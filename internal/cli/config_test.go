package cli

import (
	"strings"
	"testing"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
)

func TestConfigGetSetListPath(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	if _, err := e.st.UpdateAccount("tt-1", func(a *store.Account) error {
		a.Defaults.Title = "Initial"
		a.Defaults.Category = "Minecraft"
		a.Defaults.CategoryID = "123"
		a.Defaults.AudienceType = "0"
		return nil
	}); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	// get all defaults
	code, env, _ := e.jsonRun("config", "get", "--json")
	if code != 0 || env.Command != "config.get" {
		t.Fatalf("get code=%d cmd=%q err=%+v", code, env.Command, env.Error)
	}
	var defaults struct {
		Title        string `json:"title"`
		Category     string `json:"category"`
		CategoryID   string `json:"categoryId"`
		AudienceType string `json:"audienceType"`
	}
	decodeData(t, env, &defaults)
	if defaults.Title != "Initial" || defaults.Category != "Minecraft" || defaults.CategoryID != "123" || defaults.AudienceType != "0" {
		t.Fatalf("defaults=%+v", defaults)
	}

	// get single key
	code, env, _ = e.jsonRun("config", "get", "title", "--json")
	if code != 0 {
		t.Fatalf("get title code=%d err=%+v", code, env.Error)
	}
	var kv struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	decodeData(t, env, &kv)
	if kv.Key != "title" || kv.Value != "Initial" {
		t.Fatalf("kv=%+v", kv)
	}

	// invalid key
	code, env, _ = e.jsonRun("config", "get", "nope", "--json")
	if code != 2 || env.Error == nil || env.Error.Code != "usage" {
		t.Fatalf("invalid key code=%d err=%+v", code, env.Error)
	}

	// set title with spaces
	code, env, _ = e.jsonRun("config", "set", "title", "New", "Title", "--json")
	if code != 0 {
		t.Fatalf("set title code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &defaults)
	if defaults.Title != "New Title" {
		t.Fatalf("title=%q", defaults.Title)
	}
	if got := e.account(t, "tt-1").Defaults.Title; got != "New Title" {
		t.Fatalf("persisted title=%q", got)
	}

	// setting category clears categoryId
	code, env, _ = e.jsonRun("config", "set", "category", "Fortnite", "--json")
	if code != 0 {
		t.Fatalf("set category code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &defaults)
	if defaults.Category != "Fortnite" || defaults.CategoryID != "" {
		t.Fatalf("after category set: %+v", defaults)
	}

	// set categoryId
	code, env, _ = e.jsonRun("config", "set", "categoryId", "999", "--json")
	if code != 0 {
		t.Fatalf("set categoryId code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &defaults)
	if defaults.CategoryID != "999" {
		t.Fatalf("categoryId=%q", defaults.CategoryID)
	}

	// audienceType validation
	code, env, _ = e.jsonRun("config", "set", "audienceType", "2", "--json")
	if code != 2 || env.Error == nil || env.Error.Code != "usage" {
		t.Fatalf("audience invalid code=%d err=%+v", code, env.Error)
	}
	code, env, _ = e.jsonRun("config", "set", "audienceType", "1", "--json")
	if code != 0 {
		t.Fatalf("audience 1 code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &defaults)
	if defaults.AudienceType != "1" {
		t.Fatalf("audienceType=%q", defaults.AudienceType)
	}

	// list
	code, env, _ = e.jsonRun("config", "list", "--json")
	if code != 0 || env.Command != "config.list" {
		t.Fatalf("list code=%d cmd=%q err=%+v", code, env.Command, env.Error)
	}
	var list struct {
		AccountID     string `json:"accountId"`
		ActiveAccount string `json:"activeAccount"`
		ConfigDir     string `json:"configDir"`
		Defaults      struct {
			Title        string `json:"title"`
			Category     string `json:"category"`
			CategoryID   string `json:"categoryId"`
			AudienceType string `json:"audienceType"`
		} `json:"defaults"`
	}
	decodeData(t, env, &list)
	if list.AccountID != "tt-1" || list.ActiveAccount != "tt-1" || list.ConfigDir != e.dir || list.Defaults.Title != "New Title" {
		t.Fatalf("list=%+v", list)
	}

	// set with missing value / missing key
	code, env, _ = e.jsonRun("config", "set", "--json")
	if code != 2 {
		t.Fatalf("set missing code=%d", code)
	}
	code, env, _ = e.jsonRun("config", "set", "title", "--json")
	if code != 2 {
		t.Fatalf("set missing value code=%d", code)
	}

	// text get single value
	code, out, _ := e.textRun("config", "get", "title")
	if code != 0 || strings.TrimSpace(out) != "New Title" {
		t.Fatalf("text get title code=%d out=%q", code, out)
	}
	code, out, _ = e.textRun("config", "get")
	if code != 0 || !strings.Contains(out, "New Title") || !strings.Contains(out, "Fortnite") {
		t.Fatalf("text get code=%d out=%q", code, out)
	}
}

func TestConfigRequiresAccount(t *testing.T) {
	e := newTestEnv(t)
	code, env, _ := e.jsonRun("config", "get", "--json")
	if code != 3 || env.Error == nil || env.Error.Code != "auth_required" {
		t.Fatalf("code=%d err=%+v", code, env.Error)
	}
}
