package server

import (
	"errors"
	"net/http"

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

// sendWhatsApp writes to the owner; sessions and automations use it to reach them.
func (s *Server) sendWhatsApp(w http.ResponseWriter, r *http.Request) {
	if s.whatsappOff(w) {
		return
	}
	var body struct {
		Text string `json:"text"`
		// To is the number of a contact the owner allowed in comms-hub; empty writes to the owner.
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
	if body.To != "" {
		if body.Session != "" {
			if _, err := s.store.Session(r.Context(), body.Session); err != nil {
				writeError(w, http.StatusBadRequest, "no such session")
				return
			}
		}
		if err := s.whatsapp.SendTo(r.Context(), body.Session, body.To, body.Text); err != nil {
			writeError(w, hubStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"sent": true, "forwarded": false})
		return
	}
	forwarded, err := s.whatsapp.Request(r.Context(), body.Session, body.Text)
	if err != nil {
		writeError(w, hubStatus(err), err.Error())
		return
	}
	// forwarded: the Caixa got it and decides; nothing reached the owner yet.
	writeJSON(w, http.StatusOK, map[string]bool{"sent": !forwarded, "forwarded": forwarded})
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
		writeError(w, hubStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

// earlierWhatsApp asked the phone for older messages of a chat. comms-hub does not do that.
func (s *Server) earlierWhatsApp(w http.ResponseWriter, r *http.Request) {
	if s.whatsappOff(w) {
		return
	}
	writeError(w, http.StatusNotImplemented, "fetching earlier messages is not available: comms-hub does not ask the phone for history")
}

// hubStatus is the answer for what comms-hub said: 409 when it cannot send now, as when Orla had
// the connection itself.
func hubStatus(err error) int {
	switch {
	case errors.Is(err, channel.ErrNoMessage):
		return http.StatusNotFound
	case errors.Is(err, channel.ErrNotAllowed):
		return http.StatusForbidden
	case errors.Is(err, channel.ErrTooMany):
		return http.StatusTooManyRequests
	case errors.Is(err, channel.ErrNotConnected), errors.Is(err, channel.ErrNoOwner), errors.Is(err, channel.ErrHubOff):
		return http.StatusConflict
	}
	return http.StatusBadGateway
}

// hubEvent takes what comms-hub delivers. It is outside Orla's own token: the hub signs with the
// token both share, which is the only one accepted here. Any 2xx confirms; the run goes on in
// the background.
func (s *Server) hubEvent(w http.ResponseWriter, r *http.Request) {
	if s.whatsapp == nil || !s.whatsapp.Hub.Authorized(r.Header.Get("Authorization")) {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var e channel.HubEvent
	if !decode(w, r, &e) {
		return
	}
	s.whatsapp.Deliver(r.Context(), e)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
