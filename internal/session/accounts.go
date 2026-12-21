package session

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/byjuliocesa/orla/internal/account"
	"github.com/byjuliocesa/orla/internal/engine/cli"
	"github.com/byjuliocesa/orla/internal/events"
	"github.com/byjuliocesa/orla/internal/store"
)

// AccountsFrom sets the accounts runs sign in to. Call it before the first run.
func (s *Service) AccountsFrom(m *account.Manager) { s.accounts = m }

// maxRenewals bounds how often one run may go on after its login ended.
const maxRenewals = 3

// runOnAccount runs the CLI signed in to the session's account. When the account refuses midway,
// the same run goes on in the same conversation: with the login renewed if it ended, or in
// another account if the limit was hit, the owner turned switching on and the session did not
// pick its account itself.
func (s *Service) runOnAccount(ctx, record context.Context, sess *store.Session, run string, runner Runner, spec cli.Spec, secrets map[string]string) cli.Outcome {
	publish := func(out cli.Out) { s.publish(record, *sess, run, out.Type, out.Data) }
	native := func(native string) {
		sess.NativeSession = native
		if err := s.store.SetNativeSession(record, sess.ID, native); err != nil {
			s.log.Error("saving native session", "session", sess.ID, "err", err)
		}
	}
	if s.accounts == nil {
		return runner.Run(ctx, spec, publish, native)
	}

	fail := func(acct string, err error) cli.Outcome {
		msg := "The account " + s.accounts.Name(acct) + " could not be used: " + err.Error() + "."
		if errors.Is(err, account.ErrSignedOut) {
			msg = "The account " + s.accounts.Name(acct) + " is signed out. Sign in again in Settings › Accounts."
		}
		publish(cli.Out{Type: events.Error, Data: map[string]any{"message": msg, "retryable": false}})
		return cli.Outcome{NativeSession: sess.NativeSession, Status: store.RunFailed, Summary: msg}
	}

	acct := s.accounts.Resolve(sess.Account)
	// Held from before the login is read, so the account is not removed in between.
	release := s.accounts.Use(acct)
	defer func() { release() }()
	login, err := s.accounts.Login(ctx, acct)
	if err != nil {
		return fail(acct, err)
	}
	prompt, env := spec.Prompt, spec.Env
	var logins []string
	tried, renewals := []string{acct}, 0
	for {
		if login.Token != "" {
			// Every login this run had stays hidden, the ones before a renewal too.
			logins = append(logins, login.Token)
			s.hideSecrets(run, secrets, logins...)
		}
		// The session's own secrets come last: an API key the owner gave it wins.
		spec.Env = slices.Concat(login.Env, env)
		var refused []cli.Out
		outcome := runner.Run(ctx, spec, func(out cli.Out) {
			if out.Refused {
				refused = append(refused, out)
				return
			}
			s.noteLimits(acct, &out)
			publish(out)
		}, native)

		again := false
		if ctx.Err() == nil {
			switch outcome.Refusal {
			case cli.RefusedLogin:
				if acct == account.Machine || renewals == maxRenewals {
					break
				}
				renewed, err := s.accounts.Renew(ctx, acct, login.Token)
				if err != nil {
					return fail(acct, err)
				}
				renewals++
				login, again = renewed, true
			case cli.RefusedLimit:
				if sess.Account != "" || !s.accounts.AutoSwitch() {
					break
				}
				data := map[string]any{"from": s.accounts.Name(acct), "reason": "limit"}
				to, ok := s.accounts.Next(ctx, acct, tried)
				if ok {
					release()
					release = s.accounts.Use(to)
					if login, err = s.accounts.Login(ctx, to); err != nil {
						return fail(to, err)
					}
					data["to"] = s.accounts.Name(to)
					acct, tried, again = to, append(tried, to), true
				}
				publish(cli.Out{Type: events.AccountSwitched, Data: data})
			}
		}
		if !again {
			for _, out := range refused {
				publish(out)
			}
			return outcome
		}
		if sess.NativeSession != "" {
			spec.Resume, spec.Fork, spec.ResumeAt = sess.NativeSession, false, ""
			if !strings.HasPrefix(prompt, "/") { // a command is only read at the start
				spec.Prompt = cli.GoOn(prompt)
			}
		}
	}
}

// noteLimits keeps the windows a run reports with its account, and names the account in the
// report when it is not the machine's own.
func (s *Service) noteLimits(acct string, out *cli.Out) {
	data, ok := out.Data.(map[string]any)
	if !ok || out.Type != events.Usage || data["scope"] != "account" {
		return
	}
	windows, _ := data["limits"].(map[string]any)
	limits := map[string]account.Window{}
	for name, v := range windows {
		w, _ := v.(map[string]any)
		used, _ := w["used"].(float64)
		at, _ := w["resets_at"].(int64)
		limits[name] = account.Window{Used: used, ResetsAt: at}
	}
	s.accounts.Note(acct, limits)
	if acct != account.Machine {
		data["account"] = acct
	}
}
