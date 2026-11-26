package channel

import (
	"path/filepath"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	waEvents "go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestSentSessionSurvivesRestart(t *testing.T) {
	db := filepath.Join(t.TempDir(), "wa.db")
	w := &WhatsApp{DBPath: db}
	w.remember("A1", "ses_card")
	w.remember("A2", "ses_other")
	again := &WhatsApp{DBPath: db}
	again.loadSent()
	if got := again.SessionOf("A1"); got != "ses_card" {
		t.Fatalf("A1 belongs to %q, want ses_card", got)
	}
	if got := again.SessionOf("missing"); got != "" {
		t.Fatalf("unknown message belongs to %q", got)
	}
}

func TestIncomingReadsTheQuote(t *testing.T) {
	e := &waEvents.Message{
		Info: types.MessageInfo{MessageSource: types.MessageSource{Sender: types.NewJID("5571988480079", types.DefaultUserServer)}, ID: "B1"},
		Message: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String("pode seguir"),
			ContextInfo: &waE2E.ContextInfo{
				StanzaID:      proto.String("A1"),
				QuotedMessage: &waE2E.Message{Conversation: proto.String("Card bloqueado: libero?")},
			},
		}},
	}
	m, ok := incoming(e)
	if !ok || m.Quoted != "A1" || m.QuotedText != "Card bloqueado: libero?" || m.Text != "pode seguir" {
		t.Fatalf("got %+v", m)
	}
}
