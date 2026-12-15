package server

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/byjuliocesa/orla/internal/library"
)

// listSecrets answers the names of the library's secrets, never a value.
func (s *Server) listSecrets(w http.ResponseWriter, r *http.Request) {
	if s.shelf == nil {
		writeError(w, http.StatusNotFound, "This Orla keeps no library.")
		return
	}
	list, err := s.shelf.Secrets()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// saveSecret adds a secret or replaces its value; an empty value keeps the saved one.
func (s *Server) saveSecret(w http.ResponseWriter, r *http.Request) {
	if s.shelf == nil {
		writeError(w, http.StatusNotFound, "This Orla keeps no library.")
		return
	}
	var in struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "Send the secret as JSON.")
		return
	}
	if err := s.shelf.SaveSecret(r.PathValue("name"), in.Value); err != nil {
		writeError(w, mcpStatus(err), err.Error())
		return
	}
	s.listSecrets(w, r)
}

// removeSecret deletes a secret and turns it off in every session, so another one saved later
// under the same name reaches none of them by itself.
func (s *Server) removeSecret(w http.ResponseWriter, r *http.Request) {
	if s.shelf == nil {
		writeError(w, http.StatusNotFound, "This Orla keeps no library.")
		return
	}
	name := r.PathValue("name")
	if err := s.shelf.RemoveSecret(name); err != nil {
		writeError(w, mcpStatus(err), err.Error())
		return
	}
	all, err := s.store.Sessions(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, x := range all {
		if !slices.Contains(x.Secrets, name) {
			continue
		}
		left := slices.DeleteFunc(x.Secrets, func(n string) bool { return n == name })
		if err := s.store.SetSessionSecrets(r.Context(), x.ID, left); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.announce(r.Context(), x, x.Title)
	}
	s.listSecrets(w, r)
}

// checkSecretNames refuses a list with a name no secret can have.
func checkSecretNames(names []string) error {
	for _, n := range names {
		if err := library.CheckSecretName(n); err != nil {
			return err
		}
	}
	return nil
}
