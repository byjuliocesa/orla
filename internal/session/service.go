package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/byjuliocesa/orla/internal/auth"
	"github.com/byjuliocesa/orla/internal/engine/cli"
	"github.com/byjuliocesa/orla/internal/events"
	"github.com/byjuliocesa/orla/internal/git"
	"github.com/byjuliocesa/orla/internal/id"
	"github.com/byjuliocesa/orla/internal/store"
)

var (
	// ErrBusy: a CLI conversation runs one prompt at a time, so a session takes one run at a
	// time too.
	ErrBusy         = errors.New("session already has a run in progress")
	ErrUnknownAgent = errors.New("unknown agent")
	ErrNotRunning   = errors.New("session has no run in progress")
)

// Agents that can back a session.
var Agents = []string{"claude"}

// Runner runs one headless CLI run. cli.Claude is one.
type Runner interface {
	Run(ctx context.Context, spec cli.Spec, emit func(cli.Out), native func(string)) cli.Outcome
}

// Service owns sessions and their runs.
type Service struct {
	log     *slog.Logger
	store   *store.Store
	bus     *events.Bus
	runners map[string]Runner

	// ctx outlives any request: a run goes on after the client that started it leaves.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu     sync.Mutex
	active map[string]*active // by session id
	// runSecrets and approvals are guarded by mu.
	runSecrets map[string]runAccess // by run id, while the run is in progress
	approvals  map[string]*pending  // by approval id
	// watchers follow the files of sessions with a run in progress, by session id.
	watchers map[string]*git.Watcher

	// approvalsURL is where a run's MCP endpoint lives, followed by the run id. Empty leaves
	// permission prompts to the CLI's own settings.
	approvalsURL string
	// interrupted are the runs the last process left in progress, to be started again.
	interrupted  []store.Run
	approvalWait time.Duration

	// media is where pictures from tool results are kept, one folder each, as uploads are;
	// empty drops them.
	media string
	// scans follow, by run id, the pictures a run made on disk. Guarded by mu.
	scans map[string]*scan

	// beforeRun readies a session's folder before each run and again after it, such as its
	// environment files.
	beforeRun func(ctx context.Context, cwd string)

	// secretsFrom reads the values of the secrets a session receives.
	secretsFrom func(names []string) (map[string]string, error)
	// redactors hide, by run id, the secret values of a run in progress. Guarded by mu.
	redactors map[string]*strings.Replacer

	hookMu sync.Mutex
	// stopping holds interactive runs past their Stop, waiting for the transcript. Guarded by
	// hookMu.
	stopping map[string]bool
	// calls are the tool calls of interactive runs waiting for their result, by session id.
	// Guarded by hookMu.
	calls map[string][]openCall
}

type active struct {
	run    string
	cancel context.CancelFunc
	// mode is the permission mode the run was started in, told with its approval requests.
	mode string
}

func NewService(log *slog.Logger, st *store.Store, bus *events.Bus, runners map[string]Runner) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		log: log, store: st, bus: bus, runners: runners,
		ctx: ctx, cancel: cancel, active: map[string]*active{},
		stopping: map[string]bool{}, calls: map[string][]openCall{},
		runSecrets: map[string]runAccess{}, approvals: map[string]*pending{},
		redactors:    map[string]*strings.Replacer{},
		watchers:     map[string]*git.Watcher{},
		approvalWait: defaultApprovalWait,
	}
}

// ApprovalsAt has headless runs send permission prompts to Orla, at url followed by the run id.
// Call it before the first run.
// KeepMedia sets the folder pictures from tool results are kept in, served as uploads.
func (s *Service) KeepMedia(dir string) { s.media = dir }

// BeforeRun sets what readies a session's folder before and after each of its runs.
func (s *Service) BeforeRun(f func(ctx context.Context, cwd string)) { s.beforeRun = f }

func (s *Service) ApprovalsAt(url string) { s.approvalsURL = url }

// Recover closes runs left "running" by a previous process. Their CLI died with it, so they
// end as failed, with the run.finished event clients wait for.
func (s *Service) Recover(ctx context.Context) error {
	runs, err := s.store.RunningRuns(ctx)
	if err != nil {
		return err
	}
	for _, r := range runs {
		if n := cli.KillLeftovers(r.ID); n > 0 {
			s.log.Warn("killed processes left by a run interrupted by a crash", "run", r.ID, "count", n)
		}
		sess, err := s.store.Session(ctx, r.Session)
		if err != nil {
			return err
		}
		s.publish(ctx, sess, r.ID, events.RunFinished, map[string]any{
			"status": store.RunFailed, "summary": "the server stopped while this run was in progress",
		})
		if err := s.store.FinishRun(ctx, r.ID, store.RunFailed, time.Now()); err != nil {
			return err
		}
		// A run typed in a terminal belongs to that terminal; a headless one Orla started again.
		if sess.Terminal == "" {
			s.interrupted = append(s.interrupted, r)
		}
	}
	return nil
}

// LastOptions is the permission mode, model and effort the session's latest run had, empty when
// it has none: a message sent without them keeps what the session was using.
func (s *Service) LastOptions(ctx context.Context, sessionID string) (mode, model, effort string) {
	evs, err := s.store.After(ctx, sessionID, 0, 200_000)
	if err != nil {
		return "", "", ""
	}
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Type != events.RunStarted {
			continue
		}
		var d struct {
			Mode   string `json:"permission_mode"`
			Model  string `json:"model"`
			Effort string `json:"effort"`
		}
		_ = json.Unmarshal(evs[i].Data, &d)
		return d.Mode, d.Model, d.Effort
	}
	return "", "", ""
}

// ResumeInterrupted starts again, in the same sessions, the runs Recover found cut short, with
// the mode and model they had, asking the agent to go on from where it stopped. Call it once the
// API is up: a run's approvals go through it.
func (s *Service) ResumeInterrupted(ctx context.Context) {
	runs := s.interrupted
	s.interrupted = nil
	if raw, err := s.store.Pref(ctx, interruptedPref); err == nil && raw != nil {
		var cut []store.Run
		if json.Unmarshal(raw, &cut) == nil {
			for _, r := range cut {
				if !slices.ContainsFunc(runs, func(x store.Run) bool { return x.ID == r.ID }) {
					runs = append(runs, r)
				}
			}
		}
		_ = s.store.SetPref(ctx, interruptedPref, json.RawMessage("[]"))
	}
	for _, r := range runs {
		opts := RunOptions{Prompt: "Orla restarted while this message was running, and it stopped midway. " +
			"Go on from where it stopped; do not redo what is already done. The message was:\n\n" + r.Prompt}
		if evs, err := s.store.After(ctx, r.Session, 0, 200_000); err == nil {
			for _, e := range evs {
				if e.Run != r.ID || e.Type != events.RunStarted {
					continue
				}
				var d struct {
					Mode   string `json:"permission_mode"`
					Model  string `json:"model"`
					Effort string `json:"effort"`
				}
				_ = json.Unmarshal(e.Data, &d)
				opts.PermissionMode, opts.Model, opts.Effort = d.Mode, d.Model, d.Effort
				break
			}
		}
		if _, err := s.Start(ctx, r.Session, opts); err != nil {
			s.log.Warn("could not resume an interrupted run", "run", r.ID, "session", r.Session, "err", err)
			continue
		}
		s.log.Info("resumed a run the restart interrupted", "run", r.ID, "session", r.Session)
	}
}

func (s *Service) Create(ctx context.Context, agent, cwd string) (store.Session, error) {
	if !slices.Contains(Agents, agent) || s.runners[agent] == nil {
		return store.Session{}, fmt.Errorf("%w: %q", ErrUnknownAgent, agent)
	}
	sess := store.Session{ID: id.New("ses"), Agent: agent, Cwd: cwd, Created: time.Now().UTC()}
	return sess, s.store.CreateSession(ctx, sess)
}

// Fork makes a session that goes on from where from's conversation is now, on a path of its
// own: its first run resumes that conversation under a new id, and from is left as it was.
// at is the CLI's id of the last message kept; empty keeps the whole conversation.
func (s *Service) Fork(ctx context.Context, from store.Session, title, at, run string) (store.Session, error) {
	if from.NativeSession == "" {
		return store.Session{}, ErrNothingToFork
	}
	sess := store.Session{
		ID: id.New("ses"), Agent: from.Agent, Cwd: from.Cwd, Created: time.Now().UTC(),
		Title: title, ForkOf: from.NativeSession, ForkAt: at, ForkParent: from.ID, ForkRun: run,
	}
	return sess, s.store.CreateSession(ctx, sess)
}

// ErrNothingToFork: the session has no CLI conversation yet.
var ErrNothingToFork = errors.New("the session has no conversation to fork yet")

// Busy reports the run in progress in a session, if any.
func (s *Service) Busy(session string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.active[session]
	if !ok {
		return "", false
	}
	return a.run, true
}

type RunOptions struct {
	Prompt         string
	PermissionMode string
	Model          string
	// Effort is the CLI's effort level (low, medium, high, xhigh, max); empty keeps its default.
	Effort string
	// AddDirs are folders outside the session's own that the agent may read, such as uploads.
	AddDirs   []string
	ParentRun string
}

// Start begins a run in the background and returns its id. Its progress is published as
// events on the session.
func (s *Service) Start(ctx context.Context, sessionID string, opts RunOptions) (store.Run, error) {
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return store.Run{}, err
	}
	runner := s.runners[sess.Agent]
	if runner == nil {
		return store.Run{}, fmt.Errorf("%w: %q", ErrUnknownAgent, sess.Agent)
	}
	// A conversation also typed into a terminal: resuming it headless at the same time would
	// fork it.
	if running, err := s.store.RunningRunsOf(ctx, sess.ID); err != nil {
		return store.Run{}, err
	} else if len(running) > 0 {
		return store.Run{}, ErrBusy
	}

	run := store.Run{
		ID: id.New("run"), Session: sess.ID, ParentRun: opts.ParentRun, Prompt: opts.Prompt,
		Status: store.RunRunning, Started: time.Now().UTC(),
	}
	runCtx, cancel := context.WithCancel(s.ctx)

	// Claimed before anything is stored, so two concurrent starts cannot both get through.
	s.mu.Lock()
	if _, busy := s.active[sess.ID]; busy {
		s.mu.Unlock()
		cancel()
		return store.Run{}, ErrBusy
	}
	s.active[sess.ID] = &active{run: run.ID, cancel: cancel, mode: opts.PermissionMode}
	s.mu.Unlock()

	release := func() {
		s.mu.Lock()
		delete(s.active, sess.ID)
		s.mu.Unlock()
		cancel()
	}
	if err := s.store.CreateRun(ctx, run); err != nil {
		release()
		return store.Run{}, err
	}
	s.publish(ctx, sess, run.ID, events.RunStarted, map[string]any{
		"prompt": opts.Prompt, "cwd": sess.Cwd, "permission_mode": opts.PermissionMode,
		"model": opts.Model, "effort": opts.Effort, "resumes": sess.NativeSession,
	})

	s.wg.Go(func() {
		defer release()
		resume, fork, resumeAt := sess.NativeSession, false, ""
		if resume == "" && sess.ForkOf != "" {
			// Resumed under a new id, which the run reports, up to where the fork was made.
			resume, fork, resumeAt = sess.ForkOf, true, sess.ForkAt
		}
		secrets := s.secretsFor(sess.ID, sess.Secrets)
		s.hideSecrets(run.ID, secrets)
		defer s.forgetSecrets(run.ID)
		spec := cli.Spec{
			Run: run.ID, Session: sess.ID, Cwd: sess.Cwd, Prompt: opts.Prompt, Resume: resume, Fork: fork,
			ResumeAt:       resumeAt,
			Settings:       cli.SkillSettings(Off(sess)),
			System:         System(opts.Prompt) + Always(userHome(), sess.Cwd, sess.SkillsAlways) + secretNote(secrets),
			Env:            secretEnv(secrets),
			PermissionMode: opts.PermissionMode, Model: opts.Model, Effort: opts.Effort, AddDirs: opts.AddDirs,
		}
		if s.approvalsURL != "" {
			// The secret ties the MCP endpoint to this run: a run can only ask for itself.
			secret := auth.NewSecret()
			s.storeRunAccess(run.ID, sess, secret, runCtx)
			defer s.dropRunAccess(run.ID)
			// The CLI outwaits Orla, so a request ends by Orla's rule, which the owner was told.
			spec.Approvals = &cli.Approvals{URL: s.approvalsURL + run.ID, Token: secret, Wait: s.approvalWait + time.Minute}
		}
		if s.beforeRun != nil {
			s.beforeRun(runCtx, sess.Cwd)
		}
		// Recording is never cancelled: a run stopped midway, or by shutdown, must still store
		// what it did and how it ended.
		record := context.WithoutCancel(runCtx)
		if s.beforeRun != nil {
			// After the run too: a repository it cloned gets its files before the next message.
			defer s.beforeRun(record, sess.Cwd)
		}
		outcome := runner.Run(runCtx, spec,
			func(out cli.Out) { s.publish(record, sess, run.ID, out.Type, out.Data) },
			func(native string) {
				sess.NativeSession = native
				if err := s.store.SetNativeSession(record, sess.ID, native); err != nil {
					s.log.Error("saving native session", "session", sess.ID, "err", err)
				}
			})

		s.publish(record, sess, run.ID, events.RunFinished, map[string]any{
			"status": outcome.Status, "summary": outcome.Summary,
		})
		if err := s.store.FinishRun(record, run.ID, outcome.Status, time.Now()); err != nil {
			s.log.Error("finishing run", "run", run.ID, "err", err)
		}
	})
	return run, nil
}

// Cancel stops the run in progress in a session. It returns once the stop is requested; the
// run.finished event says when it is over.
func (s *Service) Cancel(session string) error {
	s.mu.Lock()
	a, ok := s.active[session]
	s.mu.Unlock()
	if !ok {
		return ErrNotRunning
	}
	a.cancel()
	return nil
}

// Close cancels every run and waits for them to record how they ended.
func (s *Service) Close() {
	// Runs a stop cuts end as cancelled, which reads like the owner stopping them: note them
	// first, so the next start resumes them as it does the ones a crash leaves.
	ctx := context.Background()
	if runs, err := s.store.RunningRuns(ctx); err == nil && len(runs) > 0 {
		var cut []store.Run
		for _, r := range runs {
			if sess, err := s.store.Session(ctx, r.Session); err == nil && sess.Terminal == "" {
				cut = append(cut, r)
			}
		}
		if raw, err := json.Marshal(cut); err == nil {
			_ = s.store.SetPref(ctx, interruptedPref, raw)
		}
	}
	s.cancel()
	s.wg.Wait()
}

// interruptedPref keeps the runs the last stop cut, until the next start resumes them.
const interruptedPref = "session.interrupted"

func (s *Service) publish(ctx context.Context, sess store.Session, run, typ string, data any) {
	if typ == events.RunFinished {
		// The run's last changes come before its end, so a client that reloads when a run
		// ends sees them.
		s.unwatchFiles(sess.ID)
	}
	if typ == events.ToolResult {
		data = s.withImages(run, sess.Cwd, data)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		s.log.Error("encoding event", "type", typ, "err", err)
		return
	}
	raw = s.redact(run, raw)
	_, err = s.bus.Publish(ctx, events.Event{
		Session: sess.ID,
		Run:     run,
		Source:  events.Source{Engine: events.EngineCLI, Agent: sess.Agent, NativeSession: sess.NativeSession},
		Type:    typ,
		Data:    raw,
	})
	if err != nil {
		s.log.Error("publishing event", "type", typ, "session", sess.ID, "err", err)
	}
	switch typ {
	case events.RunStarted:
		s.watchFiles(ctx, sess, run)
		s.mu.Lock()
		if s.scans == nil {
			s.scans = map[string]*scan{}
		}
		s.scans[run] = &scan{since: time.Now(), seen: map[string]bool{}}
		s.mu.Unlock()
	case events.RunFinished:
		s.mu.Lock()
		delete(s.scans, run)
		s.mu.Unlock()
	case events.ToolCall:
		s.noteCall(run, data)
	case events.ToolResult:
		s.mu.Lock()
		if w := s.watchers[sess.ID]; w != nil {
			w.Nudge()
		}
		s.mu.Unlock()
	}
}

// watchEvery is how often a run's work tree is checked between tool results, for changes no
// tool result announces: a background process, or the owner typing in the terminal.
const watchEvery = 3 * time.Second

// maxChangedPaths bounds the paths one files.changed event lists.
const maxChangedPaths = 200

// watchFiles reports the files a run changes as files.changed events, while it is in progress.
// It is called before the run does anything, so the state it starts from is the run's own.
func (s *Service) watchFiles(ctx context.Context, sess store.Session, run string) {
	if s.ctx.Err() != nil {
		return
	}
	record := context.WithoutCancel(s.ctx)
	w, err := git.Watch(ctx, sess.Cwd, watchEvery, func(paths []string) {
		data := map[string]any{"paths": paths}
		if len(paths) > maxChangedPaths {
			data = map[string]any{"paths": paths[:maxChangedPaths], "more": len(paths) - maxChangedPaths}
		}
		s.publish(record, sess, run, events.FilesChanged, data)
	})
	if err != nil {
		return // not a repository, or gone: nothing to review
	}
	s.mu.Lock()
	old := s.watchers[sess.ID]
	s.watchers[sess.ID] = w
	s.mu.Unlock()
	if old != nil {
		old.Stop()
	}
	s.wg.Go(func() { w.Run(s.ctx) })
}

func (s *Service) unwatchFiles(session string) {
	s.mu.Lock()
	w := s.watchers[session]
	delete(s.watchers, session)
	s.mu.Unlock()
	if w != nil {
		w.Stop()
	}
}
