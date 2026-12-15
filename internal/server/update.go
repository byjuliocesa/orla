package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/byjuliocesa/orla/internal/store"
	"github.com/byjuliocesa/orla/internal/terminal"
	"github.com/byjuliocesa/orla/internal/update"
)

// Interruptible lists what a restart of Orla cuts. A run typed in a terminal goes with it, so
// only the terminal is listed.
func Interruptible(st *store.Store, terminals *terminal.Manager) func(ctx context.Context) ([]update.Activity, error) {
	return func(ctx context.Context) ([]update.Activity, error) {
		runs, err := st.RunningRuns(ctx)
		if err != nil {
			return nil, err
		}
		var out []update.Activity
		for _, r := range runs {
			if sess, err := st.Session(ctx, r.Session); err == nil {
				if _, open := terminals.Get(sess.Terminal); open {
					continue
				}
			}
			out = append(out, update.Activity{ID: r.ID, Kind: "run"})
		}
		for _, t := range terminals.List() {
			out = append(out, update.Activity{ID: t.ID, Kind: "terminal"})
		}
		return out, nil
	}
}

// getUpdate answers at once with what is known; ?check=cached asks GitHub when the last answer
// is old, ?check=now always.
func (s *Server) getUpdate(w http.ResponseWriter, r *http.Request) {
	if check := r.URL.Query().Get("check"); check != "" {
		s.updater.Check(r.Context(), check == "now")
	}
	s.writeUpdate(w, r, http.StatusOK)
}

func (s *Server) applyUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		// Interrupt are the ids, from the status, of what the owner agreed to cut.
		Interrupt []string `json:"interrupt"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "The body is not JSON.")
		return
	}
	if err := s.updater.Apply(body.Interrupt); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.writeUpdate(w, r, http.StatusAccepted)
}

func (s *Server) writeUpdate(w http.ResponseWriter, r *http.Request, code int) {
	st, err := s.updater.Status(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, code, st)
}
