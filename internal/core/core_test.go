package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/localtoken"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/streamlabs"
)

var fixedNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

const fixedNowString = "2026-12-20T12:00:00Z"

type startArgs struct {
	title        string
	categoryID   string
	audienceType string
}

type fakeAPI struct {
	tokens        []string
	infoCalls     int
	searchCalls   int
	startCalls    int
	endCalls      int
	searchQueries []string
	startArgs     []startArgs
	endIDs        []string

	infoFn   func(context.Context) (*streamlabs.Info, error)
	searchFn func(context.Context, string) ([]streamlabs.Category, error)
	startFn  func(context.Context, string, string, string) (*streamlabs.StartResult, error)
	endFn    func(context.Context, string) error
}

func (f *fakeAPI) Info(ctx context.Context) (*streamlabs.Info, error) {
	f.infoCalls++
	if f.infoFn != nil {
		return f.infoFn(ctx)
	}
	return &streamlabs.Info{}, nil
}

func (f *fakeAPI) Search(ctx context.Context, query string) ([]streamlabs.Category, error) {
	f.searchCalls++
	f.searchQueries = append(f.searchQueries, query)
	if f.searchFn != nil {
		return f.searchFn(ctx, query)
	}
	return []streamlabs.Category{}, nil
}

func (f *fakeAPI) Start(ctx context.Context, title, categoryID, audienceType string) (*streamlabs.StartResult, error) {
	f.startCalls++
	f.startArgs = append(f.startArgs, startArgs{title: title, categoryID: categoryID, audienceType: audienceType})
	if f.startFn != nil {
		return f.startFn(ctx, title, categoryID, audienceType)
	}
	return &streamlabs.StartResult{ID: "stream-1", RTMP: "rtmp://example/live", Key: "key-1"}, nil
}

func (f *fakeAPI) End(ctx context.Context, streamID string) error {
	f.endCalls++
	f.endIDs = append(f.endIDs, streamID)
	if f.endFn != nil {
		return f.endFn(ctx, streamID)
	}
	return nil
}

type testEnv struct {
	t    *testing.T
	dir  string
	st   *store.Store
	svc  *Service
	api  *fakeAPI
	now  time.Time
	step int
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir, store.WithoutKeyring())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	api := &fakeAPI{}
	e := &testEnv{t: t, dir: dir, st: st, api: api, now: fixedNow}
	e.svc = New(st)
	e.svc.NewAPI = func(token string) API {
		api.tokens = append(api.tokens, token)
		return api
	}
	e.svc.Now = func() time.Time { return e.now }
	return e
}

func (e *testEnv) saveAccount(a store.Account) store.Account {
	e.t.Helper()
	if a.SchemaVersion == 0 {
		a.SchemaVersion = 1
	}
	if err := e.st.SaveAccount(&a); err != nil {
		e.t.Fatalf("SaveAccount: %v", err)
	}
	return a
}

func (e *testEnv) saveAccountWithToken(a store.Account, token string) store.Account {
	e.t.Helper()
	a = e.saveAccount(a)
	if _, err := e.st.SetToken(a.ID, token); err != nil {
		e.t.Fatalf("SetToken: %v", err)
	}
	return a
}

func requireAppErr(t *testing.T, err error, wantCode apperr.Code) *apperr.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %s, got nil", wantCode)
	}
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		t.Fatalf("expected *apperr.Error, got %T: %v", err, err)
	}
	if ae.Code != wantCode {
		t.Fatalf("error code = %q, want %q (message %q)", ae.Code, wantCode, ae.Message)
	}
	return ae
}

func eligibleInfo(username string) *streamlabs.Info {
	return &streamlabs.Info{
		User:              streamlabs.User{Username: username},
		CanBeLive:         new(true),
		ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
		Reason:            new(0),
	}
}

func TestResolveAccount(t *testing.T) {
	t.Run("id beats label and username", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "main", Label: "Alpha", Identity: store.Identity{Username: "alice"}})
		e.saveAccount(store.Account{ID: "tt-2", Label: "Main", Identity: store.Identity{Username: "bob"}})

		got, err := e.svc.ResolveAccount("main")
		if err != nil {
			t.Fatalf("ResolveAccount: %v", err)
		}
		if got.ID != "main" {
			t.Fatalf("ID = %q, want main", got.ID)
		}
	})

	t.Run("label equal fold", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-alice", Label: "Main Account", Identity: store.Identity{Username: "alice"}})
		e.saveAccount(store.Account{ID: "u-bob", Label: "Other", Identity: store.Identity{Username: "bob"}})

		got, err := e.svc.ResolveAccount("  main account  ")
		if err != nil {
			t.Fatalf("ResolveAccount: %v", err)
		}
		if got.ID != "u-alice" {
			t.Fatalf("ID = %q, want u-alice", got.ID)
		}
	})

	t.Run("label beats username", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-a", Label: "Bob", Identity: store.Identity{Username: "alice"}})
		e.saveAccount(store.Account{ID: "u-b", Label: "Other", Identity: store.Identity{Username: "Bob"}})

		got, err := e.svc.ResolveAccount("bob")
		if err != nil {
			t.Fatalf("ResolveAccount: %v", err)
		}
		if got.ID != "u-a" {
			t.Fatalf("ID = %q, want u-a", got.ID)
		}
	})

	t.Run("username equal fold", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-alice", Label: "Main", Identity: store.Identity{Username: "Alice"}})
		e.saveAccount(store.Account{ID: "u-bob", Label: "Other", Identity: store.Identity{Username: "bob"}})

		got, err := e.svc.ResolveAccount("ALICE")
		if err != nil {
			t.Fatalf("ResolveAccount: %v", err)
		}
		if got.ID != "u-alice" {
			t.Fatalf("ID = %q, want u-alice", got.ID)
		}
	})

	t.Run("env selector and explicit override", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-a"})
		e.saveAccount(store.Account{ID: "u-b"})
		t.Setenv("SLOBS_TIKTOK_ACCOUNT", "u-b")

		got, err := e.svc.ResolveAccount("")
		if err != nil {
			t.Fatalf("ResolveAccount(env): %v", err)
		}
		if got.ID != "u-b" {
			t.Fatalf("env selection ID = %q, want u-b", got.ID)
		}

		got, err = e.svc.ResolveAccount("u-a")
		if err != nil {
			t.Fatalf("ResolveAccount(explicit): %v", err)
		}
		if got.ID != "u-a" {
			t.Fatalf("explicit selection ID = %q, want u-a", got.ID)
		}
	})

	t.Run("active account", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-a"})
		e.saveAccount(store.Account{ID: "u-b"})
		if err := e.st.SetActiveAccount("u-b"); err != nil {
			t.Fatalf("SetActiveAccount: %v", err)
		}
		t.Setenv("SLOBS_TIKTOK_ACCOUNT", "")

		got, err := e.svc.ResolveAccount("")
		if err != nil {
			t.Fatalf("ResolveAccount: %v", err)
		}
		if got.ID != "u-b" {
			t.Fatalf("ID = %q, want u-b", got.ID)
		}
	})

	t.Run("stale active falls back to sole account", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-a"})
		e.saveAccount(store.Account{ID: "u-b"})
		if err := e.st.SetActiveAccount("u-b"); err != nil {
			t.Fatalf("SetActiveAccount: %v", err)
		}
		if err := os.Remove(filepath.Join(e.st.Dir(), "accounts", "u-b.json")); err != nil {
			t.Fatalf("remove account file: %v", err)
		}
		t.Setenv("SLOBS_TIKTOK_ACCOUNT", "")

		got, err := e.svc.ResolveAccount("")
		if err != nil {
			t.Fatalf("ResolveAccount: %v", err)
		}
		if got.ID != "u-a" {
			t.Fatalf("ID = %q, want u-a", got.ID)
		}
	})

	t.Run("stale active with multiple accounts is ambiguous", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-a"})
		e.saveAccount(store.Account{ID: "u-b"})
		e.saveAccount(store.Account{ID: "u-c"})
		if err := e.st.SetActiveAccount("u-b"); err != nil {
			t.Fatalf("SetActiveAccount: %v", err)
		}
		if err := os.Remove(filepath.Join(e.st.Dir(), "accounts", "u-b.json")); err != nil {
			t.Fatalf("remove account file: %v", err)
		}
		t.Setenv("SLOBS_TIKTOK_ACCOUNT", "")

		_, err := e.svc.ResolveAccount("")
		ae := requireAppErr(t, err, apperr.CodeStateConflict)
		candidates, ok := ae.Details["candidates"].([]string)
		if !ok {
			t.Fatalf("details.candidates type = %T, want []string", ae.Details["candidates"])
		}
		want := []string{"u-a", "u-c"}
		if !reflect.DeepEqual(candidates, want) {
			t.Fatalf("candidates = %v, want %v", candidates, want)
		}
		if !strings.Contains(ae.Hint, "--account") || !strings.Contains(ae.Hint, "accounts use") {
			t.Fatalf("hint = %q, want --account and accounts use", ae.Hint)
		}
	})

	t.Run("sole account", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-only"})
		t.Setenv("SLOBS_TIKTOK_ACCOUNT", "")
		got, err := e.svc.ResolveAccount("")
		if err != nil {
			t.Fatalf("ResolveAccount: %v", err)
		}
		if got.ID != "u-only" {
			t.Fatalf("ID = %q, want u-only", got.ID)
		}
	})

	t.Run("ambiguous", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-a"})
		e.saveAccount(store.Account{ID: "u-b"})
		t.Setenv("SLOBS_TIKTOK_ACCOUNT", "")

		_, err := e.svc.ResolveAccount("")
		ae := requireAppErr(t, err, apperr.CodeStateConflict)
		candidates, ok := ae.Details["candidates"].([]string)
		if !ok {
			t.Fatalf("details.candidates type = %T, want []string", ae.Details["candidates"])
		}
		want := []string{"u-a", "u-b"}
		if !reflect.DeepEqual(candidates, want) {
			t.Fatalf("candidates = %v, want %v", candidates, want)
		}
	})

	t.Run("no accounts", func(t *testing.T) {
		e := newTestEnv(t)
		t.Setenv("SLOBS_TIKTOK_ACCOUNT", "")
		_, err := e.svc.ResolveAccount("")
		ae := requireAppErr(t, err, apperr.CodeAuthRequired)
		if !strings.Contains(strings.ToLower(ae.Hint), "login") {
			t.Fatalf("hint = %q, want login hint", ae.Hint)
		}
	})

	t.Run("unmatched selector", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-a", Label: "Alpha"})
		_, err := e.svc.ResolveAccount("nope")
		requireAppErr(t, err, apperr.CodeNotFound)
	})
}

func TestAddAccount(t *testing.T) {
	t.Run("create, fallback warning, auto active, no token leak", func(t *testing.T) {
		e := newTestEnv(t)
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return &streamlabs.Info{
				User:              streamlabs.User{Username: "Alice", DisplayName: "Alice Display", OpenID: "openid-1"},
				CanBeLive:         new(true),
				ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
				Reason:            new(0),
			}, nil
		}
		const secretToken = "super-secret-token-123"
		added, err := e.svc.AddAccount(context.Background(), "  "+secretToken+"  ", AddOptions{Label: "Main"})
		if err != nil {
			t.Fatalf("AddAccount: %v", err)
		}
		if !added.Created {
			t.Fatal("Created = false, want true")
		}
		if added.Account.ID != "oid-openid-1" {
			t.Fatalf("ID = %q, want oid-openid-1", added.Account.ID)
		}
		if added.Account.Label != "Main" {
			t.Fatalf("Label = %q, want Main", added.Account.Label)
		}
		if added.Account.Identity.Username != "Alice" ||
			added.Account.Identity.DisplayName != "Alice Display" ||
			added.Account.Identity.OpenID != "openid-1" ||
			added.Account.Identity.Source != "token" ||
			added.Account.Identity.VerifiedAt != fixedNowString {
			t.Fatalf("Identity = %#v", added.Account.Identity)
		}
		if added.Account.Eligibility.CanBeLive == nil || !*added.Account.Eligibility.CanBeLive ||
			added.Account.Eligibility.ApplicationStatus != "approved" ||
			added.Account.Eligibility.Reason == nil || *added.Account.Eligibility.Reason != 0 ||
			added.Account.Eligibility.CheckedAt != fixedNowString {
			t.Fatalf("Eligibility = %#v", added.Account.Eligibility)
		}
		if added.Account.CreatedAt == "" || added.Account.UpdatedAt == "" {
			t.Fatalf("timestamps = %q / %q", added.Account.CreatedAt, added.Account.UpdatedAt)
		}
		if added.TokenBackend != "file" {
			t.Fatalf("TokenBackend = %q, want file", added.TokenBackend)
		}
		if added.Warnings == nil || len(added.Warnings) != 1 || added.Warnings[0].Code != "file_token_store" {
			t.Fatalf("Warnings = %#v", added.Warnings)
		}
		if !reflect.DeepEqual(e.api.tokens, []string{secretToken}) {
			t.Fatalf("API tokens = %v, want trimmed token", e.api.tokens)
		}
		tok, err := e.st.Token(added.Account.ID)
		if err != nil || tok != secretToken {
			t.Fatalf("stored token = %q, err %v", tok, err)
		}
		active, err := e.st.ActiveAccount()
		if err != nil || active != added.Account.ID {
			t.Fatalf("active = %q, err %v; want %q", active, err, added.Account.ID)
		}
		raw, err := json.Marshal(added)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		if strings.Contains(string(raw), secretToken) {
			t.Fatalf("JSON leaked token: %s", raw)
		}
	})

	t.Run("not eligible warning and existing active preserved", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-old"})
		if err := e.st.SetActiveAccount("u-old"); err != nil {
			t.Fatalf("SetActiveAccount: %v", err)
		}
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return &streamlabs.Info{
				User:              streamlabs.User{Username: "bob"},
				CanBeLive:         new(false),
				ApplicationStatus: streamlabs.ApplicationStatus{Status: "pending"},
				Reason:            new(9),
			}, nil
		}
		added, err := e.svc.AddAccount(context.Background(), "tok-bob", AddOptions{Label: "Bob"})
		if err != nil {
			t.Fatalf("AddAccount: %v", err)
		}
		if !added.Created || added.Account.ID != "u-bob" {
			t.Fatalf("Created=%v ID=%q", added.Created, added.Account.ID)
		}
		if len(added.Warnings) != 2 ||
			added.Warnings[0].Code != "file_token_store" ||
			added.Warnings[1].Code != "not_eligible" {
			t.Fatalf("Warnings = %#v", added.Warnings)
		}
		if added.Account.Eligibility.CanBeLive == nil || *added.Account.Eligibility.CanBeLive {
			t.Fatalf("Eligibility.CanBeLive = %v, want false", added.Account.Eligibility.CanBeLive)
		}
		if added.Account.Eligibility.Reason == nil || *added.Account.Eligibility.Reason != 9 {
			t.Fatalf("Reason = %v, want 9", added.Account.Eligibility.Reason)
		}
		active, err := e.st.ActiveAccount()
		if err != nil || active != "u-old" {
			t.Fatalf("active = %q, err %v; want u-old", active, err)
		}
		raw, _ := json.Marshal(added)
		if strings.Contains(string(raw), "tok-bob") {
			t.Fatalf("JSON leaked token: %s", raw)
		}
	})

	t.Run("make active overrides existing active", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-old"})
		if err := e.st.SetActiveAccount("u-old"); err != nil {
			t.Fatalf("SetActiveAccount: %v", err)
		}
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return eligibleInfo("carol"), nil
		}
		added, err := e.svc.AddAccount(context.Background(), "tok-carol", AddOptions{MakeActive: true})
		if err != nil {
			t.Fatalf("AddAccount: %v", err)
		}
		active, err := e.st.ActiveAccount()
		if err != nil || active != added.Account.ID {
			t.Fatalf("active = %q, err %v; want %q", active, err, added.Account.ID)
		}
	})

	t.Run("update by id preserves defaults live label and createdAt", func(t *testing.T) {
		e := newTestEnv(t)
		live := &store.LiveState{
			StreamID: "stream-old", RTMP: "rtmp-old", Key: "key-old",
			Title: "Live Title", Category: "Gaming", CategoryID: "g1",
			AudienceType: "1", StartedAt: "2020-01-02T00:00:00Z",
		}
		e.saveAccountWithToken(store.Account{
			ID:        "tt-777",
			Label:     "Old Label",
			CreatedAt: "2020-01-01T00:00:00Z",
			Identity: store.Identity{
				PlatformID: "777", Username: "oldname", DisplayName: "Old D",
				OpenID: "oldopen", Source: "legacy", VerifiedAt: "2020-01-01T00:00:00Z",
			},
			Eligibility: store.Eligibility{CanBeLive: new(false), ApplicationStatus: "rejected"},
			Defaults:    store.Defaults{Title: "Def Title", Category: "Gaming", CategoryID: "g1", AudienceType: "1"},
			Live:        live,
		}, "old-token")
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return &streamlabs.Info{
				User:              streamlabs.User{Username: "newname", DisplayName: "New D", OpenID: "newopen"},
				CanBeLive:         new(true),
				ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
				Reason:            new(2),
			}, nil
		}
		added, err := e.svc.AddAccount(context.Background(), "new-token", AddOptions{PlatformID: "777"})
		if err != nil {
			t.Fatalf("AddAccount: %v", err)
		}
		if added.Created {
			t.Fatal("Created = true, want false")
		}
		if added.Account.ID != "tt-777" {
			t.Fatalf("ID = %q, want tt-777", added.Account.ID)
		}
		if added.Account.Label != "Old Label" {
			t.Fatalf("Label = %q, want Old Label", added.Account.Label)
		}
		if added.Account.CreatedAt != "2020-01-01T00:00:00Z" {
			t.Fatalf("CreatedAt = %q, want preserved", added.Account.CreatedAt)
		}
		wantDefaults := store.Defaults{Title: "Def Title", Category: "Gaming", CategoryID: "g1", AudienceType: "1"}
		if added.Account.Defaults != wantDefaults {
			t.Fatalf("Defaults = %#v, want %#v", added.Account.Defaults, wantDefaults)
		}
		if added.Account.Live == nil || added.Account.Live.StreamID != "stream-old" || added.Account.Live.Key != "key-old" {
			t.Fatalf("Live = %#v, want preserved", added.Account.Live)
		}
		id := added.Account.Identity
		if id.PlatformID != "777" || id.Username != "newname" || id.DisplayName != "New D" ||
			id.OpenID != "newopen" || id.Source != "legacy" || id.VerifiedAt != fixedNowString {
			t.Fatalf("Identity = %#v", id)
		}
		el := added.Account.Eligibility
		if el.CanBeLive == nil || !*el.CanBeLive || el.ApplicationStatus != "approved" ||
			el.Reason == nil || *el.Reason != 2 || el.CheckedAt != fixedNowString {
			t.Fatalf("Eligibility = %#v", el)
		}
		tok, err := e.st.Token("tt-777")
		if err != nil || tok != "new-token" {
			t.Fatalf("stored token = %q, err %v", tok, err)
		}
	})

	t.Run("update by username reuses existing id and applies label/source", func(t *testing.T) {
		e := newTestEnv(t)
		live := &store.LiveState{StreamID: "stream-x", RTMP: "rtmp-x", Key: "key-x", StartedAt: "2020-01-02T00:00:00Z"}
		e.saveAccountWithToken(store.Account{
			ID:        "u-custom-old",
			Label:     "Keep",
			Identity:  store.Identity{Username: "Alice", Source: "migrated"},
			Defaults:  store.Defaults{Title: "T", Category: "Gaming", CategoryID: "g1", AudienceType: "1"},
			Live:      live,
			CreatedAt: "2020-01-01T00:00:00Z",
		}, "old-tok")
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return &streamlabs.Info{
				User:      streamlabs.User{Username: "alice", DisplayName: "Alice New"},
				CanBeLive: new(true),
			}, nil
		}
		added, err := e.svc.AddAccount(context.Background(), "new-tok", AddOptions{Label: "New Label", Source: "desktop_scan"})
		if err != nil {
			t.Fatalf("AddAccount: %v", err)
		}
		if added.Created {
			t.Fatal("Created = true, want false")
		}
		if added.Account.ID != "u-custom-old" {
			t.Fatalf("ID = %q, want u-custom-old", added.Account.ID)
		}
		if added.Account.Label != "New Label" {
			t.Fatalf("Label = %q, want New Label", added.Account.Label)
		}
		if added.Account.Identity.Username != "alice" || added.Account.Identity.DisplayName != "Alice New" ||
			added.Account.Identity.Source != "desktop_scan" || added.Account.Identity.VerifiedAt != fixedNowString {
			t.Fatalf("Identity = %#v", added.Account.Identity)
		}
		if added.Account.Live == nil || added.Account.Live.StreamID != "stream-x" {
			t.Fatalf("Live = %#v, want preserved", added.Account.Live)
		}
		if added.Account.Defaults.CategoryID != "g1" || added.Account.Defaults.Title != "T" {
			t.Fatalf("Defaults = %#v, want preserved", added.Account.Defaults)
		}
		if added.Account.CreatedAt != "2020-01-01T00:00:00Z" {
			t.Fatalf("CreatedAt = %q, want preserved", added.Account.CreatedAt)
		}
	})

	t.Run("empty token auth required", func(t *testing.T) {
		e := newTestEnv(t)
		_, err := e.svc.AddAccount(context.Background(), "   ", AddOptions{})
		requireAppErr(t, err, apperr.CodeAuthRequired)
		if e.api.infoCalls != 0 {
			t.Fatalf("Info calls = %d, want 0", e.api.infoCalls)
		}
	})

	t.Run("info error propagates without saving", func(t *testing.T) {
		e := newTestEnv(t)
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return nil, apperr.New(apperr.CodeInvalidToken, "invalid token")
		}
		_, err := e.svc.AddAccount(context.Background(), "tok", AddOptions{})
		requireAppErr(t, err, apperr.CodeInvalidToken)
		accounts, err := e.st.ListAccounts()
		if err != nil {
			t.Fatalf("ListAccounts: %v", err)
		}
		if len(accounts) != 0 {
			t.Fatalf("accounts = %d, want 0", len(accounts))
		}
		if _, err := e.st.Token(store.MakeAccountID("", "", "", "tok")); err == nil {
			t.Fatal("token unexpectedly saved after Info failure")
		}
	})
}

func TestRefreshAccount(t *testing.T) {
	t.Run("updates identity and eligibility preserves defaults", func(t *testing.T) {
		e := newTestEnv(t)
		live := &store.LiveState{StreamID: "s1", RTMP: "r1", Key: "k1", StartedAt: "2020-01-02T00:00:00Z"}
		e.saveAccountWithToken(store.Account{
			ID:        "u-alice",
			Label:     "Main",
			CreatedAt: "2020-01-01T00:00:00Z",
			Identity:  store.Identity{Username: "olduser", Source: "web_login", VerifiedAt: "2020-01-01T00:00:00Z"},
			Eligibility: store.Eligibility{
				CanBeLive: new(false), ApplicationStatus: "pending",
				Reason: new(5), CheckedAt: "2020-01-01T00:00:00Z",
			},
			Defaults: store.Defaults{Title: "T", Category: "Gaming", CategoryID: "g1", AudienceType: "1"},
			Live:     live,
		}, "tok-refresh")
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return &streamlabs.Info{
				User:              streamlabs.User{Username: "newuser", DisplayName: "New Name", OpenID: "new-open"},
				CanBeLive:         new(true),
				ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
				Reason:            new(1),
			}, nil
		}
		got, err := e.svc.RefreshAccount(context.Background(), "u-alice")
		if err != nil {
			t.Fatalf("RefreshAccount: %v", err)
		}
		if got.ID != "u-alice" || got.Label != "Main" || got.CreatedAt != "2020-01-01T00:00:00Z" {
			t.Fatalf("identity-level fields changed: %#v", got)
		}
		if got.Identity.Username != "newuser" || got.Identity.DisplayName != "New Name" ||
			got.Identity.OpenID != "new-open" || got.Identity.Source != "web_login" {
			t.Fatalf("Identity = %#v", got.Identity)
		}
		el := got.Eligibility
		if el.CanBeLive == nil || !*el.CanBeLive || el.ApplicationStatus != "approved" ||
			el.Reason == nil || *el.Reason != 1 || el.CheckedAt != fixedNowString {
			t.Fatalf("Eligibility = %#v", el)
		}
		wantDefaults := store.Defaults{Title: "T", Category: "Gaming", CategoryID: "g1", AudienceType: "1"}
		if got.Defaults != wantDefaults {
			t.Fatalf("Defaults = %#v, want %#v", got.Defaults, wantDefaults)
		}
		if got.Live == nil || got.Live.StreamID != "s1" || got.Live.Key != "k1" {
			t.Fatalf("Live = %#v, want preserved", got.Live)
		}
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Identity.Username != "newuser" || stored.Eligibility.CheckedAt != fixedNowString {
			t.Fatalf("stored account not updated: %#v", stored)
		}
		if !reflect.DeepEqual(e.api.tokens, []string{"tok-refresh"}) {
			t.Fatalf("API tokens = %v", e.api.tokens)
		}
	})

	t.Run("missing token auth required", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-alice"})
		_, err := e.svc.RefreshAccount(context.Background(), "u-alice")
		requireAppErr(t, err, apperr.CodeAuthRequired)
		if e.api.infoCalls != 0 {
			t.Fatalf("Info calls = %d, want 0", e.api.infoCalls)
		}
	})

	t.Run("info error propagates and preserves state", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:          "u-alice",
			Identity:    store.Identity{Username: "olduser"},
			Eligibility: store.Eligibility{ApplicationStatus: "old", CheckedAt: "2020-01-01T00:00:00Z"},
		}, "tok")
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return nil, apperr.New(apperr.CodeNetwork, "network down")
		}
		_, err := e.svc.RefreshAccount(context.Background(), "u-alice")
		requireAppErr(t, err, apperr.CodeNetwork)
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Identity.Username != "olduser" || stored.Eligibility.CheckedAt != "2020-01-01T00:00:00Z" {
			t.Fatalf("state changed on Info error: %#v", stored)
		}
	})

	t.Run("unknown account not found", func(t *testing.T) {
		e := newTestEnv(t)
		_, err := e.svc.RefreshAccount(context.Background(), "u-nope")
		requireAppErr(t, err, apperr.CodeNotFound)
	})
}

func TestCategories(t *testing.T) {
	newCatEnv := func(t *testing.T) *testEnv {
		t.Helper()
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{ID: "u-alice", Identity: store.Identity{Username: "alice"}}, "tok-cat")
		e.api.searchFn = func(_ context.Context, q string) ([]streamlabs.Category, error) {
			if q == "" {
				return []streamlabs.Category{}, nil
			}
			return []streamlabs.Category{
				{FullName: "Gaming", GameMaskID: "g1"},
				{FullName: "Just Chatting", GameMaskID: "j1"},
				{FullName: "Other", GameMaskID: "", Synthetic: true},
			}, nil
		}
		return e
	}

	t.Run("search passes token and query", func(t *testing.T) {
		e := newCatEnv(t)
		cats, err := e.svc.SearchCategories(context.Background(), "u-alice", "Gaming")
		if err != nil {
			t.Fatalf("SearchCategories: %v", err)
		}
		if len(cats) != 3 || cats[0].FullName != "Gaming" || cats[0].GameMaskID != "g1" {
			t.Fatalf("categories = %#v", cats)
		}
		if !reflect.DeepEqual(e.api.tokens, []string{"tok-cat"}) {
			t.Fatalf("API tokens = %v", e.api.tokens)
		}
		if !reflect.DeepEqual(e.api.searchQueries, []string{"Gaming"}) {
			t.Fatalf("search queries = %v", e.api.searchQueries)
		}
	})

	t.Run("search empty query returns empty slice", func(t *testing.T) {
		e := newCatEnv(t)
		cats, err := e.svc.SearchCategories(context.Background(), "u-alice", "")
		if err != nil {
			t.Fatalf("SearchCategories: %v", err)
		}
		if cats == nil || len(cats) != 0 {
			t.Fatalf("categories = %#v, want non-nil empty", cats)
		}
		if !reflect.DeepEqual(e.api.searchQueries, []string{""}) {
			t.Fatalf("search queries = %v", e.api.searchQueries)
		}
	})

	t.Run("resolve exact case-sensitive and trims query", func(t *testing.T) {
		e := newCatEnv(t)
		cat, err := e.svc.ResolveCategory(context.Background(), "u-alice", "  Gaming  ")
		if err != nil {
			t.Fatalf("ResolveCategory: %v", err)
		}
		if cat.FullName != "Gaming" || cat.GameMaskID != "g1" {
			t.Fatalf("category = %#v", cat)
		}
		if !reflect.DeepEqual(e.api.searchQueries, []string{"Gaming"}) {
			t.Fatalf("search queries = %v", e.api.searchQueries)
		}

		_, err = e.svc.ResolveCategory(context.Background(), "u-alice", "gaming")
		ae := requireAppErr(t, err, apperr.CodeNotFound)
		if ae.Message != "category not found: gaming" {
			t.Fatalf("message = %q", ae.Message)
		}
		if ae.Hint != "choose a suggestion or pass --category-id" {
			t.Fatalf("hint = %q", ae.Hint)
		}
		suggestions, ok := ae.Details["suggestions"].([]string)
		if !ok {
			t.Fatalf("suggestions type = %T, want []string", ae.Details["suggestions"])
		}
		want := []string{"Gaming", "Just Chatting", "Other"}
		if !reflect.DeepEqual(suggestions, want) {
			t.Fatalf("suggestions = %v, want %v", suggestions, want)
		}
	})

	t.Run("resolve Other allowed with empty id", func(t *testing.T) {
		e := newCatEnv(t)
		cat, err := e.svc.ResolveCategory(context.Background(), "u-alice", "Other")
		if err != nil {
			t.Fatalf("ResolveCategory: %v", err)
		}
		if cat.FullName != "Other" || cat.GameMaskID != "" || !cat.Synthetic {
			t.Fatalf("category = %#v", cat)
		}
	})

	t.Run("resolve empty query usage", func(t *testing.T) {
		e := newCatEnv(t)
		_, err := e.svc.ResolveCategory(context.Background(), "u-alice", "   ")
		requireAppErr(t, err, apperr.CodeUsage)
		if e.api.searchCalls != 0 {
			t.Fatalf("search calls = %d, want 0", e.api.searchCalls)
		}
	})

	t.Run("suggestions capped at eight and non-nil", func(t *testing.T) {
		e := newCatEnv(t)
		e.api.searchFn = func(context.Context, string) ([]streamlabs.Category, error) {
			cats := make([]streamlabs.Category, 0, 10)
			for i := range 10 {
				cats = append(cats, streamlabs.Category{FullName: fmt.Sprintf("Cat%02d", i), GameMaskID: fmt.Sprintf("id%02d", i)})
			}
			return cats, nil
		}
		_, err := e.svc.ResolveCategory(context.Background(), "u-alice", "NoMatch")
		ae := requireAppErr(t, err, apperr.CodeNotFound)
		suggestions, ok := ae.Details["suggestions"].([]string)
		if !ok || len(suggestions) != 8 {
			t.Fatalf("suggestions = %#v, want 8 strings", ae.Details["suggestions"])
		}
		if suggestions[0] != "Cat00" || suggestions[7] != "Cat07" {
			t.Fatalf("suggestions = %v", suggestions)
		}

		e.api.searchFn = func(context.Context, string) ([]streamlabs.Category, error) {
			return []streamlabs.Category{}, nil
		}
		_, err = e.svc.ResolveCategory(context.Background(), "u-alice", "NoMatch")
		ae = requireAppErr(t, err, apperr.CodeNotFound)
		suggestions, ok = ae.Details["suggestions"].([]string)
		if !ok || suggestions == nil || len(suggestions) != 0 {
			t.Fatalf("empty suggestions = %#v, want non-nil empty []string", ae.Details["suggestions"])
		}
	})

	t.Run("search error propagates", func(t *testing.T) {
		e := newCatEnv(t)
		e.api.searchFn = func(context.Context, string) ([]streamlabs.Category, error) {
			return nil, apperr.New(apperr.CodeNetwork, "network down")
		}
		_, err := e.svc.ResolveCategory(context.Background(), "u-alice", "Gaming")
		requireAppErr(t, err, apperr.CodeNetwork)
	})

	t.Run("unknown account and missing token", func(t *testing.T) {
		e := newCatEnv(t)
		_, err := e.svc.ResolveCategory(context.Background(), "u-nope", "Gaming")
		requireAppErr(t, err, apperr.CodeNotFound)

		e.saveAccount(store.Account{ID: "u-notoken"})
		_, err = e.svc.ResolveCategory(context.Background(), "u-notoken", "Gaming")
		requireAppErr(t, err, apperr.CodeAuthRequired)
		if e.api.searchCalls != 0 {
			t.Fatalf("search calls = %d, want 0", e.api.searchCalls)
		}
	})
}

func TestPreviewStart(t *testing.T) {
	setup := func(t *testing.T, defaults store.Defaults, live *store.LiveState) *testEnv {
		t.Helper()
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:          "u-alice",
			Identity:    store.Identity{Username: "alice"},
			Eligibility: store.Eligibility{CanBeLive: new(false), ApplicationStatus: "old", CheckedAt: "2020-01-01T00:00:00Z"},
			Defaults:    defaults,
			Live:        live,
		}, "tok-alice")
		e.api.searchFn = func(_ context.Context, q string) ([]streamlabs.Category, error) {
			return []streamlabs.Category{{FullName: q, GameMaskID: "id-" + q}}, nil
		}
		return e
	}

	t.Run("defaults and persists eligibility", func(t *testing.T) {
		defaults := store.Defaults{Title: "Default Title", Category: "Gaming", CategoryID: "g1", AudienceType: "1"}
		e := setup(t, defaults, nil)
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return &streamlabs.Info{
				User:              streamlabs.User{Username: "alice-new"},
				CanBeLive:         new(true),
				ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
				Reason:            new(0),
			}, nil
		}
		plan, err := e.svc.PreviewStart(context.Background(), "u-alice", StartRequest{})
		if err != nil {
			t.Fatalf("PreviewStart: %v", err)
		}
		if plan.AccountID != "u-alice" || plan.Username != "alice-new" ||
			plan.Title != "Default Title" || plan.CategoryName != "Gaming" ||
			plan.CategoryID != "g1" || plan.AudienceType != "1" ||
			!plan.Mature || plan.ApplicationStatus != "approved" || plan.AlreadyLive {
			t.Fatalf("plan = %#v", plan)
		}
		if e.api.searchCalls != 0 {
			t.Fatalf("search calls = %d, want 0", e.api.searchCalls)
		}
		if e.api.infoCalls != 1 || e.api.startCalls != 0 || e.api.endCalls != 0 {
			t.Fatalf("calls info=%d start=%d end=%d", e.api.infoCalls, e.api.startCalls, e.api.endCalls)
		}
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Identity.Username != "alice-new" {
			t.Fatalf("stored username = %q, want alice-new", stored.Identity.Username)
		}
		el := stored.Eligibility
		if el.CanBeLive == nil || !*el.CanBeLive || el.ApplicationStatus != "approved" ||
			el.CheckedAt != fixedNowString {
			t.Fatalf("stored Eligibility = %#v", el)
		}
		if stored.Defaults != defaults || stored.Live != nil {
			t.Fatalf("stored account defaults/live changed: %#v", stored)
		}
	})

	t.Run("defaults category name without id resolves via search", func(t *testing.T) {
		e := setup(t, store.Defaults{Title: "T", Category: "Gaming"}, nil)
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return eligibleInfo("alice"), nil
		}
		plan, err := e.svc.PreviewStart(context.Background(), "u-alice", StartRequest{})
		if err != nil {
			t.Fatalf("PreviewStart: %v", err)
		}
		if plan.CategoryName != "Gaming" || plan.CategoryID != "id-Gaming" {
			t.Fatalf("plan = %#v", plan)
		}
		if !reflect.DeepEqual(e.api.searchQueries, []string{"Gaming"}) {
			t.Fatalf("search queries = %v", e.api.searchQueries)
		}
	})

	t.Run("request overrides and mature set false", func(t *testing.T) {
		defaults := store.Defaults{Title: "Def", Category: "Gaming", CategoryID: "g1", AudienceType: "1"}
		e := setup(t, defaults, nil)
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return &streamlabs.Info{
				CanBeLive:         new(true),
				ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
			}, nil
		}
		plan, err := e.svc.PreviewStart(context.Background(), "u-alice", StartRequest{
			Title: "Req Title", Category: "Music", MatureSet: true, Mature: false,
		})
		if err != nil {
			t.Fatalf("PreviewStart: %v", err)
		}
		if plan.Title != "Req Title" || plan.CategoryName != "Music" || plan.CategoryID != "id-Music" ||
			plan.AudienceType != "0" || plan.Mature || plan.Username != "alice" {
			t.Fatalf("plan = %#v", plan)
		}
		if !reflect.DeepEqual(e.api.searchQueries, []string{"Music"}) {
			t.Fatalf("search queries = %v", e.api.searchQueries)
		}
	})

	t.Run("explicit category id uses matching default name", func(t *testing.T) {
		defaults := store.Defaults{Title: "T", Category: "Gaming", CategoryID: "g1"}
		e := setup(t, defaults, nil)
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return eligibleInfo(""), nil
		}
		plan, err := e.svc.PreviewStart(context.Background(), "u-alice", StartRequest{CategoryID: "g1"})
		if err != nil {
			t.Fatalf("PreviewStart: %v", err)
		}
		if plan.CategoryID != "g1" || plan.CategoryName != "Gaming" || plan.AudienceType != "0" || plan.Mature {
			t.Fatalf("plan = %#v", plan)
		}
		if e.api.searchCalls != 0 {
			t.Fatalf("search calls = %d, want 0", e.api.searchCalls)
		}
	})

	t.Run("explicit category id differing from defaults has empty name", func(t *testing.T) {
		defaults := store.Defaults{Title: "T", Category: "Gaming", CategoryID: "g1"}
		e := setup(t, defaults, nil)
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return eligibleInfo("alice"), nil
		}
		plan, err := e.svc.PreviewStart(context.Background(), "u-alice", StartRequest{CategoryID: "custom"})
		if err != nil {
			t.Fatalf("PreviewStart: %v", err)
		}
		if plan.CategoryID != "custom" || plan.CategoryName != "" {
			t.Fatalf("plan = %#v", plan)
		}
		if e.api.searchCalls != 0 {
			t.Fatalf("search calls = %d, want 0", e.api.searchCalls)
		}
	})

	t.Run("defaults category id without name", func(t *testing.T) {
		defaults := store.Defaults{Title: "T", Category: "", CategoryID: "only-id"}
		e := setup(t, defaults, nil)
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return eligibleInfo("alice"), nil
		}
		plan, err := e.svc.PreviewStart(context.Background(), "u-alice", StartRequest{})
		if err != nil {
			t.Fatalf("PreviewStart: %v", err)
		}
		if plan.CategoryID != "only-id" || plan.CategoryName != "" {
			t.Fatalf("plan = %#v", plan)
		}
		if e.api.searchCalls != 0 {
			t.Fatalf("search calls = %d, want 0", e.api.searchCalls)
		}
	})

	t.Run("Other allowed with empty id", func(t *testing.T) {
		e := setup(t, store.Defaults{Title: "T"}, nil)
		e.api.searchFn = func(context.Context, string) ([]streamlabs.Category, error) {
			return []streamlabs.Category{{FullName: "Other", GameMaskID: "", Synthetic: true}}, nil
		}
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return eligibleInfo("alice"), nil
		}
		plan, err := e.svc.PreviewStart(context.Background(), "u-alice", StartRequest{Category: "Other"})
		if err != nil {
			t.Fatalf("PreviewStart: %v", err)
		}
		if plan.CategoryName != "Other" || plan.CategoryID != "" {
			t.Fatalf("plan = %#v", plan)
		}
	})

	t.Run("resolved category missing id rejected", func(t *testing.T) {
		e := setup(t, store.Defaults{Title: "T"}, nil)
		e.api.searchFn = func(context.Context, string) ([]streamlabs.Category, error) {
			return []streamlabs.Category{{FullName: "Weird", GameMaskID: ""}}, nil
		}
		_, err := e.svc.PreviewStart(context.Background(), "u-alice", StartRequest{Category: "Weird"})
		requireAppErr(t, err, apperr.CodeUsage)
		if e.api.infoCalls != 0 {
			t.Fatalf("Info calls = %d, want 0", e.api.infoCalls)
		}
	})

	t.Run("eligibility denied", func(t *testing.T) {
		e := setup(t, store.Defaults{Title: "T"}, nil)
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return &streamlabs.Info{
				CanBeLive:         new(false),
				ApplicationStatus: streamlabs.ApplicationStatus{Status: "pending"},
			}, nil
		}
		_, err := e.svc.PreviewStart(context.Background(), "u-alice", StartRequest{CategoryID: "g1", Category: "Gaming"})
		ae := requireAppErr(t, err, apperr.CodeEligibilityDenied)
		if ae.Details["canBeLive"] != false || ae.Details["applicationStatus"] != "pending" {
			t.Fatalf("details = %#v", ae.Details)
		}
		if e.api.startCalls != 0 {
			t.Fatalf("start calls = %d, want 0", e.api.startCalls)
		}
	})

	t.Run("title missing", func(t *testing.T) {
		e := setup(t, store.Defaults{}, nil)
		_, err := e.svc.PreviewStart(context.Background(), "u-alice", StartRequest{CategoryID: "g1"})
		ae := requireAppErr(t, err, apperr.CodeUsage)
		if ae.Hint != "pass --title or config set title" {
			t.Fatalf("hint = %q", ae.Hint)
		}
		if e.api.infoCalls != 0 || e.api.searchCalls != 0 {
			t.Fatalf("network called: info=%d search=%d", e.api.infoCalls, e.api.searchCalls)
		}
	})

	t.Run("category missing", func(t *testing.T) {
		e := setup(t, store.Defaults{Title: "T"}, nil)
		_, err := e.svc.PreviewStart(context.Background(), "u-alice", StartRequest{})
		requireAppErr(t, err, apperr.CodeUsage)
		if e.api.infoCalls != 0 || e.api.searchCalls != 0 {
			t.Fatalf("network called: info=%d search=%d", e.api.infoCalls, e.api.searchCalls)
		}
	})

	t.Run("already live plan flag", func(t *testing.T) {
		live := &store.LiveState{StreamID: "s1", RTMP: "r1", Key: "k1", StartedAt: "2020-01-02T00:00:00Z"}
		e := setup(t, store.Defaults{Title: "T"}, live)
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return eligibleInfo("alice"), nil
		}
		plan, err := e.svc.PreviewStart(context.Background(), "u-alice", StartRequest{CategoryID: "g1", Category: "Gaming"})
		if err != nil {
			t.Fatalf("PreviewStart: %v", err)
		}
		if !plan.AlreadyLive {
			t.Fatalf("plan.AlreadyLive = false, want true")
		}
		if e.api.infoCalls != 1 || e.api.startCalls != 0 {
			t.Fatalf("calls info=%d start=%d", e.api.infoCalls, e.api.startCalls)
		}
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Live == nil || stored.Live.StreamID != "s1" {
			t.Fatalf("live state changed: %#v", stored.Live)
		}
	})

	t.Run("info error propagates and eligibility unchanged", func(t *testing.T) {
		e := setup(t, store.Defaults{Title: "T"}, nil)
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return nil, apperr.New(apperr.CodeInvalidToken, "invalid token")
		}
		_, err := e.svc.PreviewStart(context.Background(), "u-alice", StartRequest{CategoryID: "g1", Category: "Gaming"})
		requireAppErr(t, err, apperr.CodeInvalidToken)
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Eligibility.CheckedAt != "2020-01-01T00:00:00Z" || stored.Eligibility.ApplicationStatus != "old" {
			t.Fatalf("eligibility changed on error: %#v", stored.Eligibility)
		}
	})

	t.Run("missing token auth required", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{
			ID:       "u-notoken",
			Defaults: store.Defaults{Title: "T", Category: "Gaming", CategoryID: "g1"},
		})
		_, err := e.svc.PreviewStart(context.Background(), "u-notoken", StartRequest{})
		requireAppErr(t, err, apperr.CodeAuthRequired)
		if e.api.infoCalls != 0 || e.api.searchCalls != 0 {
			t.Fatalf("network called: info=%d search=%d", e.api.infoCalls, e.api.searchCalls)
		}
	})
}

func TestStartStream(t *testing.T) {
	t.Run("starts and persists live state before outcome", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:          "u-alice",
			Identity:    store.Identity{Username: "alice"},
			Eligibility: store.Eligibility{CanBeLive: new(false), ApplicationStatus: "old", CheckedAt: "2020-01-01T00:00:00Z"},
			Defaults:    store.Defaults{Title: "Def", Category: "Gaming", CategoryID: "g1", AudienceType: "0"},
		}, "tok-alice")
		e.api.searchFn = func(context.Context, string) ([]streamlabs.Category, error) {
			return []streamlabs.Category{{FullName: "Gaming", GameMaskID: "g1"}, {FullName: "Other", Synthetic: true}}, nil
		}
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return &streamlabs.Info{
				User:              streamlabs.User{Username: "alice"},
				CanBeLive:         new(true),
				ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
				Reason:            new(0),
			}, nil
		}
		e.api.startFn = func(_ context.Context, title, categoryID, audienceType string) (*streamlabs.StartResult, error) {
			return &streamlabs.StartResult{
				ID: "stream-1", RTMP: "rtmp://example/live", Key: "stream-key-secret", BroadcastID: "b1",
			}, nil
		}
		out, err := e.svc.StartStream(context.Background(), "u-alice", StartRequest{
			Title: "My Stream", Category: "Gaming", MatureSet: true, Mature: true,
		})
		if err != nil {
			t.Fatalf("StartStream: %v", err)
		}
		if out.AlreadyLive {
			t.Fatal("AlreadyLive = true, want false")
		}
		if out.Warnings == nil || len(out.Warnings) != 0 {
			t.Fatalf("Warnings = %#v, want non-nil empty", out.Warnings)
		}
		p := out.Plan
		if p.AccountID != "u-alice" || p.Username != "alice" || p.Title != "My Stream" ||
			p.CategoryName != "Gaming" || p.CategoryID != "g1" || p.AudienceType != "1" ||
			!p.Mature || p.ApplicationStatus != "approved" || p.AlreadyLive {
			t.Fatalf("plan = %#v", p)
		}
		live := out.Account.Live
		if live == nil {
			t.Fatal("outcome Account.Live = nil")
		}
		if live.StreamID != "stream-1" || live.RTMP != "rtmp://example/live" ||
			live.Key != "stream-key-secret" || live.Title != "My Stream" ||
			live.Category != "Gaming" || live.CategoryID != "g1" ||
			live.AudienceType != "1" || live.StartedAt != fixedNowString {
			t.Fatalf("live = %#v", live)
		}
		if e.api.infoCalls != 1 || e.api.searchCalls != 1 || e.api.startCalls != 1 || e.api.endCalls != 0 {
			t.Fatalf("calls info=%d search=%d start=%d end=%d",
				e.api.infoCalls, e.api.searchCalls, e.api.startCalls, e.api.endCalls)
		}
		wantStart := startArgs{title: "My Stream", categoryID: "g1", audienceType: "1"}
		if !reflect.DeepEqual(e.api.startArgs, []startArgs{wantStart}) {
			t.Fatalf("start args = %#v, want %#v", e.api.startArgs, wantStart)
		}
		if !reflect.DeepEqual(e.api.tokens, []string{"tok-alice"}) {
			t.Fatalf("API tokens = %v", e.api.tokens)
		}
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Live == nil || stored.Live.StreamID != "stream-1" ||
			stored.Live.Key != "stream-key-secret" || stored.Live.StartedAt != fixedNowString {
			t.Fatalf("stored Live = %#v", stored.Live)
		}
		el := stored.Eligibility
		if el.CanBeLive == nil || !*el.CanBeLive || el.ApplicationStatus != "approved" ||
			el.CheckedAt != fixedNowString {
			t.Fatalf("stored Eligibility = %#v", el)
		}
		if stored.Identity.Username != "alice" {
			t.Fatalf("stored username = %q", stored.Identity.Username)
		}
	})

	t.Run("already live returns without network or token", func(t *testing.T) {
		e := newTestEnv(t)
		live := &store.LiveState{
			StreamID: "stream-old", RTMP: "rtmp-old", Key: "key-old",
			Title: "Old Title", Category: "Old Cat", CategoryID: "old-id",
			AudienceType: "1", StartedAt: "2020-01-02T00:00:00Z",
		}
		e.saveAccount(store.Account{
			ID:          "u-alice",
			Identity:    store.Identity{Username: "alice"},
			Eligibility: store.Eligibility{ApplicationStatus: "approved"},
			Live:        live,
		})
		out, err := e.svc.StartStream(context.Background(), "u-alice", StartRequest{Title: "Ignored", Category: "X"})
		if err != nil {
			t.Fatalf("StartStream: %v", err)
		}
		if !out.AlreadyLive {
			t.Fatal("AlreadyLive = false, want true")
		}
		if out.Warnings == nil || len(out.Warnings) != 0 {
			t.Fatalf("Warnings = %#v, want non-nil empty", out.Warnings)
		}
		if out.Account.ID != "u-alice" || out.Account.Live == nil || out.Account.Live.StreamID != "stream-old" {
			t.Fatalf("outcome Account = %#v", out.Account)
		}
		p := out.Plan
		if p.AccountID != "u-alice" || p.Username != "alice" || p.Title != "Old Title" ||
			p.CategoryName != "Old Cat" || p.CategoryID != "old-id" || p.AudienceType != "1" ||
			!p.Mature || p.ApplicationStatus != "approved" || !p.AlreadyLive {
			t.Fatalf("plan = %#v", p)
		}
		if e.api.infoCalls != 0 || e.api.searchCalls != 0 || e.api.startCalls != 0 || e.api.endCalls != 0 {
			t.Fatalf("network called: info=%d search=%d start=%d end=%d",
				e.api.infoCalls, e.api.searchCalls, e.api.startCalls, e.api.endCalls)
		}
		if len(e.api.tokens) != 0 {
			t.Fatalf("API constructed with tokens %v, want none", e.api.tokens)
		}
	})

	t.Run("force restarts and replaces live", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:       "u-alice",
			Identity: store.Identity{Username: "alice"},
			Live: &store.LiveState{
				StreamID: "stream-old", RTMP: "rtmp-old", Key: "key-old",
				StartedAt: "2020-01-02T00:00:00Z",
			},
			Defaults: store.Defaults{Title: "Def", Category: "Gaming", CategoryID: "g1"},
		}, "tok-alice")
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return eligibleInfo("alice"), nil
		}
		e.api.startFn = func(context.Context, string, string, string) (*streamlabs.StartResult, error) {
			return &streamlabs.StartResult{ID: "stream-new", RTMP: "rtmp-new", Key: "key-new"}, nil
		}
		out, err := e.svc.StartStream(context.Background(), "u-alice", StartRequest{
			Title: "New Title", Category: "New Cat", CategoryID: "new-cat", Force: true,
		})
		if err != nil {
			t.Fatalf("StartStream: %v", err)
		}
		if out.AlreadyLive {
			t.Fatal("AlreadyLive = true, want false when force starts")
		}
		if !out.Plan.AlreadyLive {
			t.Fatal("Plan.AlreadyLive = false, want true when account had live state")
		}
		if out.Account.Live == nil || out.Account.Live.StreamID != "stream-new" || out.Account.Live.Key != "key-new" {
			t.Fatalf("outcome Live = %#v", out.Account.Live)
		}
		if e.api.startCalls != 1 {
			t.Fatalf("start calls = %d, want 1", e.api.startCalls)
		}
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Live == nil || stored.Live.StreamID != "stream-new" || stored.Live.Title != "New Title" {
			t.Fatalf("stored Live = %#v", stored.Live)
		}
	})

	t.Run("start error propagates and state unchanged", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:          "u-alice",
			Identity:    store.Identity{Username: "alice"},
			Eligibility: store.Eligibility{ApplicationStatus: "old", CheckedAt: "2020-01-01T00:00:00Z"},
			Defaults:    store.Defaults{Title: "T", Category: "Gaming", CategoryID: "g1"},
		}, "tok-alice")
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return eligibleInfo("alice"), nil
		}
		e.api.startFn = func(context.Context, string, string, string) (*streamlabs.StartResult, error) {
			return nil, apperr.New(apperr.CodeAlreadyLive, "user already live")
		}
		_, err := e.svc.StartStream(context.Background(), "u-alice", StartRequest{CategoryID: "g1", Category: "Gaming"})
		requireAppErr(t, err, apperr.CodeAlreadyLive)
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Live != nil {
			t.Fatalf("Live = %#v, want nil", stored.Live)
		}
		if stored.Eligibility.CheckedAt != "2020-01-01T00:00:00Z" {
			t.Fatalf("eligibility persisted despite start failure: %#v", stored.Eligibility)
		}
	})

	t.Run("eligibility denied never starts", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:       "u-alice",
			Defaults: store.Defaults{Title: "T", Category: "Gaming", CategoryID: "g1"},
		}, "tok-alice")
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return &streamlabs.Info{
				CanBeLive:         new(false),
				ApplicationStatus: streamlabs.ApplicationStatus{Status: "pending"},
			}, nil
		}
		_, err := e.svc.StartStream(context.Background(), "u-alice", StartRequest{CategoryID: "g1", Category: "Gaming"})
		requireAppErr(t, err, apperr.CodeEligibilityDenied)
		if e.api.startCalls != 0 {
			t.Fatalf("start calls = %d, want 0", e.api.startCalls)
		}
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Live != nil {
			t.Fatalf("Live = %#v, want nil", stored.Live)
		}
	})

	t.Run("save after start failure exposes safe recovery info only", func(t *testing.T) {
		e := newTestEnv(t)
		const (
			token     = "tok-secret-for-recovery-test"
			rtmpURL   = "rtmp://example/recover/secret-path"
			streamKey = "key-recovery-secret"
			streamID  = "stream-1"
			accountID = "u-alice"
		)
		e.saveAccountWithToken(store.Account{
			ID:       accountID,
			Defaults: store.Defaults{Title: "T", Category: "Gaming", CategoryID: "g1"},
		}, token)
		e.api.infoFn = func(context.Context) (*streamlabs.Info, error) {
			return eligibleInfo("alice"), nil
		}
		e.api.startFn = func(context.Context, string, string, string) (*streamlabs.StartResult, error) {
			if err := os.Remove(filepath.Join(e.st.Dir(), "accounts", accountID+".json")); err != nil {
				t.Fatalf("remove account for failure injection: %v", err)
			}
			return &streamlabs.StartResult{ID: streamID, RTMP: rtmpURL, Key: streamKey}, nil
		}
		out, err := e.svc.StartStream(context.Background(), accountID, StartRequest{CategoryID: "g1", Category: "Gaming"})
		if out != nil {
			t.Fatalf("outcome = %#v, want nil", out)
		}
		ae := requireAppErr(t, err, apperr.CodeInternal)
		if ae.Message == "" {
			t.Fatal("error message is empty")
		}
		if ae.Details["streamId"] != streamID {
			t.Fatalf("details.streamId = %v, want %q", ae.Details["streamId"], streamID)
		}
		if len(ae.Details) != 1 {
			t.Fatalf("details = %#v, want only streamId", ae.Details)
		}
		if !strings.Contains(ae.Hint, "stream status --show-key") {
			t.Fatalf("hint = %q, want stream status --show-key recovery hint", ae.Hint)
		}
		if !strings.Contains(strings.ToLower(ae.Hint), "live") {
			t.Fatalf("hint = %q, want live-state recovery context", ae.Hint)
		}
		if !strings.Contains(ae.Hint, accountID) {
			t.Fatalf("hint = %q, want account id %q", ae.Hint, accountID)
		}
		raw, err := json.Marshal(ae)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		for _, forbidden := range []string{token, rtmpURL, streamKey} {
			if strings.Contains(string(raw), forbidden) {
				t.Fatalf("serialized error leaked %q: %s", forbidden, raw)
			}
		}
	})

	t.Run("missing token auth required", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{
			ID:       "u-notoken",
			Defaults: store.Defaults{Title: "T", Category: "Gaming", CategoryID: "g1"},
		})
		_, err := e.svc.StartStream(context.Background(), "u-notoken", StartRequest{})
		requireAppErr(t, err, apperr.CodeAuthRequired)
		if e.api.infoCalls != 0 || e.api.startCalls != 0 {
			t.Fatalf("calls info=%d start=%d, want 0", e.api.infoCalls, e.api.startCalls)
		}
	})
}

func TestStopStream(t *testing.T) {
	t.Run("clears live state", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID: "u-alice",
			Live: &store.LiveState{
				StreamID: "stream-1", RTMP: "rtmp-1", Key: "key-1",
				Title: "T", Category: "Gaming", CategoryID: "g1",
				AudienceType: "0", StartedAt: "2020-01-02T00:00:00Z",
			},
			Defaults: store.Defaults{Title: "Keep"},
		}, "tok-stop")
		out, err := e.svc.StopStream(context.Background(), "u-alice", "")
		if err != nil {
			t.Fatalf("StopStream: %v", err)
		}
		if out.AccountID != "u-alice" || out.StreamID != "stream-1" ||
			!out.Changed || out.AlreadyStopped {
			t.Fatalf("outcome = %#v", out)
		}
		if !reflect.DeepEqual(e.api.endIDs, []string{"stream-1"}) {
			t.Fatalf("end IDs = %v", e.api.endIDs)
		}
		if !reflect.DeepEqual(e.api.tokens, []string{"tok-stop"}) {
			t.Fatalf("API tokens = %v", e.api.tokens)
		}
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Live != nil {
			t.Fatalf("stored Live = %#v, want nil", stored.Live)
		}
		if stored.Defaults.Title != "Keep" {
			t.Fatalf("Defaults = %#v, want preserved", stored.Defaults)
		}
	})

	t.Run("explicit different stream id does not clear live", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:   "u-alice",
			Live: &store.LiveState{StreamID: "stream-1", RTMP: "rtmp-1", StartedAt: "2020-01-02T00:00:00Z"},
		}, "tok-stop")
		out, err := e.svc.StopStream(context.Background(), "u-alice", "stream-2")
		if err != nil {
			t.Fatalf("StopStream: %v", err)
		}
		if out.StreamID != "stream-2" || !out.Changed || out.AlreadyStopped {
			t.Fatalf("outcome = %#v", out)
		}
		if !reflect.DeepEqual(e.api.endIDs, []string{"stream-2"}) {
			t.Fatalf("end IDs = %v", e.api.endIDs)
		}
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Live == nil || stored.Live.StreamID != "stream-1" {
			t.Fatalf("stored Live = %#v, want stream-1 preserved", stored.Live)
		}
	})

	t.Run("explicit id with no live state", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{ID: "u-alice"}, "tok-stop")
		out, err := e.svc.StopStream(context.Background(), "u-alice", "stream-9")
		if err != nil {
			t.Fatalf("StopStream: %v", err)
		}
		if out.StreamID != "stream-9" || !out.Changed || out.AlreadyStopped {
			t.Fatalf("outcome = %#v", out)
		}
		if !reflect.DeepEqual(e.api.endIDs, []string{"stream-9"}) {
			t.Fatalf("end IDs = %v", e.api.endIDs)
		}
	})

	t.Run("idempotent no live no stream id", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{ID: "u-alice"}, "tok-stop")
		out, err := e.svc.StopStream(context.Background(), "u-alice", "")
		if err != nil {
			t.Fatalf("StopStream: %v", err)
		}
		if out.AccountID != "u-alice" || out.StreamID != "" || out.Changed || !out.AlreadyStopped {
			t.Fatalf("outcome = %#v", out)
		}
		if e.api.endCalls != 0 {
			t.Fatalf("end calls = %d, want 0", e.api.endCalls)
		}
	})

	t.Run("no live and no token is idempotent", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-alice"})
		out, err := e.svc.StopStream(context.Background(), "u-alice", "")
		if err != nil {
			t.Fatalf("StopStream: %v", err)
		}
		if out.AccountID != "u-alice" || out.StreamID != "" || out.Changed || !out.AlreadyStopped {
			t.Fatalf("outcome = %#v", out)
		}
		if e.api.endCalls != 0 || len(e.api.tokens) != 0 {
			t.Fatalf("network called: end=%d tokens=%v", e.api.endCalls, e.api.tokens)
		}
	})

	t.Run("not found clears matching live state", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:   "u-alice",
			Live: &store.LiveState{StreamID: "stream-1", RTMP: "rtmp-1", Key: "key-1", StartedAt: "2020-01-02T00:00:00Z"},
		}, "tok-stop")
		e.api.endFn = func(context.Context, string) error {
			return apperr.New(apperr.CodeNotFound, "stream not found")
		}
		out, err := e.svc.StopStream(context.Background(), "u-alice", "")
		if err != nil {
			t.Fatalf("StopStream: %v", err)
		}
		if out.AccountID != "u-alice" || out.StreamID != "stream-1" ||
			!out.Changed || !out.AlreadyStopped {
			t.Fatalf("outcome = %#v", out)
		}
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Live != nil {
			t.Fatalf("stored Live = %#v, want nil", stored.Live)
		}
	})

	t.Run("not found with explicit non-matching id leaves live state", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:   "u-alice",
			Live: &store.LiveState{StreamID: "stream-1", RTMP: "rtmp-1", Key: "key-1", StartedAt: "2020-01-02T00:00:00Z"},
		}, "tok-stop")
		e.api.endFn = func(context.Context, string) error {
			return apperr.New(apperr.CodeNotFound, "stream not found")
		}
		out, err := e.svc.StopStream(context.Background(), "u-alice", "stream-2")
		if err != nil {
			t.Fatalf("StopStream: %v", err)
		}
		if out.AccountID != "u-alice" || out.StreamID != "stream-2" ||
			out.Changed || !out.AlreadyStopped {
			t.Fatalf("outcome = %#v", out)
		}
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Live == nil || stored.Live.StreamID != "stream-1" || stored.Live.Key != "key-1" {
			t.Fatalf("stored Live = %#v, want unchanged", stored.Live)
		}
	})

	t.Run("not found clearing failure returns error", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:   "u-alice",
			Live: &store.LiveState{StreamID: "stream-1", RTMP: "rtmp-1", Key: "key-1", StartedAt: "2020-01-02T00:00:00Z"},
		}, "tok-stop")
		e.api.endFn = func(context.Context, string) error {
			if err := os.Remove(filepath.Join(e.st.Dir(), "accounts", "u-alice.json")); err != nil {
				t.Fatalf("remove account for failure injection: %v", err)
			}
			return apperr.New(apperr.CodeNotFound, "stream not found")
		}
		out, err := e.svc.StopStream(context.Background(), "u-alice", "")
		if out != nil {
			t.Fatalf("outcome = %#v, want nil", out)
		}
		requireAppErr(t, err, apperr.CodeNotFound)
	})

	t.Run("error leaves live state untouched", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:   "u-alice",
			Live: &store.LiveState{StreamID: "stream-1", RTMP: "rtmp-1", Key: "key-1", StartedAt: "2020-01-02T00:00:00Z"},
		}, "tok-stop")
		e.api.endFn = func(context.Context, string) error {
			return apperr.New(apperr.CodeNetwork, "end failed")
		}
		out, err := e.svc.StopStream(context.Background(), "u-alice", "")
		if out != nil {
			t.Fatalf("outcome = %#v, want nil", out)
		}
		requireAppErr(t, err, apperr.CodeNetwork)
		stored, err := e.st.GetAccount("u-alice")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Live == nil || stored.Live.StreamID != "stream-1" || stored.Live.Key != "key-1" {
			t.Fatalf("stored Live = %#v, want unchanged", stored.Live)
		}
	})

	t.Run("missing token auth required", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{
			ID:   "u-alice",
			Live: &store.LiveState{StreamID: "stream-1", RTMP: "rtmp-1", StartedAt: "2020-01-02T00:00:00Z"},
		})
		_, err := e.svc.StopStream(context.Background(), "u-alice", "")
		requireAppErr(t, err, apperr.CodeAuthRequired)
		if e.api.endCalls != 0 {
			t.Fatalf("end calls = %d, want 0", e.api.endCalls)
		}
	})

	t.Run("unknown account not found", func(t *testing.T) {
		e := newTestEnv(t)
		_, err := e.svc.StopStream(context.Background(), "u-nope", "")
		requireAppErr(t, err, apperr.CodeNotFound)
	})
}

func TestStopAllStale(t *testing.T) {
	t.Run("stops all accounts with live state", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:   "u-a1",
			Live: &store.LiveState{StreamID: "s1", RTMP: "r1", StartedAt: "2020-01-02T00:00:00Z"},
		}, "tok-1")
		e.saveAccountWithToken(store.Account{ID: "u-a2"}, "tok-2")
		e.saveAccountWithToken(store.Account{
			ID:   "u-a3",
			Live: &store.LiveState{StreamID: "s3", RTMP: "r3", StartedAt: "2020-01-02T00:00:00Z"},
		}, "tok-3")
		outcomes, err := e.svc.StopAllStale(context.Background())
		if err != nil {
			t.Fatalf("StopAllStale: %v", err)
		}
		if outcomes == nil || len(outcomes) != 2 {
			t.Fatalf("outcomes = %#v, want 2", outcomes)
		}
		if outcomes[0].AccountID != "u-a1" || outcomes[0].StreamID != "s1" || !outcomes[0].Changed || outcomes[0].AlreadyStopped {
			t.Fatalf("outcomes[0] = %#v", outcomes[0])
		}
		if outcomes[1].AccountID != "u-a3" || outcomes[1].StreamID != "s3" || !outcomes[1].Changed || outcomes[1].AlreadyStopped {
			t.Fatalf("outcomes[1] = %#v", outcomes[1])
		}
		if !reflect.DeepEqual(e.api.endIDs, []string{"s1", "s3"}) {
			t.Fatalf("end IDs = %v", e.api.endIDs)
		}
		for _, id := range []string{"u-a1", "u-a3"} {
			stored, err := e.st.GetAccount(id)
			if err != nil {
				t.Fatalf("GetAccount(%s): %v", id, err)
			}
			if stored.Live != nil {
				t.Fatalf("%s Live = %#v, want nil", id, stored.Live)
			}
		}
	})

	t.Run("collects outcomes and returns first error", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:   "u-a1",
			Live: &store.LiveState{StreamID: "s1", RTMP: "r1", StartedAt: "2020-01-02T00:00:00Z"},
		}, "tok-1")
		e.saveAccountWithToken(store.Account{
			ID:   "u-a2",
			Live: &store.LiveState{StreamID: "s2", RTMP: "r2", StartedAt: "2020-01-02T00:00:00Z"},
		}, "tok-2")
		e.api.endFn = func(_ context.Context, streamID string) error {
			if streamID == "s1" {
				return apperr.New(apperr.CodeNetwork, "end s1 failed")
			}
			return nil
		}
		outcomes, err := e.svc.StopAllStale(context.Background())
		requireAppErr(t, err, apperr.CodeNetwork)
		if len(outcomes) != 1 || outcomes[0].AccountID != "u-a2" || outcomes[0].StreamID != "s2" || !outcomes[0].Changed {
			t.Fatalf("outcomes = %#v", outcomes)
		}
		if !reflect.DeepEqual(e.api.endIDs, []string{"s1", "s2"}) {
			t.Fatalf("end IDs = %v", e.api.endIDs)
		}
		a1, err := e.st.GetAccount("u-a1")
		if err != nil {
			t.Fatalf("GetAccount(u-a1): %v", err)
		}
		if a1.Live == nil || a1.Live.StreamID != "s1" {
			t.Fatalf("u-a1 Live = %#v, want preserved", a1.Live)
		}
		a2, err := e.st.GetAccount("u-a2")
		if err != nil {
			t.Fatalf("GetAccount(u-a2): %v", err)
		}
		if a2.Live != nil {
			t.Fatalf("u-a2 Live = %#v, want nil", a2.Live)
		}
	})

	t.Run("not found upstream counts as stopped and clears state", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:   "u-a1",
			Live: &store.LiveState{StreamID: "s1", RTMP: "r1", StartedAt: "2020-01-02T00:00:00Z"},
		}, "tok-1")
		e.api.endFn = func(context.Context, string) error {
			return apperr.New(apperr.CodeNotFound, "stream not found")
		}
		outcomes, err := e.svc.StopAllStale(context.Background())
		if err != nil {
			t.Fatalf("StopAllStale: %v", err)
		}
		if len(outcomes) != 1 || outcomes[0].AccountID != "u-a1" ||
			outcomes[0].StreamID != "s1" || !outcomes[0].Changed || !outcomes[0].AlreadyStopped {
			t.Fatalf("outcomes = %#v", outcomes)
		}
		stored, err := e.st.GetAccount("u-a1")
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if stored.Live != nil {
			t.Fatalf("stored Live = %#v, want nil", stored.Live)
		}
	})

	t.Run("no live accounts returns non-nil empty", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{ID: "u-a1"}, "tok-1")
		outcomes, err := e.svc.StopAllStale(context.Background())
		if err != nil {
			t.Fatalf("StopAllStale: %v", err)
		}
		if outcomes == nil || len(outcomes) != 0 {
			t.Fatalf("outcomes = %#v, want non-nil empty", outcomes)
		}
		if e.api.endCalls != 0 {
			t.Fatalf("end calls = %d, want 0", e.api.endCalls)
		}
	})
}

func TestImportLocal(t *testing.T) {
	t.Run("multiple tokens invalid collected use sets active", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-old", Label: "Old"})
		if err := e.st.SetActiveAccount("u-old"); err != nil {
			t.Fatalf("SetActiveAccount: %v", err)
		}
		e.svc.NewAPI = func(token string) API {
			return &fakeAPI{
				infoFn: func(context.Context) (*streamlabs.Info, error) {
					switch token {
					case "tok-a":
						return &streamlabs.Info{
							User:              streamlabs.User{Username: "alice"},
							CanBeLive:         new(true),
							ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
						}, nil
					case "tok-b":
						return &streamlabs.Info{
							User:              streamlabs.User{Username: "bob"},
							CanBeLive:         new(true),
							ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
						}, nil
					case "tok-bad":
						return nil, apperr.New(apperr.CodeInvalidToken, "invalid token")
					default:
						return nil, apperr.New(apperr.CodeInternal, "unexpected token")
					}
				},
			}
		}
		var gotPatterns []string
		e.svc.ScanTokens = func(patterns []string) ([]string, localtoken.Stats, error) {
			gotPatterns = append([]string(nil), patterns...)
			return []string{"tok-a", "tok-bad", "tok-b"}, localtoken.Stats{FilesScanned: 5}, nil
		}
		res, err := e.svc.ImportLocal(context.Background(), ImportOptions{
			Patterns: []string{"/tmp/leveldb/*.log"},
			Use:      true,
		})
		if err != nil {
			t.Fatalf("ImportLocal: %v", err)
		}
		if !reflect.DeepEqual(gotPatterns, []string{"/tmp/leveldb/*.log"}) {
			t.Fatalf("patterns = %v", gotPatterns)
		}
		if res.FilesScanned != 5 || res.Candidates != 3 {
			t.Fatalf("FilesScanned=%d Candidates=%d", res.FilesScanned, res.Candidates)
		}
		if len(res.Added) != 2 {
			t.Fatalf("Added = %#v, want 2", res.Added)
		}
		if res.Added[0].Account.ID != "u-alice" || res.Added[0].Account.Identity.Source != "desktop_scan" ||
			res.Added[1].Account.ID != "u-bob" || res.Added[1].Account.Identity.Source != "desktop_scan" {
			t.Fatalf("Added = %#v", res.Added)
		}
		if res.Invalid == nil || len(res.Invalid) != 1 {
			t.Fatalf("Invalid = %#v, want 1", res.Invalid)
		}
		if res.Invalid[0].Code != apperr.CodeInvalidToken || res.Invalid[0].Message != "invalid token" {
			t.Fatalf("Invalid[0] = %#v", res.Invalid[0])
		}
		active, err := e.st.ActiveAccount()
		if err != nil || active != "u-alice" {
			t.Fatalf("active = %q, err %v; want u-alice", active, err)
		}
		accounts, err := e.st.ListAccounts()
		if err != nil {
			t.Fatalf("ListAccounts: %v", err)
		}
		if len(accounts) != 3 {
			t.Fatalf("accounts = %d, want 3", len(accounts))
		}
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		for _, tok := range []string{"tok-a", "tok-b", "tok-bad"} {
			if strings.Contains(string(raw), tok) {
				t.Fatalf("ImportResult JSON leaked token %q: %s", tok, raw)
			}
		}
	})

	t.Run("non-apperr failure becomes internal", func(t *testing.T) {
		e := newTestEnv(t)
		e.svc.NewAPI = func(string) API {
			return &fakeAPI{
				infoFn: func(context.Context) (*streamlabs.Info, error) {
					return nil, errors.New("boom")
				},
			}
		}
		e.svc.ScanTokens = func([]string) ([]string, localtoken.Stats, error) {
			return []string{"tok-boom"}, localtoken.Stats{FilesScanned: 1}, nil
		}
		res, err := e.svc.ImportLocal(context.Background(), ImportOptions{Patterns: []string{"p"}})
		if err != nil {
			t.Fatalf("ImportLocal: %v", err)
		}
		if res.Invalid == nil || len(res.Invalid) != 1 {
			t.Fatalf("Invalid = %#v, want 1", res.Invalid)
		}
		if res.Invalid[0].Code != apperr.CodeInternal || res.Invalid[0].Message != "boom" {
			t.Fatalf("Invalid[0] = %#v", res.Invalid[0])
		}
		if res.Added == nil || len(res.Added) != 0 {
			t.Fatalf("Added = %#v, want non-nil empty", res.Added)
		}
	})

	t.Run("scan error propagates", func(t *testing.T) {
		e := newTestEnv(t)
		e.svc.ScanTokens = func([]string) ([]string, localtoken.Stats, error) {
			return nil, localtoken.Stats{}, apperr.New(apperr.CodeUsage, "bad pattern")
		}
		res, err := e.svc.ImportLocal(context.Background(), ImportOptions{Patterns: []string{"["}})
		if res != nil {
			t.Fatalf("result = %#v, want nil", res)
		}
		requireAppErr(t, err, apperr.CodeUsage)

		e.svc.ScanTokens = func([]string) ([]string, localtoken.Stats, error) {
			return nil, localtoken.Stats{}, errors.New("scan boom")
		}
		_, err = e.svc.ImportLocal(context.Background(), ImportOptions{Patterns: []string{"p"}})
		requireAppErr(t, err, apperr.CodeInternal)
	})

	t.Run("no tokens leaves active unchanged", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-old"})
		if err := e.st.SetActiveAccount("u-old"); err != nil {
			t.Fatalf("SetActiveAccount: %v", err)
		}
		e.svc.ScanTokens = func([]string) ([]string, localtoken.Stats, error) {
			return []string{}, localtoken.Stats{FilesScanned: 0}, nil
		}
		res, err := e.svc.ImportLocal(context.Background(), ImportOptions{Patterns: []string{"p"}, Use: true})
		if err != nil {
			t.Fatalf("ImportLocal: %v", err)
		}
		if res.FilesScanned != 0 || res.Candidates != 0 {
			t.Fatalf("result = %#v", res)
		}
		if res.Added == nil || len(res.Added) != 0 {
			t.Fatalf("Added = %#v, want non-nil empty", res.Added)
		}
		if res.Invalid == nil || len(res.Invalid) != 0 {
			t.Fatalf("Invalid = %#v, want non-nil empty", res.Invalid)
		}
		active, err := e.st.ActiveAccount()
		if err != nil || active != "u-old" {
			t.Fatalf("active = %q, err %v; want u-old", active, err)
		}
	})

	t.Run("use false does not change active", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccount(store.Account{ID: "u-old"})
		if err := e.st.SetActiveAccount("u-old"); err != nil {
			t.Fatalf("SetActiveAccount: %v", err)
		}
		e.svc.NewAPI = func(string) API {
			return &fakeAPI{
				infoFn: func(context.Context) (*streamlabs.Info, error) {
					return eligibleInfo("carol"), nil
				},
			}
		}
		e.svc.ScanTokens = func([]string) ([]string, localtoken.Stats, error) {
			return []string{"tok-c"}, localtoken.Stats{FilesScanned: 1}, nil
		}
		res, err := e.svc.ImportLocal(context.Background(), ImportOptions{Patterns: []string{"p"}, Use: false})
		if err != nil {
			t.Fatalf("ImportLocal: %v", err)
		}
		if len(res.Added) != 1 || res.Added[0].Account.ID != "u-carol" {
			t.Fatalf("Added = %#v", res.Added)
		}
		active, err := e.st.ActiveAccount()
		if err != nil || active != "u-old" {
			t.Fatalf("active = %q, err %v; want u-old", active, err)
		}
	})

	t.Run("default patterns used when patterns empty", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
		e := newTestEnv(t)
		var gotPatterns []string
		e.svc.ScanTokens = func(patterns []string) ([]string, localtoken.Stats, error) {
			gotPatterns = append([]string(nil), patterns...)
			return []string{}, localtoken.Stats{}, nil
		}
		_, err := e.svc.ImportLocal(context.Background(), ImportOptions{})
		if err != nil {
			t.Fatalf("ImportLocal: %v", err)
		}
		if len(gotPatterns) != 2 {
			t.Fatalf("patterns = %v, want 2 default patterns", gotPatterns)
		}
		if !strings.HasSuffix(gotPatterns[0], "*.log") || !strings.HasSuffix(gotPatterns[1], "*.ldb") {
			t.Fatalf("patterns = %v", gotPatterns)
		}
	})
}

func TestDeleteAccount(t *testing.T) {
	t.Run("live stream guard unless force", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{
			ID:   "u-alice",
			Live: &store.LiveState{StreamID: "s1", RTMP: "r1", StartedAt: "2020-01-02T00:00:00Z"},
		}, "tok-delete")
		if err := e.st.SetActiveAccount("u-alice"); err != nil {
			t.Fatalf("SetActiveAccount: %v", err)
		}
		err := e.svc.DeleteAccount("u-alice", false)
		ae := requireAppErr(t, err, apperr.CodeStateConflict)
		if ae.Hint != "stop the stream first or pass --force" {
			t.Fatalf("hint = %q", ae.Hint)
		}
		if _, err := e.st.GetAccount("u-alice"); err != nil {
			t.Fatalf("account should still exist: %v", err)
		}
		if tok, err := e.st.Token("u-alice"); err != nil || tok != "tok-delete" {
			t.Fatalf("token = %q, err %v; want preserved", tok, err)
		}

		if err := e.svc.DeleteAccount("u-alice", true); err != nil {
			t.Fatalf("DeleteAccount(force): %v", err)
		}
		_, err = e.st.GetAccount("u-alice")
		requireAppErr(t, err, apperr.CodeNotFound)
		_, err = e.st.Token("u-alice")
		requireAppErr(t, err, apperr.CodeAuthRequired)
		active, err := e.st.ActiveAccount()
		if err != nil || active != "" {
			t.Fatalf("active = %q, err %v; want empty", active, err)
		}
	})

	t.Run("no live deletes without force", func(t *testing.T) {
		e := newTestEnv(t)
		e.saveAccountWithToken(store.Account{ID: "u-bob"}, "tok-bob")
		if err := e.svc.DeleteAccount("u-bob", false); err != nil {
			t.Fatalf("DeleteAccount: %v", err)
		}
		_, err := e.st.GetAccount("u-bob")
		requireAppErr(t, err, apperr.CodeNotFound)
		_, err = e.st.Token("u-bob")
		requireAppErr(t, err, apperr.CodeAuthRequired)
	})

	t.Run("unknown account not found", func(t *testing.T) {
		e := newTestEnv(t)
		err := e.svc.DeleteAccount("u-nope", true)
		requireAppErr(t, err, apperr.CodeNotFound)
	})
}
