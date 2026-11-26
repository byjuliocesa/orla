package server

import (
	"errors"
	"net/http"
	"time"

	"github.com/byjuliocesa/orla/internal/channel"
)

func (s *Server) whatsappOff(w http.ResponseWriter) bool {
	if s.whatsapp == nil {
		writeError(w, http.StatusNotFound, "this Orla runs without WhatsApp")
		return true
	}
	return false
}

func (s *Server) getWhatsApp(w http.ResponseWriter, r *http.Request) {
	if s.whatsappOff(w) {
		return
	}
	writeJSON(w, http.StatusOK, s.whatsapp.Status(r.Context()))
}

func (s *Server) setWhatsApp(w http.ResponseWriter, r *http.Request) {
	if s.whatsappOff(w) {
		return
	}
	var c channel.WhatsAppConfig
	if !decode(w, r, &c) {
		return
	}
	for _, id := range []string{c.Session, c.Others} {
		if id == "" {
			continue
		}
		if _, err := s.store.Session(r.Context(), id); err != nil {
			writeError(w, http.StatusBadRequest, "no such session")
			return
		}
	}
	if err := s.whatsapp.Save(r.Context(), c); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.whatsapp.Status(r.Context()))
}

func (s *Server) pairWhatsApp(w http.ResponseWriter, r *http.Request) {
	if s.whatsappOff(w) {
		return
	}
	var body struct {
		Phone string `json:"phone"`
	}
	if !decode(w, r, &body) {
		return
	}
	code, err := s.whatsapp.Pair(r.Context(), body.Phone)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"code": code})
}

func (s *Server) logoutWhatsApp(w http.ResponseWriter, r *http.Request) {
	if s.whatsappOff(w) {
		return
	}
	if err := s.whatsapp.Logout(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.whatsapp.Status(r.Context()))
}

// sendWhatsApp writes to the owner; sessions and automations use it to reach them.
func (s *Server) sendWhatsApp(w http.ResponseWriter, r *http.Request) {
	if s.whatsappOff(w) {
		return
	}
	var body struct {
		Text string `json:"text"`
		// To is a contact saved on the agent's phone; empty writes to the owner.
		To string `json:"to"`
		// Session is the one writing (ORLA_SESSION in a run): the owner's reply quoting this
		// message goes back to it.
		Session string `json:"session"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Text == "" {
		writeError(w, http.StatusBadRequest, "nothing to send")
		return
	}
	if body.Session == "" {
		body.Session = r.Header.Get("X-Orla-Session")
	}
	send := func() error { return s.whatsapp.SendFrom(r.Context(), body.Session, body.Text) }
	if body.To != "" {
		send = func() error { return s.whatsapp.SendTo(r.Context(), body.To, body.Text) }
	}
	if err := send(); err != nil {
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, channel.ErrNotPaired) || errors.Is(err, channel.ErrNoOwner):
			status = http.StatusConflict
		case errors.Is(err, channel.ErrNotAContact):
			status = http.StatusForbidden
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

func (s *Server) whatsappInbox(w http.ResponseWriter, r *http.Request) {
	if s.whatsappOff(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": s.whatsapp.Inbox()})
}

// replyWhatsApp answers, quoting it, a message someone sent the agent's number.
func (s *Server) replyWhatsApp(w http.ResponseWriter, r *http.Request) {
	if s.whatsappOff(w) {
		return
	}
	var body struct {
		Message string `json:"message"`
		Text    string `json:"text"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Text == "" {
		writeError(w, http.StatusBadRequest, "nothing to send")
		return
	}
	if err := s.whatsapp.Reply(r.Context(), body.Message, body.Text); err != nil {
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, channel.ErrNoMessage):
			status = http.StatusNotFound
		case errors.Is(err, channel.ErrNotPaired):
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

// earlierWhatsApp asks the phone for the messages before a kept one, to answer one that came
// before Orla kept them.
func (s *Server) earlierWhatsApp(w http.ResponseWriter, r *http.Request) {
	if s.whatsappOff(w) {
		return
	}
	var body struct {
		Message string `json:"message"`
		// Chat and At name the anchor when Orla never kept it.
		Chat  string    `json:"chat"`
		At    time.Time `json:"at"`
		Count int       `json:"count"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.whatsapp.Earlier(r.Context(), body.Message, body.Chat, body.At, body.Count); err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, channel.ErrNoMessage) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"asked": true})
}
