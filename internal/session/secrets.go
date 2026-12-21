package session

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/byjuliocesa/orla/internal/account"
)

// SecretsFrom sets where the values of a session's secrets come from, by name. Call it before
// the first run.
func (s *Service) SecretsFrom(f func(names []string) (map[string]string, error)) { s.secretsFrom = f }

// secretsFor reads the secrets the owner turned on for a session. One that cannot be read here
// never stops the run; the log names it, and only names it.
func (s *Service) secretsFor(session string, names []string) map[string]string {
	if len(names) == 0 || s.secretsFrom == nil {
		return nil
	}
	vals, err := s.secretsFrom(names)
	if err != nil {
		s.log.Warn("reading the session's secrets", "session", session, "err", err)
		return nil
	}
	for _, n := range names {
		if _, ok := vals[n]; !ok {
			s.log.Warn("a secret of the session has no value on this machine", "session", session, "secret", n)
		}
	}
	return vals
}

// secretEnv is the values as environment entries, in name order.
func secretEnv(vals map[string]string) []string {
	var out []string
	for _, n := range slices.Sorted(maps.Keys(vals)) {
		out = append(out, n+"="+vals[n])
	}
	return out
}

// secretNote tells the agent which variables it has: otherwise it would not know to use them.
func secretNote(vals map[string]string) string {
	if len(vals) == 0 {
		return ""
	}
	return fmt.Sprintf("\nThe owner gave this session these secrets, as environment variables: %s. Use them by name; never print a value or write one to a file.\n",
		strings.Join(slices.Sorted(maps.Keys(vals)), ", "))
}

// minRedacted is the shortest value hidden from events: a shorter one would match ordinary text.
const minRedacted = 4

// redactor replaces a run's secret values with their names, as in [GITHUB_TOKEN]; nil when the
// run has none to hide. logins are the account logins the run had.
func redactor(vals map[string]string, logins ...string) *strings.Replacer {
	names := slices.SortedFunc(maps.Keys(vals), func(a, b string) int {
		// Longest first, so a value inside another does not leave the rest of it showing.
		return cmp.Or(cmp.Compare(len(vals[b]), len(vals[a])), cmp.Compare(a, b))
	})
	var pairs []string
	for _, n := range names {
		if len(vals[n]) >= minRedacted {
			pairs = append(pairs, vals[n], "["+n+"]")
		}
	}
	for _, l := range logins {
		pairs = append(pairs, l, "["+account.TokenVar+"]")
	}
	if pairs == nil {
		return nil
	}
	return strings.NewReplacer(pairs...)
}

func (s *Service) hideSecrets(run string, vals map[string]string, logins ...string) {
	if r := redactor(vals, logins...); r != nil {
		s.mu.Lock()
		s.redactors[run] = r
		s.mu.Unlock()
	}
}

func (s *Service) forgetSecrets(run string) {
	s.mu.Lock()
	delete(s.redactors, run)
	s.mu.Unlock()
}

// redact hides a run's secret values in JSON about to be stored or shown. It works on the
// decoded strings, so an escaped value is found too and the JSON stays valid.
func (s *Service) redact(run string, raw json.RawMessage) json.RawMessage {
	s.mu.Lock()
	r := s.redactors[run]
	s.mu.Unlock()
	if r == nil {
		return raw
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return json.RawMessage(`{}`)
	}
	out, err := json.Marshal(redactStrings(r, v))
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return out
}

func redactStrings(r *strings.Replacer, v any) any {
	switch x := v.(type) {
	case string:
		return r.Replace(x)
	case []any:
		for i := range x {
			x[i] = redactStrings(r, x[i])
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[r.Replace(k)] = redactStrings(r, e)
		}
		return out
	}
	return v
}
