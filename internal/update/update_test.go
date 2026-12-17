package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeRelease serves tag as GitHub would, its binary a script that prints says.
func fakeRelease(t *testing.T, tag, says string, corrupt bool) string {
	t.Helper()
	name := "orla-" + tag + "-linux-amd64"
	script := "#!/bin/sh\necho " + says + "\n"
	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: name + "/orla", Mode: 0o755, Size: int64(len(script)), Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte(script))
	tw.Close()
	gz.Close()
	sum := fmt.Sprintf("%x  %s.tar.gz\n", sha256.Sum256(tgz.Bytes()), name)
	if corrupt {
		sum = strings.Repeat("0", 64) + "  x\n"
	}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/latest", func(w http.ResponseWriter, _ *http.Request) {
		asset := func(n string) map[string]string {
			return map[string]string{"name": n, "browser_download_url": srv.URL + "/" + n}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": tag, "assets": []any{asset(name + ".tar.gz"), asset(name + ".tar.gz.sha256")}})
	})
	mux.HandleFunc("/"+name+".tar.gz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(tgz.Bytes()) })
	mux.HandleFunc("/"+name+".tar.gz.sha256", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(sum)) })
	return srv.URL + "/latest"
}

func updater(t *testing.T, endpoint string, running *[]Activity) (*Updater, *int) {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "orla")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	restarts := 0
	u := &Updater{
		current: "v0.1.9", endpoint: endpoint, exe: exe, unit: "orla.service", state: Idle,
		restart:  func(context.Context, string) error { restarts++; return nil },
		activity: func(context.Context) ([]Activity, error) { return *running, nil },
	}
	u.Check(t.Context(), true)
	return u, &restarts
}

// settle waits for Apply's work; a restart leaves the state at Restarting.
func settle(t *testing.T, u *Updater, want string) Status {
	t.Helper()
	for range 500 {
		s, err := u.Status(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if s.State == want {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the update never reached %s", want)
	return Status{}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestUpdateSwapsAndRestarts(t *testing.T) {
	u, _ := updater(t, fakeRelease(t, "v0.1.10", "v0.1.10", false), &[]Activity{})
	if s, _ := u.Status(t.Context()); !s.Available || s.Latest != "v0.1.10" {
		t.Fatalf("v0.1.10 not offered over v0.1.9: %+v", s)
	}
	if err := u.Apply(nil); err != nil {
		t.Fatal(err)
	}
	settle(t, u, Restarting)
	if !strings.Contains(read(t, u.exe), "echo v0.1.10") || read(t, u.exe+".previous") != "old" {
		t.Fatal("the executable was not swapped, or the old one not kept")
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(u.exe), ".orla-update-*"))
	if len(left) > 0 {
		t.Fatalf("left behind: %v", left)
	}
}

func TestBadDownloadLeavesTheExecutable(t *testing.T) {
	for name, endpoint := range map[string]string{
		"sha256 does not match": fakeRelease(t, "v0.1.10", "v0.1.10", true),
		"says it is":            fakeRelease(t, "v0.1.10", "v9.9.9", false),
	} {
		u, restarts := updater(t, endpoint, &[]Activity{})
		if err := u.Apply(nil); err != nil {
			t.Fatal(err)
		}
		s := settle(t, u, Idle)
		if !strings.Contains(s.Error, name) || s.Installed != "" || read(t, u.exe) != "old" || *restarts != 0 {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

func TestRestartWaitsForWhatTheOwnerWasNotTold(t *testing.T) {
	running := []Activity{{ID: "run_told", Kind: "run"}, {ID: "run_new", Kind: "run"}}
	u, restarts := updater(t, fakeRelease(t, "v0.1.10", "v0.1.10", false), &running)
	if err := u.Apply([]string{"run_told"}); err != nil {
		t.Fatal(err)
	}
	s := settle(t, u, Idle)
	if s.Installed != "v0.1.10" || s.Available || *restarts != 0 {
		t.Fatalf("restarted over a run nobody agreed to cut: %+v", s)
	}
	if err := u.Apply([]string{"run_told", "run_new"}); err != nil {
		t.Fatal(err)
	}
	settle(t, u, Restarting)
}

func TestOutsideAServiceItOnlyInstalls(t *testing.T) {
	u, restarts := updater(t, fakeRelease(t, "v0.1.10", "v0.1.10", false), &[]Activity{})
	u.unit = ""
	if err := u.Apply(nil); err != nil {
		t.Fatal(err)
	}
	if s := settle(t, u, Idle); s.Installed != "v0.1.10" || s.Restarts || *restarts != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestDevBuildIsNotOffered(t *testing.T) {
	u, _ := updater(t, fakeRelease(t, "v0.1.10", "v0.1.10", false), &[]Activity{})
	u.current = ""
	if s, _ := u.Status(t.Context()); s.Available || s.Latest != "" {
		t.Fatalf("%+v", s)
	}
	if err := u.Apply(nil); err != ErrDev {
		t.Fatalf("Apply = %v", err)
	}
}

func TestUserUnit(t *testing.T) {
	const user = "0::/user.slice/user-1000.slice/user@1000.service/app.slice/"
	for _, c := range []struct{ cgroup, pid, want string }{
		{user + "orla.service\n", "42", "orla.service"},
		{user + "orla.service\n", "41", ""}, // started by hand inside the service
		{user + "app-kitty.scope\n", "42", ""},
		{"0::/system.slice/orla.service\n", "42", ""},
	} {
		if got := userUnit(c.cgroup, c.pid, 42); got != c.want {
			t.Errorf("userUnit(%q, %s) = %q, want %q", c.cgroup, c.pid, got, c.want)
		}
	}
}

// withoutAPI is a GitHub whose API answers status. Its releases page redirects to tag, or answers
// 503 when tag is empty.
func withoutAPI(t *testing.T, status int, tag string, corrupt bool) *Updater {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/api", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		if tag == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		http.Redirect(w, r, "/releases/tag/"+tag, http.StatusFound)
	})
	mux.HandleFunc("/releases/tag/", func(http.ResponseWriter, *http.Request) {})
	if tag != "" {
		files := strings.TrimSuffix(fakeRelease(t, tag, tag, corrupt), "/latest")
		mux.HandleFunc("/releases/download/"+tag+"/{name}", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, files+"/"+r.PathValue("name"), http.StatusFound)
		})
	}
	u, _ := updater(t, srv.URL+"/api", &[]Activity{})
	u.latestPage = srv.URL + "/releases/latest"
	u.Check(t.Context(), true)
	return u
}

func TestSpentAPIFallsBackToTheReleasesPage(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests} {
		u := withoutAPI(t, status, "v0.1.10", false)
		s, _ := u.Status(t.Context())
		if !s.Available || s.Latest != "v0.1.10" || s.Error != "" || !strings.HasSuffix(s.Notes, "/releases/tag/v0.1.10") {
			t.Fatalf("%d: %+v", status, s)
		}
		if err := u.Apply(nil); err != nil {
			t.Fatal(err)
		}
		settle(t, u, Restarting)
		if !strings.Contains(read(t, u.exe), "echo v0.1.10") {
			t.Fatalf("%d: the executable was not swapped", status)
		}
	}
}

func TestFallbackStillChecksTheSum(t *testing.T) {
	u := withoutAPI(t, http.StatusForbidden, "v0.1.10", true)
	if err := u.Apply(nil); err != nil {
		t.Fatal(err)
	}
	if s := settle(t, u, Idle); !strings.Contains(s.Error, "sha256 does not match") || read(t, u.exe) != "old" {
		t.Fatalf("%+v", s)
	}
}

func TestBothWaysFailing(t *testing.T) {
	const spent = "Could not check for updates: GitHub got too many requests from this network in the last hour, and its releases page "
	says := func(u *Updater, want string) {
		t.Helper()
		if s, _ := u.Status(t.Context()); s.Error != spent+want+". Try again in an hour" || s.Available {
			t.Errorf("%+v", s)
		}
	}
	u := withoutAPI(t, http.StatusForbidden, "", false)
	says(u, "answered 503 Service Unavailable")
	says(withoutAPI(t, http.StatusForbidden, "nightly", false), "shows no release")
	gone := httptest.NewServer(nil)
	u.latestPage = gone.URL + "/releases/latest"
	gone.Close()
	u.Check(t.Context(), true)
	says(u, "could not be reached")
}

func TestOtherFailuresDoNotFallBack(t *testing.T) {
	u := withoutAPI(t, http.StatusInternalServerError, "v0.1.10", false)
	if s, _ := u.Status(t.Context()); s.Available || s.Error != "Could not check for updates: GitHub answered 500 Internal Server Error" {
		t.Fatalf("%+v", s)
	}
}
