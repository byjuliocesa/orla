package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/byjuliocesa/orla/internal/account/accounttest"
)

type accountsAnswer struct {
	Accounts []struct {
		ID, Name, Email string
		Current         bool
		SignedIn        bool `json:"signed_in"`
		Limits          map[string]struct{ Used float64 }
	}
	AutoSwitch bool `json:"auto_switch"`
}

func TestAccountsFromTheBrowser(t *testing.T) {
	f := accounttest.New(t)
	f.SetUsage("ana", 40)
	srv, _ := newServerOn(t, fakeClaude(t), f.Manager)
	ask := func(method, path string, body any, want int) (a accountsAnswer) {
		t.Helper()
		res := request(t, srv, method, path, testToken, body)
		raw, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s = %d %s, want %d", method, path, res.StatusCode, raw, want)
		}
		if strings.Contains(string(raw), "token-") {
			t.Fatalf("%s %s answers a credential: %s", method, path, raw)
		}
		_ = json.Unmarshal(raw, &a)
		return a
	}
	begin := func() string {
		t.Helper()
		var in struct{ Login, Page string }
		_ = json.NewDecoder(request(t, srv, "POST", "/v1/account-logins", testToken, map[string]string{}).Body).Decode(&in)
		if in.Page != "https://example.com/authorize?x=1" {
			t.Fatalf("sign-in = %+v", in)
		}
		return in.Login
	}

	if a := ask("GET", "/v1/accounts", nil, 200); len(a.Accounts) != 1 || !a.Accounts[0].Current || a.AutoSwitch {
		t.Fatalf("at first = %+v", a)
	}
	ask("POST", "/v1/account-logins/"+begin()+"/code", map[string]string{"code": "bad"}, http.StatusUnprocessableEntity)
	ask("DELETE", "/v1/account-logins/"+begin(), nil, http.StatusNoContent)
	in := begin()
	a := ask("POST", "/v1/account-logins/"+in+"/code", map[string]string{"code": "ana", "name": "Personal"}, 200)
	if len(a.Accounts) != 2 || a.Accounts[1].Name != "Personal" || a.Accounts[1].Email != "ana@example.com" || a.Accounts[1].Limits["five_hour"].Used != 0.4 {
		t.Fatalf("added = %+v", a)
	}
	ask("POST", "/v1/account-logins/"+in+"/code", map[string]string{"code": "ana"}, http.StatusConflict)
	if left, _ := filepath.Glob(filepath.Join(f.Dir, "login-*")); len(left) != 0 {
		t.Errorf("sign-ins left on disk: %v", left)
	}

	id := a.Accounts[1].ID
	var s struct{ ID, Account string }
	_ = json.NewDecoder(request(t, srv, "POST", "/v1/sessions", testToken, map[string]string{"cwd": t.TempDir(), "account": id}).Body).Decode(&s)
	if s.Account != id {
		t.Fatalf("session = %+v", s)
	}
	ask("PATCH", "/v1/sessions/"+s.ID, map[string]string{"account": "acc_nope"}, http.StatusBadRequest)
	if a = ask("POST", "/v1/accounts/"+id+"/use", nil, 200); !a.Accounts[1].Current {
		t.Errorf("use = %+v", a)
	}
	if a = ask("PATCH", "/v1/accounts", map[string]bool{"auto_switch": true}, 200); !a.AutoSwitch {
		t.Errorf("auto switch = %+v", a)
	}
	ask("PATCH", "/v1/accounts/"+id, map[string]string{"name": " "}, http.StatusBadRequest)
	if a = ask("PATCH", "/v1/accounts/"+id, map[string]string{"name": "Side"}, 200); a.Accounts[1].Name != "Side" {
		t.Errorf("rename = %+v", a)
	}
	ask("DELETE", "/v1/accounts/machine", nil, http.StatusConflict)
	if a = ask("DELETE", "/v1/accounts/"+id, nil, 200); len(a.Accounts) != 1 || !a.Accounts[0].Current {
		t.Errorf("removed = %+v", a)
	}
	s.Account = ""
	var got struct{ Session struct{ Account string } }
	_ = json.NewDecoder(request(t, srv, "GET", "/v1/sessions/"+s.ID, testToken, nil).Body).Decode(&got)
	if got.Session.Account != "" {
		t.Errorf("the session still picks the removed account")
	}
}

// The usage beside the prompt is the one of the account the session runs on.
func TestLimitsAreTheSessionsAccounts(t *testing.T) {
	f := accounttest.New(t)
	ana := f.Join("ana", 8*time.Hour)
	f.SetUsage("ana", 70)
	f.SetUsage("machine", 15)
	srv, _ := newServerOn(t, fakeClaude(t), f.Manager)
	request(t, srv, "GET", "/v1/accounts?check=now", testToken, nil)
	var s struct{ ID string }
	_ = json.NewDecoder(request(t, srv, "POST", "/v1/sessions", testToken, map[string]string{"cwd": t.TempDir(), "account": ana}).Body).Decode(&s)
	for path, want := range map[string]float64{"/v1/limits": 0.15, "/v1/limits?session=" + s.ID: 0.7, "/v1/limits?account=" + ana: 0.7} {
		var l struct {
			Limits map[string]struct{ Used float64 }
		}
		_ = json.NewDecoder(request(t, srv, "GET", path, testToken, nil).Body).Decode(&l)
		if l.Limits["five_hour"].Used != want {
			t.Errorf("%s = %+v, want %v", path, l, want)
		}
	}
	if _, err := os.Stat(filepath.Join(f.Home, ".credentials.json")); err == nil {
		t.Error("something was written where the machine's own login is")
	}
}
