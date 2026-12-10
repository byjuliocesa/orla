package channel

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/byjuliocesa/orla/internal/events"
)

// memLog keeps events in memory, for a bus under test.
type memLog struct {
	mu   sync.Mutex
	evs  []events.Event
	seqs map[string]int64
}

func (l *memLog) Append(_ context.Context, e events.Event) (int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seqs == nil {
		l.seqs = map[string]int64{}
	}
	l.seqs[e.Session]++
	e.Seq = l.seqs[e.Session]
	l.evs = append(l.evs, e)
	return e.Seq, nil
}

func (l *memLog) After(_ context.Context, session string, after int64, limit int) ([]events.Event, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []events.Event
	for _, e := range l.evs {
		if e.Session == session && e.Seq > after && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}

// publish puts one event of a run on the bus, the way a session does.
func publish(t *testing.T, bus *events.Bus, session, run, typ string, data map[string]any) {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bus.Publish(context.Background(), events.Event{Session: session, Run: run, Type: typ, Data: raw}); err != nil {
		t.Fatal(err)
	}
}

func text(s string) map[string]any { return map[string]any{"text": s, "final": true} }

// The answer comes from the events, not the run's result. A Stop hook that makes the agent write
// again adds its turn to the first answer; it does not replace it.
func TestAnswerKeepsTheFirstAnswerWhenAStopHookMakesASecondTurn(t *testing.T) {
	bus := events.NewBus(&memLog{})
	w := &WhatsApp{Bus: bus}
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("O saldo é R$ 40."))
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("Conferi: o saldo é R$ 40."))
	publish(t, bus, "ses_a", "run_1", events.RunFinished, map[string]any{"status": "done", "summary": "Conferi: o saldo é R$ 40."})

	got := w.awaitAnswer(context.Background(), "ses_a", "run_1", "prompt", false)
	if want := "O saldo é R$ 40.\n\nConferi: o saldo é R$ 40."; got != want {
		t.Fatalf("answer = %q, want %q", got, want)
	}
}

func TestAnswerWithAStopHookKeepsDistinctTexts(t *testing.T) {
	bus := events.NewBus(&memLog{})
	w := &WhatsApp{Bus: bus}
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("Feito: subi a versão."))
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("Checagem: os testes passam."))
	publish(t, bus, "ses_a", "run_1", events.RunFinished, map[string]any{"status": "done", "summary": "Checagem: os testes passam."})

	got := w.awaitAnswer(context.Background(), "ses_a", "run_1", "prompt", false)
	if want := "Feito: subi a versão.\n\nChecagem: os testes passam."; got != want {
		t.Fatalf("answer = %q, want %q", got, want)
	}
}

// Only the turn that closes the run is the answer: what the agent said between tool calls is
// narration and is not sent. Tool calls of subagents do not cut the answer.
func TestAStopHookRewriteContainingTheFirstTextLeavesOneAnswer(t *testing.T) {
	bus := events.NewBus(&memLog{})
	w := &WhatsApp{Bus: bus}
	publish(t, bus, "ses_a", "run_1", events.ToolCall, map[string]any{"name": "Bash"})
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("O saldo é R$ 40."))
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("O saldo é R$ 40. Conferi nas contas."))
	publish(t, bus, "ses_a", "run_1", events.RunFinished, map[string]any{"status": "done", "summary": "ok"})

	if got := w.awaitAnswer(context.Background(), "ses_a", "run_1", "p", false); got != "O saldo é R$ 40. Conferi nas contas." {
		t.Fatalf("answer = %q", got)
	}
}

func TestOnlyTheTextAfterTheLastToolCallIsSent(t *testing.T) {
	bus := events.NewBus(&memLog{})
	w := &WhatsApp{Bus: bus}
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("Agora abre. Vejo o que veio."))
	publish(t, bus, "ses_a", "run_1", events.ToolCall, map[string]any{"name": "Bash"})
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("Escrevendo as migrations…"))
	publish(t, bus, "ses_a", "run_1", events.ToolCall, map[string]any{"name": "Write"})
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("Parte 1 da resposta."))
	publish(t, bus, "ses_a", "run_1", events.ToolCall, map[string]any{"name": "Grep", "parent_call": "call_9"})
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("Parte 2 da resposta."))
	publish(t, bus, "ses_a", "run_1", events.RunFinished, map[string]any{"status": "done", "summary": "Conferi tudo."})

	if got := w.awaitAnswer(context.Background(), "ses_a", "run_1", "p", false); got != "Parte 1 da resposta.\n\nParte 2 da resposta." {
		t.Fatalf("answer = %q", got)
	}
}

// With no text after the tool calls, the run's summary is still the fallback.
func TestNoTextAfterTheLastToolCallFallsBackToTheSummary(t *testing.T) {
	bus := events.NewBus(&memLog{})
	w := &WhatsApp{Bus: bus}
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("Vou ver."))
	publish(t, bus, "ses_a", "run_1", events.ToolCall, map[string]any{"name": "Bash"})
	publish(t, bus, "ses_a", "run_1", events.RunFinished, map[string]any{"status": "done", "summary": "Feito."})

	if got := w.awaitAnswer(context.Background(), "ses_a", "run_1", "p", false); got != "Feito." {
		t.Fatalf("answer = %q", got)
	}
}

// Texts of subagents are not the answer; they are left out.
func TestSubagentTextIsLeftOut(t *testing.T) {
	bus := events.NewBus(&memLog{})
	w := &WhatsApp{Bus: bus}
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, map[string]any{"text": "buscando no repositório", "parent_call": "call_9"})
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("Achei: a tarefa está pronta."))
	publish(t, bus, "ses_a", "run_1", events.RunFinished, map[string]any{"status": "done"})

	if got := w.awaitAnswer(context.Background(), "ses_a", "run_1", "p", false); got != "Achei: a tarefa está pronta." {
		t.Fatalf("answer = %q", got)
	}
}

// A run that wrote nothing answers with its summary, which says why it stopped.
func TestRunWithoutTextAnswersWithItsSummary(t *testing.T) {
	bus := events.NewBus(&memLog{})
	w := &WhatsApp{Bus: bus}
	publish(t, bus, "ses_a", "run_1", events.RunFinished, map[string]any{"status": "failed", "summary": "the CLI ended without a result"})

	if got := w.awaitAnswer(context.Background(), "ses_a", "run_1", "p", false); got != "the CLI ended without a result\n\na execução falhou." {
		t.Fatalf("answer = %q", got)
	}
}

func TestJoinAnswer(t *testing.T) {
	for _, c := range []struct {
		name  string
		texts []string
		want  string
	}{
		{"nothing", nil, ""},
		{"blank ones dropped", []string{"  ", "Oi.", ""}, "Oi."},
		{"repeated later is kept once", []string{"Sim, feito.", "Sim, feito."}, "Sim, feito."},
		{"earlier part of a later text is dropped", []string{"Vou ver.", "Vou ver. Pronto: era isso."}, "Vou ver. Pronto: era isso."},
		{"different texts both kept", []string{"Um.", "Dois."}, "Um.\n\nDois."},
	} {
		if got := joinAnswer(c.texts); got != c.want {
			t.Errorf("%s: joinAnswer = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestFinalAnswerSaysHowAFailedRunEnded(t *testing.T) {
	if got := finalAnswer([]string{"Vou ver"}, "failed", "x"); got != "Vou ver\n\na execução falhou." {
		t.Errorf("failed with text = %q", got)
	}
	if got := finalAnswer(nil, "cancelled", ""); got != "a execução foi parada." {
		t.Errorf("cancelled with nothing = %q", got)
	}
	if got := finalAnswer(nil, "done", ""); got != "" {
		t.Errorf("done with nothing = %q", got)
	}
}

// A restart cuts the run; the answer is the one from the run that resumes the same prompt.
func TestAfterARestartTheResumedRunAnswers(t *testing.T) {
	bus := events.NewBus(&memLog{})
	w := &WhatsApp{Bus: bus}
	const prompt = "[WhatsApp, from the owner] quanto é o saldo?"
	publish(t, bus, "ses_a", "run_1", events.RunStarted, map[string]any{"prompt": prompt})
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("Olhando as contas, parcial"))
	publish(t, bus, "ses_a", "run_1", events.RunFinished, map[string]any{"status": "failed", "summary": "the server stopped while this run was in progress"})
	publish(t, bus, "ses_a", "run_2", events.RunStarted, map[string]any{"prompt": "Orla restarted while this message was running. The message was:\n\n" + prompt})
	publish(t, bus, "ses_a", "run_2", events.MessageAssistant, text("O saldo é R$ 40."))
	publish(t, bus, "ses_a", "run_2", events.RunFinished, map[string]any{"status": "done", "summary": "O saldo é R$ 40."})

	if got := w.awaitAnswer(context.Background(), "ses_a", "run_1", prompt, true); got != "O saldo é R$ 40." {
		t.Fatalf("answer = %q", got)
	}
}

// A run the restart cut, which ended only as cut, is not answered as if it had finished.
func TestAfterARestartTheCutRunIsNotTheAnswer(t *testing.T) {
	bus := events.NewBus(&memLog{})
	w := &WhatsApp{Bus: bus, adoptWait: 50 * time.Millisecond}
	const prompt = "[WhatsApp, from the owner] oi"
	publish(t, bus, "ses_a", "run_1", events.RunStarted, map[string]any{"prompt": prompt})
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("parcial"))
	publish(t, bus, "ses_a", "run_1", events.RunFinished, map[string]any{"status": "failed", "summary": "the server stopped while this run was in progress"})

	got := w.awaitAnswer(context.Background(), "ses_a", "run_1", prompt, true)
	if !strings.Contains(got, "reiniciou") || strings.Contains(got, "parcial") {
		t.Fatalf("answer = %q, want a notice that the restart cut it", got)
	}
}

// A run that finished before the restart answers at once: nothing resumes it.
func TestAfterARestartAFinishedRunAnswersAtOnce(t *testing.T) {
	bus := events.NewBus(&memLog{})
	w := &WhatsApp{Bus: bus}
	const prompt = "[WhatsApp, from the owner] oi"
	publish(t, bus, "ses_a", "run_1", events.RunStarted, map[string]any{"prompt": prompt})
	publish(t, bus, "ses_a", "run_1", events.MessageAssistant, text("Oi!"))
	publish(t, bus, "ses_a", "run_1", events.RunFinished, map[string]any{"status": "done", "summary": "Oi!"})

	if got := w.awaitAnswer(context.Background(), "ses_a", "run_1", prompt, true); got != "Oi!" {
		t.Fatalf("answer = %q", got)
	}
}

// What is owed survives a restart, and is forgotten once answered.
func TestOwedAnswerSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	w := &WhatsApp{Dir: dir}
	p := pendingAnswer{ID: "whatsapp:OWN1", Session: "ses_a", Prompt: "[WhatsApp, from the owner] oi", Run: "run_1"}
	w.mark(p, false)

	again := &WhatsApp{Dir: dir}
	again.load("whatsapp.pending.json", &again.pending)
	if len(again.pending) != 1 || again.pending[0] != p {
		t.Fatalf("after restart = %+v", again.pending)
	}

	again.mark(p, true)
	once := &WhatsApp{Dir: dir}
	once.load("whatsapp.pending.json", &once.pending)
	if len(once.pending) != 0 {
		t.Fatalf("answered message still owed: %+v", once.pending)
	}
}

// A session's messages carry its name on their own line; Orla's own do not.
func TestSessionMessagesAreLabeled(t *testing.T) {
	w := &WhatsApp{Title: func(_ context.Context, s string) string {
		if s == "ses_card" {
			return "Card 42 *Login*"
		}
		return ""
	}}
	if got := w.labeled(context.Background(), "", "oi"); got != "oi" {
		t.Errorf("orla's own = %q", got)
	}
	if got := w.labeled(context.Background(), "ses_card", "pronto"); got != "*Card 42 Login*\npronto" {
		t.Errorf("session = %q", got)
	}
	if got := w.labeled(context.Background(), "ses_none", "pronto"); got != "pronto" {
		t.Errorf("unnamed session = %q", got)
	}
	long := &WhatsApp{Title: func(context.Context, string) string { return strings.Repeat("x", 60) }}
	if got := long.labeled(context.Background(), "s", "a"); got != "*"+strings.Repeat("x", 40)+"…*\na" {
		t.Errorf("long label = %q", got)
	}
}
