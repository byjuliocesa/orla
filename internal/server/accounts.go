package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/byjuliocesa/orla/internal/account"
	"github.com/byjuliocesa/orla/internal/engine/cli"
	"github.com/byjuliocesa/orla/internal/store"
)

// accountFailed answers an error of the accounts, whose words are for the owner.
func accountFailed(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, account.ErrUnknown):
		status = http.StatusNotFound
	case errors.Is(err, account.ErrName):
		status = http.StatusBadRequest
	case errors.Is(err, account.ErrInUse), errors.Is(err, account.ErrMachine), errors.Is(err, account.ErrSame):
		status = http.StatusConflict
	}
	msg := err.Error()
	writeError(w, status, strings.ToUpper(msg[:1])+msg[1:]+".")
}

func (s *Server) writeAccounts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"accounts": s.accounts.List(r.Context()), "auto_switch": s.accounts.AutoSwitch(),
	})
}

// listAccounts answers at once with the usage last reported. ?check=cached first asks Claude Code
// for the reports older than 5 minutes, ?check=now for all of them.
func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Query().Get("check") {
	case "cached":
		s.accounts.Check(r.Context(), s.accounts.IDs(), 5*time.Minute)
	case "now":
		s.accounts.Check(r.Context(), s.accounts.IDs(), 0)
	}
	s.writeAccounts(w, r)
}

func (s *Server) accountSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AutoSwitch *bool `json:"auto_switch"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.AutoSwitch != nil {
		if err := s.accounts.SetAutoSwitch(*body.AutoSwitch); err != nil {
			accountFailed(w, err)
			return
		}
	}
	s.writeAccounts(w, r)
}

func (s *Server) renameAccount(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.accounts.Rename(r.PathValue("id"), body.Name); err != nil {
		accountFailed(w, err)
		return
	}
	s.writeAccounts(w, r)
}

func (s *Server) useAccount(w http.ResponseWriter, r *http.Request) {
	if err := s.accounts.Select(r.PathValue("id")); err != nil {
		accountFailed(w, err)
		return
	}
	s.writeAccounts(w, r)
}

func (s *Server) removeAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.accounts.Remove(r.Context(), id); err != nil {
		accountFailed(w, err)
		return
	}
	if err := s.store.DropAccount(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeAccounts(w, r)
}

// startAccountLogin begins the sign-in of a new account, or of the one named in "account" again.
func (s *Server) startAccountLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Account string `json:"account"`
	}
	if !decode(w, r, &body) {
		return
	}
	in, err := s.accounts.SignIn(body.Account)
	if err != nil {
		accountFailed(w, err)
		return
	}
	l, page, status, err := s.beginSignIn(in.ID, in.Argv, in.Env)
	if err != nil {
		s.accounts.Drop(in)
		writeError(w, status, err.Error())
		return
	}
	s.loginMu.Lock()
	l.account = &in
	s.loginMu.Unlock()
	// One left open is forgotten, with the process that waits for its code.
	time.AfterFunc(30*time.Minute, func() { s.endAccountLogin(in.ID, l) })
	writeJSON(w, http.StatusOK, map[string]string{"login": in.ID, "page": page})
}

func (s *Server) accountLogin(id string) *signIn {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if l := s.logins[id]; l != nil && l.account != nil {
		return l
	}
	return nil
}

func (s *Server) endAccountLogin(id string, l *signIn) {
	s.dropLogin(id, l)
	s.accounts.Drop(*l.account)
}

func (s *Server) finishAccountLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body) != nil || strings.TrimSpace(body.Code) == "" {
		writeError(w, http.StatusBadRequest, "Paste the code from the sign-in page.")
		return
	}
	id := r.PathValue("login")
	l := s.accountLogin(id)
	if l == nil {
		writeError(w, http.StatusConflict, "The sign-in expired. Start it again.")
		return
	}
	said, err := l.give(r.Context(), body.Code)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if r.Context().Err() != nil {
		return
	}
	defer s.endAccountLogin(id, l)
	if !s.accounts.SignedIn(*l.account) {
		writeError(w, http.StatusUnprocessableEntity, lastLine([]byte(said), errors.New("the code was not accepted")))
		return
	}
	// Claude Code writes whose login it is just before it ends.
	acct, err := s.accounts.Add(*l.account, body.Name)
	if err != nil {
		accountFailed(w, err)
		return
	}
	s.accounts.Check(r.Context(), []string{acct}, 0)
	s.writeAccounts(w, r)
}

func (s *Server) cancelAccountLogin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("login")
	if l := s.accountLogin(id); l != nil {
		s.endAccountLogin(id, l)
	}
	w.WriteHeader(http.StatusNoContent)
}

// signedIn has Claude Code's short errands for a session use the session's account. The returned
// function ends that use.
func (s *Server) signedIn(ctx context.Context, x store.Session) (context.Context, func()) {
	if s.accounts == nil {
		return ctx, func() {}
	}
	acct := s.accounts.Resolve(x.Account)
	done := s.accounts.Use(acct)
	login, err := s.accounts.Login(ctx, acct)
	if err != nil {
		return ctx, done
	}
	return cli.WithLogin(ctx, login.Env), done
}
