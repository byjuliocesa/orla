package channel

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSamePhone(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"71988480079", "5571988480079", true},
		{"557188480079", "71988480079", true}, // an older account, without the mobile 9
		{"+55 (71) 98848-0079", "5571988480079", true},
		{"71994021625", "71988480079", false},
		{"", "71988480079", false},
	} {
		if got := SamePhone(c.a, c.b); got != c.same {
			t.Errorf("SamePhone(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

// A new Orla has no device: it opens, creates the store, and stays unpaired.
func TestOpenWithoutDevice(t *testing.T) {
	w := &WhatsApp{
		DBPath: filepath.Join(t.TempDir(), "whatsapp.db"),
		Load:   func(context.Context) (WhatsAppConfig, error) { return WhatsAppConfig{Owner: "5571988480079"}, nil },
	}
	if err := w.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := w.Status(context.Background()); st.Connected || st.Phone != "" {
		t.Fatalf("status = %+v", st)
	}
	if err := w.Send(context.Background(), "hi"); err != ErrNotPaired {
		t.Fatalf("send unpaired = %v", err)
	}
}
