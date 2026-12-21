package main

import (
	"encoding/json"

	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/byjuliocesa/orla/internal/channel"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/byjuliocesa/orla/internal/account"
	"github.com/byjuliocesa/orla/internal/auth"
	"github.com/byjuliocesa/orla/internal/automation"
	"github.com/byjuliocesa/orla/internal/engine/cli"
	"github.com/byjuliocesa/orla/internal/events"
	"github.com/byjuliocesa/orla/internal/flow"
	"github.com/byjuliocesa/orla/internal/library"
	"github.com/byjuliocesa/orla/internal/server"
	"github.com/byjuliocesa/orla/internal/session"
	"github.com/byjuliocesa/orla/internal/store"
	"github.com/byjuliocesa/orla/internal/terminal"
	"github.com/byjuliocesa/orla/internal/update"
	"github.com/byjuliocesa/orla/internal/webui"
)

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	// Loopback by default: the API opens shells on this machine, so reaching it from outside
	// must be a deliberate choice.
	addr := fs.String("addr", defaultAddr, "address to listen on")
	dataDir := fs.String("data", defaultDataDir(), "directory for the database and token")
	claudePath := fs.String("claude", "claude", "the Claude Code executable")
	uiDev := fs.String("ui-dev", "", "serve the web client from this Vite dev server (development)")
	_ = fs.Parse(args)

	var ui http.Handler
	switch {
	case *uiDev != "":
		target, err := url.Parse(*uiDev)
		if err != nil || target.Host == "" {
			return fmt.Errorf("-ui-dev: %q is not a URL", *uiDev)
		}
		ui = webui.DevProxy(target)
	case webui.Files() != nil:
		ui = webui.Handler(webui.Files())
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if host, _, err := net.SplitHostPort(*addr); err == nil {
		if ip := net.ParseIP(host); host == "" || (ip != nil && !ip.IsLoopback()) {
			log.Warn("listening beyond loopback: anyone who reaches this address and has the token gets a shell",
				"addr", *addr)
		}
	}

	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		return err
	}
	token, err := auth.LoadOrCreateToken(tokenPath(*dataDir))
	if err != nil {
		return fmt.Errorf("token: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := store.Open(ctx, filepath.Join(*dataDir, "orla.db"))
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer db.Close()

	bus := events.NewBus(db)
	claude := cli.Claude{Path: *claudePath}
	sessions := session.NewService(log, db, bus, map[string]session.Runner{
		"claude": claude,
	})
	sessions.ApprovalsAt("http://" + *addr + "/mcp/runs/")
	// Pictures the agent reads are kept with the uploads, where the browser fetches them.
	sessions.KeepMedia(filepath.Join(*dataDir, "uploads"))
	if err := sessions.Recover(ctx); err != nil {
		return fmt.Errorf("recovering runs: %w", err)
	}
	terminals := terminal.NewManager()
	if home, err := os.UserHomeDir(); err == nil {
		if err := flow.Install(home); err != nil {
			log.Warn("installing /newflow", "err", err)
		}
	}

	// Automations reach Orla over its own API, with its token.
	// The library: the owner's skills, flows and automations, kept in a repository of their own.
	home, _ := os.UserHomeDir()
	shelf := &library.Manager{Root: filepath.Join(*dataDir, "library"), Home: home, Settings: filepath.Join(*dataDir, "library.json"), Keys: filepath.Join(*dataDir, "ssh"), Log: log, Claude: claude.Exe}
	shelf.AdoptOwnerKey(context.Background())
	shelf.ShareKey()
	// Each run finds its repository's environment files in place.
	sessions.BeforeRun(func(ctx context.Context, cwd string) {
		if err := shelf.WriteEnvsAround(ctx, cwd); err != nil {
			log.Warn("library env", "cwd", cwd, "err", err)
		}
	})
	sessions.SecretsFrom(shelf.SecretValues)
	// The accounts' logins stay out of the library: they are this machine's alone.
	claudeHome := home
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		claudeHome = dir
	}
	accounts, err := account.Open(filepath.Join(*dataDir, "accounts"), claudeHome, claude.Exe, claude.Status, log)
	if err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	sessions.AccountsFrom(accounts)
	go func() {
		if err := shelf.ApplyMCP(ctx); err != nil {
			log.Warn("library mcp", "err", err)
		}
	}()
	go shelf.Run(ctx)

	automations := &automation.Manager{URL: "http://" + *addr, Token: token, Bus: bus, Logs: filepath.Join(*dataDir, "automations"), Log: log}
	defer automations.Close()

	// Every request derives from this, so ending it on shutdown ends the event streams, which
	// otherwise stay open until the client leaves: Shutdown does not cancel requests.
	requests, endRequests := context.WithCancel(context.Background())
	defer endRequests()
	whatsapp := &channel.WhatsApp{
		Dir: *dataDir, Hub: &channel.Hub{Path: filepath.Join(*dataDir, "comms-hub.json")}, Bus: bus, Log: log, Busy: session.ErrBusy,
		// What a message from a session is labeled with: its title, else its folder.
		Title: func(ctx context.Context, sid string) string {
			s, err := db.Session(ctx, sid)
			if err != nil {
				return ""
			}
			if s.Title != "" {
				return s.Title
			}
			return filepath.Base(s.Cwd)
		},
		Load: func(ctx context.Context) (channel.WhatsAppConfig, error) {
			var c channel.WhatsAppConfig
			raw, err := db.Pref(ctx, "whatsapp")
			if err == nil && raw != nil {
				err = json.Unmarshal(raw, &c)
			}
			return c, err
		},
		Save: func(ctx context.Context, c channel.WhatsAppConfig) error {
			raw, _ := json.Marshal(c)
			return db.SetPref(ctx, "whatsapp", raw)
		},
		// WhatsApp messages run in auto mode, since nobody is at the screen to approve, with the
		// model and effort the session last ran with.
		Start: func(ctx context.Context, sid, prompt string) (string, error) {
			_, model, effort := sessions.LastOptions(ctx, sid)
			r, err := sessions.Start(ctx, sid, session.RunOptions{Prompt: prompt, PermissionMode: "auto", Model: model, Effort: effort})
			return r.ID, err
		},
	}
	models := &cli.ModelList{Ask: claude.Models, Exe: claude.Exe, Latest: cli.LatestRelease}
	srv := &http.Server{
		Addr:        *addr,
		BaseContext: func(net.Listener) context.Context { return requests },
		Handler: server.New(server.Deps{
			Log: log, Token: token, Terminals: terminals, Store: db, Bus: bus, Sessions: sessions,
			HookURL: "http://" + *addr + "/hooks/claude", UI: ui, Titler: claude.Title, Contexter: claude.Context, Library: claude.Library,
			Worktrees:   filepath.Join(*dataDir, "worktrees"),
			Uploads:     filepath.Join(*dataDir, "uploads"),
			Automations: automations,
			WhatsApp:    whatsapp,
			Updater:     update.New(server.Interruptible(db, terminals)),
			Shelf:       shelf,
			Models:      models.Get,
			Accounts:    accounts,
			Agents: []server.Agent{{
				ID: "claude", Name: "Claude Code", Status: claude.Status,
				Install: []string{"sh", "-c", cli.InstallCommand},
				Login:   func() []string { return []string{claude.Exe(), "auth", "login"} },
			}},
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	failed := make(chan error, 1)
	// What WhatsApp kept is loaded before the hub can deliver, and owed answers go on.
	whatsapp.Open(context.Background())
	go func() {
		// What was on when Orla stopped runs again, once the API it talks to is up.
		time.Sleep(500 * time.Millisecond)
		server.ResumeAutomations(context.Background(), db, automations, log)
		sessions.ResumeInterrupted(context.Background())
	}()
	// Asked now, so the first prompt box finds the list ready.
	go models.Get(ctx, false)
	go func() {
		log.Info("listening", "addr", *addr, "data", *dataDir, "token_file", tokenPath(*dataDir))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			failed <- err
		}
	}()

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Runs record how they ended before the streams that report them close.
	sessions.Close()
	automations.Close()
	terminals.CloseAll()
	endRequests()
	if err := srv.Shutdown(shutdown); err != nil {
		return srv.Close()
	}
	return nil
}
