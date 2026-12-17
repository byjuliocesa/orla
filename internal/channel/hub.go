package channel

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Hub is comms-hub, the service that owns the WhatsApp connection: Orla writes the owner through
// it, and it delivers to Orla what the owner (or anyone else) writes. Its address and the token
// that works both ways live in a file of the owner's, read on each use, so setting it up needs no
// restart. The token is never logged.
type Hub struct {
	// Path is the JSON file with {"url": "...", "token": "..."}.
	Path   string
	Client *http.Client
}

type hubCreds struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

// ErrHubOff is returned when Orla has no comms-hub to talk through.
var ErrHubOff = errors.New("Orla is not set up with comms-hub (comms-hub.json is missing)")

// ErrNotConnected is returned when comms-hub does not answer or its WhatsApp is down.
var ErrNotConnected = errors.New("WhatsApp is not connected: comms-hub is down or offline")

// ErrNoOwner is returned when comms-hub has nobody to write to.
var ErrNoOwner = errors.New("comms-hub has no owner set, or the owner is not on WhatsApp")

// ErrNotAllowed is returned when the owner has not let Orla write to a contact.
var ErrNotAllowed = errors.New("the owner has not allowed this contact: comms contact add <number> --system orla")

// ErrTooMany is returned when the hub's limit of messages to a contact is reached.
var ErrTooMany = errors.New("too many messages to this contact: wait before writing again")

// ErrNoMessage is returned when a reply names a message the hub never got.
var ErrNoMessage = errors.New("no such message: a reply answers one that arrived")

func (h *Hub) creds() (hubCreds, error) {
	var c hubCreds
	if h == nil || h.Path == "" {
		return c, ErrHubOff
	}
	b, err := os.ReadFile(h.Path)
	if err != nil {
		return c, ErrHubOff
	}
	if json.Unmarshal(b, &c) != nil || c.URL == "" || c.Token == "" {
		return c, fmt.Errorf("%s is not {\"url\", \"token\"}", h.Path)
	}
	c.URL = strings.TrimRight(c.URL, "/")
	return c, nil
}

func (h *Hub) client() *http.Client {
	if h.Client != nil {
		return h.Client
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// URL is the hub's address, empty when Orla has none.
func (h *Hub) URL() string {
	c, err := h.creds()
	if err != nil {
		return ""
	}
	return c.URL
}

// Authorized says whether an Authorization header carries the hub's token: what the hub sends
// when it delivers. Orla's own token is not this one.
func (h *Hub) Authorized(header string) bool {
	c, err := h.creds()
	if err != nil {
		return false
	}
	got, ok := strings.CutPrefix(header, "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(got)), []byte(c.Token)) == 1
}

// Connected asks the hub whether its WhatsApp is up.
func (h *Hub) Connected(ctx context.Context) (bool, error) {
	c, err := h.creds()
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+"/v1/health", nil)
	if err != nil {
		return false, err
	}
	res, err := h.client().Do(req)
	if err != nil {
		return false, errors.New("comms-hub does not answer")
	}
	defer res.Body.Close()
	var body struct {
		WhatsApp bool `json:"whatsapp"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&body) != nil {
		return false, fmt.Errorf("comms-hub health answered %d", res.StatusCode)
	}
	return body.WhatsApp, nil
}

// Send writes text through the hub: to the owner, or, with replyTo ("whatsapp:<id>"), quoting a
// message the hub received, to whoever wrote it. It returns the sent message's id, which comes
// back as reply_to when the owner answers quoting it.
func (h *Hub) Send(ctx context.Context, text, replyTo string) (string, error) {
	return h.post(ctx, map[string]string{"text": text, "reply_to": replyTo})
}

// SendTo writes first to a contact the owner allowed in the hub, by phone number.
func (h *Hub) SendTo(ctx context.Context, to, text string) (string, error) {
	return h.post(ctx, map[string]string{"text": text, "to": to})
}

func (h *Hub) post(ctx context.Context, msg map[string]string) (string, error) {
	c, err := h.creds()
	if err != nil {
		return "", err
	}
	body, _ := json.Marshal(msg)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/v1/send", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	res, err := h.client().Do(req)
	if err != nil {
		return "", ErrNotConnected
	}
	defer res.Body.Close()
	var out struct {
		ID    string `json:"id"`
		Error string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&out)
	switch res.StatusCode {
	case http.StatusOK:
		return out.ID, nil
	case http.StatusServiceUnavailable:
		return "", ErrNotConnected
	case http.StatusConflict:
		return "", ErrNoOwner
	case http.StatusNotFound:
		return "", ErrNoMessage
	case http.StatusForbidden:
		return "", ErrNotAllowed
	case http.StatusTooManyRequests:
		return "", ErrTooMany
	case http.StatusUnauthorized:
		return "", errors.New("comms-hub refused Orla's token (comms-hub.json)")
	}
	if out.Error == "" {
		out.Error = http.StatusText(res.StatusCode)
	}
	return "", fmt.Errorf("comms-hub: %s (%d)", out.Error, res.StatusCode)
}
