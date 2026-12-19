package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/streamlabs"
)

func TestAccountsList(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	if _, err := e.st.UpdateAccount("tt-1", func(a *store.Account) error {
		a.Label = "Main"
		a.Eligibility.ApplicationStatus = "approved"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.seedLive("tt-2", "bob", "s1", "key")
	if _, err := e.st.UpdateAccount("tt-2", func(a *store.Account) error {
		a.Label = "Second"
		a.Eligibility.CanBeLive = new(false)
		a.Eligibility.ApplicationStatus = "pending"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetActiveAccount("tt-2"); err != nil {
		t.Fatal(err)
	}

	code, env, _ := e.jsonRun("accounts", "list", "--json")
	if code != 0 || env.Command != "accounts.list" {
		t.Fatalf("code=%d cmd=%q err=%+v", code, env.Command, env.Error)
	}
	var data struct {
		ActiveAccount string `json:"activeAccount"`
		Accounts      []struct {
			ID                string `json:"id"`
			Label             string `json:"label"`
			Username          string `json:"username"`
			Active            bool   `json:"active"`
			CanBeLive         *bool  `json:"canBeLive"`
			ApplicationStatus string `json:"applicationStatus"`
			Live              bool   `json:"live"`
		} `json:"accounts"`
	}
	decodeData(t, env, &data)
	if data.ActiveAccount != "tt-2" || len(data.Accounts) != 2 {
		t.Fatalf("data=%+v", data)
	}
	if data.Accounts[0].ID != "tt-1" || data.Accounts[0].Active || data.Accounts[0].Live || data.Accounts[0].CanBeLive == nil || !*data.Accounts[0].CanBeLive {
		t.Fatalf("first=%+v", data.Accounts[0])
	}
	if data.Accounts[1].ID != "tt-2" || !data.Accounts[1].Active || !data.Accounts[1].Live || data.Accounts[1].CanBeLive == nil || *data.Accounts[1].CanBeLive || data.Accounts[1].ApplicationStatus != "pending" {
		t.Fatalf("second=%+v", data.Accounts[1])
	}

	code, out, _ := e.textRun("accounts", "list")
	if code != 0 || !strings.Contains(out, "* tt-2") || !strings.Contains(out, "tt-1") {
		t.Fatalf("text code=%d out=%q", code, out)
	}
}

func TestAccountsShowNeverLeaksSecrets(t *testing.T) {
	e := newTestEnv(t)
	e.seedLive("tt-1", "alice", "s1", "SUPER-SECRET-KEY")
	code, env, raw := e.jsonRun("accounts", "show", "tt-1", "--json")
	if code != 0 {
		t.Fatalf("code=%d err=%+v", code, env.Error)
	}
	if strings.Contains(raw, "SUPER-SECRET-KEY") || strings.Contains(raw, "tok-tt-1") || strings.Contains(e.stderr.String(), "SUPER-SECRET-KEY") {
		t.Fatalf("secret leaked: %s", raw)
	}
	var data struct {
		ID       string `json:"id"`
		Active   bool   `json:"active"`
		HasToken bool   `json:"hasToken"`
		Identity struct {
			Username string `json:"username"`
		} `json:"identity"`
		Live *struct {
			StreamID string `json:"streamId"`
			Key      string `json:"key"`
		} `json:"live"`
	}
	decodeData(t, env, &data)
	if data.ID != "tt-1" || !data.Active || !data.HasToken || data.Identity.Username != "alice" {
		t.Fatalf("data=%+v", data)
	}
	if data.Live == nil || data.Live.StreamID != "s1" || data.Live.Key != "" {
		t.Fatalf("live=%+v", data.Live)
	}

	// selector by username works
	code, env, _ = e.jsonRun("accounts", "show", "alice", "--json")
	if code != 0 {
		t.Fatalf("by username code=%d err=%+v", code, env.Error)
	}
	// global --account selector works
	code, env, _ = e.jsonRun("accounts", "show", "--account", "tt-1", "--json")
	if code != 0 {
		t.Fatalf("by flag code=%d err=%+v", code, env.Error)
	}
	// no arg falls back to active
	code, env, _ = e.jsonRun("accounts", "show", "--json")
	if code != 0 {
		t.Fatalf("no arg code=%d err=%+v", code, env.Error)
	}

	code, out, errOut := e.textRun("accounts", "show", "tt-1")
	if code != 0 || strings.Contains(out, "SUPER-SECRET-KEY") || strings.Contains(errOut, "tok-tt-1") {
		t.Fatalf("text code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(out, "alice") {
		t.Fatalf("summary missing username: %q", out)
	}
}

func TestAccountsUseRenameRemove(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	e.seedAccount("tt-2", "bob", new(true))

	code, env, _ := e.jsonRun("accounts", "use", "--json")
	if code != 2 || env.Error == nil || env.Error.Code != apperr.CodeUsage {
		t.Fatalf("use missing code=%d err=%+v", code, env.Error)
	}
	code, env, _ = e.jsonRun("accounts", "use", "alice", "--json")
	if code != 0 {
		t.Fatalf("use code=%d err=%+v", code, env.Error)
	}
	var use struct {
		ActiveAccount string `json:"activeAccount"`
	}
	decodeData(t, env, &use)
	if use.ActiveAccount != "tt-1" {
		t.Fatalf("active=%q", use.ActiveAccount)
	}
	if active, _ := e.st.ActiveAccount(); active != "tt-1" {
		t.Fatalf("store active=%q", active)
	}
	code, env, _ = e.jsonRun("accounts", "use", "nobody", "--json")
	if code != 7 || env.Error == nil || env.Error.Code != apperr.CodeNotFound {
		t.Fatalf("use unknown code=%d err=%+v", code, env.Error)
	}

	code, env, _ = e.jsonRun("accounts", "rename", "--json")
	if code != 2 {
		t.Fatalf("rename missing code=%d", code)
	}
	code, env, _ = e.jsonRun("accounts", "rename", "tt-1", "Alice", "Main", "--json")
	if code != 0 {
		t.Fatalf("rename code=%d err=%+v", code, env.Error)
	}
	var show struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	}
	decodeData(t, env, &show)
	if show.ID != "tt-1" || show.Label != "Alice Main" {
		t.Fatalf("rename data=%+v", show)
	}
	if acct := e.account(t, "tt-1"); acct.Label != "Alice Main" {
		t.Fatalf("persisted label=%q", acct.Label)
	}

	code, env, _ = e.jsonRun("accounts", "remove", "tt-2", "--json")
	if code != 8 || env.Error == nil || env.Error.Code != apperr.CodeConfirmation {
		t.Fatalf("remove no yes code=%d err=%+v", code, env.Error)
	}
	code, env, _ = e.jsonRun("accounts", "remove", "tt-2", "--yes", "--json")
	if code != 0 {
		t.Fatalf("remove code=%d err=%+v", code, env.Error)
	}
	var removed struct {
		Removed string `json:"removed"`
	}
	decodeData(t, env, &removed)
	if removed.Removed != "tt-2" {
		t.Fatalf("removed=%q", removed.Removed)
	}
	if _, err := e.st.GetAccount("tt-2"); err == nil {
		t.Fatalf("tt-2 still exists")
	}

	// live account needs --force
	e.seedLive("tt-3", "carol", "s3", "key")
	code, env, _ = e.jsonRun("accounts", "remove", "tt-3", "--yes", "--json")
	if code != 6 || env.Error == nil || env.Error.Code != apperr.CodeStateConflict {
		t.Fatalf("remove live code=%d err=%+v", code, env.Error)
	}
	code, env, _ = e.jsonRun("accounts", "remove", "tt-3", "--yes", "--force", "--json")
	if code != 0 {
		t.Fatalf("remove live force code=%d err=%+v", code, env.Error)
	}
}

func TestAccountsCheck(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	e.seedAccount("tt-2", "bob", new(true))
	if err := e.st.SetActiveAccount("tt-1"); err != nil {
		t.Fatal(err)
	}
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		username := "alice"
		canLive := true
		if token == "tok-tt-2" {
			username = "bob2"
			canLive = false
		}
		return &streamlabs.Info{
			User:              streamlabs.User{Username: username, DisplayName: "D " + username},
			ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
			CanBeLive:         &canLive,
		}, nil
	})

	// no args -> active account only
	code, env, _ := e.jsonRun("accounts", "check", "--json")
	if code != 0 {
		t.Fatalf("check code=%d err=%+v", code, env.Error)
	}
	var data struct {
		Results []struct {
			AccountID         string `json:"accountId"`
			Username          string `json:"username"`
			OK                bool   `json:"ok"`
			CanBeLive         *bool  `json:"canBeLive"`
			ApplicationStatus string `json:"applicationStatus"`
			Error             any    `json:"error"`
		} `json:"results"`
	}
	decodeData(t, env, &data)
	if len(data.Results) != 1 || data.Results[0].AccountID != "tt-1" || !data.Results[0].OK || data.Results[0].CanBeLive == nil || !*data.Results[0].CanBeLive {
		t.Fatalf("results=%+v", data.Results)
	}

	// explicit selectors, eligibility false is still ok
	code, env, _ = e.jsonRun("accounts", "check", "tt-1", "tt-2", "--json")
	if code != 0 {
		t.Fatalf("check two code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &data)
	if len(data.Results) != 2 || data.Results[1].Username != "bob2" || !data.Results[1].OK || data.Results[1].CanBeLive == nil || *data.Results[1].CanBeLive {
		t.Fatalf("results=%+v", data.Results)
	}

	// auth failure -> exit 3, error envelope with results in details
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		if token == "tok-tt-1" {
			return nil, apperr.New(apperr.CodeInvalidToken, "token rejected")
		}
		return &streamlabs.Info{User: streamlabs.User{Username: "bob"}, CanBeLive: new(true)}, nil
	})
	code, env, _ = e.jsonRun("accounts", "check", "tt-1", "tt-2", "--json")
	if code != 3 || env.OK || env.Error == nil || env.Error.Code != apperr.CodeInvalidToken {
		t.Fatalf("auth failure code=%d ok=%v err=%+v", code, env.OK, env.Error)
	}
	var details struct {
		Results []json.RawMessage `json:"results"`
	}
	rawDetails, _ := json.Marshal(env.Error.Details)
	if err := json.Unmarshal(rawDetails, &details); err != nil || len(details.Results) != 2 {
		t.Fatalf("details=%s err=%v", rawDetails, err)
	}

	// network failure -> exit 5
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		return nil, apperr.New(apperr.CodeNetwork, "offline")
	})
	code, env, _ = e.jsonRun("accounts", "check", "tt-1", "--json")
	if code != 5 || env.Error == nil || env.Error.Code != apperr.CodeNetwork {
		t.Fatalf("network failure code=%d err=%+v", code, env.Error)
	}

	// auth failure wins over network failure
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		if token == "tok-tt-1" {
			return nil, apperr.New(apperr.CodeNetwork, "offline")
		}
		return nil, apperr.New(apperr.CodeInvalidToken, "bad")
	})
	code, env, _ = e.jsonRun("accounts", "check", "tt-1", "tt-2", "--json")
	if code != 3 || env.Error == nil || env.Error.Code != apperr.CodeInvalidToken {
		t.Fatalf("priority code=%d err=%+v", code, env.Error)
	}
}
