package channel

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/byjuliocesa/orla/internal/events"
)

// awaitAnswer follows a run to its end and returns what the agent wrote the owner in it: the
// texts of the main agent after its last tool call, the turn that closes the run. What it said
// between tool calls ("Agora abre.") is narration and is left out. Texts are read from the events,
// not from the run's result, so a Stop hook that makes the agent write again (a rewrite) cannot
// swap the answer for its check text; a later text that contains an earlier one replaces it.
// Subagents' texts are left out. The run's own result is only the fallback, when no text came.
func (w *WhatsApp) awaitAnswer(ctx context.Context, session, run, prompt string, restarted bool) string {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	wait := w.adoptWait
	if wait == 0 {
		wait = 5 * time.Minute
	}
	// watch is the run whose texts are the answer; empty while a restart's resumed run is awaited.
	watch := run
	var texts []string
	var expire <-chan time.Time
	if restarted {
		expire = time.After(wait)
	}
	sub := w.Bus.Subscribe(ctx, session, 0)
	for {
		select {
		case <-expire:
			if watch == "" {
				return "Orla reiniciou no meio da sua mensagem, e a sessão não voltou a respondê-la. Mande de novo, se ainda precisar."
			}
			expire = nil
		case e, ok := <-sub:
			if !ok {
				return joinAnswer(texts)
			}
			if restarted && watch == "" && e.Type == events.RunStarted && e.Run != run {
				var d struct {
					Prompt string `json:"prompt"`
				}
				_ = json.Unmarshal(e.Data, &d)
				if strings.Contains(d.Prompt, prompt) {
					watch, texts, expire = e.Run, nil, nil
				}
				continue
			}
			if watch == "" || e.Run != watch {
				continue
			}
			switch e.Type {
			case events.ToolCall:
				var d struct {
					ParentCall string `json:"parent_call"`
				}
				_ = json.Unmarshal(e.Data, &d)
				if d.ParentCall == "" {
					texts = nil // what came before the tool call was narration
				}
			case events.MessageAssistant:
				var d struct {
					Text       string `json:"text"`
					ParentCall string `json:"parent_call"`
				}
				_ = json.Unmarshal(e.Data, &d)
				if d.ParentCall == "" {
					texts = append(texts, d.Text)
				}
			case events.RunFinished:
				var d struct{ Status, Summary string }
				_ = json.Unmarshal(e.Data, &d)
				if restarted && e.Run == run && strings.Contains(d.Summary, "server stopped") {
					// The restart cut this run (session.Recover says so); the run that resumes
					// the prompt is what answers. The cut run's partial texts are left out.
					watch, texts = "", nil
					continue
				}
				return finalAnswer(texts, d.Status, d.Summary)
			}
		}
	}
}

// joinAnswer is the answer from the texts a run wrote, in order: blank ones are dropped, and a
// text repeated in a later one is dropped, since the later one has it. Nothing else is cut.
func joinAnswer(texts []string) string {
	var kept []string
	for i, t := range texts {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		repeated := false
		for _, later := range texts[i+1:] {
			if strings.Contains(later, t) {
				repeated = true
				break
			}
		}
		if !repeated {
			kept = append(kept, t)
		}
	}
	return strings.Join(kept, "\n\n")
}

// finalAnswer adds how the run ended to its answer, when it did not end well. A run that wrote
// nothing answers with its summary, which says why it stopped.
func finalAnswer(texts []string, status, summary string) string {
	answer := joinAnswer(texts)
	if status == "done" || status == "" {
		if answer == "" {
			return strings.TrimSpace(summary)
		}
		return answer
	}
	ended := map[string]string{"failed": "a execução falhou", "cancelled": "a execução foi parada"}[status]
	if ended == "" {
		ended = "a execução terminou como " + status
	}
	if answer == "" {
		return strings.TrimSpace(summary + "\n\n" + ended + ".")
	}
	return answer + "\n\n" + ended + "."
}

var nonDigit = regexp.MustCompile(`\D`)

func digits(s string) string { return nonDigit.ReplaceAllString(s, "") }

// clip keeps a message under WhatsApp's practical length.
func clip(s string) string {
	const max = 3800
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}
