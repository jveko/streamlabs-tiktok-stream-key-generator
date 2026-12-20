package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/auth"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/localtoken"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/streamlabs"
)

func TestAuthAddFromStdin(t *testing.T) {
	e := newTestEnv(t)
	e.deps.Stdin = strings.NewReader("  secret-token-123 \n")
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		return &streamlabs.Info{
			User:              streamlabs.User{Username: "alice"},
			ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
			CanBeLive:         new(true),
		}, nil
	})
	code, env, raw := e.jsonRun("auth", "add", "--label", "Main", "--use", "--json")
	if code != 0 || env.Command != "auth.add" {
		t.Fatalf("code=%d cmd=%q err=%+v", code, env.Command, env.Error)
	}
	if strings.Contains(raw, "secret-token-123") || strings.Contains(e.stderr.String(), "secret-token-123") {
		t.Fatalf("token leaked to output: stdout=%q stderr=%q", raw, e.stderr.String())
	}
	var data struct {
		Account struct {
			ID       string `json:"id"`
			Label    string `json:"label"`
			Identity struct {
				Username string `json:"username"`
			} `json:"identity"`
		} `json:"account"`
		Created      bool   `json:"created"`
		TokenBackend string `json:"tokenBackend"`
		Warnings     []struct {
			Code string `json:"code"`
		} `json:"warnings"`
	}
	decodeData(t, env, &data)
	if data.Account.ID != "u-alice" || !data.Created || data.Account.Label != "Main" || data.Account.Identity.Username != "alice" {
		t.Fatalf("data=%+v", data)
	}
	if data.TokenBackend != "file" {
		t.Fatalf("tokenBackend=%q", data.TokenBackend)
	}
	tok, err := e.st.Token("u-alice")
	if err != nil || tok != "secret-token-123" {
		t.Fatalf("stored token=%q err=%v", tok, err)
	}
	if active, _ := e.st.ActiveAccount(); active != "u-alice" {
		t.Fatalf("active=%q", active)
	}
}

func TestAuthAddEmptyAndFile(t *testing.T) {
	e := newTestEnv(t)
	e.deps.Stdin = strings.NewReader("   \n")
	code, env, _ := e.jsonRun("auth", "add", "--json")
	if code != 2 || env.Error == nil || env.Error.Code != apperr.CodeUsage {
		t.Fatalf("empty stdin code=%d err=%+v", code, env.Error)
	}

	path := filepath.Join(t.TempDir(), "token.txt")
	if err := os.WriteFile(path, []byte("file-token-456\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		return &streamlabs.Info{
			User:              streamlabs.User{Username: "bob"},
			ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
			CanBeLive:         new(true),
		}, nil
	})
	code, env, raw := e.jsonRun("auth", "add", "--token-file", path, "--json")
	if code != 0 {
		t.Fatalf("file token code=%d err=%+v", code, env.Error)
	}
	if strings.Contains(raw, "file-token-456") || strings.Contains(e.stderr.String(), "file-token-456") {
		t.Fatalf("token leaked")
	}
	if tok, err := e.st.Token("u-bob"); err != nil || tok != "file-token-456" {
		t.Fatalf("stored token=%q err=%v", tok, err)
	}

	big := filepath.Join(t.TempDir(), "big.txt")
	if err := os.WriteFile(big, []byte(strings.Repeat("a", 64*1024+10)), 0o600); err != nil {
		t.Fatal(err)
	}
	code, env, _ = e.jsonRun("auth", "add", "--token-file", big, "--json")
	if code != 2 || env.Error == nil || env.Error.Code != apperr.CodeUsage {
		t.Fatalf("big token file code=%d err=%+v", code, env.Error)
	}
}

func TestAuthLoginForegroundJSON(t *testing.T) {
	e := newTestEnv(t)
	e.deps.IsTTY = true
	var gotNoBrowser bool
	var gotURL string
	e.deps.Login = func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error) {
		gotNoBrowser = opts.NoBrowser
		gotURL = "https://auth.test/slobs/login?state=xyz"
		if opts.OnURL != nil {
			opts.OnURL(gotURL)
		}
		return &auth.ExchangeResult{Token: "web-token-789", PlatformID: "42", PlatformUsername: "alice"}, nil
	}
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		return &streamlabs.Info{User: streamlabs.User{Username: "alice"}, CanBeLive: new(true)}, nil
	})
	code, env, raw := e.jsonRun("auth", "login", "--label", "Web", "--use", "--json")
	if code != 0 || env.Command != "auth.login" {
		t.Fatalf("code=%d cmd=%q err=%+v", code, env.Command, env.Error)
	}
	if !gotNoBrowser {
		t.Fatalf("--json must imply NoBrowser")
	}
	if !strings.Contains(e.stderr.String(), gotURL) {
		t.Fatalf("stderr missing URL: %q", e.stderr.String())
	}
	if strings.Contains(raw, "web-token-789") || strings.Contains(e.stderr.String(), "web-token-789") {
		t.Fatalf("token leaked")
	}
	var data struct {
		Account struct {
			ID       string `json:"id"`
			Label    string `json:"label"`
			Identity struct {
				Username string `json:"username"`
			} `json:"identity"`
		} `json:"account"`
	}
	decodeData(t, env, &data)
	if data.Account.ID != "tt-42" || data.Account.Label != "Web" || data.Account.Identity.Username != "alice" {
		t.Fatalf("data=%+v", data)
	}
	if tok, _ := e.st.Token("tt-42"); tok != "web-token-789" {
		t.Fatalf("stored token=%q", tok)
	}
}

func TestAuthLoginNDJSONEmitsURLEvent(t *testing.T) {
	e := newTestEnv(t)
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		return &streamlabs.Info{User: streamlabs.User{Username: "alice"}, CanBeLive: new(true)}, nil
	})
	e.deps.Login = func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error) {
		if opts.OnURL != nil {
			opts.OnURL("https://auth.test/slobs/login?state=xyz")
		}
		return &auth.ExchangeResult{Token: "nd-token", PlatformUsername: "alice"}, nil
	}
	code := e.run("auth", "login", "--ndjson")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%q", code, e.stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(e.stdout.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 ndjson lines, got %d: %q", len(lines), e.stdout.String())
	}
	var event map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &event); err != nil {
		t.Fatalf("event line: %v", err)
	}
	if event["event"] != "login.url" || event["url"] != "https://auth.test/slobs/login?state=xyz" {
		t.Fatalf("event=%v", event)
	}
	var env testEnvelope
	if err := json.Unmarshal([]byte(lines[1]), &env); err != nil {
		t.Fatalf("envelope line: %v", err)
	}
	if !env.OK || env.Command != "auth.login" {
		t.Fatalf("envelope=%+v", env)
	}
	if !strings.Contains(e.stderr.String(), "https://auth.test/slobs/login?state=xyz") {
		t.Fatalf("stderr missing URL")
	}
}

func TestAuthLoginForegroundTTYTextOpensBrowser(t *testing.T) {
	e := newTestEnv(t)
	e.deps.IsTTY = true
	opened := false
	e.deps.OpenBrowser = func(string) error { opened = true; return nil }
	e.deps.Login = func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error) {
		if opts.NoBrowser {
			t.Fatalf("NoBrowser=true on TTY text login")
		}
		if cfg.OpenBrowser == nil {
			t.Fatalf("cfg.OpenBrowser nil")
		}
		if opts.OnURL != nil {
			opts.OnURL("https://auth.test/login")
		}
		return &auth.ExchangeResult{Token: "tty-token", PlatformUsername: "alice"}, nil
	}
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		return &streamlabs.Info{User: streamlabs.User{Username: "alice"}, CanBeLive: new(true)}, nil
	})
	code, out, errOut := e.textRun("auth", "login")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%q", code, errOut)
	}
	_ = opened
	if !strings.Contains(errOut, "https://auth.test/login") {
		t.Fatalf("stderr missing URL: %q", errOut)
	}
	if !strings.Contains(out, "alice") || strings.Contains(out, "tty-token") {
		t.Fatalf("stdout=%q", out)
	}
}

func TestAuthLoginManual(t *testing.T) {
	e := newTestEnv(t)
	var gotCode, gotVerifier string
	e.deps.Exchange = func(ctx context.Context, cfg auth.Config, code, verifier string) (*auth.ExchangeResult, error) {
		gotCode, gotVerifier = code, verifier
		return &auth.ExchangeResult{Token: "manual-token", PlatformUsername: "manualuser"}, nil
	}
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		return &streamlabs.Info{User: streamlabs.User{Username: "manualuser"}, CanBeLive: new(true)}, nil
	})
	code, env, raw := e.jsonRun("auth", "login", "--manual", "--code", "abc123", "--json")
	if code != 0 {
		t.Fatalf("code=%d err=%+v stderr=%q", code, env.Error, e.stderr.String())
	}
	if gotCode != "abc123" || len(gotVerifier) != 128 {
		t.Fatalf("exchange code=%q verifier len=%d", gotCode, len(gotVerifier))
	}
	if !strings.Contains(e.stderr.String(), "https://auth.test/slobs/login?") ||
		!strings.Contains(e.stderr.String(), "code_challenge_method=S256") {
		t.Fatalf("stderr missing auth URL: %q", e.stderr.String())
	}
	if strings.Contains(raw, "manual-token") {
		t.Fatalf("token leaked")
	}
	var data struct {
		Account struct {
			ID string `json:"id"`
		} `json:"account"`
	}
	decodeData(t, env, &data)
	if data.Account.ID != "u-manualuser" {
		t.Fatalf("id=%q", data.Account.ID)
	}

	// Non-TTY without --code is a usage error and does not call Exchange.
	called := false
	e.deps.Exchange = func(ctx context.Context, cfg auth.Config, code, verifier string) (*auth.ExchangeResult, error) {
		called = true
		return nil, nil
	}
	code, env, _ = e.jsonRun("auth", "login", "--manual", "--json")
	if code != 2 || env.Error == nil || env.Error.Code != apperr.CodeUsage || called {
		t.Fatalf("manual no code code=%d err=%+v called=%v", code, env.Error, called)
	}

	// TTY prompts from stdin.
	e.deps.IsTTY = true
	e.deps.Stdin = strings.NewReader("prompted-code\n")
	e.deps.Exchange = func(ctx context.Context, cfg auth.Config, code, verifier string) (*auth.ExchangeResult, error) {
		gotCode = code
		return &auth.ExchangeResult{Token: "manual-token-2", PlatformUsername: "manualuser"}, nil
	}
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		return &streamlabs.Info{User: streamlabs.User{Username: "manualuser"}, CanBeLive: new(true)}, nil
	})
	code, env, _ = e.jsonRun("auth", "login", "--manual", "--json")
	if code != 0 || gotCode != "prompted-code" {
		t.Fatalf("prompted code=%q code=%d err=%+v", gotCode, code, env.Error)
	}
}

func TestAuthLoginFlagConflicts(t *testing.T) {
	e := newTestEnv(t)
	cases := [][]string{
		{"auth", "login", "--manual", "--detach", "--json"},
		{"auth", "login", "--manual", "--login-id", "x", "--json"},
		{"auth", "login", "--detach", "--login-id", "x", "--json"},
		{"auth", "login", "--login-id", "x", "--json"},
		{"auth", "login", "--wait", "--json"},
	}
	for _, args := range cases {
		code, env, _ := e.jsonRun(args...)
		if code != 2 || env.Error == nil || env.Error.Code != apperr.CodeUsage {
			t.Fatalf("%v: code=%d err=%+v", args, code, env.Error)
		}
	}
}

func TestAuthLoginDetach(t *testing.T) {
	e := newTestEnv(t)
	code, env, raw := e.jsonRun("auth", "login", "--detach", "--label", "Detached", "--use", "--json")
	if code != 9 {
		t.Fatalf("exit=%d want 9 err=%+v", code, env.Error)
	}
	if !env.OK || env.Command != "auth.login" {
		t.Fatalf("envelope ok=%v command=%q", env.OK, env.Command)
	}
	var data struct {
		Status       string `json:"status"`
		LoginID      string `json:"loginId"`
		URL          string `json:"url"`
		CallbackPort int    `json:"callbackPort"`
		ExpiresAt    string `json:"expiresAt"`
		Hint         string `json:"hint"`
	}
	decodeData(t, env, &data)
	if data.Status != "pending" || data.LoginID == "" || data.CallbackPort == 0 || data.Hint == "" {
		t.Fatalf("data=%+v", data)
	}
	if !strings.Contains(data.URL, "https://auth.test/slobs/login?") || !strings.Contains(data.URL, "code_challenge_method=S256") {
		t.Fatalf("url=%q", data.URL)
	}
	if !strings.Contains(e.stderr.String(), data.URL) {
		t.Fatalf("stderr missing URL: %q", e.stderr.String())
	}
	if strings.Contains(raw, "verifier") {
		t.Fatalf("raw contains verifier field: %q", raw)
	}
	if len(e.detached) != 1 || e.detached[0][0] != data.LoginID || e.detached[0][1] != e.dir {
		t.Fatalf("StartDetached calls=%v", e.detached)
	}
	if e.b.infoCalls != 0 {
		t.Fatalf("detach must not call API, got %d", e.b.infoCalls)
	}
	pending, err := e.st.GetPendingLogin(data.LoginID)
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	if pending.Status != "pending" || pending.Label != "Detached" || !pending.Use || pending.URL != data.URL || pending.CallbackPort != data.CallbackPort {
		t.Fatalf("pending=%+v", pending)
	}
	if len(pending.Verifier) != 128 || len(pending.State) != 64 {
		t.Fatalf("verifier len=%d state len=%d", len(pending.Verifier), len(pending.State))
	}
	if strings.Contains(raw, pending.Verifier) || strings.Contains(raw, "verifier") {
		t.Fatalf("verifier leaked to stdout: %q", raw)
	}
	if pending.ExpiresAt == "" {
		t.Fatalf("missing expiresAt")
	}
}

func TestAuthLoginWaitSucceeded(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	if err := e.st.SavePendingLogin(&store.PendingLogin{
		LoginID:   "login01",
		Status:    "succeeded",
		AccountID: "tt-1",
	}); err != nil {
		t.Fatal(err)
	}
	code, env, _ := e.jsonRun("auth", "login", "--wait", "--login-id", "login01", "--json")
	if code != 0 || !env.OK {
		t.Fatalf("code=%d err=%+v", code, env.Error)
	}
	var data struct {
		Status    string `json:"status"`
		LoginID   string `json:"loginId"`
		AccountID string `json:"accountId"`
		Account   struct {
			ID string `json:"id"`
		} `json:"account"`
	}
	decodeData(t, env, &data)
	if data.Status != "succeeded" || data.LoginID != "login01" || data.AccountID != "tt-1" || data.Account.ID != "tt-1" {
		t.Fatalf("data=%+v", data)
	}

	code, env, _ = e.jsonRun("auth", "login", "--wait", "--login-id", "missing", "--json")
	if code != 7 || env.Error == nil || env.Error.Code != apperr.CodeNotFound {
		t.Fatalf("missing code=%d err=%+v", code, env.Error)
	}
}

func TestAuthLoginWaitFailed(t *testing.T) {
	e := newTestEnv(t)
	if err := e.st.SavePendingLogin(&store.PendingLogin{
		LoginID:      "login02",
		Status:       "failed",
		ErrorCode:    string(apperr.CodeInvalidToken),
		ErrorMessage: "token rejected",
	}); err != nil {
		t.Fatal(err)
	}
	code, env, _ := e.jsonRun("auth", "login", "--wait", "--login-id", "login02", "--json")
	if code != 3 || env.Error == nil || env.Error.Code != apperr.CodeInvalidToken || env.Error.Message != "token rejected" {
		t.Fatalf("code=%d err=%+v", code, env.Error)
	}
}

func TestAuthLoginWaitTimeout(t *testing.T) {
	e := newTestEnv(t)
	if err := e.st.SavePendingLogin(&store.PendingLogin{
		LoginID:   "login03",
		Status:    "pending",
		ExpiresAt: e.now.Add(-time.Minute).UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	code, env, _ := e.jsonRun("auth", "login", "--wait", "--login-id", "login03", "--json")
	if code != 10 || env.Error == nil || env.Error.Code != apperr.CodeTimeout {
		t.Fatalf("code=%d err=%+v", code, env.Error)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("expired wait took too long: %v", time.Since(start))
	}
}

func TestAuthLoginWaitPollsUntilSucceeded(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	if err := e.st.SavePendingLogin(&store.PendingLogin{
		LoginID:   "login04",
		Status:    "pending",
		ExpiresAt: e.now.Add(5 * time.Second).UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(15 * time.Millisecond)
		p, err := e.st.GetPendingLogin("login04")
		if err != nil {
			return
		}
		p.Status = "succeeded"
		p.AccountID = "tt-1"
		_ = e.st.SavePendingLogin(p)
	}()
	code, env, _ := e.jsonRun("auth", "login", "--wait", "--login-id", "login04", "--json")
	if code != 0 || !env.OK {
		t.Fatalf("code=%d err=%+v", code, env.Error)
	}
}

func fireCallback(port int, path string) {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d%s", port, path))
		if err == nil {
			_ = resp.Body.Close()
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAuthHelperSuccess(t *testing.T) {
	e := newTestEnv(t)
	e.now = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	port, err := auth.FreePort()
	if err != nil {
		t.Fatal(err)
	}
	state := "helperstate"
	if err := e.st.SavePendingLogin(&store.PendingLogin{
		LoginID:      "helper01",
		Verifier:     "verifier01",
		State:        state,
		CallbackPort: port,
		ExpiresAt:    e.now.Add(30 * time.Second).UTC().Format(time.RFC3339),
		Status:       "pending",
		Label:        "Helper",
		Use:          true,
	}); err != nil {
		t.Fatal(err)
	}
	e.deps.Exchange = func(ctx context.Context, cfg auth.Config, code, verifier string) (*auth.ExchangeResult, error) {
		if code != "code01" || verifier != "verifier01" {
			return nil, apperr.New(apperr.CodeAuthRequired, "unexpected code")
		}
		return &auth.ExchangeResult{Token: "helper-token", PlatformID: "77", PlatformUsername: "helperuser"}, nil
	}
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		return &streamlabs.Info{User: streamlabs.User{Username: "helperuser"}, CanBeLive: new(true)}, nil
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		fireCallback(port, "/?success=true&code=code01&state="+state)
	}()
	code := e.run("__auth-helper", "helper01", "--config-dir", e.dir)
	<-done
	if code != 0 {
		t.Fatalf("helper exit=%d stderr=%q", code, e.stderr.String())
	}
	pending, err := e.st.GetPendingLogin("helper01")
	if err != nil {
		t.Fatal(err)
	}
	if pending.Status != "succeeded" || pending.AccountID != "tt-77" {
		t.Fatalf("pending=%+v", pending)
	}
	acct, err := e.st.GetAccount("tt-77")
	if err != nil || acct.Label != "Helper" {
		t.Fatalf("account=%+v err=%v", acct, err)
	}
	if tok, _ := e.st.Token("tt-77"); tok != "helper-token" {
		t.Fatalf("token=%q", tok)
	}
	if active, _ := e.st.ActiveAccount(); active != "tt-77" {
		t.Fatalf("active=%q", active)
	}
}

func TestAuthHelperFailedExchange(t *testing.T) {
	e := newTestEnv(t)
	e.now = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	port, _ := auth.FreePort()
	state := "helperstate2"
	if err := e.st.SavePendingLogin(&store.PendingLogin{
		LoginID:      "helper02",
		Verifier:     "verifier02",
		State:        state,
		CallbackPort: port,
		ExpiresAt:    e.now.Add(30 * time.Second).UTC().Format(time.RFC3339),
		Status:       "pending",
	}); err != nil {
		t.Fatal(err)
	}
	e.deps.Exchange = func(ctx context.Context, cfg auth.Config, code, verifier string) (*auth.ExchangeResult, error) {
		return nil, apperr.New(apperr.CodeInvalidToken, "bad code")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fireCallback(port, "/?success=true&code=code02&state="+state)
	}()
	code := e.run("__auth-helper", "helper02", "--config-dir", e.dir)
	<-done
	if code == 0 {
		t.Fatalf("expected helper failure exit")
	}
	pending, err := e.st.GetPendingLogin("helper02")
	if err != nil {
		t.Fatal(err)
	}
	if pending.Status != "failed" || pending.ErrorCode != string(apperr.CodeInvalidToken) || pending.ErrorMessage != "bad code" {
		t.Fatalf("pending=%+v", pending)
	}
}

func TestAuthHelperCallbackPortUnavailable(t *testing.T) {
	e := newTestEnv(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	if err := e.st.SavePendingLogin(&store.PendingLogin{
		LoginID:      "helper03",
		Verifier:     "verifier03",
		State:        "s",
		CallbackPort: port,
		ExpiresAt:    e.now.Add(30 * time.Second).UTC().Format(time.RFC3339),
		Status:       "pending",
	}); err != nil {
		t.Fatal(err)
	}
	code := e.run("__auth-helper", "helper03", "--config-dir", e.dir)
	if code == 0 {
		t.Fatalf("expected failure")
	}
	pending, err := e.st.GetPendingLogin("helper03")
	if err != nil {
		t.Fatal(err)
	}
	if pending.Status != "failed" || pending.ErrorCode == "" {
		t.Fatalf("pending=%+v", pending)
	}
}

func TestAuthImportLocal(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-old", "olduser", new(true))
	e.deps.Scan = func(patterns []string) ([]string, localtoken.Stats, error) {
		e.mu.Lock()
		e.scanPatterns = patterns
		e.mu.Unlock()
		return []string{"tok-one", "tok-two"}, localtoken.Stats{FilesScanned: 2, FilesMatched: 2}, nil
	}
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		username := "one"
		if token == "tok-two" {
			username = "two"
		}
		return &streamlabs.Info{User: streamlabs.User{Username: username}, CanBeLive: new(true)}, nil
	})
	code, env, _ := e.jsonRun("auth", "import-local", "--path", "/tmp/level", "--use", "--json")
	if code != 0 {
		t.Fatalf("code=%d err=%+v", code, env.Error)
	}
	if len(e.scanPatterns) != 2 || !strings.HasSuffix(e.scanPatterns[0], "*.log") || !strings.HasSuffix(e.scanPatterns[1], "*.ldb") {
		t.Fatalf("patterns=%v", e.scanPatterns)
	}
	var result struct {
		FilesScanned int `json:"filesScanned"`
		Candidates   int `json:"candidates"`
		Added        []struct {
			Account struct {
				ID string `json:"id"`
			} `json:"account"`
		} `json:"added"`
		Invalid []json.RawMessage `json:"invalid"`
	}
	decodeData(t, env, &result)
	if result.FilesScanned != 2 || result.Candidates != 2 || len(result.Added) != 2 || result.Invalid == nil {
		t.Fatalf("result=%+v", result)
	}
	// --use activates the first added account.
	if active, _ := e.st.ActiveAccount(); active != result.Added[0].Account.ID {
		t.Fatalf("active=%q want %q", active, result.Added[0].Account.ID)
	}
}

func TestAuthImportLocalWarningsAndInvalid(t *testing.T) {
	e := newTestEnv(t)
	e.deps.Scan = func(patterns []string) ([]string, localtoken.Stats, error) {
		return nil, localtoken.Stats{}, nil
	}
	code, env, _ := e.jsonRun("auth", "import-local", "--json")
	if code != 0 {
		t.Fatalf("code=%d err=%+v", code, env.Error)
	}
	if len(env.Warnings) != 1 || env.Warnings[0].Code != "no_local_data" {
		t.Fatalf("warnings=%+v", env.Warnings)
	}

	e.deps.Scan = func(patterns []string) ([]string, localtoken.Stats, error) {
		return []string{"badtoken"}, localtoken.Stats{FilesScanned: 1}, nil
	}
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		return nil, apperr.New(apperr.CodeInvalidToken, "bad token")
	})
	code, env, _ = e.jsonRun("auth", "import-local", "--json")
	if code != 3 || !env.OK {
		t.Fatalf("all invalid code=%d ok=%v err=%+v", code, env.OK, env.Error)
	}
	var result struct {
		Added   []json.RawMessage `json:"added"`
		Invalid []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"invalid"`
	}
	decodeData(t, env, &result)
	if len(result.Added) != 0 || len(result.Invalid) != 1 || result.Invalid[0].Code != "invalid_token" {
		t.Fatalf("result=%+v", result)
	}
}

func TestAuthStatus(t *testing.T) {
	e := newTestEnv(t)
	code, env, _ := e.jsonRun("auth", "status", "--json")
	if code != 3 || env.Error == nil || env.Error.Code != apperr.CodeAuthRequired {
		t.Fatalf("empty code=%d err=%+v", code, env.Error)
	}
	accounts, ok := env.Error.Details["accounts"].([]any)
	if !ok || accounts == nil {
		t.Fatalf("details.accounts=%v", env.Error.Details)
	}

	e.seedAccount("tt-1", "alice", new(true))
	code, env, _ = e.jsonRun("auth", "status", "--json")
	if code != 0 {
		t.Fatalf("seeded code=%d err=%+v", code, env.Error)
	}
	var data struct {
		ActiveAccount string `json:"activeAccount"`
		Accounts      []struct {
			ID           string `json:"id"`
			Label        string `json:"label"`
			Username     string `json:"username"`
			Active       bool   `json:"active"`
			TokenPresent bool   `json:"tokenPresent"`
			Live         bool   `json:"live"`
		} `json:"accounts"`
	}
	decodeData(t, env, &data)
	if data.ActiveAccount != "tt-1" || len(data.Accounts) != 1 {
		t.Fatalf("data=%+v", data)
	}
	a := data.Accounts[0]
	if a.ID != "tt-1" || a.Username != "alice" || !a.Active || !a.TokenPresent || a.Live {
		t.Fatalf("account=%+v", a)
	}

	if err := e.st.DeleteToken("tt-1"); err != nil {
		t.Fatal(err)
	}
	code, env, _ = e.jsonRun("auth", "status", "--json")
	if code != 3 || env.Error == nil || env.Error.Code != apperr.CodeAuthRequired {
		t.Fatalf("missing token code=%d err=%+v", code, env.Error)
	}
}

func TestAuthLogout(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	code, env, _ := e.jsonRun("auth", "logout", "--json")
	if code != 8 || env.Error == nil || env.Error.Code != apperr.CodeConfirmation {
		t.Fatalf("no yes code=%d err=%+v", code, env.Error)
	}
	if _, err := e.st.GetAccount("tt-1"); err != nil {
		t.Fatalf("account removed without confirmation")
	}
	code, env, _ = e.jsonRun("auth", "logout", "--yes", "--json")
	if code != 0 {
		t.Fatalf("logout code=%d err=%+v", code, env.Error)
	}
	var data struct {
		Removed string `json:"removed"`
	}
	decodeData(t, env, &data)
	if data.Removed != "tt-1" {
		t.Fatalf("removed=%q", data.Removed)
	}
	if _, err := e.st.GetAccount("tt-1"); err == nil {
		t.Fatalf("account still exists")
	}
	if active, _ := e.st.ActiveAccount(); active != "" {
		t.Fatalf("active=%q", active)
	}

	e.seedLive("tt-2", "bob", "s1", "key")
	code, env, _ = e.jsonRun("auth", "logout", "--yes", "--json")
	if code != 6 || env.Error == nil || env.Error.Code != apperr.CodeStateConflict {
		t.Fatalf("live logout code=%d err=%+v", code, env.Error)
	}

	e2 := newTestEnv(t)
	e2.seedAccount("tt-a", "a", new(true))
	e2.seedAccount("tt-b", "b", new(true))
	code, env, _ = e2.jsonRun("auth", "logout", "--all", "--yes", "--json")
	if code != 0 {
		t.Fatalf("all logout code=%d err=%+v", code, env.Error)
	}
	var all struct {
		Removed []string `json:"removed"`
	}
	decodeData(t, env, &all)
	if len(all.Removed) != 2 {
		t.Fatalf("removed=%v", all.Removed)
	}
	accts, _ := e2.st.ListAccounts()
	if len(accts) != 0 {
		t.Fatalf("accounts remain: %v", accts)
	}
}

func TestAuthLogoutAllPrevalidatesLiveAccounts(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	e.seedLive("tt-2", "bob", "s2", "key2")

	// Without --force: conflict, and nothing is removed.
	code, env, _ := e.jsonRun("auth", "logout", "--all", "--yes", "--json")
	if code != 6 || env.Error == nil || env.Error.Code != apperr.CodeStateConflict {
		t.Fatalf("no force code=%d err=%+v", code, env.Error)
	}
	accts, err := e.st.ListAccounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(accts) != 2 {
		t.Fatalf("accounts removed on refusal: %+v", accts)
	}
	for _, id := range []string{"tt-1", "tt-2"} {
		if _, err := e.st.GetAccount(id); err != nil {
			t.Fatalf("account %s missing after refusal: %v", id, err)
		}
	}

	// With --force: every account is removed.
	code, env, _ = e.jsonRun("auth", "logout", "--all", "--yes", "--force", "--json")
	if code != 0 {
		t.Fatalf("force code=%d err=%+v", code, env.Error)
	}
	var all struct {
		Removed []string `json:"removed"`
	}
	decodeData(t, env, &all)
	if len(all.Removed) != 2 {
		t.Fatalf("removed=%v", all.Removed)
	}
	got := map[string]bool{}
	for _, id := range all.Removed {
		got[id] = true
	}
	if !got["tt-1"] || !got["tt-2"] {
		t.Fatalf("removed=%v", all.Removed)
	}
	accts, _ = e.st.ListAccounts()
	if len(accts) != 0 {
		t.Fatalf("accounts remain: %+v", accts)
	}
}

func TestAuthLogoutSingleForce(t *testing.T) {
	e := newTestEnv(t)
	e.seedLive("tt-1", "alice", "s1", "key1")
	code, env, _ := e.jsonRun("auth", "logout", "--yes", "--json")
	if code != 6 || env.Error == nil || env.Error.Code != apperr.CodeStateConflict {
		t.Fatalf("no force code=%d err=%+v", code, env.Error)
	}
	if _, err := e.st.GetAccount("tt-1"); err != nil {
		t.Fatalf("live account removed without force")
	}
	code, env, _ = e.jsonRun("auth", "logout", "--yes", "--force", "--json")
	if code != 0 {
		t.Fatalf("force code=%d err=%+v", code, env.Error)
	}
	var data struct {
		Removed string `json:"removed"`
	}
	decodeData(t, env, &data)
	if data.Removed != "tt-1" {
		t.Fatalf("removed=%q", data.Removed)
	}
	if _, err := e.st.GetAccount("tt-1"); err == nil {
		t.Fatalf("account still exists")
	}
}

func TestAuthHelperCancelledByInterrupt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Process.Signal(os.Interrupt) is not supported on Windows")
	}
	e := newTestEnv(t)
	e.now = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	port, err := auth.FreePort()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.SavePendingLogin(&store.PendingLogin{
		LoginID:      "helperint",
		Verifier:     "v",
		State:        "s",
		CallbackPort: port,
		ExpiresAt:    e.now.Add(30 * time.Second).UTC().Format(time.RFC3339),
		Status:       "pending",
	}); err != nil {
		t.Fatal(err)
	}

	codeCh := make(chan int, 1)
	go func() {
		codeCh <- e.run("__auth-helper", "helperint", "--config-dir", e.dir)
	}()

	// Wait until the helper has bound its callback listener.
	deadline := time.Now().Add(2 * time.Second)
	listening := false
	for time.Now().Before(deadline) {
		conn, derr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 50*time.Millisecond)
		if derr == nil {
			_ = conn.Close()
			listening = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !listening {
		t.Fatal("helper callback listener did not start")
	}

	proc, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := proc.Signal(os.Interrupt); err != nil {
		t.Fatalf("send interrupt: %v", err)
	}

	var code int
	select {
	case code = <-codeCh:
	case <-time.After(2 * time.Second):
		t.Fatal("helper did not exit after interrupt")
	}
	if code != 1 {
		t.Fatalf("helper exit=%d want 1 stderr=%q", code, e.stderr.String())
	}
	pending, err := e.st.GetPendingLogin("helperint")
	if err != nil {
		t.Fatal(err)
	}
	if pending.Status != "failed" || pending.ErrorCode != "interrupted" {
		t.Fatalf("pending=%+v", pending)
	}
}

func TestAuthStatusSingleAndAll(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	e.seedAccount("tt-2", "bob", new(true))
	// seedAccount makes each new account active; tt-2 is active now.
	code, env, _ := e.jsonRun("auth", "status", "--json")
	if code != 0 {
		t.Fatalf("single code=%d err=%+v", code, env.Error)
	}
	var data struct {
		ActiveAccount string `json:"activeAccount"`
		Accounts      []struct {
			ID           string `json:"id"`
			Username     string `json:"username"`
			Active       bool   `json:"active"`
			TokenPresent bool   `json:"tokenPresent"`
		} `json:"accounts"`
	}
	decodeData(t, env, &data)
	if data.ActiveAccount != "tt-2" || len(data.Accounts) != 1 || data.Accounts[0].ID != "tt-2" || data.Accounts[0].Username != "bob" || !data.Accounts[0].Active || !data.Accounts[0].TokenPresent {
		t.Fatalf("single data=%+v", data)
	}

	// Global --account selector restricts the report to that account.
	code, env, _ = e.jsonRun("--account", "tt-1", "auth", "status", "--json")
	if code != 0 {
		t.Fatalf("selected code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &data)
	if len(data.Accounts) != 1 || data.Accounts[0].ID != "tt-1" || data.Accounts[0].Username != "alice" || data.Accounts[0].Active {
		t.Fatalf("selected data=%+v", data)
	}

	// Text mode only reports the selected account.
	code, out, _ := e.textRun("--account", "tt-1", "auth", "status")
	if code != 0 || !strings.Contains(out, "tt-1") || strings.Contains(out, "tt-2") {
		t.Fatalf("selected text code=%d out=%q", code, out)
	}

	// --all reports every account.
	code, env, _ = e.jsonRun("auth", "status", "--all", "--json")
	if code != 0 {
		t.Fatalf("all code=%d err=%+v", code, env.Error)
	}
	decodeData(t, env, &data)
	if len(data.Accounts) != 2 || data.Accounts[0].ID != "tt-1" || data.Accounts[1].ID != "tt-2" || data.Accounts[0].Active || !data.Accounts[1].Active {
		t.Fatalf("all data=%+v", data)
	}

	// Multiple accounts with no active selection: single mode is ambiguous.
	if err := e.st.SetActiveAccount(""); err != nil {
		t.Fatal(err)
	}
	code, env, _ = e.jsonRun("auth", "status", "--json")
	if code != 6 || env.Error == nil || env.Error.Code != apperr.CodeStateConflict {
		t.Fatalf("ambiguous code=%d err=%+v", code, env.Error)
	}
	// Explicit selector still works without an active account.
	code, env, _ = e.jsonRun("--account", "tt-1", "auth", "status", "--json")
	if code != 0 {
		t.Fatalf("selected no-active code=%d err=%+v", code, env.Error)
	}
	// --all preserves the auth_required contract when no active account exists.
	code, env, _ = e.jsonRun("auth", "status", "--all", "--json")
	if code != 3 || env.Error == nil || env.Error.Code != apperr.CodeAuthRequired {
		t.Fatalf("all no-active code=%d err=%+v", code, env.Error)
	}

	// Missing token on the selected account is auth_required with that entry.
	if err := e.st.SetActiveAccount("tt-1"); err != nil {
		t.Fatal(err)
	}
	if err := e.st.DeleteToken("tt-1"); err != nil {
		t.Fatal(err)
	}
	code, env, _ = e.jsonRun("auth", "status", "--json")
	if code != 3 || env.Error == nil || env.Error.Code != apperr.CodeAuthRequired {
		t.Fatalf("missing token code=%d err=%+v", code, env.Error)
	}
	details := env.Error.Details["accounts"]
	raw, _ := json.Marshal(details)
	var entries []struct {
		ID           string `json:"id"`
		TokenPresent bool   `json:"tokenPresent"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil || len(entries) != 1 || entries[0].ID != "tt-1" || entries[0].TokenPresent {
		t.Fatalf("missing token details=%s err=%v", raw, err)
	}
}
