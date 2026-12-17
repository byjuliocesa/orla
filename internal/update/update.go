// Package update replaces the running Orla with the latest release on GitHub: it downloads the
// release, checks its sha256, swaps the executable and restarts the systemd user service.
package update

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Set by the release build through -ldflags. Without a Version the build is a development one,
// which is never offered an update.
var (
	Version  = ""
	endpoint = "https://api.github.com/repos/byjuliocesa/orla/releases/latest"
	// latestPage redirects to the page of the latest release, whose name is the tag.
	latestPage = "https://github.com/byjuliocesa/orla/releases/latest"
)

const (
	// GitHub's API allows 60 unauthenticated requests an hour per address, shared with every other
	// program there.
	checkEvery = 30 * time.Minute
	// maxArchive and maxBinary bound what a release may unpack to.
	maxArchive = 200 << 20
	maxBinary  = 500 << 20
)

// What an update is doing.
const (
	Idle        = "idle"
	Downloading = "downloading"
	Restarting  = "restarting"
)

var (
	ErrDev     = errors.New("this Orla was built from source, so it has no release to update from")
	ErrBusy    = errors.New("an update is already in progress")
	ErrCurrent = errors.New("this is already the latest release")
)

// Activity is something a restart cuts: a headless run, which goes on by itself after it, or a
// terminal, which does not come back.
type Activity struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // "run" or "terminal"
}

type Status struct {
	// Current is the version running; empty in a development build.
	Current string `json:"current"`
	// Installed is the version on disk once an update swapped it and the restart is still due.
	Installed string `json:"installed,omitempty"`
	Latest    string `json:"latest,omitempty"`
	Notes     string `json:"notes,omitempty"`
	Available bool   `json:"available"`
	State     string `json:"state"`
	// Restarts says Orla can restart itself: it runs as a systemd user service.
	Restarts bool   `json:"restarts"`
	Unit     string `json:"unit,omitempty"`
	Error    string `json:"error,omitempty"`
	// Running is what a restart would cut now.
	Running []Activity `json:"running"`
}

type release struct {
	Tag    string  `json:"tag_name"`
	Page   string  `json:"html_url"`
	Assets []asset `json:"assets"`
}

type asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}

func (r release) asset(name string) string {
	for _, a := range r.Assets {
		if a.Name == name {
			return a.URL
		}
	}
	return ""
}

// folderOf is the folder inside a release's archive, which is named after it.
func folderOf(tag string) string { return "orla-" + tag + "-linux-amd64" }

type Updater struct {
	current, endpoint, latestPage, exe, unit string

	restart  func(ctx context.Context, unit string) error
	activity func(ctx context.Context) ([]Activity, error)

	checking sync.Mutex // one request to GitHub at a time

	mu        sync.Mutex
	latest    release
	checked   time.Time
	checkErr  string
	state     string
	installed string
	failure   string
}

// New reads the executable's path now: once the file is swapped, Linux reports it as deleted.
func New(activity func(ctx context.Context) ([]Activity, error)) *Updater {
	exe, _ := os.Executable()
	cgroup, _ := os.ReadFile("/proc/self/cgroup")
	return &Updater{
		current: Version, endpoint: endpoint, latestPage: latestPage, exe: exe, state: Idle, activity: activity,
		restart: systemctlRestart, unit: userUnit(string(cgroup), os.Getenv("SYSTEMD_EXEC_PID"), os.Getpid()),
	}
}

// userUnit is the systemd user service this process is the main process of, or empty. An Orla
// started by hand in one of the service's terminals shares its cgroup, but not its pid.
func userUnit(cgroup, execPID string, pid int) string {
	if execPID != strconv.Itoa(pid) {
		return ""
	}
	for line := range strings.Lines(cgroup) {
		p := strings.TrimSpace(line)
		if unit := path.Base(p); strings.HasSuffix(unit, ".service") && strings.Contains(p, "/user@") && !strings.HasPrefix(unit, "user@") {
			return unit
		}
	}
	return ""
}

func systemctlRestart(ctx context.Context, unit string) error {
	// Without --no-block the command would wait for the stop that kills it.
	out, err := exec.CommandContext(ctx, "systemctl", "--user", "--no-block", "restart", unit).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (u *Updater) Status(ctx context.Context) (Status, error) {
	running, err := u.activity(ctx)
	if err != nil {
		return Status{}, err
	}
	if running == nil {
		running = []Activity{}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	s := Status{
		Current: u.current, Installed: u.installed, State: u.state, Unit: u.unit, Restarts: u.unit != "",
		Error: u.failure, Running: running,
	}
	if u.current == "" {
		return s, nil
	}
	s.Latest, s.Notes = u.latest.Tag, u.latest.Page
	s.Available = newer(u.latest.Tag, u.onDisk())
	if s.Error == "" {
		s.Error = u.checkErr
	}
	return s, nil
}

// onDisk is the version the next start would run. Call it with mu held.
func (u *Updater) onDisk() string {
	if u.installed != "" {
		return u.installed
	}
	return u.current
}

// Check asks GitHub for the latest release, unless it was asked lately and now is false. What
// went wrong shows in the status.
func (u *Updater) Check(ctx context.Context, now bool) {
	if u.current == "" {
		return
	}
	u.checking.Lock()
	defer u.checking.Unlock()
	u.mu.Lock()
	fresh := !u.checked.IsZero() && time.Since(u.checked) < checkEvery
	u.mu.Unlock()
	if fresh && !now {
		return
	}
	rel, err := u.fetchLatest(ctx)
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return // the browser left; the next visit asks again
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.checked = time.Now()
	if err != nil {
		u.checkErr = "Could not check for updates: " + err.Error()
		return
	}
	u.latest, u.checkErr = rel, ""
	if now && u.state == Idle {
		u.failure = ""
	}
}

func (u *Updater) fetchLatest(ctx context.Context) (release, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var rel release
	body, err := get(ctx, u.endpoint)
	if refused, ok := errors.AsType[statusError](err); ok && (refused.code == http.StatusForbidden || refused.code == http.StatusTooManyRequests) {
		return fromPage(ctx, u.latestPage)
	}
	if err != nil {
		return rel, err
	}
	defer body.Close()
	if err := json.NewDecoder(io.LimitReader(body, 4<<20)).Decode(&rel); err != nil {
		return rel, err
	}
	if _, ok := parse(rel.Tag); !ok {
		return rel, fmt.Errorf("the latest release has no version: %q", rel.Tag)
	}
	return rel, nil
}

// fromPage finds the latest release without the API, whose hourly requests ran out: the tag from
// where latest redirects to, the files' addresses from the names the release workflow gives them.
func fromPage(ctx context.Context, latest string) (release, error) {
	const spent = "GitHub got too many requests from this network in the last hour, and its releases page "
	const later = ". Try again in an hour"
	res, err := request(ctx, http.MethodHead, latest)
	if refused, ok := errors.AsType[statusError](err); ok {
		return release{}, fmt.Errorf(spent+"answered %s"+later, refused.status)
	}
	if errors.Is(err, context.Canceled) {
		return release{}, err
	}
	if err != nil {
		return release{}, errors.New(spent + "could not be reached" + later)
	}
	res.Body.Close()
	tag := path.Base(res.Request.URL.Path)
	if _, ok := parse(tag); !ok {
		return release{}, errors.New(spent + "shows no release" + later)
	}
	releases := strings.TrimSuffix(latest, "/latest")
	archive := folderOf(tag) + ".tar.gz"
	file := func(name string) asset {
		return asset{Name: name, URL: releases + "/download/" + tag + "/" + name}
	}
	return release{Tag: tag, Page: releases + "/tag/" + tag, Assets: []asset{file(archive), file(archive + ".sha256")}}, nil
}

// statusError is an answer other than 200.
type statusError struct {
	code   int
	status string
}

func (e statusError) Error() string { return "GitHub answered " + e.status }

func get(ctx context.Context, url string) (io.ReadCloser, error) {
	res, err := request(ctx, http.MethodGet, url)
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}

func request(ctx context.Context, method, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "orla")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, statusError{res.StatusCode, res.Status}
	}
	return res, nil
}

// Apply installs the latest release, if it is newer than the one on disk, and restarts Orla. It
// returns at once; the status tells how it goes. interrupt names the activity the owner agreed
// to cut: with anything else running at the end, the release stays installed and the restart
// waits for another Apply.
func (u *Updater) Apply(interrupt []string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.current == "" {
		return ErrDev
	}
	if u.state != Idle {
		return ErrBusy
	}
	rel := u.latest
	install := newer(rel.Tag, u.onDisk())
	if !install && u.installed == "" {
		return ErrCurrent
	}
	u.failure = ""
	u.state = Downloading
	if !install {
		u.state = Restarting
	}
	go u.apply(rel, install, interrupt)
	return nil
}

func (u *Updater) apply(rel release, install bool, interrupt []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if install {
		if err := u.install(ctx, rel); err != nil {
			u.rest("Could not update: " + err.Error())
			return
		}
		u.mu.Lock()
		u.installed = rel.Tag
		u.mu.Unlock()
	}
	if u.unit == "" {
		u.rest("")
		return
	}
	running, err := u.activity(ctx)
	if err != nil {
		u.rest("Could not tell what is running: " + err.Error())
		return
	}
	if slices.ContainsFunc(running, func(a Activity) bool { return !slices.Contains(interrupt, a.ID) }) {
		u.rest("")
		return
	}
	u.mu.Lock()
	u.state = Restarting
	u.mu.Unlock()
	if err := u.restart(ctx, u.unit); err != nil {
		u.rest("Orla could not restart itself: " + err.Error())
	}
}

func (u *Updater) rest(failure string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.state, u.failure = Idle, failure
}

func (u *Updater) install(ctx context.Context, rel release) error {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return fmt.Errorf("releases are built for linux-amd64, and this is %s-%s", runtime.GOOS, runtime.GOARCH)
	}
	folder := folderOf(rel.Tag)
	archive := folder + ".tar.gz"
	if rel.asset(archive) == "" || rel.asset(archive+".sha256") == "" {
		return fmt.Errorf("release %s lacks %s or its .sha256", rel.Tag, archive)
	}
	want, err := fetchSum(ctx, rel.asset(archive+".sha256"))
	if err != nil {
		return err
	}

	// Beside the executable: a rename is atomic only within one filesystem.
	dir, err := os.MkdirTemp(filepath.Dir(u.exe), ".orla-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	tgz := filepath.Join(dir, "orla.tar.gz")
	if err := download(ctx, rel.asset(archive), tgz, want); err != nil {
		return err
	}
	next := filepath.Join(dir, "orla")
	if err := extract(tgz, folder+"/orla", next); err != nil {
		return err
	}
	// A binary that cannot run here must not take the place of one that does.
	out, err := exec.CommandContext(ctx, next, "version").Output()
	if err != nil {
		return fmt.Errorf("the new version does not run here: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != rel.Tag {
		return fmt.Errorf("the download says it is %q, not %s", got, rel.Tag)
	}
	return swap(u.exe, next)
}

// swap puts next in exe's place, keeping the old one as exe.previous.
func swap(exe, next string) error {
	previous := exe + ".previous"
	if err := os.Remove(previous); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Link(exe, previous); err != nil {
		return err
	}
	return os.Rename(next, exe)
}

var sumLine = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

func fetchSum(ctx context.Context, url string) (string, error) {
	body, err := get(ctx, url)
	if err != nil {
		return "", err
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, 4096))
	if err != nil {
		return "", err
	}
	sum, _, _ := strings.Cut(strings.TrimSpace(string(raw)), " ")
	if !sumLine.MatchString(sum) {
		return "", errors.New("the release's .sha256 is not a checksum")
	}
	return strings.ToLower(sum), nil
}

func download(ctx context.Context, url, to, want string) error {
	body, err := get(ctx, url)
	if err != nil {
		return err
	}
	defer body.Close()
	f, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, maxArchive+1))
	if err != nil {
		return err
	}
	if n > maxArchive {
		return errors.New("the download is too large")
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return errors.New("the download's sha256 does not match the release's")
	}
	return f.Close()
}

// extract writes one file of the archive, synced, so a power cut after the swap cannot leave an
// empty executable.
func extract(tgz, name, to string) error {
	f, err := os.Open(tgz)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("the download has no %s", name)
		}
		if err != nil {
			return err
		}
		if h.Name != name || h.Typeflag != tar.TypeReg {
			continue
		}
		if h.Size > maxBinary {
			return errors.New("the executable is too large")
		}
		out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		defer out.Close()
		if _, err := io.Copy(out, tr); err != nil {
			return err
		}
		if err := out.Sync(); err != nil {
			return err
		}
		return out.Close()
	}
}

// parse reads a release tag, vMAJOR.MINOR.PATCH.
func parse(tag string) ([3]int, bool) {
	var v [3]int
	rest, ok := strings.CutPrefix(tag, "v")
	parts := strings.Split(rest, ".")
	if !ok || len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func newer(a, b string) bool {
	x, okA := parse(a)
	y, okB := parse(b)
	return okA && okB && slices.Compare(x[:], y[:]) > 0
}
