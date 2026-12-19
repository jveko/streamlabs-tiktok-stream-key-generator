package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/auth"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/core"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/localtoken"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/streamlabs"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/update"
)

// testEnvelope mirrors the CLI envelope for JSON assertions.
type testEnvelope struct {
	SchemaVersion string           `json:"schemaVersion"`
	Command       string           `json:"command"`
	OK            bool             `json:"ok"`
	Data          json.RawMessage  `json:"data"`
	Warnings      []apperr.Warning `json:"warnings"`
	Error         *apperr.Error    `json:"error"`
}

type startCall struct {
	Title        string
	CategoryID   string
	AudienceType string
}

type fakeBackend struct {
	mu          sync.Mutex
	info        func(token string) (*streamlabs.Info, error)
	infoCalls   int
	infoTokens  []string
	search      []streamlabs.Category
	searchErr   error
	searchCalls []string
	startResult *streamlabs.StartResult
	startErr    error
	startCalls  []startCall
	endErr      error
	endCalls    []string
	tokens      []string
}

func (b *fakeBackend) api(token string) core.API {
	b.mu.Lock()
	b.tokens = append(b.tokens, token)
	b.mu.Unlock()
	return &fakeAPI{backend: b, token: token}
}

func (b *fakeBackend) staticInfo() (*streamlabs.Info, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.infoCalls++
	if b.info == nil {
		return &streamlabs.Info{
			User:              streamlabs.User{Username: "alice"},
			ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
			CanBeLive:         new(true),
		}, nil
	}
	return b.info("")
}

func (b *fakeBackend) setInfo(fn func(token string) (*streamlabs.Info, error)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.info = fn
}

func (b *fakeBackend) setStartResult(r *streamlabs.StartResult, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.startResult = r
	b.startErr = err
}

func (b *fakeBackend) setEndErr(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.endErr = err
}

func (b *fakeBackend) startCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.startCalls)
}

func (b *fakeBackend) endCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.endCalls)
}

type fakeAPI struct {
	backend *fakeBackend
	token   string
}

func (a *fakeAPI) Info(ctx context.Context) (*streamlabs.Info, error) {
	a.backend.mu.Lock()
	a.backend.infoCalls++
	a.backend.infoTokens = append(a.backend.infoTokens, a.token)
	fn := a.backend.info
	a.backend.mu.Unlock()
	if fn != nil {
		return fn(a.token)
	}
	return &streamlabs.Info{
		User:              streamlabs.User{Username: "alice"},
		ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
		CanBeLive:         new(true),
	}, nil
}

func (a *fakeAPI) Search(ctx context.Context, query string) ([]streamlabs.Category, error) {
	a.backend.mu.Lock()
	a.backend.searchCalls = append(a.backend.searchCalls, query)
	cats := a.backend.search
	err := a.backend.searchErr
	a.backend.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if cats == nil {
		cats = []streamlabs.Category{}
	}
	return cats, nil
}

func (a *fakeAPI) Start(ctx context.Context, title, categoryID, audienceType string) (*streamlabs.StartResult, error) {
	a.backend.mu.Lock()
	a.backend.startCalls = append(a.backend.startCalls, startCall{Title: title, CategoryID: categoryID, AudienceType: audienceType})
	res := a.backend.startResult
	err := a.backend.startErr
	a.backend.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if res == nil {
		res = &streamlabs.StartResult{ID: "stream-1", RTMP: "rtmp://live.example/app", Key: "live-key-123"}
	}
	return res, nil
}

func (a *fakeAPI) End(ctx context.Context, streamID string) error {
	a.backend.mu.Lock()
	a.backend.endCalls = append(a.backend.endCalls, streamID)
	err := a.backend.endErr
	a.backend.mu.Unlock()
	return err
}

type testEnv struct {
	t      *testing.T
	dir    string
	st     *store.Store
	deps   *Deps
	stdout bytes.Buffer
	stderr bytes.Buffer
	b      *fakeBackend
	now    time.Time

	envConfigDir string

	mu             sync.Mutex
	detached       [][2]string
	login          func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error)
	exchange       func(ctx context.Context, cfg auth.Config, code, verifier string) (*auth.ExchangeResult, error)
	scan           func(patterns []string) ([]string, localtoken.Stats, error)
	updateCheck    func(ctx context.Context, current string) (*update.Release, error)
	openBrowser    func(url string) error
	keyringProbe   func() error
	runGUI         func(account string) error
	scanPatterns   []string
	startDetachedN int
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("SLOBS_TIKTOK_ACCOUNT", "")
	st, err := store.Open(dir, store.WithoutKeyring())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	e := &testEnv{
		t:    t,
		dir:  dir,
		st:   st,
		b:    &fakeBackend{},
		now:  time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
		deps: DefaultDeps("1.2.3"),
	}
	e.deps.Stdin = strings.NewReader("")
	e.deps.Stdout = &e.stdout
	e.deps.Stderr = &e.stderr
	e.deps.IsTTY = false
	e.deps.Now = func() time.Time { return e.now }
	e.deps.PollInterval = 2 * time.Millisecond
	e.deps.AuthBaseURL = "https://auth.test"
	e.deps.OpenStore = func(d string) (*store.Store, error) {
		return store.Open(d, store.WithoutKeyring())
	}
	e.deps.NewAPI = e.b.api
	e.deps.KeyringProbe = nil
	e.deps.RunGUI = nil
	e.deps.OpenBrowser = func(string) error { return nil }
	e.deps.Login = func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error) {
		return &auth.ExchangeResult{Token: "login-token", PlatformUsername: "alice"}, nil
	}
	e.deps.Exchange = func(ctx context.Context, cfg auth.Config, code, verifier string) (*auth.ExchangeResult, error) {
		return &auth.ExchangeResult{Token: "exchange-token", PlatformUsername: "alice"}, nil
	}
	e.deps.Scan = func(patterns []string) ([]string, localtoken.Stats, error) {
		e.mu.Lock()
		e.scanPatterns = patterns
		e.mu.Unlock()
		return nil, localtoken.Stats{}, nil
	}
	e.deps.UpdateCheck = func(ctx context.Context, current string) (*update.Release, error) {
		return &update.Release{Current: current, Latest: current, UpdateAvailable: false}, nil
	}
	e.deps.StartDetached = func(loginID, configDir string) error {
		e.mu.Lock()
		e.detached = append(e.detached, [2]string{loginID, configDir})
		e.startDetachedN++
		e.mu.Unlock()
		return nil
	}
	return e
}

func (e *testEnv) run(args ...string) int {
	e.t.Helper()
	e.stdout.Reset()
	e.stderr.Reset()
	target := e.envConfigDir
	if target == "" {
		target = e.dir
	}
	old, had := os.LookupEnv("SLOBS_TIKTOK_CONFIG_DIR")
	_ = os.Setenv("SLOBS_TIKTOK_CONFIG_DIR", target)
	defer func() {
		if had {
			_ = os.Setenv("SLOBS_TIKTOK_CONFIG_DIR", old)
		} else {
			_ = os.Unsetenv("SLOBS_TIKTOK_CONFIG_DIR")
		}
	}()
	return Run(args, e.deps)
}

func (e *testEnv) jsonRun(args ...string) (int, testEnvelope, string) {
	e.t.Helper()
	code := e.run(args...)
	raw := e.stdout.String()
	var env testEnvelope
	dec := json.NewDecoder(strings.NewReader(raw))
	if err := dec.Decode(&env); err != nil {
		e.t.Fatalf("decode stdout JSON %q: %v (stderr=%q)", raw, err, e.stderr.String())
	}
	if dec.More() {
		e.t.Fatalf("stdout contains more than one JSON document: %q", raw)
	}
	var extra any
	if err := dec.Decode(&extra); err == nil {
		e.t.Fatalf("stdout contains trailing JSON: %q", raw)
	}
	if env.SchemaVersion != "1" {
		e.t.Fatalf("schemaVersion = %q, want 1", env.SchemaVersion)
	}
	if env.Warnings == nil {
		e.t.Fatalf("warnings is null, want [] in %q", raw)
	}
	if env.Error != nil {
		if string(env.Data) != "null" {
			e.t.Fatalf("error envelope data = %s, want null", string(env.Data))
		}
		if env.OK {
			e.t.Fatalf("error envelope ok = true")
		}
	} else if !env.OK {
		e.t.Fatalf("success envelope ok = false")
	}
	return code, env, raw
}

func (e *testEnv) textRun(args ...string) (int, string, string) {
	e.t.Helper()
	code := e.run(args...)
	return code, e.stdout.String(), e.stderr.String()
}

func (e *testEnv) seedAccount(id, username string, canLive *bool) {
	e.t.Helper()
	acct := &store.Account{
		SchemaVersion: 1,
		ID:            id,
		Label:         id,
		Identity:      store.Identity{Username: username, Source: "token"},
		Eligibility:   store.Eligibility{CanBeLive: canLive, ApplicationStatus: "approved"},
	}
	if err := e.st.SaveAccount(acct); err != nil {
		e.t.Fatalf("save account: %v", err)
	}
	if _, err := e.st.SetToken(id, "tok-"+id); err != nil {
		e.t.Fatalf("set token: %v", err)
	}
	if err := e.st.SetActiveAccount(id); err != nil {
		e.t.Fatalf("set active: %v", err)
	}
}

func (e *testEnv) seedLive(id, username, streamID, key string) {
	e.t.Helper()
	e.seedAccount(id, username, new(true))
	if _, err := e.st.UpdateAccount(id, func(a *store.Account) error {
		a.Live = &store.LiveState{
			StreamID:     streamID,
			RTMP:         "rtmp://live.example/app",
			Key:          key,
			Title:        "Live Title",
			Category:     "Minecraft",
			CategoryID:   "123",
			AudienceType: "0",
			StartedAt:    "2026-12-20T12:00:00Z",
		}
		return nil
	}); err != nil {
		e.t.Fatalf("set live state: %v", err)
	}
}

func (e *testEnv) account(t *testing.T, id string) *store.Account {
	t.Helper()
	acct, err := e.st.GetAccount(id)
	if err != nil {
		t.Fatalf("get account %s: %v", id, err)
	}
	return acct
}

func decodeData(t *testing.T, env testEnvelope, v any) {
	t.Helper()
	if err := json.Unmarshal(env.Data, v); err != nil {
		t.Fatalf("decode data %s: %v", string(env.Data), err)
	}
}

var errFake = errors.New("fake failure")
