package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/streamlabs"
)

func seedDefaults(t *testing.T, e *testEnv, id, title, category, categoryID string) {
	t.Helper()
	if _, err := e.st.UpdateAccount(id, func(a *store.Account) error {
		a.Defaults.Title = title
		a.Defaults.Category = category
		a.Defaults.CategoryID = categoryID
		a.Defaults.AudienceType = "0"
		return nil
	}); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
}

func TestCategoriesSearchAndLimit(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	e.b.search = []streamlabs.Category{
		{FullName: "Minecraft", GameMaskID: "123"},
		{FullName: "Fortnite", GameMaskID: "456"},
		{FullName: "Other", GameMaskID: "", Synthetic: true},
	}
	code, env, _ := e.jsonRun("categories", "search", "Mine", "--json")
	if code != 0 || env.Command != "categories.search" {
		t.Fatalf("code=%d cmd=%q err=%+v", code, env.Command, env.Error)
	}
	if len(e.b.searchCalls) != 1 || e.b.searchCalls[0] != "Mine" {
		t.Fatalf("searchCalls=%v", e.b.searchCalls)
	}
	var data struct {
		Query      string `json:"query"`
		Categories []struct {
			FullName   string `json:"fullName"`
			GameMaskID string `json:"gameMaskId"`
			Synthetic  bool   `json:"synthetic"`
		} `json:"categories"`
	}
	decodeData(t, env, &data)
	if data.Query != "Mine" || len(data.Categories) != 3 {
		t.Fatalf("data=%+v", data)
	}
	if data.Categories[0].FullName != "Minecraft" || data.Categories[0].GameMaskID != "123" || data.Categories[0].Synthetic {
		t.Fatalf("first=%+v", data.Categories[0])
	}
	if data.Categories[2].FullName != "Other" || !data.Categories[2].Synthetic {
		t.Fatalf("other=%+v", data.Categories[2])
	}

	code, env, _ = e.jsonRun("categories", "search", "Mine", "--limit", "1", "--json")
	if code != 0 {
		t.Fatalf("limit code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &data)
	if len(data.Categories) != 1 {
		t.Fatalf("limit data=%+v", data)
	}

	code, env, _ = e.jsonRun("categories", "search", "--json")
	if code != 2 || env.Error == nil || env.Error.Code != apperr.CodeUsage {
		t.Fatalf("no query code=%d err=%+v", code, env.Error)
	}

	// no account -> auth_required before search
	e2 := newTestEnv(t)
	code, env, _ = e2.jsonRun("categories", "search", "Mine", "--json")
	if code != 3 || env.Error == nil || env.Error.Code != apperr.CodeAuthRequired {
		t.Fatalf("no account code=%d err=%+v", code, env.Error)
	}

	code, out, _ := e.textRun("categories", "search", "Mine")
	if code != 0 || !strings.Contains(out, "Minecraft") || !strings.Contains(out, "Other") {
		t.Fatalf("text code=%d out=%q", code, out)
	}
}

func TestCategoriesResolve(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	e.b.search = []streamlabs.Category{
		{FullName: "Minecraft", GameMaskID: "123"},
		{FullName: "Grand Theft Auto V", GameMaskID: "789"},
	}
	code, env, _ := e.jsonRun("categories", "resolve", "Minecraft", "--json")
	if code != 0 || env.Command != "categories.resolve" {
		t.Fatalf("code=%d cmd=%q err=%+v", code, env.Command, env.Error)
	}
	var cat struct {
		FullName   string `json:"fullName"`
		GameMaskID string `json:"gameMaskId"`
		Synthetic  bool   `json:"synthetic"`
	}
	decodeData(t, env, &cat)
	if cat.FullName != "Minecraft" || cat.GameMaskID != "123" {
		t.Fatalf("cat=%+v", cat)
	}

	code, env, _ = e.jsonRun("categories", "resolve", "Grand", "Theft", "Auto", "V", "--json")
	if code != 0 {
		t.Fatalf("multi arg code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &cat)
	if cat.FullName != "Grand Theft Auto V" || cat.GameMaskID != "789" {
		t.Fatalf("cat=%+v", cat)
	}

	code, env, _ = e.jsonRun("categories", "resolve", "Nope", "--json")
	if code != 7 || env.Error == nil || env.Error.Code != apperr.CodeNotFound {
		t.Fatalf("notfound code=%d err=%+v", code, env.Error)
	}
	raw, _ := json.Marshal(env.Error.Details)
	if !strings.Contains(string(raw), "Minecraft") {
		t.Fatalf("suggestions missing from details: %s", raw)
	}

	// --limit truncates suggestions on resolve errors.
	e.b.search = []streamlabs.Category{
		{FullName: "Game One", GameMaskID: "1"},
		{FullName: "Game Two", GameMaskID: "2"},
		{FullName: "Game Three", GameMaskID: "3"},
	}
	code, env, _ = e.jsonRun("categories", "resolve", "Missing", "--limit", "1", "--json")
	if code != 7 || env.Error == nil {
		t.Fatalf("limit resolve code=%d err=%+v", code, env.Error)
	}
	var suggestions []string
	if v, ok := env.Error.Details["suggestions"]; ok {
		raw, _ := json.Marshal(v)
		_ = json.Unmarshal(raw, &suggestions)
	}
	if len(suggestions) != 1 || suggestions[0] != "Game One" {
		t.Fatalf("limit suggestions=%v", suggestions)
	}
}

func TestStreamStatus(t *testing.T) {
	e := newTestEnv(t)
	e.seedLive("tt-1", "alice", "s1", "STREAM-KEY-SECRET")

	code, env, raw := e.jsonRun("stream", "status", "--json")
	if code != 0 || env.Command != "stream.status" {
		t.Fatalf("code=%d cmd=%q err=%+v", code, env.Command, env.Error)
	}
	if strings.Contains(raw, "STREAM-KEY-SECRET") || strings.Contains(e.stderr.String(), "STREAM-KEY-SECRET") {
		t.Fatalf("key leaked without --show-key: %s", raw)
	}
	var data struct {
		AccountID         string `json:"accountId"`
		Username          string `json:"username"`
		Live              bool   `json:"live"`
		CanBeLive         *bool  `json:"canBeLive"`
		ApplicationStatus string `json:"applicationStatus"`
		Stream            *struct {
			StreamID     string `json:"streamId"`
			RTMPURL      string `json:"rtmpUrl"`
			Title        string `json:"title"`
			Category     string `json:"category"`
			CategoryID   string `json:"categoryId"`
			AudienceType string `json:"audienceType"`
			StartedAt    string `json:"startedAt"`
			StreamKey    string `json:"streamKey"`
		} `json:"stream"`
	}
	decodeData(t, env, &data)
	if data.AccountID != "tt-1" || data.Username != "alice" || !data.Live || data.Stream == nil {
		t.Fatalf("data=%+v", data)
	}
	if data.Stream.StreamID != "s1" || data.Stream.RTMPURL != "rtmp://live.example/app" ||
		data.Stream.Title != "Live Title" || data.Stream.StreamKey != "" {
		t.Fatalf("stream=%+v", data.Stream)
	}
	if data.CanBeLive == nil || !*data.CanBeLive {
		t.Fatalf("canBeLive=%v", data.CanBeLive)
	}

	code, env, raw = e.jsonRun("stream", "status", "--show-key", "--json")
	if code != 0 {
		t.Fatalf("show-key code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &data)
	if data.Stream == nil || data.Stream.StreamKey != "STREAM-KEY-SECRET" {
		t.Fatalf("show-key stream=%+v", data.Stream)
	}
	if !strings.Contains(raw, "STREAM-KEY-SECRET") {
		t.Fatalf("show-key missing key")
	}

	code, out, _ := e.textRun("stream", "status")
	if code != 0 || strings.Contains(out, "STREAM-KEY-SECRET") || !strings.Contains(out, "s1") {
		t.Fatalf("text code=%d out=%q", code, out)
	}
	code, out, _ = e.textRun("stream", "status", "--show-key")
	if code != 0 || !strings.Contains(out, "STREAM-KEY-SECRET") {
		t.Fatalf("text show-key code=%d out=%q", code, out)
	}

	// not live -> stream null
	e2 := newTestEnv(t)
	e2.seedAccount("tt-1", "alice", new(true))
	code, env, raw = e2.jsonRun("stream", "status", "--json")
	if code != 0 {
		t.Fatalf("not live code=%d err=%+v", code, env.Error)
	}
	if !strings.Contains(raw, `"stream":null`) {
		t.Fatalf("expected stream null: %s", raw)
	}
}

func TestStreamStartRequiresConfirmation(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	seedDefaults(t, e, "tt-1", "My Title", "Minecraft", "123")

	code, env, _ := e.jsonRun("stream", "start", "--json")
	if code != 8 || env.Error == nil || env.Error.Code != apperr.CodeConfirmation {
		t.Fatalf("code=%d err=%+v", code, env.Error)
	}
	detailsRaw, _ := json.Marshal(env.Error.Details)
	for _, want := range []string{"tt-1", "My Title", "123", "Minecraft"} {
		if !strings.Contains(string(detailsRaw), want) {
			t.Fatalf("details %s missing %q", detailsRaw, want)
		}
	}
	if e.b.startCount() != 0 {
		t.Fatalf("Start called %d times without --yes", e.b.startCount())
	}
	// preview did call Info
	if e.b.infoCalls == 0 {
		t.Fatalf("expected preview Info call")
	}
}

func TestStreamStartDryRun(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	seedDefaults(t, e, "tt-1", "My Title", "Minecraft", "123")

	code, env, _ := e.jsonRun("stream", "start", "--dry-run", "--mature", "--json")
	if code != 0 || env.Command != "stream.start" {
		t.Fatalf("code=%d cmd=%q err=%+v", code, env.Command, env.Error)
	}
	var data struct {
		DryRun       bool   `json:"dryRun"`
		AccountID    string `json:"accountId"`
		Username     string `json:"username"`
		Title        string `json:"title"`
		AudienceType string `json:"audienceType"`
		Mature       bool   `json:"mature"`
		AlreadyLive  bool   `json:"alreadyLive"`
		Endpoint     string `json:"endpoint"`
		Category     struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"category"`
	}
	decodeData(t, env, &data)
	if !data.DryRun || data.AccountID != "tt-1" || data.Username != "alice" || data.Title != "My Title" ||
		data.Category.ID != "123" || data.Category.Name != "Minecraft" ||
		data.AudienceType != "1" || !data.Mature || data.AlreadyLive ||
		data.Endpoint != "/api/v5/slobs/tiktok/stream/start" {
		t.Fatalf("data=%+v", data)
	}
	if e.b.startCount() != 0 {
		t.Fatalf("dry-run called Start")
	}

	// title/category overrides
	e.b.search = []streamlabs.Category{{FullName: "Fortnite", GameMaskID: "999"}}
	code, env, _ = e.jsonRun("stream", "start", "--dry-run", "--title", "New Title", "--category", "Fortnite", "--json")
	if code != 0 {
		t.Fatalf("override code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &data)
	if data.Title != "New Title" || data.Category.ID != "999" || data.Category.Name != "Fortnite" || data.Mature {
		t.Fatalf("override data=%+v", data)
	}
	if len(e.b.searchCalls) != 1 || e.b.searchCalls[0] != "Fortnite" {
		t.Fatalf("searchCalls=%v", e.b.searchCalls)
	}

	// dry-run works without --yes even when TTY false; already live reported
	e.seedLive("tt-2", "bob", "s2", "key2")
	seedDefaults(t, e, "tt-2", "Live", "Minecraft", "123")
	code, env, _ = e.jsonRun("stream", "start", "--dry-run", "--account", "tt-2", "--json")
	if code != 0 {
		t.Fatalf("live dry-run code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &data)
	if !data.AlreadyLive {
		t.Fatalf("expected alreadyLive true: %+v", data)
	}
}

func TestStreamStartWithYesAndIdempotency(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	seedDefaults(t, e, "tt-1", "My Title", "Minecraft", "123")
	e.b.setStartResult(&streamlabs.StartResult{ID: "s1", RTMP: "rtmp://live.example/app", Key: "live-key-123"}, nil)

	code, env, raw := e.jsonRun("stream", "start", "--yes", "--json")
	if code != 0 || env.Command != "stream.start" {
		t.Fatalf("code=%d cmd=%q err=%+v", code, env.Command, env.Error)
	}
	var data struct {
		AccountID     string `json:"accountId"`
		Username      string `json:"username"`
		Live          bool   `json:"live"`
		AlreadyLive   bool   `json:"alreadyLive"`
		StreamID      string `json:"streamId"`
		RTMPURL       string `json:"rtmpUrl"`
		StreamKey     string `json:"streamKey"`
		StreamKeyFile string `json:"streamKeyFile"`
		Title         string `json:"title"`
		AudienceType  string `json:"audienceType"`
		Mature        bool   `json:"mature"`
		StartedAt     string `json:"startedAt"`
		Category      struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"category"`
	}
	decodeData(t, env, &data)
	if !data.Live || data.AlreadyLive || data.AccountID != "tt-1" || data.Username != "alice" ||
		data.StreamID != "s1" || data.RTMPURL != "rtmp://live.example/app" || data.StreamKey != "live-key-123" ||
		data.Title != "My Title" || data.Category.ID != "123" || data.Category.Name != "Minecraft" ||
		data.AudienceType != "0" || data.Mature || data.StartedAt == "" || data.StreamKeyFile != "" {
		t.Fatalf("data=%+v", data)
	}
	if !strings.Contains(raw, "live-key-123") {
		t.Fatalf("expected key in start output")
	}
	acct := e.account(t, "tt-1")
	if acct.Live == nil || acct.Live.StreamID != "s1" || acct.Live.Key != "live-key-123" {
		t.Fatalf("persisted live=%+v", acct.Live)
	}
	if e.b.startCount() != 1 {
		t.Fatalf("start count=%d", e.b.startCount())
	}

	// second start without --force returns alreadyLive without calling Start
	code, env, _ = e.jsonRun("stream", "start", "--yes", "--json")
	if code != 0 {
		t.Fatalf("second code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &data)
	if !data.AlreadyLive || data.StreamID != "s1" || data.StreamKey != "live-key-123" {
		t.Fatalf("second data=%+v", data)
	}
	if e.b.startCount() != 1 {
		t.Fatalf("idempotent start called API: %d", e.b.startCount())
	}

	// --force calls Start again
	e.b.setStartResult(&streamlabs.StartResult{ID: "s2", RTMP: "rtmp://live.example/app2", Key: "live-key-456"}, nil)
	code, env, _ = e.jsonRun("stream", "start", "--yes", "--force", "--json")
	if code != 0 {
		t.Fatalf("force code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &data)
	if data.AlreadyLive || data.StreamID != "s2" || data.StreamKey != "live-key-456" {
		t.Fatalf("force data=%+v", data)
	}
	if e.b.startCount() != 2 {
		t.Fatalf("force start count=%d", e.b.startCount())
	}
}

func TestStreamStartKeyFileAndRedact(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	seedDefaults(t, e, "tt-1", "My Title", "Minecraft", "123")
	e.b.setStartResult(&streamlabs.StartResult{ID: "s1", RTMP: "rtmp://live.example/app", Key: "live-key-123"}, nil)

	keyPath := filepath.Join(t.TempDir(), "key.txt")
	code, env, raw := e.jsonRun("stream", "start", "--yes", "--key-file", keyPath, "--json")
	if code != 0 {
		t.Fatalf("key-file code=%d err=%+v", code, env.Error)
	}
	if strings.Contains(raw, "live-key-123") {
		t.Fatalf("key leaked into stdout with --key-file")
	}
	var data struct {
		StreamKey     string `json:"streamKey"`
		StreamKeyFile string `json:"streamKeyFile"`
		StreamID      string `json:"streamId"`
	}
	decodeData(t, env, &data)
	if data.StreamKey != "" || data.StreamKeyFile != keyPath || data.StreamID != "s1" {
		t.Fatalf("data=%+v", data)
	}
	b, err := os.ReadFile(keyPath)
	if err != nil || string(b) != "live-key-123" {
		t.Fatalf("key file content=%q err=%v", b, err)
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		t.Logf("skipping POSIX key file permission check on Windows (mode=%o)", info.Mode().Perm())
	} else if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("key file perm=%o want 600", perm)
	}

	// force fresh start and redact
	e.b.setStartResult(&streamlabs.StartResult{ID: "s2", RTMP: "rtmp://live.example/app2", Key: "redact-key-456"}, nil)
	code, env, raw = e.jsonRun("stream", "start", "--yes", "--force", "--redact", "--json")
	if code != 0 {
		t.Fatalf("redact code=%d err=%+v", code, env.Error)
	}
	if strings.Contains(raw, "redact-key-456") {
		t.Fatalf("key leaked with --redact")
	}
	data.StreamKey = ""
	data.StreamKeyFile = ""
	decodeData(t, env, &data)
	if data.StreamKey != "" || data.StreamKeyFile != "" || data.StreamID != "s2" {
		t.Fatalf("redact data=%+v", data)
	}

	// text mode redact does not print key
	e.b.setStartResult(&streamlabs.StartResult{ID: "s3", RTMP: "rtmp://live.example/app3", Key: "text-redact-999"}, nil)
	code, out, errOut := e.textRun("stream", "start", "--yes", "--force", "--redact")
	if code != 0 {
		t.Fatalf("text redact code=%d stderr=%q", code, errOut)
	}
	if strings.Contains(out, "text-redact-999") || strings.Contains(errOut, "text-redact-999") {
		t.Fatalf("text output leaked key: out=%q err=%q", out, errOut)
	}
	if !strings.Contains(out, "rtmp://live.example/app3") {
		t.Fatalf("text redact output missing rtmp: %q", out)
	}
}

func TestStreamStartTextAndQuiet(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	seedDefaults(t, e, "tt-1", "My Title", "Minecraft", "123")
	e.b.setStartResult(&streamlabs.StartResult{ID: "s1", RTMP: "rtmp://live.example/app", Key: "live-key-123"}, nil)

	code, out, errOut := e.textRun("stream", "start", "--yes")
	if code != 0 {
		t.Fatalf("text code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "rtmp://live.example/app") || !strings.Contains(out, "live-key-123") {
		t.Fatalf("text output missing rtmp/key: %q", out)
	}

	// Fresh environment for quiet (so start actually happens)
	e2 := newTestEnv(t)
	e2.seedAccount("tt-1", "alice", new(true))
	seedDefaults(t, e2, "tt-1", "My Title", "Minecraft", "123")
	e2.b.setStartResult(&streamlabs.StartResult{ID: "s1", RTMP: "rtmp://live.example/app", Key: "quiet-key-789"}, nil)
	code, out, errOut = e2.textRun("stream", "start", "--yes", "--quiet")
	if code != 0 {
		t.Fatalf("quiet code=%d stderr=%q", code, errOut)
	}
	if strings.TrimSpace(out) != "quiet-key-789" {
		t.Fatalf("quiet stdout=%q want key only", out)
	}

	// quiet with key-file prints the file path
	keyPath := filepath.Join(t.TempDir(), "k.txt")
	e3 := newTestEnv(t)
	e3.seedAccount("tt-1", "alice", new(true))
	seedDefaults(t, e3, "tt-1", "My Title", "Minecraft", "123")
	e3.b.setStartResult(&streamlabs.StartResult{ID: "s1", RTMP: "rtmp://live.example/app", Key: "file-key-111"}, nil)
	code, out, errOut = e3.textRun("stream", "start", "--yes", "--quiet", "--key-file", keyPath)
	if code != 0 {
		t.Fatalf("quiet key-file code=%d stderr=%q", code, errOut)
	}
	if strings.TrimSpace(out) != keyPath {
		t.Fatalf("quiet key-file stdout=%q", out)
	}
}

func TestStreamStartTTYPromptDeclineAndConfirm(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	seedDefaults(t, e, "tt-1", "My Title", "Minecraft", "123")
	e.deps.IsTTY = true
	e.deps.Stdin = strings.NewReader("n\n")
	code, env, _ := e.jsonRun("stream", "start", "--json")
	if code != 8 || env.Error == nil || env.Error.Code != apperr.CodeConfirmation {
		t.Fatalf("decline code=%d err=%+v", code, env.Error)
	}
	if !strings.Contains(e.stderr.String(), "Start live?") {
		t.Fatalf("missing prompt on stderr: %q", e.stderr.String())
	}
	if e.b.startCount() != 0 {
		t.Fatalf("Start called after decline")
	}

	e2 := newTestEnv(t)
	e2.seedAccount("tt-1", "alice", new(true))
	seedDefaults(t, e2, "tt-1", "My Title", "Minecraft", "123")
	e2.deps.IsTTY = true
	e2.deps.Stdin = strings.NewReader("yes\n")
	e2.b.setStartResult(&streamlabs.StartResult{ID: "s1", RTMP: "rtmp://live.example/app", Key: "key"}, nil)
	code, env, _ = e2.jsonRun("stream", "start", "--json")
	if code != 0 {
		t.Fatalf("confirm code=%d err=%+v", code, env.Error)
	}
	if e2.b.startCount() != 1 {
		t.Fatalf("start count=%d", e2.b.startCount())
	}
}

func TestStreamStartEligibilityDenied(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(false))
	seedDefaults(t, e, "tt-1", "My Title", "Minecraft", "123")
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		return &streamlabs.Info{
			User:              streamlabs.User{Username: "alice"},
			ApplicationStatus: streamlabs.ApplicationStatus{Status: "rejected"},
			CanBeLive:         new(false),
		}, nil
	})
	code, env, _ := e.jsonRun("stream", "start", "--yes", "--json")
	if code != 4 || env.Error == nil || env.Error.Code != apperr.CodeEligibilityDenied {
		t.Fatalf("code=%d err=%+v", code, env.Error)
	}
	if e.b.startCount() != 0 {
		t.Fatalf("Start called despite ineligibility")
	}
}

func TestStreamStop(t *testing.T) {
	e := newTestEnv(t)
	e.seedLive("tt-1", "alice", "s1", "key")

	code, env, _ := e.jsonRun("stream", "stop", "--json")
	if code != 0 || env.Command != "stream.stop" {
		t.Fatalf("code=%d cmd=%q err=%+v", code, env.Command, env.Error)
	}
	var data struct {
		AccountID      string `json:"accountId"`
		StreamID       string `json:"streamId"`
		Changed        bool   `json:"changed"`
		AlreadyStopped bool   `json:"alreadyStopped"`
	}
	decodeData(t, env, &data)
	if data.AccountID != "tt-1" || data.StreamID != "s1" || !data.Changed || data.AlreadyStopped {
		t.Fatalf("data=%+v", data)
	}
	if e.b.endCount() != 1 || e.b.endCalls[0] != "s1" {
		t.Fatalf("endCalls=%v", e.b.endCalls)
	}
	if acct := e.account(t, "tt-1"); acct.Live != nil {
		t.Fatalf("live state not cleared: %+v", acct.Live)
	}

	// second stop is an idempotent no-op with no API call and no --yes
	code, env, _ = e.jsonRun("stream", "stop", "--json")
	if code != 0 {
		t.Fatalf("idempotent code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &data)
	if data.Changed || !data.AlreadyStopped || data.StreamID != "" {
		t.Fatalf("idempotent data=%+v", data)
	}
	if e.b.endCount() != 1 {
		t.Fatalf("idempotent stop called API")
	}

	code, out, _ := e.textRun("stream", "stop")
	if code != 0 {
		t.Fatalf("text stop code=%d", code)
	}
	if !strings.Contains(out, "already stopped") {
		t.Fatalf("text stop out=%q", out)
	}
}

func TestStreamStopExplicitIDAndErrors(t *testing.T) {
	e := newTestEnv(t)
	e.seedLive("tt-1", "alice", "s1", "key")
	code, env, _ := e.jsonRun("stream", "stop", "--id", "other", "--json")
	if code != 0 {
		t.Fatalf("explicit id code=%d err=%+v", code, env.Error)
	}
	if e.b.endCount() != 1 || e.b.endCalls[0] != "other" {
		t.Fatalf("endCalls=%v", e.b.endCalls)
	}
	// account live state remains because the stopped id differed
	if acct := e.account(t, "tt-1"); acct.Live == nil || acct.Live.StreamID != "s1" {
		t.Fatalf("live state changed unexpectedly: %+v", acct.Live)
	}

	e.b.setEndErr(apperr.New(apperr.CodeNetwork, "offline"))
	code, env, _ = e.jsonRun("stream", "stop", "--json")
	if code != 5 || env.Error == nil || env.Error.Code != apperr.CodeNetwork {
		t.Fatalf("error code=%d err=%+v", code, env.Error)
	}
	if acct := e.account(t, "tt-1"); acct.Live == nil {
		t.Fatalf("live state cleared after failed stop")
	}
}

func TestStreamStopAllStale(t *testing.T) {
	e := newTestEnv(t)
	e.seedLive("tt-1", "alice", "s1", "key1")
	e.seedAccount("tt-2", "bob", new(true))
	e.seedLive("tt-3", "carol", "s3", "key3")
	code, env, _ := e.jsonRun("stream", "stop", "--all-stale", "--json")
	if code != 0 {
		t.Fatalf("all-stale code=%d err=%+v", code, env.Error)
	}
	var data struct {
		Results []struct {
			AccountID string `json:"accountId"`
			StreamID  string `json:"streamId"`
			Changed   bool   `json:"changed"`
		} `json:"results"`
	}
	decodeData(t, env, &data)
	if len(data.Results) != 2 {
		t.Fatalf("results=%+v", data.Results)
	}
	if e.b.endCount() != 2 {
		t.Fatalf("endCalls=%v", e.b.endCalls)
	}

	e2 := newTestEnv(t)
	e2.seedLive("tt-1", "alice", "s1", "key1")
	e2.b.setEndErr(apperr.New(apperr.CodeNetwork, "offline"))
	code, env, _ = e2.jsonRun("stream", "stop", "--all-stale", "--json")
	if code != 5 || env.OK || env.Error == nil || env.Error.Code != apperr.CodeNetwork {
		t.Fatalf("all-stale error code=%d err=%+v", code, env.Error)
	}
	raw, _ := json.Marshal(env.Error.Details)
	if !strings.Contains(string(raw), "results") {
		t.Fatalf("details missing results: %s", raw)
	}

	code, env, _ = e.jsonRun("stream", "stop", "--all-stale", "--id", "x", "--json")
	if code != 2 || env.Error == nil || env.Error.Code != apperr.CodeUsage {
		t.Fatalf("conflicting stop flags code=%d err=%+v", code, env.Error)
	}
}

func TestStreamStartKeyFileWriteFailureMessage(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	seedDefaults(t, e, "tt-1", "My Title", "Minecraft", "123")
	e.b.setStartResult(&streamlabs.StartResult{ID: "s1", RTMP: "rtmp://live.example/app", Key: "live-key-123"}, nil)

	missingDir := filepath.Join(t.TempDir(), "missing")
	keyPath := filepath.Join(missingDir, "key.txt")
	code, env, _ := e.jsonRun("stream", "start", "--yes", "--key-file", keyPath, "--json")
	if code != 1 || env.Error == nil || env.Error.Code != apperr.CodeInternal {
		t.Fatalf("code=%d err=%+v", code, env.Error)
	}
	if !strings.Contains(env.Error.Message, "live") || !strings.Contains(env.Error.Hint, "already live") ||
		!strings.Contains(env.Error.Hint, "stream status --show-key") ||
		!strings.Contains(env.Error.Hint, "tt-1") {
		t.Fatalf("error message/hint missing recovery guidance: %+v", env.Error)
	}
	acct := e.account(t, "tt-1")
	if acct.Live == nil || acct.Live.StreamID != "s1" || acct.Live.Key != "live-key-123" {
		t.Fatalf("live state not persisted before key-file failure: %+v", acct.Live)
	}
}
