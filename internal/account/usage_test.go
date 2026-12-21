package account

import (
	"testing"
	"time"
)

func TestParseUsage(t *testing.T) {
	now := time.Date(2026, 12, 30, 20, 0, 0, 0, time.UTC)
	got := parseUsage("You are using your subscription\n\nCurrent session: 30% used · resets 11:15pm (Europe/Berlin)\n"+
		"Current week (all models): 20.5% used · resets Jan 2, 10pm (Europe/Berlin)\nCurrent week (Opus): 0% used\n", now)
	if len(got) != 3 || got["five_hour"].Used != 0.3 || got["seven_day"].Used != 0.205 {
		t.Fatalf("usage = %+v", got)
	}
	if at := time.Unix(got["five_hour"].ResetsAt, 0).UTC(); !at.Equal(time.Date(2026, 12, 30, 22, 15, 0, 0, time.UTC)) {
		t.Errorf("session resets %v", at)
	}
	if at := time.Unix(got["seven_day"].ResetsAt, 0).UTC(); !at.Equal(time.Date(2027, 1, 2, 21, 0, 0, 0, time.UTC)) {
		t.Errorf("week resets %v", at)
	}
	if _, ok := got["seven_day_opus"]; !ok {
		t.Errorf("no window of its own for a model: %+v", got)
	}
	if len(parseUsage("Usage: 0 input, 0 output", now)) != 0 {
		t.Error("read windows where there are none")
	}
}
