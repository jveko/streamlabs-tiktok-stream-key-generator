package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/auth"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/core"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/localtoken"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/streamlabs"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/update"
)

// fakeBackend is internally synchronized because core calls it from
// goroutines while tests inspect counters on the test goroutine.
type fakeBackend struct {
	mu sync.Mutex

	infos    map[string]*streamlabs.Info
	infoErr  error
	infoGate <-chan struct{}

	categories    []streamlabs.Category
	categoriesErr error
	searchGate    <-chan struct{}

	searchCalls   int
	searchQueries []string

	startResult *streamlabs.StartResult
	startErr    error
	startGate   <-chan struct{}
	startSeq    int
	startCalls  int
	startTitles []string
	startCatIDs []string
	startAuds   []string
	endErr      error
	endGate     <-chan struct{}
	endCalls    int
	endIDs      []string
}

type fakeAPI struct {
	token string
	b     *fakeBackend
}

func (b *fakeBackend) newAPI(token string) core.API { return &fakeAPI{token: token, b: b} }

func (b *fakeBackend) setInfo(token, username string, canLive *bool, status string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.infos == nil {
		b.infos = map[string]*streamlabs.Info{}
	}
	info := &streamlabs.Info{
		User:              streamlabs.User{Username: username, DisplayName: username},
		ApplicationStatus: streamlabs.ApplicationStatus{Status: status},
	}
	if canLive != nil {
		v := *canLive
		info.CanBeLive = &v
	}
	b.infos[token] = info
}

func (b *fakeBackend) setInfoErr(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.infoErr = err
}

func (b *fakeBackend) info(token string) (*streamlabs.Info, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.infoErr != nil {
		return nil, b.infoErr
	}
	src := b.infos[token]
	if src == nil {
		ok := true
		src = &streamlabs.Info{
			User:              streamlabs.User{Username: "user-" + token},
			ApplicationStatus: streamlabs.ApplicationStatus{Status: "approved"},
			CanBeLive:         &ok,
		}
	}
	cp := *src
	if src.CanBeLive != nil {
		v := *src.CanBeLive
		cp.CanBeLive = &v
	}
	if src.Reason != nil {
		v := *src.Reason
		cp.Reason = &v
	}
	return &cp, nil
}

func (f *fakeAPI) Info(ctx context.Context) (*streamlabs.Info, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := f.b.info(f.token)
	if err != nil {
		return nil, err
	}
	f.b.mu.Lock()
	gate := f.b.infoGate
	f.b.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return info, nil
}

func (f *fakeAPI) Search(ctx context.Context, query string) ([]streamlabs.Category, error) {
	f.b.mu.Lock()
	f.b.searchCalls++
	f.b.searchQueries = append(f.b.searchQueries, query)
	gate := f.b.searchGate
	err := f.b.categoriesErr
	cats := append([]streamlabs.Category(nil), f.b.categories...)
	f.b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return cats, nil
}

func (f *fakeAPI) Start(ctx context.Context, title, categoryID, audienceType string) (*streamlabs.StartResult, error) {
	f.b.mu.Lock()
	f.b.startCalls++
	f.b.startTitles = append(f.b.startTitles, title)
	f.b.startCatIDs = append(f.b.startCatIDs, categoryID)
	f.b.startAuds = append(f.b.startAuds, audienceType)
	gate := f.b.startGate
	f.b.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.b.mu.Lock()
	err := f.b.startErr
	var res *streamlabs.StartResult
	if err == nil {
		if f.b.startResult != nil {
			cp := *f.b.startResult
			res = &cp
		} else {
			f.b.startSeq++
			res = &streamlabs.StartResult{
				ID:   fmt.Sprintf("stream-%s-%d", f.token, f.b.startSeq),
				RTMP: "rtmp://live.example/app/" + f.token,
				Key:  fmt.Sprintf("key-%s-%d", f.token, f.b.startSeq),
			}
		}
	}
	f.b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (f *fakeAPI) End(ctx context.Context, streamID string) error {
	f.b.mu.Lock()
	f.b.endCalls++
	f.b.endIDs = append(f.b.endIDs, streamID)
	err := f.b.endErr
	gate := f.b.endGate
	f.b.mu.Unlock()
	if err != nil {
		return err
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (b *fakeBackend) setInfoGate(gate <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.infoGate = gate
}

func (b *fakeBackend) setCategories(cats ...streamlabs.Category) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.categories = append([]streamlabs.Category(nil), cats...)
}

func (b *fakeBackend) setSearchGate(gate <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.searchGate = gate
}

func (b *fakeBackend) setStartGate(gate <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.startGate = gate
}

func (b *fakeBackend) setEndGate(gate <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.endGate = gate
}

func (b *fakeBackend) setStartResult(res *streamlabs.StartResult) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if res == nil {
		b.startResult = nil
		return
	}
	cp := *res
	b.startResult = &cp
}

func (b *fakeBackend) setStartErr(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.startErr = err
}

func (b *fakeBackend) setEndErr(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.endErr = err
}

func (b *fakeBackend) searchInfo() (int, []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.searchCalls, append([]string(nil), b.searchQueries...)
}

func (b *fakeBackend) startInfo() (int, []string, []string, []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.startCalls,
		append([]string(nil), b.startTitles...),
		append([]string(nil), b.startCatIDs...),
		append([]string(nil), b.startAuds...)
}

func (b *fakeBackend) endInfo() (int, []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.endCalls, append([]string(nil), b.endIDs...)
}

type harness struct {
	t   *testing.T
	st  *store.Store
	svc *core.Service
	fb  *fakeBackend

	opts guiOptions
	app  *app
	tt   *ui.Tester
	now  time.Time

	mu            sync.Mutex
	scanTokens    []string
	scanErr       error
	scanGate      <-chan struct{}
	scanCalls     int
	loginResult   *auth.ExchangeResult
	loginErr      error
	loginOnURL    string
	loginGate     <-chan struct{}
	loginCalls    int
	loginCfg      auth.Config
	loginOpts     auth.LoginOptions
	updateRelease *update.Release
	updateErr     error
	updateCalls   int
	updateCurrent string
	browserURLs   []string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir, store.WithoutKeyring())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	fb := &fakeBackend{infos: map[string]*streamlabs.Info{}}
	h := &harness{
		t:   t,
		st:  st,
		fb:  fb,
		now: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
	}
	h.svc = core.New(st)
	h.svc.NewAPI = fb.newAPI
	h.svc.ScanTokens = h.fakeScan
	h.svc.Now = h.nowTime

	h.opts = guiOptions{
		Version:     "0.1.0",
		Login:       h.fakeLogin,
		OpenBrowser: h.fakeOpenBrowser,
		CheckUpdate: h.fakeUpdate,
		Now:         h.nowTime,
	}
	return h
}

func (h *harness) nowTime() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *harness) advanceNow(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = h.now.Add(d)
}

func (h *harness) fakeScan(patterns []string) ([]string, localtoken.Stats, error) {
	h.mu.Lock()
	h.scanCalls++
	err := h.scanErr
	tokens := append([]string(nil), h.scanTokens...)
	gate := h.scanGate
	h.mu.Unlock()
	if err != nil {
		return nil, localtoken.Stats{}, err
	}
	if gate != nil {
		<-gate
	}
	return tokens, localtoken.Stats{FilesScanned: 1, FilesMatched: len(tokens)}, nil
}

func (h *harness) setScanGate(gate <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.scanGate = gate
}

func (h *harness) setInfoGate(gate <-chan struct{}) {
	h.fb.setInfoGate(gate)
}

func (h *harness) fakeLogin(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error) {
	h.mu.Lock()
	h.loginCalls++
	h.loginCfg = cfg
	h.loginOpts = opts
	err := h.loginErr
	var res *auth.ExchangeResult
	if h.loginResult != nil {
		cp := *h.loginResult
		res = &cp
	}
	urlText := h.loginOnURL
	gate := h.loginGate
	h.mu.Unlock()
	if urlText != "" && opts.OnURL != nil {
		opts.OnURL(urlText)
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, errors.New("no fake login result configured")
	}
	return res, nil
}

func (h *harness) setLoginOnURL(url string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loginOnURL = url
}

func (h *harness) setLoginGate(gate <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loginGate = gate
}

func (h *harness) fakeOpenBrowser(url string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.browserURLs = append(h.browserURLs, url)
	return nil
}

func (h *harness) fakeUpdate(ctx context.Context, current string) (*update.Release, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.updateCalls++
	h.updateCurrent = current
	if h.updateErr != nil {
		return nil, h.updateErr
	}
	if h.updateRelease == nil {
		return nil, errors.New("no fake release configured")
	}
	cp := *h.updateRelease
	return &cp, nil
}

func (h *harness) setScanTokens(tokens ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.scanTokens = append([]string(nil), tokens...)
}

func (h *harness) setLoginResult(res *auth.ExchangeResult) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if res == nil {
		h.loginResult = nil
		return
	}
	cp := *res
	h.loginResult = &cp
}

func (h *harness) setLoginErr(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loginErr = err
}

func (h *harness) loginSnapshot() (int, auth.Config, auth.LoginOptions) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.loginCalls, h.loginCfg, h.loginOpts
}

func (h *harness) setUpdateRelease(rel *update.Release) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if rel == nil {
		h.updateRelease = nil
		return
	}
	cp := *rel
	h.updateRelease = &cp
}

func (h *harness) setUpdateErr(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.updateErr = err
}

func (h *harness) updateSnapshot() (int, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.updateCalls, h.updateCurrent
}

func (h *harness) browserSnapshot() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.browserURLs...)
}

func (h *harness) seedInfo(token, username string, canLive *bool, status string) {
	h.fb.setInfo(token, username, canLive, status)
}

func (h *harness) seedAccount(token, username, label string, canLive *bool, status string) store.Account {
	h.t.Helper()
	h.fb.setInfo(token, username, canLive, status)
	added, err := h.svc.AddAccount(context.Background(), token, core.AddOptions{Label: label, Source: "token"})
	if err != nil {
		h.t.Fatalf("seed account %s: %v", username, err)
	}
	return added.Account
}

func (h *harness) setDefaults(id string, defaults store.Defaults) {
	h.t.Helper()
	if _, err := h.st.UpdateAccount(id, func(a *store.Account) error {
		a.Defaults = defaults
		return nil
	}); err != nil {
		h.t.Fatalf("set defaults: %v", err)
	}
}

func (h *harness) setLive(id string, live *store.LiveState) {
	h.t.Helper()
	if _, err := h.st.UpdateAccount(id, func(a *store.Account) error {
		a.Live = live
		return nil
	}); err != nil {
		h.t.Fatalf("set live: %v", err)
	}
}

func (h *harness) start(initial string) {
	h.t.Helper()
	opts := h.opts
	opts.InitialAccount = initial
	h.app = newApp(h.svc, opts)
	h.tt = ui.NewTester(h.app.view, guiWindowWidth, guiWindowHeight)
	h.t.Cleanup(h.tt.Close)
	h.tt.Frame()
}

func (h *harness) waitFor(desc string, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.tt.Frame()
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s; texts: %q", desc, h.tt.Texts())
		}
		runtime.Gosched()
	}
}

func (h *harness) waitToken() {
	h.t.Helper()
	h.waitFor("token presence", func() bool {
		return h.app.selectedID.Peek() != "" && h.app.hasToken.Peek()
	})
}

func (h *harness) dialogInfo(name string) (ui.AccessInfo, bool) {
	if info, ok := h.tt.AccessByRole(ui.RoleDialog, name); ok {
		return info, true
	}
	return h.tt.AccessByRole(ui.RoleAlertDialog, name)
}

func (h *harness) waitDialog(name string) {
	h.t.Helper()
	h.waitFor("dialog "+name, func() bool {
		_, ok := h.dialogInfo(name)
		return ok
	})
}

func (h *harness) fieldInfo(name string) ui.AccessInfo {
	h.t.Helper()
	if info, ok := h.tt.AccessByRole(ui.RoleTextField, name); ok {
		return info
	}
	info, ok := h.tt.AccessNamed(name)
	if !ok {
		h.t.Fatalf("no accessible text field named %q; texts: %q", name, h.tt.Texts())
	}
	return info
}

func (h *harness) fieldValue(name string) string {
	h.t.Helper()
	return h.fieldInfo(name).Value
}

func (h *harness) button(name string) ui.AccessInfo {
	h.t.Helper()
	info, ok := h.tt.AccessByRole(ui.RoleButton, name)
	if !ok {
		h.t.Fatalf("no button named %q; texts: %q", name, h.tt.Texts())
	}
	return info
}

func (h *harness) click(name string) {
	h.t.Helper()
	if err := h.tt.Click(name); err != nil {
		h.t.Fatalf("click %q: %v", name, err)
	}
}

func (h *harness) focus(name string) {
	h.t.Helper()
	if err := h.tt.Focus(name); err == nil {
		return
	}
	if info, ok := h.tt.AccessByRole(ui.RoleTextField, name); ok && info.Bounds.W > 0 && info.Bounds.H > 0 {
		h.tt.ClickAt(info.Bounds.Center())
		if h.tt.Focused(name) {
			return
		}
	}
	h.t.Fatalf("focus %q failed; texts: %q", name, h.tt.Texts())
}

func (h *harness) openAdvanced() {
	h.t.Helper()
	if !h.app.advancedOpen.Peek() {
		h.click("Advanced: paste a token")
	}
}

func (h *harness) addTokenViaOnboarding(token, label string) {
	h.t.Helper()
	h.openAdvanced()
	h.focus("Access Token")
	h.tt.Type(token)
	if label != "" {
		h.focus("Account Label")
		h.tt.Type(label)
	}
	h.click("Add Token")
}

func (h *harness) goLiveSelected() {
	h.t.Helper()
	h.click("Go Live")
	h.waitDialog("Review your LIVE")
	h.click("Go Live Now")
	h.waitFor("selected account live", func() bool {
		acct := h.app.selected.Peek()
		return acct != nil && acct.Live != nil && !h.app.liveBusy.Peek()
	})
}

func (h *harness) assertNoSecret(secret string) {
	h.t.Helper()
	for _, text := range h.tt.Texts() {
		if strings.Contains(text, secret) {
			h.t.Errorf("secret %q leaked in shown text %q", secret, text)
		}
	}
	for _, a := range h.tt.AccessAll() {
		for _, text := range []string{a.Name, a.Value, a.Description, a.Placeholder} {
			if strings.Contains(text, secret) {
				h.t.Errorf("secret %q leaked in accessibility text %q", secret, text)
			}
		}
	}
}

func (h *harness) checkClean() {
	h.t.Helper()
	if u := h.tt.Untracked(); len(u) > 0 {
		h.t.Errorf("untracked reads: %v", u)
	}
	if s := h.tt.StaticEffects(); len(s) > 0 {
		h.t.Errorf("static effects: %v", s)
	}
	if w := h.tt.OwnedWrites(); len(w) > 0 {
		h.t.Errorf("owned writes: %v", w)
	}
	if w := h.tt.StoreWrites(); len(w) > 0 {
		h.t.Errorf("store writes: %v", w)
	}
}

func TestInitialEmptyState(t *testing.T) {
	h := newHarness(t)
	h.start("")

	for _, want := range []string{
		"Connect your first account",
		"This app uses your Streamlabs login to create TikTok LIVE stream keys. Your token stays on this computer.",
		"No account selected",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("missing onboarding text %q; texts: %q", want, h.tt.Texts())
		}
	}
	for _, name := range []string{"Sign in with browser", "Import from Streamlabs Desktop", "Advanced: paste a token"} {
		if h.button(name).Disabled {
			t.Errorf("%s should be enabled", name)
		}
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Go Live"); ok {
		t.Error("Go Live should not be present without accounts")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleHeading, "Connect your first account"); !ok {
		t.Error("missing onboarding heading")
	}
	if _, ok := h.dialogInfo(""); ok {
		t.Error("startup should not show a dialog")
	}
	h.checkClean()
}

func TestAddAccountTokenFlow(t *testing.T) {
	h := newHarness(t)
	const token = "tok-main-secret-value"
	h.seedInfo(token, "mainuser", new(true), "approved")
	h.start("")

	h.addTokenViaOnboarding(token, "Main")
	h.waitFor("account added", func() bool {
		return h.app.selectedID.Peek() != "" &&
			h.tt.HasText("Account added: Main") &&
			h.tt.HasText("@mainuser") &&
			h.tt.HasText("Eligible") &&
			h.tt.HasText("Ready to go live.")
	})
	h.waitToken()

	if h.tt.HasText("Connect your first account") {
		t.Error("onboarding still shown after adding an account")
	}
	if h.app.tokenDraft.Peek() != "" {
		t.Errorf("token draft not cleared: %q", h.app.tokenDraft.Peek())
	}
	if !h.tt.HasExactText("Account added: Main") {
		t.Errorf("success notice should not include warning text; texts: %q", h.tt.Texts())
	}
	warning := "token stored in a fallback file because the system keyring is unavailable"
	if !h.tt.HasExactText(warning) {
		t.Errorf("keyring fallback warning not shown in its own warning notice; texts: %q", h.tt.Texts())
	}
	h.assertNoSecret(token)

	accounts, err := h.st.ListAccounts()
	if err != nil || len(accounts) != 1 {
		t.Fatalf("accounts: %v (err %v)", accounts, err)
	}
	id := accounts[0].ID
	if accounts[0].Label != "Main" || accounts[0].Identity.Username != "mainuser" {
		t.Errorf("stored account = %+v", accounts[0])
	}
	if tok, err := h.st.Token(id); err != nil || tok != token {
		t.Errorf("stored token = %q, %v", tok, err)
	}
	active, _ := h.st.ActiveAccount()
	if active != id {
		t.Errorf("active account = %q, want %q", active, id)
	}
	if h.button("Go Live").Disabled {
		t.Error("Go Live should be enabled for a token-backed eligible account")
	}
	if !h.button("End Live").Disabled {
		t.Error("End Live should be disabled before going live")
	}
	if h.button("Save Defaults").Disabled {
		t.Error("Save Defaults should be enabled for an account with a token")
	}
	h.checkClean()
}

func TestAddTokenValidationAssociatesFieldError(t *testing.T) {
	h := newHarness(t)
	h.start("")
	h.openAdvanced()
	h.click("Add Token")

	h.waitFor("token required error", func() bool { return h.tt.HasText("Token is required.") })
	field := h.fieldInfo("Access Token")
	if !field.Invalid {
		t.Errorf("Access Token should be marked invalid: %+v", field)
	}
	if !strings.Contains(field.Description, "Token is required.") {
		t.Errorf("Access Token description = %q, want field error", field.Description)
	}
	if accounts, _ := h.st.ListAccounts(); len(accounts) != 0 {
		t.Errorf("accounts created with empty token: %v", accounts)
	}

	h.focus("Access Token")
	h.tt.Type("tok-later")
	if h.fieldInfo("Access Token").Invalid {
		t.Error("typing a token should clear the invalid state")
	}
	h.checkClean()
}

func TestAddIneligibleAccountShowsStatusAndDisablesGoLive(t *testing.T) {
	h := newHarness(t)
	const token = "tok-ineligible"
	h.seedInfo(token, "nolive", new(false), "rejected")
	h.start("")

	h.addTokenViaOnboarding(token, "")
	h.waitFor("ineligible account added", func() bool {
		return h.tt.HasText("This account can't go live: TikTok LIVE access isn't approved.") &&
			h.tt.HasText("@nolive") &&
			h.tt.HasText("Not eligible")
	})
	h.waitToken()
	if !h.button("Go Live").Disabled {
		t.Error("Go Live should be disabled for an ineligible account")
	}
	desc := h.button("Go Live").Description
	if !strings.Contains(desc, "can't go live") {
		t.Errorf("Go Live tooltip/description = %q, want disabled reason", desc)
	}
	if !h.tt.HasText("account is not eligible to go live on TikTok") {
		t.Errorf("missing eligibility warning notice; texts: %q", h.tt.Texts())
	}
	h.assertNoSecret(token)
	h.checkClean()
}

func TestOnboardingImportFromStreamlabsDesktop(t *testing.T) {
	h := newHarness(t)
	const tok1 = "tok-local-one"
	const tok2 = "tok-local-two"
	h.seedInfo(tok1, "localone", new(true), "approved")
	h.seedInfo(tok2, "localtwo", new(true), "approved")
	h.setScanTokens(tok1, tok2)
	h.start("")

	h.click("Import from Streamlabs Desktop")
	h.waitFor("local accounts loaded", func() bool {
		return h.tt.HasText("Loaded 2 account(s) from Streamlabs Desktop.") &&
			h.tt.HasText("@localone") &&
			h.tt.HasText("@localtwo")
	})
	h.waitToken()

	accounts, err := h.st.ListAccounts()
	if err != nil || len(accounts) != 2 {
		t.Fatalf("accounts = %v (err %v)", accounts, err)
	}
	active, _ := h.st.ActiveAccount()
	if active == "" {
		t.Error("first imported account was not made active")
	}
	if h.app.selectedID.Peek() != active {
		t.Errorf("selected %q, want imported %q", h.app.selectedID.Peek(), active)
	}
	h.assertNoSecret(tok1)
	h.assertNoSecret(tok2)
	if h.button("Go Live").Disabled {
		t.Error("Go Live should be enabled after import")
	}
	h.checkClean()
}

func TestLoginOnboardingPendingCancelCopyOpenAndRetry(t *testing.T) {
	h := newHarness(t)
	const loginURL = "https://streamlabs.com/slobs/login?state=abc&code_challenge=xyz"
	h.setLoginOnURL(loginURL)
	gate := make(chan struct{})
	h.setLoginGate(gate)
	h.start("")

	h.click("Sign in with browser")
	h.waitFor("login URL shown", func() bool {
		info, ok := h.tt.AccessByRole(ui.RoleTextField, "Login URL")
		return h.app.loginBusy.Peek() &&
			h.tt.HasText("Waiting for browser sign-in…") &&
			ok && info.Value == loginURL
	})
	loginField := h.fieldInfo("Login URL")
	if !loginField.ReadOnly {
		t.Error("Login URL field should be read-only")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleProgress, "Waiting for browser sign-in"); !ok {
		t.Error("missing pending login spinner")
	}
	for _, name := range []string{"Copy Login Link", "Open Login Link", "Cancel Login"} {
		if _, ok := h.tt.AccessByRole(ui.RoleButton, name); !ok {
			t.Errorf("missing pending login button %q", name)
		}
	}
	if !h.button("Sign in with browser").Disabled {
		t.Error("Sign in with browser should be disabled while pending")
	}
	if !h.button("Import from Streamlabs Desktop").Disabled {
		t.Error("Import should be disabled while login is pending")
	}

	h.click("Copy Login Link")
	if got := h.tt.Clipboard(); got != loginURL {
		t.Errorf("clipboard after Copy Login Link = %q", got)
	}
	if !h.tt.HasText("Login link copied.") {
		t.Error("missing copy login toast")
	}
	h.click("Open Login Link")
	urls := h.tt.OpenedURLs()
	if len(urls) != 1 || urls[0] != loginURL {
		t.Errorf("opened URLs = %v", urls)
	}

	h.click("Cancel Login")
	h.waitFor("login cancelled", func() bool {
		return !h.app.loginBusy.Peek() && h.tt.HasText("Login cancelled.")
	})
	if _, ok := h.tt.AccessByRole(ui.RoleTextField, "Login URL"); ok {
		t.Error("login URL field still shown after cancel")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Cancel Login"); ok {
		t.Error("Cancel Login button still shown after cancel")
	}
	if h.button("Sign in with browser").Disabled {
		t.Error("Sign in with browser should be enabled after cancel")
	}

	const token = "tok-web-retry"
	h.seedInfo(token, "webretry", new(true), "approved")
	h.setLoginGate(nil)
	h.setLoginOnURL("")
	h.setLoginResult(&auth.ExchangeResult{
		Token:            token,
		PlatformID:       "pid-retry",
		PlatformUsername: "webretry",
	})
	h.click("Sign in with browser")
	h.waitFor("retry logged in", func() bool {
		return h.app.selectedID.Peek() != "" &&
			h.tt.HasText("Logged in: webretry") &&
			h.tt.HasText("@webretry") &&
			!h.app.loginBusy.Peek()
	})
	calls, _, _ := h.loginSnapshot()
	if calls != 2 {
		t.Errorf("login calls = %d, want 2", calls)
	}
	h.waitToken()
	accounts, err := h.st.ListAccounts()
	if err != nil || len(accounts) != 1 {
		t.Fatalf("accounts = %v (err %v)", accounts, err)
	}
	got := accounts[0]
	if got.Label != "" || got.Identity.Source != "web_login" || got.Identity.PlatformID != "pid-retry" || got.Identity.Username != "webretry" {
		t.Errorf("stored account = %+v", got)
	}
	h.assertNoSecret(token)
	h.checkClean()
	if gate != nil {
		close(gate)
	}
}

func TestLoginCompletionClearsPendingState(t *testing.T) {
	h := newHarness(t)
	const loginURL = "https://streamlabs.com/slobs/login?state=complete"
	const token = "tok-web-complete"
	h.seedInfo(token, "webdone", new(true), "approved")
	h.setLoginOnURL(loginURL)
	h.setLoginResult(&auth.ExchangeResult{
		Token:            token,
		PlatformID:       "pid-done",
		PlatformUsername: "webdone",
	})
	gate := make(chan struct{})
	h.setLoginGate(gate)
	h.start("")

	h.click("Sign in with browser")
	h.waitFor("login URL shown", func() bool {
		info, ok := h.tt.AccessByRole(ui.RoleTextField, "Login URL")
		return h.app.loginBusy.Peek() && ok && info.Value == loginURL
	})
	close(gate)
	h.waitFor("login completed", func() bool {
		return h.tt.HasText("Logged in: webdone") &&
			!h.app.loginBusy.Peek() &&
			h.app.loginURL.Peek() == ""
	})
	if _, ok := h.tt.AccessByRole(ui.RoleTextField, "Login URL"); ok {
		t.Error("login URL field still shown after completion")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Cancel Login"); ok {
		t.Error("Cancel Login button still shown after completion")
	}
}

func TestLoginFailureShowsInlineError(t *testing.T) {
	h := newHarness(t)
	h.setLoginErr(apperr.New(apperr.CodeAuthRequired, "login was cancelled"))
	h.start("")

	h.click("Sign in with browser")
	h.waitFor("login error", func() bool { return h.tt.HasText("login was cancelled") })
	if h.app.loginBusy.Peek() {
		t.Error("login busy stuck true")
	}
	if h.button("Sign in with browser").Disabled {
		t.Error("Sign in with browser should be enabled again after failure")
	}
	accounts, _ := h.st.ListAccounts()
	if len(accounts) != 0 {
		t.Errorf("accounts created on failed login: %v", accounts)
	}
	h.checkClean()
}

func TestAddAccountDialogAndResetOnClose(t *testing.T) {
	h := newHarness(t)
	h.seedAccount("tok-first", "first", "Main", new(true), "approved")
	h.start("")
	h.waitToken()

	h.click("Add Account")
	h.waitDialog("Add Account")
	for _, name := range []string{"Sign in with browser", "Import from Streamlabs Desktop", "Advanced: paste a token", "Close"} {
		if _, ok := h.tt.AccessByRole(ui.RoleButton, name); !ok {
			t.Errorf("Add Account dialog missing button %q", name)
		}
	}

	h.openAdvanced()
	h.click("Add Token")
	h.waitFor("dialog validation error", func() bool { return h.tt.HasText("Token is required.") })
	h.focus("Access Token")
	h.tt.Type("draft-secret-token")
	h.click("Close")
	h.waitFor("add dialog closed", func() bool {
		_, ok := h.dialogInfo("Add Account")
		return !ok
	})
	if h.app.tokenDraft.Peek() != "" || h.app.tokenFieldErr.Peek() != "" {
		t.Errorf("draft/error not reset on close: token=%q err=%q", h.app.tokenDraft.Peek(), h.app.tokenFieldErr.Peek())
	}
	h.assertNoSecret("draft-secret-token")

	h.click("Add Account")
	h.waitDialog("Add Account")
	if h.tt.HasText("Token is required.") {
		t.Error("stale validation error shown after reopening dialog")
	}
	if h.app.advancedOpen.Peek() {
		t.Error("advanced section should reset closed on dialog close")
	}

	const token = "tok-second-secret"
	h.seedInfo(token, "second", new(true), "approved")
	h.openAdvanced()
	h.focus("Access Token")
	h.tt.Type(token)
	h.focus("Account Label")
	h.tt.Type("Second")
	h.click("Add Token")
	h.waitFor("second account added", func() bool {
		_, open := h.dialogInfo("Add Account")
		return !open &&
			h.tt.HasText("Account added: Second") &&
			h.tt.HasText("@second")
	})
	accounts, _ := h.st.ListAccounts()
	if len(accounts) != 2 {
		t.Fatalf("accounts after dialog add = %d, want 2", len(accounts))
	}
	if accounts[0].Label != "Main" || accounts[1].Label != "Second" {
		t.Errorf("account row order changed: %+v", accounts)
	}
	h.assertNoSecret(token)
	h.checkClean()
}

func TestAddAccountDialogCancelsPendingLoginOnClose(t *testing.T) {
	h := newHarness(t)
	h.seedAccount("tok-first", "first", "Main", new(true), "approved")
	const loginURL = "https://streamlabs.com/slobs/login?state=dialog"
	gate := make(chan struct{})
	h.start("")
	h.waitToken()
	h.setLoginOnURL(loginURL)
	h.setLoginGate(gate)

	h.click("Add Account")
	h.waitDialog("Add Account")
	h.click("Sign in with browser")
	h.waitFor("dialog login pending", func() bool {
		info, ok := h.tt.AccessByRole(ui.RoleTextField, "Login URL")
		return h.app.loginBusy.Peek() && h.tt.HasText("Waiting for browser sign-in…") && ok && info.Value == loginURL
	})
	h.click("Close")
	h.waitFor("dialog closed and login cancelled", func() bool {
		_, open := h.dialogInfo("Add Account")
		return !open && !h.app.loginBusy.Peek() && h.app.loginURL.Peek() == ""
	})
	h.click("Add Account")
	h.waitDialog("Add Account")
	if h.tt.HasText("Waiting for browser sign-in…") {
		t.Error("pending login still shown after closing dialog")
	}
	if h.app.loginBusy.Peek() {
		t.Error("login still busy after closing dialog")
	}
	h.click("Close")
	close(gate)
	h.checkClean()
}

func TestAccountSwitchingLoadsDefaults(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-a", "alice", "Main", new(true), "approved")
	b := h.seedAccount("tok-b", "bob", "Alt", new(true), "approved")
	h.setDefaults(a.ID, store.Defaults{
		Title:        "Alice Title",
		Category:     "Just Chatting",
		CategoryID:   "509658",
		AudienceType: "1",
	})
	h.setDefaults(b.ID, store.Defaults{
		Title:        "Bob Title",
		Category:     "Chess",
		CategoryID:   "743",
		AudienceType: "0",
	})
	h.start("")
	h.waitToken()

	if got := h.fieldValue("Stream Title"); got != "Alice Title" {
		t.Errorf("initial title = %q", got)
	}
	if !h.tt.Checked("Enable mature content") {
		t.Error("initial mature checkbox should be checked")
	}

	h.click("Account: Alt")
	h.waitFor("selected alt", func() bool { return h.app.selectedID.Peek() == b.ID })
	if got := h.fieldValue("Stream Title"); got != "Bob Title" {
		t.Errorf("alt title = %q", got)
	}
	if got := h.fieldValue("Category"); got != "Chess" {
		t.Errorf("alt category = %q", got)
	}
	if h.app.categoryID.Peek() != "743" {
		t.Errorf("alt category id = %q", h.app.categoryID.Peek())
	}
	if h.tt.Checked("Enable mature content") {
		t.Error("alt mature checkbox should be unchecked")
	}
	if row, ok := h.tt.AccessNamed("Account: Alt"); !ok || !row.Selected {
		t.Errorf("Alt row selected state = %+v (ok %v)", row, ok)
	}

	h.click("Account: Main")
	h.waitFor("selected main", func() bool { return h.app.selectedID.Peek() == a.ID })
	if got := h.fieldValue("Category"); got != "Just Chatting" {
		t.Errorf("main category = %q", got)
	}
	if h.app.categoryID.Peek() != "509658" {
		t.Errorf("main category id = %q", h.app.categoryID.Peek())
	}
	if !h.tt.Checked("Enable mature content") {
		t.Error("main mature checkbox should be checked again")
	}
	h.checkClean()
}

func TestKeyboardAccountListSelection(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-a", "alice", "Alpha", new(true), "approved")
	b := h.seedAccount("tok-b", "bob", "Beta", new(true), "approved")
	c := h.seedAccount("tok-c", "carol", "Gamma", new(true), "approved")
	h.start("")
	h.waitToken()

	if _, ok := h.tt.AccessByRole(ui.RoleList, "Accounts list"); !ok {
		t.Fatal("missing accessible account list")
	}
	h.focus("Accounts list")
	h.tt.Key(0, ui.KeyDown)
	h.waitFor("down selects Beta", func() bool { return h.app.selectedID.Peek() == b.ID })
	h.tt.Key(0, ui.KeyEnd)
	h.waitFor("end selects Gamma", func() bool { return h.app.selectedID.Peek() == c.ID })
	h.tt.Key(0, ui.KeyHome)
	h.waitFor("home selects Alpha", func() bool { return h.app.selectedID.Peek() == a.ID })
	h.tt.Key(0, ui.KeyUp)
	h.waitFor("up keeps first", func() bool { return h.app.selectedID.Peek() == a.ID })
	h.tt.Key(0, ui.KeyDown)
	h.waitFor("down selects Beta again", func() bool { return h.app.selectedID.Peek() == b.ID })
	if got := h.fieldValue("Stream Title"); got != "" {
		t.Errorf("title after keyboard switch = %q", got)
	}

	selected := 0
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleListItem && strings.HasPrefix(info.Name, "Account: ") {
			if info.Selected {
				selected++
			}
		}
	}
	if selected != 1 {
		t.Errorf("selected list rows = %d, want 1", selected)
	}
	h.checkClean()
}

func TestInitialAccountSelection(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-a", "alice", "Main", new(true), "approved")
	b := h.seedAccount("tok-b", "bob", "Alt", new(true), "approved")
	h.setDefaults(a.ID, store.Defaults{Title: "Alice Title"})
	h.setDefaults(b.ID, store.Defaults{Title: "Bob Title"})
	h.start("Alt")

	if h.app.selectedID.Peek() != b.ID {
		t.Errorf("selected = %q, want %q", h.app.selectedID.Peek(), b.ID)
	}
	if got := h.fieldValue("Stream Title"); got != "Bob Title" {
		t.Errorf("title = %q", got)
	}
	if h.app.activeID.Peek() != a.ID {
		t.Errorf("initial selection changed active account to %q", h.app.activeID.Peek())
	}
	h.checkClean()
}

func TestCategorySearchSuggestionClickAndEditClearsID(t *testing.T) {
	h := newHarness(t)
	h.seedAccount("tok-cat", "catuser", "Main", new(true), "approved")
	h.fb.setCategories(
		streamlabs.Category{FullName: "Just Chatting", GameMaskID: "509658"},
		streamlabs.Category{FullName: "Other", Synthetic: true},
	)
	h.start("")
	h.waitToken()

	h.click("Search")
	if !h.tt.HasText("Enter a category name to search.") {
		t.Errorf("empty search should show inline error; texts: %q", h.tt.Texts())
	}

	h.focus("Category")
	h.tt.Type("just")
	h.click("Search")
	h.waitFor("suggestions shown", func() bool {
		return h.tt.HasText("Just Chatting") && h.tt.HasText("Other")
	})
	if _, queries := h.fb.searchInfo(); len(queries) == 0 || queries[len(queries)-1] != "just" {
		t.Errorf("search queries = %v", queries)
	}

	h.click("Just Chatting")
	if h.app.category.Peek() != "Just Chatting" || h.app.categoryID.Peek() != "509658" {
		t.Errorf("category = %q, id = %q", h.app.category.Peek(), h.app.categoryID.Peek())
	}
	if got := h.fieldValue("Category"); got != "Just Chatting" {
		t.Errorf("category field = %q", got)
	}
	if !h.tt.HasText("Selected category: Just Chatting") {
		t.Errorf("selected category not shown persistently; texts: %q", h.tt.Texts())
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Other"); ok {
		t.Error("suggestions should clear after choosing a category")
	}

	h.focus("Category")
	h.tt.Type(" Game")
	h.click("Search")
	h.waitFor("suggestions shown again", func() bool { return h.tt.HasText("Other") })
	h.click("Other")
	if h.app.category.Peek() != "Other" || h.app.categoryID.Peek() != "" {
		t.Errorf("Other category = %q, id = %q", h.app.category.Peek(), h.app.categoryID.Peek())
	}

	h.focus("Category")
	h.tt.Type("!")
	if h.app.categoryID.Peek() != "" {
		t.Errorf("editing category did not clear id: %q", h.app.categoryID.Peek())
	}
	h.checkClean()
}

func TestStaleSearchIsCancelledOnAccountSwitch(t *testing.T) {
	h := newHarness(t)
	h.seedAccount("tok-a", "alice", "Main", new(true), "approved")
	b := h.seedAccount("tok-b", "bob", "Alt", new(true), "approved")
	h.fb.setCategories(streamlabs.Category{FullName: "Stale Game", GameMaskID: "1"})
	gate := make(chan struct{})
	h.fb.setSearchGate(gate)
	h.start("")
	h.waitToken()

	h.focus("Category")
	h.tt.Type("stale")
	h.click("Search")
	h.waitFor("search started", func() bool {
		calls, _ := h.fb.searchInfo()
		return calls >= 1
	})

	h.click("Account: Alt")
	if h.app.selectedID.Peek() != b.ID {
		t.Fatalf("selected = %q, want %q", h.app.selectedID.Peek(), b.ID)
	}
	h.waitFor("search cancelled", func() bool { return !h.app.searchBusy.Peek() })
	close(gate)
	h.tt.Frame()
	h.tt.Frame()
	if got := h.app.suggestions.Peek(); len(got) != 0 {
		t.Errorf("stale suggestions applied: %+v", got)
	}
	if h.tt.HasText("Stale Game") {
		t.Error("stale search result shown after switching accounts")
	}
	h.checkClean()
}

func TestCategoryEditCancelsStaleSearchAndClearsSuggestions(t *testing.T) {
	h := newHarness(t)
	h.seedAccount("tok-cat-edit", "catuser", "Main", new(true), "approved")
	h.fb.setCategories(streamlabs.Category{FullName: "Stale Game", GameMaskID: "1"})
	h.start("")

	h.focus("Category")
	h.tt.Type("game")
	h.click("Search")
	h.waitFor("suggestions shown", func() bool { return h.tt.HasText("Stale Game") })
	if got := h.app.suggestions.Peek(); len(got) != 1 {
		t.Fatalf("suggestions = %+v", got)
	}

	h.focus("Category")
	h.tt.Type("!")
	h.waitFor("suggestions cleared on edit", func() bool { return !h.tt.HasText("Stale Game") })
	if got := h.app.suggestions.Peek(); len(got) != 0 {
		t.Errorf("suggestions after edit = %+v", got)
	}

	gate := make(chan struct{})
	h.fb.setSearchGate(gate)
	h.click("Search")
	h.waitFor("blocked search started", func() bool {
		calls, _ := h.fb.searchInfo()
		return calls >= 2
	})
	h.focus("Category")
	h.tt.Type("x")
	if h.app.searchBusy.Peek() {
		t.Error("editing category did not clear search busy state")
	}
	close(gate)
	h.tt.Frame()
	h.tt.Frame()
	if h.tt.HasText("Stale Game") {
		t.Error("stale category suggestions appeared after editing the query")
	}
	if got := h.app.suggestions.Peek(); len(got) != 0 {
		t.Errorf("stale suggestions applied: %+v", got)
	}
	h.checkClean()
}

func TestGoLivePreflightAndLiveFlow(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-live", "liveuser", "Main", new(true), "approved")
	h.setDefaults(acct.ID, store.Defaults{
		Title:        "My Stream",
		Category:     "Just Chatting",
		CategoryID:   "509658",
		AudienceType: "0",
	})
	h.fb.setStartResult(&streamlabs.StartResult{
		ID:   "stream-123",
		RTMP: "rtmp://live.example/app",
		Key:  "super-secret-stream-key",
	})
	h.start("")
	h.waitToken()
	if h.button("Go Live").Disabled {
		t.Fatal("Go Live should be enabled before going live")
	}

	h.click("Go Live")
	h.waitDialog("Review your LIVE")
	if calls, _, _, _ := h.fb.startInfo(); calls != 0 {
		t.Fatalf("StartStream called before confirmation: %d", calls)
	}
	for _, want := range []string{
		"Main (@liveuser)",
		"My Stream",
		"Just Chatting",
		"Everyone",
		"Eligible",
		"Starts now. This creates a new TikTok LIVE room and generates a stream key; any previous key stops working.",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("review dialog missing %q; texts: %q", want, h.tt.Texts())
		}
	}
	if !h.button("Cancel").Focused {
		t.Error("review dialog should focus the safe Cancel button")
	}
	if h.button("Go Live Now").Disabled {
		t.Error("Go Live Now should be enabled")
	}

	h.click("Cancel")
	h.waitFor("review cancelled", func() bool {
		_, open := h.dialogInfo("Review your LIVE")
		return !open
	})
	if acct := h.app.selected.Peek(); acct == nil || acct.Live != nil {
		t.Error("account went live after cancelling preflight")
	}
	if h.button("Go Live").Disabled {
		t.Error("Go Live should remain enabled after cancelling preflight")
	}

	h.click("Go Live")
	h.waitDialog("Review your LIVE")
	h.tt.Key(0, ui.KeyEscape)
	h.waitFor("review escaped", func() bool {
		_, open := h.dialogInfo("Review your LIVE")
		return !open && h.app.review.Peek() == nil
	})
	if h.button("Go Live").Disabled {
		t.Error("Go Live should remain enabled after Escape closed preflight")
	}

	h.click("Go Live")
	h.waitDialog("Review your LIVE")
	h.click("Go Live Now")
	h.waitFor("stream live", func() bool {
		return h.tt.HasText("You're live. Paste the stream URL and key into your streaming software.") &&
			h.app.selected.Peek() != nil && h.app.selected.Peek().Live != nil &&
			!h.app.liveBusy.Peek()
	})
	if got := h.fieldValue("Stream URL"); got != "rtmp://live.example/app" {
		t.Errorf("stream URL field = %q", got)
	}
	keyField := h.fieldInfo("Stream Key")
	if !keyField.Password {
		t.Error("Stream Key should be masked by default")
	}
	if keyField.Value != "" {
		t.Errorf("masked Stream Key exposed value %q", keyField.Value)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Show"); !ok {
		t.Fatal("missing Show key button")
	}
	h.click("Show")
	h.waitFor("key revealed", func() bool {
		info := h.fieldInfo("Stream Key")
		return !info.Password && info.Value == "super-secret-stream-key"
	})
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Hide"); !ok {
		t.Error("Show button should switch to Hide")
	}
	h.click("Hide")
	h.waitFor("key masked again", func() bool { return h.fieldInfo("Stream Key").Password })

	if !h.button("Go Live").Disabled {
		t.Error("Go Live should be disabled while live")
	}
	if h.button("End Live").Disabled {
		t.Error("End Live should be enabled while live")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleTimer, "Live elapsed time"); !ok {
		t.Error("missing accessible LIVE elapsed timer")
	}
	if !h.tt.HasText("00:00:00") {
		t.Errorf("missing initial elapsed timer; texts: %q", h.tt.Texts())
	}
	stored, err := h.st.GetAccount(acct.ID)
	if err != nil || stored.Live == nil {
		t.Fatalf("stored live = %+v (err %v)", stored, err)
	}
	if stored.Live.StreamID != "stream-123" || stored.Live.RTMP != "rtmp://live.example/app" || stored.Live.Key != "super-secret-stream-key" {
		t.Errorf("stored live = %+v", stored.Live)
	}
	calls, titles, catIDs, auds := h.fb.startInfo()
	if calls != 1 || len(titles) != 1 || titles[0] != "My Stream" || catIDs[0] != "509658" || auds[0] != "0" {
		t.Errorf("start args: calls=%d titles=%v catIDs=%v auds=%v", calls, titles, catIDs, auds)
	}

	h.click("Copy URL")
	if got := h.tt.Clipboard(); got != "rtmp://live.example/app" {
		t.Errorf("clipboard after Copy URL = %q", got)
	}
	if !h.tt.HasText("Stream URL copied.") {
		t.Error("missing copy URL toast")
	}

	oldWrite := writeConcealedText
	t.Cleanup(func() { writeConcealedText = oldWrite })
	var concealedValue string
	writeConcealedText = func(text string) error {
		concealedValue = text
		h.tt.SetClipboard(text)
		return nil
	}
	h.click("Copy Key")
	if concealedValue != "super-secret-stream-key" {
		t.Errorf("concealed clipboard got %q", concealedValue)
	}
	if !h.tt.HasText("Stream key copied (concealed).") {
		t.Error("missing concealed copy toast")
	}

	h.click("Open Live Monitor")
	if urls := h.tt.OpenedURLs(); len(urls) != 1 || urls[0] != liveMonitorURL {
		t.Errorf("opened URLs after Open Live Monitor = %v", urls)
	}

	h.click("End Live")
	h.waitDialog("End LIVE?")
	for _, want := range []string{
		"Stream: My Stream — Main (@liveuser)",
		"Viewers are disconnected now. The stream key stops working; your next LIVE gets a new key.",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("End LIVE dialog missing %q; texts: %q", want, h.tt.Texts())
		}
	}
	if !h.button("Keep Streaming").Focused {
		t.Error("End LIVE dialog should focus Keep Streaming by default")
	}
	h.click("Keep Streaming")
	h.waitFor("end live cancelled", func() bool {
		_, open := h.dialogInfo("End LIVE?")
		return !open
	})
	if calls, _ := h.fb.endInfo(); calls != 0 {
		t.Errorf("StopStream called after Keep Streaming: %d", calls)
	}
	if h.app.selected.Peek() == nil || h.app.selected.Peek().Live == nil {
		t.Fatal("stream ended after Keep Streaming")
	}

	h.click("End Live")
	h.waitDialog("End LIVE?")
	h.click("End Live Now")
	h.waitFor("stream ended", func() bool {
		return h.tt.HasText("LIVE ended.") && h.app.selected.Peek() != nil && h.app.selected.Peek().Live == nil
	})
	if _, ok := h.tt.AccessByRole(ui.RoleTextField, "Stream URL"); ok {
		t.Error("Stream URL field still shown after LIVE ended")
	}
	stored, _ = h.st.GetAccount(acct.ID)
	if stored.Live != nil {
		t.Errorf("stored live after end = %+v", stored.Live)
	}
	if !h.button("End Live").Disabled {
		t.Error("End Live should be disabled after ending")
	}
	if h.button("Go Live").Disabled {
		t.Error("Go Live should be enabled after ending")
	}
	if calls, ids := h.fb.endInfo(); calls != 1 || len(ids) != 1 || ids[0] != "stream-123" {
		t.Errorf("end args: calls=%d ids=%v", calls, ids)
	}
	h.checkClean()
}

func TestGoLivePreflightErrorShowsInlineError(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-preview", "preview", "Main", new(true), "approved")
	h.setDefaults(acct.ID, store.Defaults{Title: "Title", Category: "Game", CategoryID: "1"})
	h.start("")
	h.waitToken()

	h.fb.setInfoErr(errors.New("preview service unavailable"))
	h.click("Go Live")
	h.waitFor("preview error", func() bool {
		return h.tt.HasText("preview service unavailable") && !h.app.previewBusy.Peek()
	})
	if _, ok := h.dialogInfo("Review your LIVE"); ok {
		t.Error("review dialog opened after preview failure")
	}
	if acct := h.app.selected.Peek(); acct == nil || acct.Live != nil {
		t.Error("account went live after preview failure")
	}
	if h.button("Go Live").Disabled {
		t.Error("Go Live should be enabled again after preview failure")
	}
	if calls, _, _, _ := h.fb.startInfo(); calls != 0 {
		t.Errorf("StartStream called after preview failure: %d", calls)
	}

	h.fb.setInfoErr(nil)
	h.fb.setInfo("tok-preview", "preview", new(false), "rejected")
	h.click("Go Live")
	h.waitFor("preflight eligibility error", func() bool {
		return h.tt.HasText("account is not eligible to go live on TikTok") && !h.app.previewBusy.Peek()
	})
	if _, ok := h.dialogInfo("Review your LIVE"); ok {
		t.Error("review dialog opened for an ineligible account")
	}
	h.checkClean()
}

func TestGoLiveStartErrorKeepsReviewDialog(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-fail", "failuser", "Main", new(true), "approved")
	h.setDefaults(acct.ID, store.Defaults{Title: "Title", Category: "Game", CategoryID: "1"})
	h.fb.setStartErr(apperr.New(apperr.CodeEligibilityDenied, "TikTok says you cannot go live"))
	h.start("")
	h.waitToken()

	h.click("Go Live")
	h.waitDialog("Review your LIVE")
	h.click("Go Live Now")
	h.waitFor("live error in dialog", func() bool {
		return h.tt.HasText("TikTok says you cannot go live") && !h.app.liveBusy.Peek()
	})
	if _, open := h.dialogInfo("Review your LIVE"); !open {
		t.Error("review dialog should stay open after StartStream failure")
	}
	if acct := h.app.selected.Peek(); acct == nil || acct.Live != nil {
		t.Error("live state set after failed start")
	}
	if h.button("Go Live Now").Disabled {
		t.Error("Go Live Now should be enabled again after failure")
	}
	h.click("Cancel")
	h.waitFor("review closed", func() bool {
		_, open := h.dialogInfo("Review your LIVE")
		return !open
	})
	if h.button("Go Live").Disabled {
		t.Error("Go Live should be enabled again after cancelling failed review")
	}
	h.checkClean()
}

func TestLiveTimerTicksAndRestoredSessionNote(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-restored", "restored", "Main", new(true), "approved")
	h.setDefaults(acct.ID, store.Defaults{Title: "Restored Stream", Category: "Game", CategoryID: "1"})
	h.setLive(acct.ID, &store.LiveState{
		StreamID:  "stream-restored",
		RTMP:      "rtmp://live.example/restored",
		Key:       "restored-key",
		Title:     "Restored Stream",
		Category:  "Game",
		StartedAt: "2026-12-20T11:00:00Z",
	})
	h.start("")
	h.waitToken()

	if !h.tt.HasText("Restored live session started 2026-12-20 11:00:00") {
		t.Errorf("missing restored live note; texts: %q", h.tt.Texts())
	}
	if !h.tt.HasText("01:00:00") {
		t.Errorf("restored timer = missing; texts: %q", h.tt.Texts())
	}
	if h.tt.Timers() == 0 {
		t.Error("expected LIVE timer to be scheduled")
	}
	if d, ok := h.tt.NextTimer(); !ok || d > time.Second+50*time.Millisecond {
		t.Errorf("next timer = %v (ok %v), want about 1s", d, ok)
	}

	h.advanceNow(2 * time.Second)
	h.tt.Advance(time.Second)
	h.waitFor("timer advanced", func() bool { return h.tt.HasText("01:00:02") })

	h.click("End Live")
	h.waitDialog("End LIVE?")
	h.click("End Live Now")
	h.waitFor("restored live ended", func() bool {
		acct := h.app.selected.Peek()
		return h.tt.HasText("LIVE ended.") && acct != nil && acct.Live == nil
	})
	h.tt.Advance(5 * time.Second)
	if n := h.tt.Timers(); n != 0 {
		t.Errorf("timers after LIVE cleanup and toast expiry = %d, want 0", n)
	}

	h.goLiveSelected()
	if h.tt.HasText("Restored live session started") {
		t.Error("restored session note still shown after starting a new LIVE")
	}
	h.checkClean()
}

func TestMaskedKeyRevealResetsOnAccountSwitchAndEnd(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-a", "alice", "Alpha", new(true), "approved")
	b := h.seedAccount("tok-b", "bob", "Beta", new(true), "approved")
	h.setLive(a.ID, &store.LiveState{
		StreamID: "stream-a", RTMP: "rtmp://live.example/a", Key: "key-a-secret",
		Title: "A", Category: "Game", StartedAt: "2026-12-20T12:00:00Z",
	})
	h.setLive(b.ID, &store.LiveState{
		StreamID: "stream-b", RTMP: "rtmp://live.example/b", Key: "key-b-secret",
		Title: "B", Category: "Game", StartedAt: "2026-12-20T12:00:00Z",
	})
	h.start("")
	h.waitToken()

	if !h.fieldInfo("Stream Key").Password {
		t.Fatal("Alpha stream key should start masked")
	}
	h.click("Show")
	h.waitFor("alpha key revealed", func() bool { return h.fieldInfo("Stream Key").Value == "key-a-secret" })

	h.click("Account: Beta")
	h.waitFor("beta selected", func() bool { return h.app.selectedID.Peek() == b.ID })
	if !h.fieldInfo("Stream Key").Password {
		t.Error("reveal state did not reset on account switch")
	}
	if h.app.revealKey.Peek() {
		t.Error("reveal signal did not reset on account switch")
	}
	h.click("Show")
	h.waitFor("beta key revealed", func() bool { return h.fieldInfo("Stream Key").Value == "key-b-secret" })

	h.click("Account: Alpha")
	h.waitFor("alpha selected", func() bool { return h.app.selectedID.Peek() == a.ID })
	if !h.fieldInfo("Stream Key").Password {
		t.Error("reveal state persisted when switching back to Alpha")
	}
	h.click("Show")
	h.waitFor("alpha key revealed again", func() bool { return h.fieldInfo("Stream Key").Value == "key-a-secret" })

	h.click("End Live")
	h.waitDialog("End LIVE?")
	h.click("End Live Now")
	h.waitFor("alpha live ended", func() bool {
		acct := h.app.selected.Peek()
		return acct != nil && acct.Live == nil
	})
	if h.app.revealKey.Peek() {
		t.Error("reveal signal did not reset after ending LIVE")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleTextField, "Stream Key"); ok {
		t.Error("stream key field still shown after ending LIVE")
	}
	h.checkClean()
}

func TestEndLiveCancelConfirmAndError(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-end", "ender", "Main", new(true), "approved")
	h.setDefaults(acct.ID, store.Defaults{Title: "Ending Stream", Category: "Game", CategoryID: "1"})
	h.setLive(acct.ID, &store.LiveState{
		StreamID: "stream-end", RTMP: "rtmp://live.example/end", Key: "end-key",
		Title: "Ending Stream", Category: "Game", StartedAt: "2026-12-20T12:00:00Z",
	})
	h.start("")
	h.waitToken()

	h.click("End Live")
	h.waitDialog("End LIVE?")
	h.tt.Key(0, ui.KeyEscape)
	h.waitFor("end dialog escaped", func() bool {
		_, open := h.dialogInfo("End LIVE?")
		return !open
	})
	if calls, _ := h.fb.endInfo(); calls != 0 {
		t.Errorf("StopStream called after Escape: %d", calls)
	}

	h.click("End Live")
	h.waitDialog("End LIVE?")
	h.click("Keep Streaming")
	h.waitFor("end live cancelled", func() bool {
		_, open := h.dialogInfo("End LIVE?")
		return !open
	})
	if calls, _ := h.fb.endInfo(); calls != 0 {
		t.Errorf("StopStream called after Keep Streaming: %d", calls)
	}

	h.fb.setEndErr(errors.New("TikTok end failed"))
	h.click("End Live")
	h.waitDialog("End LIVE?")
	h.click("End Live Now")
	h.waitFor("end live error", func() bool {
		return h.tt.HasText("TikTok end failed") && !h.app.stopBusy.Peek()
	})
	if stored, _ := h.st.GetAccount(acct.ID); stored == nil || stored.Live == nil {
		t.Error("live state cleared after failed StopStream")
	}
	if h.app.selected.Peek() == nil || h.app.selected.Peek().Live == nil {
		t.Error("selected live state cleared after failed StopStream")
	}
	if h.button("End Live").Disabled {
		t.Error("End Live should be enabled again after failure")
	}
	if got := h.fieldValue("Stream URL"); got != "rtmp://live.example/end" {
		t.Errorf("Stream URL after failed end = %q", got)
	}

	h.fb.setEndErr(nil)
	h.click("End Live")
	h.waitDialog("End LIVE?")
	h.click("End Live Now")
	h.waitFor("end live succeeded", func() bool {
		acct := h.app.selected.Peek()
		return h.tt.HasText("LIVE ended.") && acct != nil && acct.Live == nil
	})
	if calls, ids := h.fb.endInfo(); calls != 2 || len(ids) != 2 || ids[0] != "stream-end" || ids[1] != "stream-end" {
		t.Errorf("end calls=%d ids=%v", calls, ids)
	}
	if stored, _ := h.st.GetAccount(acct.ID); stored == nil || stored.Live != nil {
		t.Errorf("stored live after end = %+v", stored)
	}
	if h.button("Go Live").Disabled {
		t.Error("Go Live should be enabled after ending")
	}
	h.checkClean()
}

func TestRemoveAccountDialogCancelConfirmAndLiveRefusal(t *testing.T) {
	h := newHarness(t)
	h.seedAccount("tok-remove", "removeme", "Main", new(true), "approved")
	h.start("")
	h.waitToken()

	h.click("Remove")
	h.waitDialog("Remove account?")
	if !h.tt.HasText("Main (@removeme)") ||
		!h.tt.HasText("This deletes the saved token and settings for Main (@removeme) from this computer. Your Streamlabs and TikTok accounts are not affected.") {
		t.Errorf("remove dialog message missing; texts: %q", h.tt.Texts())
	}
	if !h.button("Cancel").Focused {
		t.Error("remove dialog should focus Cancel by default")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.waitFor("remove dialog escaped", func() bool {
		_, open := h.dialogInfo("Remove account?")
		return !open
	})
	if accounts, _ := h.st.ListAccounts(); len(accounts) != 1 {
		t.Fatal("account removed after Escape")
	}

	h.click("Remove")
	h.waitDialog("Remove account?")
	h.click("Cancel")
	h.waitFor("remove cancelled", func() bool {
		_, open := h.dialogInfo("Remove account?")
		return !open
	})
	if accounts, _ := h.st.ListAccounts(); len(accounts) != 1 {
		t.Fatal("account removed after Cancel")
	}

	h.click("Remove")
	h.waitDialog("Remove account?")
	h.click("Remove Account")
	h.waitFor("account removed", func() bool {
		return h.tt.HasText("Connect your first account") && h.tt.HasText("Account removed: Main (@removeme).")
	})
	if accounts, _ := h.st.ListAccounts(); len(accounts) != 0 {
		t.Errorf("accounts after remove = %v", accounts)
	}
	if h.app.selectedID.Peek() != "" {
		t.Errorf("selection after remove = %q", h.app.selectedID.Peek())
	}

	h2 := newHarness(t)
	live := h2.seedAccount("tok-live-remove", "liveremove", "Main", new(true), "approved")
	h2.setDefaults(live.ID, store.Defaults{Title: "Live Title", Category: "Game", CategoryID: "1"})
	h2.setLive(live.ID, &store.LiveState{
		StreamID: "stream-live-remove", RTMP: "rtmp://live.example/live", Key: "live-key",
		Title: "Live Title", Category: "Game", StartedAt: "2026-12-20T12:00:00Z",
	})
	h2.start("")
	h2.waitToken()
	h2.click("Remove")
	h2.waitFor("live remove refusal", func() bool {
		return h2.tt.HasText("Stop the live stream before removing this account.")
	})
	if _, open := h2.dialogInfo("Remove account?"); open {
		t.Error("remove dialog opened for live account")
	}
	if stored, _ := h2.st.GetAccount(live.ID); stored == nil || stored.Live == nil {
		t.Fatal("live account was removed despite refusal")
	}
	h2.click("End Live")
	h2.waitDialog("End LIVE?")
	h2.click("End Live Now")
	h2.waitFor("live ended before remove", func() bool {
		acct := h2.app.selected.Peek()
		return acct != nil && acct.Live == nil
	})
	h2.click("Remove")
	h2.waitDialog("Remove account?")
	h2.click("Remove Account")
	h2.waitFor("removed after end", func() bool {
		return h2.tt.HasText("Connect your first account") && h2.tt.HasText("Account removed: Main (@liveremove).")
	})
	h2.checkClean()
	h.checkClean()
}

func TestRefreshAccountUpdatesIdentityAndEligibility(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-refresh", "olduser", "Main", new(true), "approved")
	h.setDefaults(acct.ID, store.Defaults{
		Title:        "Keep Title",
		Category:     "Keep Category",
		CategoryID:   "9",
		AudienceType: "1",
	})
	h.start("")
	h.waitToken()

	h.fb.setInfo("tok-refresh", "newuser", new(false), "rejected")
	h.click("Refresh")
	h.waitFor("refreshed", func() bool {
		return h.tt.HasText("@newuser") &&
			h.tt.HasText("Not eligible") &&
			h.tt.HasText("Application status: rejected") &&
			h.tt.HasText("Account refreshed.") &&
			h.tt.HasText("@newuser · Not eligible")
	})
	if !h.tt.HasText("This account can't go live: TikTok LIVE access isn't approved.") {
		t.Error("missing ineligible status line after refresh")
	}
	stored, err := h.st.GetAccount(acct.ID)
	if err != nil {
		t.Fatalf("get account: %v", err)
	}
	if stored.Eligibility.CanBeLive == nil || *stored.Eligibility.CanBeLive {
		t.Errorf("eligibility canBeLive = %v", stored.Eligibility.CanBeLive)
	}
	if stored.Defaults.Title != "Keep Title" ||
		stored.Defaults.Category != "Keep Category" ||
		stored.Defaults.CategoryID != "9" ||
		stored.Defaults.AudienceType != "1" {
		t.Errorf("defaults changed on refresh: %+v", stored.Defaults)
	}
	if !h.button("Go Live").Disabled {
		t.Error("Go Live should be disabled after eligibility became false")
	}
	h.checkClean()
}

func TestMakeActiveAndInFlightGuards(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-one", "one", "Main", new(true), "approved")
	b := h.seedAccount("tok-two", "two", "Alt", new(true), "approved")
	h.start("")
	h.waitToken()

	if !h.button("Make Active").Disabled {
		t.Error("Make Active should be disabled for the active account")
	}
	h.click("Account: Alt")
	h.waitFor("alt selected", func() bool { return h.app.selectedID.Peek() == b.ID })
	h.waitToken()
	if h.app.activeID.Peek() != a.ID {
		t.Fatalf("active before set = %q, want %q", h.app.activeID.Peek(), a.ID)
	}
	if h.button("Make Active").Disabled {
		t.Fatal("Make Active should be enabled for a non-active account")
	}
	h.click("Make Active")
	h.waitFor("active changed", func() bool { return h.app.activeID.Peek() == b.ID })
	active, _ := h.st.ActiveAccount()
	if active != b.ID {
		t.Errorf("stored active = %q, want %q", active, b.ID)
	}
	if !h.tt.HasText("Active account updated.") {
		t.Error("missing active-account notice")
	}
	if !h.button("Make Active").Disabled {
		t.Error("Make Active should be disabled for the active account")
	}
	h.checkClean()

	h2 := newHarness(t)
	a2 := h2.seedAccount("tok-default-a", "alpha", "Main", new(true), "approved")
	b2 := h2.seedAccount("tok-default-b", "beta", "Alt", new(true), "approved")
	h2.start("")
	h2.waitToken()
	h2.click("Account: Alt")
	h2.waitFor("alt selected", func() bool { return h2.app.selectedID.Peek() == b2.ID })
	h2.waitToken()

	var mu sync.Mutex
	calls := 0
	gate := make(chan struct{})
	h2.app.setActiveAccount = func(id string) error {
		mu.Lock()
		calls++
		mu.Unlock()
		<-gate
		return h2.st.SetActiveAccount(id)
	}
	h2.click("Make Active")
	h2.waitFor("default write started", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return calls >= 1
	})
	if !h2.button("Make Active").Disabled {
		t.Error("Make Active should be disabled while the write is in flight")
	}
	h2.app.setDefault()
	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("set-default calls = %d, want 1", gotCalls)
	}

	h2.click("Account: Main")
	h2.waitFor("main selected", func() bool { return h2.app.selectedID.Peek() == a2.ID })
	close(gate)
	h2.waitFor("default write finished", func() bool { return !h2.app.defaultBusy.Peek() })

	active2, err := h2.st.ActiveAccount()
	if err != nil || active2 != b2.ID {
		t.Fatalf("stored active = %q (err %v), want %q", active2, err, b2.ID)
	}
	if h2.app.activeID.Peek() != b2.ID {
		t.Errorf("active marker = %q, want %q", h2.app.activeID.Peek(), b2.ID)
	}
	if h2.app.selectedID.Peek() != a2.ID {
		t.Errorf("selection changed to %q, want %q", h2.app.selectedID.Peek(), a2.ID)
	}
	if h2.app.accountNotice.Peek() != "" || h2.tt.HasText("Active account updated.") {
		t.Errorf("stale active-account notice on Main: %q", h2.app.accountNotice.Peek())
	}
	if h2.app.accountError.Peek() != "" {
		t.Errorf("stale active-account error on Main: %q", h2.app.accountError.Peek())
	}
	if h2.button("Make Active").Disabled {
		t.Error("Main should be selectable as active now that Alt is active")
	}
	h2.checkClean()
}

func TestSaveDefaultsPersistsDefaults(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-save", "saver", "Main", new(true), "approved")
	h.fb.setCategories(streamlabs.Category{FullName: "Just Chatting", GameMaskID: "509658"})
	h.start("")
	h.waitToken()

	h.focus("Stream Title")
	h.tt.Type("Saved Title")
	h.focus("Category")
	h.tt.Type("just")
	h.click("Search")
	h.waitFor("category suggestion", func() bool { return h.tt.HasText("Just Chatting") })
	h.click("Just Chatting")
	h.click("Enable mature content")
	if !h.app.mature.Peek() {
		t.Fatal("mature checkbox did not toggle")
	}

	h.click("Save Defaults")
	h.waitFor("config saved", func() bool { return h.tt.HasText("Saved for @saver.") })
	stored, err := h.st.GetAccount(acct.ID)
	if err != nil {
		t.Fatalf("get account: %v", err)
	}
	want := store.Defaults{
		Title:        "Saved Title",
		Category:     "Just Chatting",
		CategoryID:   "509658",
		AudienceType: "1",
	}
	if stored.Defaults != want {
		t.Errorf("defaults = %+v, want %+v", stored.Defaults, want)
	}
	h.checkClean()
}

func TestConcurrentAccountStreamIsolation(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-aa", "alpha", "Alpha", new(true), "approved")
	b := h.seedAccount("tok-bb", "beta", "Beta", new(true), "approved")
	h.setDefaults(a.ID, store.Defaults{Title: "Alpha Stream", Category: "Game A", CategoryID: "1"})
	h.setDefaults(b.ID, store.Defaults{Title: "Beta Stream", Category: "Game B", CategoryID: "2"})
	h.fb.setStartResult(&streamlabs.StartResult{
		ID: "stream-shared-id", RTMP: "rtmp://live.example/shared", Key: "shared-key",
	})
	h.start("")
	h.waitToken()

	h.goLiveSelected()
	rtmpA := h.fieldValue("Stream URL")
	if h.fieldInfo("Stream Key").Value != "" {
		t.Error("masked stream key exposed a value")
	}

	h.click("Account: Beta")
	h.waitFor("beta selected", func() bool { return h.app.selectedID.Peek() == b.ID })
	h.waitToken()
	if got := h.fieldValue("Stream Title"); got != "Beta Stream" {
		t.Errorf("beta title = %q", got)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleTextField, "Stream URL"); ok {
		t.Error("beta should not show stream credentials before its own stream starts")
	}
	if !h.button("End Live").Disabled {
		t.Error("beta End Live should be disabled before its own stream starts")
	}
	if h.button("Go Live").Disabled {
		t.Error("beta Go Live should be enabled")
	}

	h.fb.setStartResult(&streamlabs.StartResult{
		ID: "stream-beta", RTMP: "rtmp://live.example/beta", Key: "beta-key",
	})
	h.goLiveSelected()
	rtmpB := h.fieldValue("Stream URL")
	if rtmpB == "" || rtmpB == rtmpA {
		t.Errorf("streams not isolated: A=%q B=%q", rtmpA, rtmpB)
	}
	storedA, _ := h.st.GetAccount(a.ID)
	storedB, _ := h.st.GetAccount(b.ID)
	if storedA.Live == nil || storedB.Live == nil {
		t.Fatalf("both accounts should be live: A=%+v B=%+v", storedA.Live, storedB.Live)
	}

	h.click("Account: Alpha")
	h.waitFor("alpha selected", func() bool { return h.app.selectedID.Peek() == a.ID })
	h.waitToken()
	if got := h.fieldValue("Stream URL"); got != rtmpA {
		t.Errorf("alpha URL = %q, want %q", got, rtmpA)
	}
	if !h.fieldInfo("Stream Key").Password {
		t.Error("alpha key should be masked on return")
	}
	if h.button("End Live").Disabled {
		t.Error("alpha End Live should be enabled")
	}

	h.click("End Live")
	h.waitDialog("End LIVE?")
	h.click("End Live Now")
	h.waitFor("alpha ended", func() bool {
		stored, _ := h.st.GetAccount(a.ID)
		return stored.Live == nil && h.app.selected.Peek() != nil && h.app.selected.Peek().Live == nil
	})
	storedB, _ = h.st.GetAccount(b.ID)
	if storedB.Live == nil {
		t.Fatal("ending alpha cleared beta's live state")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleTextField, "Stream URL"); ok {
		t.Error("alpha URL field still shown after end")
	}

	h.click("Account: Beta")
	h.waitFor("beta selected again", func() bool { return h.app.selectedID.Peek() == b.ID })
	h.waitToken()
	if got := h.fieldValue("Stream URL"); got != rtmpB {
		t.Errorf("beta URL after alpha ended = %q, want %q", got, rtmpB)
	}
	if h.button("End Live").Disabled {
		t.Error("beta End Live should still be enabled")
	}
	h.checkClean()
}

func TestInFlightGoLiveReconcilesAfterSwitchAwayAndBack(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-inflight-a", "alpha", "Alpha", new(true), "approved")
	b := h.seedAccount("tok-inflight-b", "beta", "Beta", new(true), "approved")
	h.setDefaults(a.ID, store.Defaults{Title: "Alpha Title", Category: "Game", CategoryID: "1"})
	h.fb.setStartResult(&streamlabs.StartResult{
		ID:   "stream-inflight",
		RTMP: "rtmp://live.example/inflight",
		Key:  "inflight-key",
	})
	gate := make(chan struct{})
	h.fb.setStartGate(gate)
	h.start("")
	h.waitToken()

	h.click("Go Live")
	h.waitDialog("Review your LIVE")
	h.click("Go Live Now")
	h.waitFor("start in flight", func() bool {
		calls, _, _, _ := h.fb.startInfo()
		return calls >= 1
	})
	// A second confirm while busy must be ignored.
	h.app.confirmGoLive()
	if calls, _, _, _ := h.fb.startInfo(); calls != 1 {
		t.Fatalf("duplicate StartStream call while busy: %d", calls)
	}

	h.app.selectAccount(b.ID)
	h.waitFor("switched to beta", func() bool { return h.app.selectedID.Peek() == b.ID })
	h.app.selectAccount(a.ID)
	h.waitFor("switched back to alpha", func() bool { return h.app.selectedID.Peek() == a.ID })
	if _, ok := h.dialogInfo("Review your LIVE"); ok {
		t.Error("review dialog should close when switching accounts")
	}

	close(gate)
	h.waitFor("go live completed after switch", func() bool {
		acct := h.app.selected.Peek()
		return h.app.streamURL.Peek() == "rtmp://live.example/inflight" &&
			acct != nil && acct.Live != nil
	})
	if got := h.fieldValue("Stream URL"); got != "rtmp://live.example/inflight" {
		t.Errorf("stream URL field = %q", got)
	}
	if !h.fieldInfo("Stream Key").Password {
		t.Error("stream key should be masked after background start completion")
	}
	stored, err := h.st.GetAccount(a.ID)
	if err != nil || stored.Live == nil || stored.Live.Key != "inflight-key" {
		t.Fatalf("stored live = %+v (err %v)", stored, err)
	}
	if !h.button("Go Live").Disabled {
		t.Error("Go Live should be disabled while live")
	}
	if h.button("End Live").Disabled {
		t.Error("End Live should be enabled after completed start")
	}
	h.checkClean()
}

func TestInFlightEndLiveReconcilesAfterSwitchAwayAndBack(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-end-a", "alpha", "Alpha", new(true), "approved")
	b := h.seedAccount("tok-end-b", "beta", "Beta", new(true), "approved")
	h.setDefaults(a.ID, store.Defaults{Title: "Alpha Title", Category: "Game", CategoryID: "1"})
	h.setLive(a.ID, &store.LiveState{
		StreamID: "stream-end-inflight", RTMP: "rtmp://live.example/end-inflight",
		Key: "end-inflight-key", Title: "Alpha Title", Category: "Game",
		StartedAt: "2026-12-20T12:00:00Z",
	})
	h.start("")
	h.waitToken()

	gate := make(chan struct{})
	h.fb.setEndGate(gate)
	h.click("End Live")
	h.waitDialog("End LIVE?")
	h.click("End Live Now")
	h.waitFor("end in flight", func() bool {
		calls, _ := h.fb.endInfo()
		return calls >= 1
	})

	h.app.selectAccount(b.ID)
	h.waitFor("switched to beta", func() bool { return h.app.selectedID.Peek() == b.ID })
	h.app.selectAccount(a.ID)
	h.waitFor("switched back to alpha", func() bool { return h.app.selectedID.Peek() == a.ID })
	if got := h.fieldValue("Stream URL"); got != "rtmp://live.example/end-inflight" {
		t.Fatalf("stream URL while end is in flight = %q", got)
	}

	close(gate)
	h.waitFor("end live completed after switch", func() bool {
		acct := h.app.selected.Peek()
		return h.app.streamURL.Peek() == "" && acct != nil && acct.Live == nil
	})
	if _, ok := h.tt.AccessByRole(ui.RoleTextField, "Stream URL"); ok {
		t.Error("stream URL field after end should be gone")
	}
	stored, err := h.st.GetAccount(a.ID)
	if err != nil || stored.Live != nil {
		t.Fatalf("stored live after end = %+v (err %v)", stored, err)
	}
	if !h.button("End Live").Disabled {
		t.Error("End Live should be disabled after end completed")
	}
	if !h.tt.HasText("LIVE ended.") {
		t.Errorf("missing LIVE ended toast; texts: %q", h.tt.Texts())
	}
	h.checkClean()
}

func TestHelpDialogAndUpdateCheck(t *testing.T) {
	h := newHarness(t)
	updateURL := "https://example.com/releases/v0.2.0"
	h.setUpdateRelease(&update.Release{
		Current:         "0.1.0",
		Latest:          "0.2.0",
		UpdateAvailable: true,
		URL:             updateURL,
	})
	h.start("")

	h.click("Help")
	h.waitDialog("Help")
	if !h.tt.HasExactText(helpText) {
		t.Errorf("help text not shown; texts: %q", h.tt.Texts())
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Close Help"); !ok {
		t.Error("missing Close Help button")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.waitFor("help escaped", func() bool {
		_, open := h.dialogInfo("Help")
		return !open
	})
	if h.tt.HasExactText(helpText) {
		t.Error("help text still shown after Escape")
	}
	h.click("Help")
	h.waitDialog("Help")
	h.click("Close Help")
	h.waitFor("help closed", func() bool {
		_, open := h.dialogInfo("Help")
		return !open
	})
	if urls := h.tt.OpenedURLs(); len(urls) != 0 {
		t.Errorf("Help opened URLs: %v", urls)
	}

	h.click("Check for Updates")
	h.waitFor("update available", func() bool {
		return h.tt.HasText("Update available: 0.2.0 (current 0.1.0).")
	})
	calls, current := h.updateSnapshot()
	if calls != 1 || current != "0.1.0" {
		t.Errorf("update calls=%d current=%q", calls, current)
	}
	h.click("Open Update Page")
	urls := h.tt.OpenedURLs()
	if len(urls) != 1 || urls[0] != updateURL {
		t.Errorf("opened urls = %v", urls)
	}

	h.setUpdateRelease(&update.Release{Current: "0.1.0", Latest: "0.1.0", UpdateAvailable: false})
	h.click("Check for Updates")
	h.waitFor("up to date", func() bool {
		return h.tt.HasText("You are up to date (0.1.0).")
	})
	if h.tt.HasText("Update available: 0.2.0") {
		t.Error("stale update notice remained")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Open Update Page"); ok {
		t.Error("Open Update Page remained after up-to-date result")
	}

	h.setUpdateErr(errors.New("update service unavailable"))
	h.click("Check for Updates")
	h.waitFor("update error", func() bool { return h.tt.HasText("update service unavailable") })
	if h.app.updateBusy.Peek() {
		t.Error("update busy stuck true")
	}
	if h.button("Check for Updates").Disabled {
		t.Error("Check for Updates should be enabled again after failure")
	}
	if h.tt.HasText("You are up to date (0.1.0).") {
		t.Error("stale up-to-date notice remained after error")
	}
	h.checkClean()
}

func TestInitialStoreLoadErrorStaysVisible(t *testing.T) {
	h := newHarness(t)
	// Replace the accounts directory with a regular file so os.ReadDir fails
	// portably instead of relying on POSIX directory permission bits.
	accountsDir := filepath.Join(h.st.Dir(), "accounts")
	if err := os.RemoveAll(accountsDir); err != nil {
		t.Fatalf("remove accounts dir: %v", err)
	}
	if err := os.WriteFile(accountsDir, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("replace accounts dir with file: %v", err)
	}

	h.start("")
	if !h.tt.HasText("cannot list accounts") {
		t.Errorf("initial store error not shown; texts: %q", h.tt.Texts())
	}
	h.checkClean()
}

func TestAnnouncementsForKeyEvents(t *testing.T) {
	h := newHarness(t)
	const token = "tok-announce"
	h.seedInfo(token, "announce", new(true), "approved")
	h.start("")

	h.tt.UseScreenReader()
	h.addTokenViaOnboarding(token, "Main")
	h.waitFor("account added", func() bool { return h.tt.HasText("Account added: Main") })
	h.waitToken()
	got := strings.Join(h.tt.Announcements(), " | ")
	if !strings.Contains(got, "Account added: Main") {
		t.Errorf("missing account added announcement: %q", got)
	}
	warning := "token stored in a fallback file because the system keyring is unavailable"
	if !strings.Contains(got, warning) {
		t.Errorf("missing keyring fallback announcement: %q", got)
	}

	acct := h.app.selected.Peek()
	h.setDefaults(acct.ID, store.Defaults{Title: "Stream", Category: "Game", CategoryID: "1"})
	h.fb.setStartResult(&streamlabs.StartResult{
		ID: "stream-announce", RTMP: "rtmp://live.example/announce", Key: "announce-key",
	})
	h.tt.UseScreenReader()
	h.goLiveSelected()
	got = strings.Join(h.tt.Announcements(), " | ")
	if !strings.Contains(got, "You are live.") {
		t.Errorf("missing LIVE start announcement: %q", got)
	}

	h.tt.UseScreenReader()
	h.click("Copy URL")
	h.waitFor("copy url toast", func() bool { return h.tt.HasText("Stream URL copied.") })
	got = strings.Join(h.tt.Announcements(), " | ")
	if !strings.Contains(got, "Stream URL copied.") {
		t.Errorf("missing copy URL announcement: %q", got)
	}

	h.tt.UseScreenReader()
	h.click("End Live")
	h.waitDialog("End LIVE?")
	h.click("End Live Now")
	h.waitFor("ended toast", func() bool { return h.tt.HasText("LIVE ended.") })
	got = strings.Join(h.tt.Announcements(), " | ")
	if !strings.Contains(got, "LIVE ended.") {
		t.Errorf("missing LIVE ended announcement: %q", got)
	}
	h.checkClean()
}

func TestDarkThemeAndReducedMotionSmoke(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-dark", "darkuser", "Main", new(true), "approved")
	h.setLive(acct.ID, &store.LiveState{
		StreamID: "stream-dark", RTMP: "rtmp://live.example/dark", Key: "dark-key",
		Title: "Dark Stream", Category: "Game", StartedAt: "2026-12-20T12:00:00Z",
	})
	h.start("")
	h.waitToken()
	h.tt.SetDark(true)
	h.tt.SetReduceMotion(true)
	h.tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1.25})
	h.tt.Frame()
	for _, want := range []string{"Stream Details", "Stream Control", "LIVE", "Stream URL"} {
		if !h.tt.HasText(want) {
			t.Errorf("missing %q in dark theme; texts: %q", want, h.tt.Texts())
		}
	}
	h.click("Help")
	h.waitDialog("Help")
	h.click("Close Help")
	h.waitFor("help closed", func() bool {
		_, open := h.dialogInfo("Help")
		return !open
	})
	h.checkClean()
}

func TestLiveLayoutFitsAtDefaultWindow(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-layout", "layoutuser", "Main", new(true), "approved")
	h.setLive(acct.ID, &store.LiveState{
		StreamID: "stream-layout", RTMP: "rtmp://live.example/layout", Key: "layout-key",
		Title: "Layout Stream", Category: "Game", StartedAt: "2026-12-20T11:00:00Z",
	})
	h.start("")
	h.waitToken()
	// Include the warning banner a keyring fallback shows in the account band.
	h.app.accountWarning.Set("token stored in a fallback file because the system keyring is unavailable")
	h.tt.Frame()

	statusTop := float32(guiWindowHeight - 28)
	checkAboveStatus := func(desc string, bounds ui.Rect) {
		t.Helper()
		if bounds.W <= 0 || bounds.H <= 0 {
			t.Errorf("%s has non-positive bounds %+v", desc, bounds)
			return
		}
		if bounds.Y < 52 || bounds.Y+bounds.H > statusTop+0.5 {
			t.Errorf("%s bounds %+v not fully visible between header (52) and status bar (%v)", desc, bounds, statusTop)
		}
	}
	checkAboveStatus("Stream URL field", h.fieldInfo("Stream URL").Bounds)
	checkAboveStatus("Stream Key field", h.fieldInfo("Stream Key").Bounds)
	if h.fieldInfo("Stream Key").Bounds.H < 30 {
		t.Errorf("Stream Key field clipped: %+v", h.fieldInfo("Stream Key").Bounds)
	}
	for _, name := range []string{"Open Live Monitor", "Copy URL", "Show", "Copy Key"} {
		info := h.button(name)
		if info.Offscreen {
			t.Errorf("%s should be onscreen", name)
		}
		checkAboveStatus(name, info.Bounds)
	}
	if timer, ok := h.tt.AccessByRole(ui.RoleTimer, "Live elapsed time"); !ok {
		t.Error("missing live elapsed timer")
	} else {
		checkAboveStatus("Live elapsed timer", timer.Bounds)
	}
	h.checkClean()
}

func TestSidebarRowAccessibilityExposesDetails(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-row-a", "alice", "Main", new(true), "approved")
	h.seedAccount("tok-row-b", "bob", "Main", new(true), "approved")
	h.setLive(a.ID, &store.LiveState{
		StreamID: "stream-row", RTMP: "rtmp://live.example/row", Key: "row-key",
		Title: "Row Stream", Category: "Game", StartedAt: "2026-12-20T12:00:00Z",
	})
	h.start("")
	h.waitToken()

	var rows []ui.AccessInfo
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleListItem && info.Name == "Account: Main" {
			rows = append(rows, info)
		}
	}
	if len(rows) != 2 {
		t.Fatalf("rows named Account: Main = %d, want 2", len(rows))
	}
	if !rows[0].Selected || rows[1].Selected {
		t.Errorf("selected states = %v, %v; want first selected only", rows[0].Selected, rows[1].Selected)
	}
	for _, want := range []string{"@alice", "LIVE", "Eligible", "Active"} {
		if !strings.Contains(rows[0].Description, want) {
			t.Errorf("selected row description %q missing %q", rows[0].Description, want)
		}
	}
	if !strings.Contains(rows[1].Description, "@bob") || !strings.Contains(rows[1].Description, "Eligible") {
		t.Errorf("other row description = %q, want @bob and Eligible", rows[1].Description)
	}
	if strings.Contains(rows[1].Description, "Active") {
		t.Errorf("non-active row description = %q, should not say Active", rows[1].Description)
	}
	seen := map[string]bool{}
	for _, info := range h.tt.AccessAll() {
		seen[info.Name] = true
	}
	for _, want := range []string{"@alice", "@bob", "LIVE", "Eligible", "Active"} {
		if !seen[want] {
			t.Errorf("accessibility tree missing text %q", want)
		}
	}

	h.click("Remove")
	h.waitFor("live remove refusal", func() bool {
		return h.tt.HasText("Stop the live stream before removing this account.")
	})
	row, ok := h.tt.AccessNamed("Account: Main")
	if !ok || !strings.Contains(row.Description, "Account error") {
		t.Errorf("selected row description = %q (ok %v), want Account error", row.Description, ok)
	}
	h.checkClean()
}

func TestStatusTransitionsAreAnnounced(t *testing.T) {
	t.Run("preview starting status", func(t *testing.T) {
		h := newHarness(t)
		acct := h.seedAccount("tok-status-preview", "statususer", "Main", new(true), "approved")
		h.setDefaults(acct.ID, store.Defaults{Title: "Status Stream", Category: "Game", CategoryID: "1"})
		gate := make(chan struct{})
		h.setInfoGate(gate)
		h.start("")
		h.waitToken()

		h.tt.UseScreenReader()
		h.tt.Frame()
		h.click("Go Live")
		h.waitFor("starting status", func() bool { return h.tt.HasText("Starting stream…") })
		ann := h.tt.Announcements()
		if countAccessItemsContaining(ann, "Starting stream…") != 1 {
			t.Errorf("status announcements = %q, want Starting stream… once", ann)
		}
		close(gate)
		h.waitDialog("Review your LIVE")
		h.click("Cancel")
		h.waitFor("review closed", func() bool {
			_, open := h.dialogInfo("Review your LIVE")
			return !open
		})
		h.checkClean()
	})

	t.Run("end live status", func(t *testing.T) {
		h := newHarness(t)
		acct := h.seedAccount("tok-status-end", "statusend", "Main", new(true), "approved")
		h.setDefaults(acct.ID, store.Defaults{Title: "Ending Status", Category: "Game", CategoryID: "1"})
		h.setLive(acct.ID, &store.LiveState{
			StreamID: "stream-status-end", RTMP: "rtmp://live.example/status", Key: "status-key",
			Title: "Ending Status", Category: "Game", StartedAt: "2026-12-20T12:00:00Z",
		})
		gate := make(chan struct{})
		h.fb.setEndGate(gate)
		h.start("")
		h.waitToken()

		h.tt.UseScreenReader()
		h.tt.Frame()
		h.click("End Live")
		h.waitDialog("End LIVE?")
		h.click("End Live Now")
		h.waitFor("ending status", func() bool { return h.tt.HasText("Ending stream…") })
		ann := h.tt.Announcements()
		if countAccessItemsContaining(ann, "Ending stream…") != 1 {
			t.Errorf("status announcements = %q, want Ending stream… once", ann)
		}
		close(gate)
		h.waitFor("end finished", func() bool {
			acct := h.app.selected.Peek()
			return acct != nil && acct.Live == nil
		})
		h.checkClean()
	})
}

func TestFailedStartErrorPersistsAfterDialogClosedAndClears(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-start-err", "starterr", "Main", new(true), "approved")
	h.setDefaults(acct.ID, store.Defaults{Title: "Title", Category: "Game", CategoryID: "1"})
	h.fb.setStartErr(apperr.New(apperr.CodeEligibilityDenied, "TikTok says you cannot go live"))
	h.start("")
	h.waitToken()

	h.click("Go Live")
	h.waitDialog("Review your LIVE")
	h.click("Go Live Now")
	h.waitFor("start error in dialog", func() bool {
		return h.tt.HasText("TikTok says you cannot go live") && !h.app.opBusy(opStart, acct.ID)
	})
	if h.app.streamError.Peek() == "" {
		t.Error("streamError not set on failed start")
	}
	if _, open := h.dialogInfo("Review your LIVE"); !open {
		t.Fatal("review dialog closed after failed start")
	}
	h.click("Cancel")
	h.waitFor("dialog closed, error still shown", func() bool {
		_, open := h.dialogInfo("Review your LIVE")
		return !open && h.tt.HasText("TikTok says you cannot go live")
	})
	if !h.tt.HasText("Stream action failed.") {
		t.Errorf("missing failed stream status; texts: %q", h.tt.Texts())
	}
	if h.tt.HasText("Starting stream…") {
		t.Error("stale Starting stream status shown after failed start")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleAlert, ""); !ok {
		t.Error("failed start error should be an alert")
	}

	h.click("Go Live")
	h.waitDialog("Review your LIVE")
	if h.app.streamError.Peek() != "" {
		t.Errorf("new Go Live attempt did not clear streamError: %q", h.app.streamError.Peek())
	}
	h.click("Cancel")
	h.waitFor("review closed again", func() bool {
		_, open := h.dialogInfo("Review your LIVE")
		return !open
	})
	h.checkClean()
}

func TestFailedStartWithReviewClosedAndSwitchClearsError(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-start-closed-a", "alpha", "Alpha", new(true), "approved")
	b := h.seedAccount("tok-start-closed-b", "beta", "Beta", new(true), "approved")
	h.setDefaults(a.ID, store.Defaults{Title: "Alpha Title", Category: "Game", CategoryID: "1"})
	h.fb.setStartResult(&streamlabs.StartResult{ID: "stream-closed", RTMP: "rtmp://live.example/closed", Key: "closed-key"})
	gate := make(chan struct{})
	h.fb.setStartGate(gate)
	h.start("")
	h.waitToken()

	h.fb.setStartErr(errors.New("start failed after switch"))
	h.click("Go Live")
	h.waitDialog("Review your LIVE")
	h.click("Go Live Now")
	h.waitFor("start pending", func() bool {
		calls, _, _, _ := h.fb.startInfo()
		return calls >= 1
	})
	// Switch away closes the review dialog for the in-flight start; switch back
	// with the review already closed.
	h.app.selectAccount(b.ID)
	h.waitFor("switched to beta", func() bool {
		_, open := h.dialogInfo("Review your LIVE")
		return h.app.selectedID.Peek() == b.ID && !open
	})
	h.app.selectAccount(a.ID)
	h.waitFor("switched back to alpha", func() bool { return h.app.selectedID.Peek() == a.ID })
	if _, open := h.dialogInfo("Review your LIVE"); open {
		t.Fatal("review dialog reopened after account switch")
	}

	close(gate)
	h.waitFor("error recorded after switch", func() bool {
		return !h.app.opBusy(opStart, a.ID) && h.app.streamError.Peek() == "start failed after switch"
	})
	if !h.tt.HasText("start failed after switch") {
		t.Errorf("missing start error after reselect; texts: %q", h.tt.Texts())
	}
	if !h.tt.HasText("Stream action failed.") {
		t.Errorf("missing failed status; texts: %q", h.tt.Texts())
	}
	if h.tt.HasText("Starting stream…") {
		t.Error("stale Starting stream status shown after error")
	}

	h.click("Account: Beta")
	h.waitFor("beta selected", func() bool { return h.app.selectedID.Peek() == b.ID })
	if h.tt.HasText("Stream action failed.") || h.app.streamError.Peek() != "" {
		t.Error("Beta should not show Alpha's stream error")
	}
	h.checkClean()
}

func TestReviewRefusesDismissalAndRemoveBlockedWhileBusy(t *testing.T) {
	t.Run("review escape during start", func(t *testing.T) {
		h := newHarness(t)
		acct := h.seedAccount("tok-review-busy", "reviewbusy", "Main", new(true), "approved")
		h.setDefaults(acct.ID, store.Defaults{Title: "Busy Review", Category: "Game", CategoryID: "1"})
		h.fb.setStartResult(&streamlabs.StartResult{ID: "stream-review-busy", RTMP: "rtmp://live.example/review-busy", Key: "review-busy-key"})
		gate := make(chan struct{})
		h.fb.setStartGate(gate)
		h.start("")
		h.waitToken()

		h.click("Go Live")
		h.waitDialog("Review your LIVE")
		h.click("Go Live Now")
		h.waitFor("start pending", func() bool {
			calls, _, _, _ := h.fb.startInfo()
			return calls >= 1
		})
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		h.tt.Frame()
		if _, open := h.dialogInfo("Review your LIVE"); !open {
			t.Fatal("Escape dismissed the Review dialog while StartStream is pending")
		}
		if !h.app.reviewOpen.Peek() {
			t.Error("reviewOpen signal false while start pending")
		}
		h.tt.ClickAt(ui.Point{X: 2, Y: 2})
		h.tt.Frame()
		h.tt.Frame()
		if _, open := h.dialogInfo("Review your LIVE"); !open {
			t.Fatal("backdrop press dismissed the Review dialog while StartStream is pending")
		}
		if calls, _, _, _ := h.fb.startInfo(); calls != 1 {
			t.Errorf("StartStream calls = %d, want 1", calls)
		}
		close(gate)
		h.waitFor("start completed", func() bool {
			acct := h.app.selected.Peek()
			return acct != nil && acct.Live != nil && !h.app.opBusy(opStart, acct.ID)
		})
		if _, open := h.dialogInfo("Review your LIVE"); open {
			t.Error("Review dialog remained open after start completed")
		}
		h.checkClean()
	})

	t.Run("remove refused during preview", func(t *testing.T) {
		h := newHarness(t)
		acct := h.seedAccount("tok-remove-busy", "removebusy", "Main", new(true), "approved")
		h.setDefaults(acct.ID, store.Defaults{Title: "Preview Busy", Category: "Game", CategoryID: "1"})
		gate := make(chan struct{})
		h.setInfoGate(gate)
		h.start("")
		h.waitToken()

		h.click("Go Live")
		h.waitFor("preview busy", func() bool { return h.tt.HasText("Starting stream…") })
		remove := h.button("Remove")
		if !remove.Disabled || !remove.Busy {
			t.Errorf("Remove should be disabled and busy during preview: %+v", remove)
		}
		h.click("Remove")
		h.waitFor("remove refusal", func() bool {
			return h.tt.HasText("Wait for the current stream action to finish before removing this account.")
		})
		if _, open := h.dialogInfo("Remove account?"); open {
			t.Error("Remove dialog opened during preview")
		}
		if accounts, _ := h.st.ListAccounts(); len(accounts) != 1 {
			t.Errorf("accounts = %v, want account kept", accounts)
		}
		h.app.confirmRemove()
		if accounts, _ := h.st.ListAccounts(); len(accounts) != 1 {
			t.Errorf("accounts after confirmRemove during preview = %v, want kept", accounts)
		}
		close(gate)
		h.waitDialog("Review your LIVE")
		h.click("Cancel")
		h.waitFor("review closed", func() bool {
			_, open := h.dialogInfo("Review your LIVE")
			return !open
		})
		h.checkClean()
	})
}

func TestPerAccountSaveBusyAndSwitch(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-save-a", "alice", "Alpha", new(true), "approved")
	b := h.seedAccount("tok-save-b", "bob", "Beta", new(true), "approved")
	h.start("")
	h.waitToken()

	gateA := make(chan struct{})
	gateB := make(chan struct{})
	startA := make(chan struct{})
	startB := make(chan struct{})
	var onceA, onceB sync.Once
	h.app.updateAccount = func(id string, mutate func(*store.Account) error) (*store.Account, error) {
		switch id {
		case a.ID:
			onceA.Do(func() { close(startA) })
			<-gateA
		case b.ID:
			onceB.Do(func() { close(startB) })
			<-gateB
		}
		return h.st.UpdateAccount(id, mutate)
	}

	h.focus("Stream Title")
	h.tt.Type("Alice Saved")
	h.click("Save Defaults")
	h.waitFor("alpha save started", func() bool {
		select {
		case <-startA:
			return true
		default:
			return false
		}
	})
	if save := h.button("Save Defaults"); !save.Disabled || !save.Busy {
		t.Errorf("Alpha Save Defaults should be busy while saving: %+v", save)
	}

	h.click("Account: Beta")
	h.waitFor("beta selected", func() bool { return h.app.selectedID.Peek() == b.ID })
	h.waitToken()
	betaSave := h.button("Save Defaults")
	if betaSave.Disabled || betaSave.Busy {
		t.Errorf("Beta should not inherit Alpha's save busy state: %+v", betaSave)
	}
	h.focus("Stream Title")
	h.tt.Type("Bob Saved")
	h.click("Save Defaults")
	h.waitFor("beta save started", func() bool {
		select {
		case <-startB:
			return true
		default:
			return false
		}
	})
	if save := h.button("Save Defaults"); !save.Disabled || !save.Busy {
		t.Errorf("Beta Save Defaults should be busy while saving: %+v", save)
	}

	close(gateA)
	h.waitFor("alpha save completed while beta pending", func() bool {
		return !h.app.opBusy(opSave, a.ID) && h.app.opBusy(opSave, b.ID)
	})
	if !h.app.configBusy.Peek() {
		t.Error("global configBusy should remain true while Beta save is pending")
	}
	betaSave = h.button("Save Defaults")
	if !betaSave.Disabled || !betaSave.Busy {
		t.Errorf("Alpha completion cleared Beta's busy state: %+v", betaSave)
	}
	if h.app.selectedID.Peek() != b.ID {
		t.Errorf("selection changed to %q during saves", h.app.selectedID.Peek())
	}

	close(gateB)
	h.waitFor("beta save completed", func() bool {
		return !h.app.opBusy(opSave, b.ID) && h.tt.HasText("Saved for @bob.")
	})
	storedA, _ := h.st.GetAccount(a.ID)
	storedB, _ := h.st.GetAccount(b.ID)
	if storedA == nil || storedA.Defaults.Title != "Alice Saved" {
		t.Errorf("Alpha defaults = %+v", storedA)
	}
	if storedB == nil || storedB.Defaults.Title != "Bob Saved" {
		t.Errorf("Beta defaults = %+v", storedB)
	}
	if save := h.button("Save Defaults"); save.Disabled || save.Busy {
		t.Errorf("Beta Save Defaults should be enabled after completion: %+v", save)
	}
	h.checkClean()
}

func TestPerAccountRefreshBusyAndSwitch(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-refresh-a", "alice", "Alpha", new(true), "approved")
	b := h.seedAccount("tok-refresh-b", "bob", "Beta", new(true), "approved")
	gate := make(chan struct{})
	h.setInfoGate(gate)
	h.start("")
	h.waitToken()

	h.click("Refresh")
	h.waitFor("alpha refresh busy", func() bool {
		row, ok := h.tt.AccessNamed("Account: Alpha")
		return h.button("Refresh").Disabled && ok && strings.Contains(row.Description, "Checking")
	})

	h.click("Account: Beta")
	h.waitFor("beta selected", func() bool { return h.app.selectedID.Peek() == b.ID })
	h.waitToken()
	rowB, ok := h.tt.AccessNamed("Account: Beta")
	if !ok || strings.Contains(rowB.Description, "Checking") {
		t.Errorf("Beta row description = %q, should not show Checking", rowB.Description)
	}
	rowA, ok := h.tt.AccessNamed("Account: Alpha")
	if !ok || !strings.Contains(rowA.Description, "Checking") {
		t.Errorf("Alpha row description = %q, should keep Checking while pending", rowA.Description)
	}
	if h.button("Refresh").Disabled {
		t.Error("Beta Refresh should be enabled while Alpha refresh is pending")
	}
	if strings.Contains(h.button("Refresh").Description, "Refreshing") {
		t.Errorf("Beta Refresh tooltip = %q, should not show Alpha busy reason", h.button("Refresh").Description)
	}

	h.click("Account: Alpha")
	h.waitFor("alpha selected again", func() bool { return h.app.selectedID.Peek() == a.ID })
	h.waitToken()
	if !h.button("Refresh").Disabled || !strings.Contains(h.button("Refresh").Description, "Refreshing") {
		t.Errorf("Alpha Refresh should restore busy state: %+v", h.button("Refresh"))
	}
	close(gate)
	h.waitFor("alpha refresh completed", func() bool {
		return !h.app.opBusy(opRefresh, a.ID) && h.tt.HasText("Account refreshed.")
	})
	if h.button("Refresh").Disabled {
		t.Error("Alpha Refresh should be enabled after completion")
	}
	h.checkClean()
}

func TestPerAccountStreamBusyAttribution(t *testing.T) {
	t.Run("preview busy", func(t *testing.T) {
		h := newHarness(t)
		a := h.seedAccount("tok-prev-a", "alice", "Alpha", new(true), "approved")
		h.seedAccount("tok-prev-b", "bob", "Beta", new(true), "approved")
		h.setDefaults(a.ID, store.Defaults{Title: "Alpha Preview", Category: "Game", CategoryID: "1"})
		gate := make(chan struct{})
		h.setInfoGate(gate)
		h.start("")
		h.waitToken()

		h.click("Go Live")
		h.waitFor("alpha preview busy", func() bool {
			return h.tt.HasText("Starting stream…") && h.button("Go Live").Disabled && h.button("Go Live").Busy
		})
		if _, ok := h.tt.AccessByRole(ui.RoleProgress, "Stream operation in progress"); !ok {
			t.Error("missing spinner while Alpha preview is pending")
		}

		h.click("Account: Beta")
		h.waitFor("beta selected", func() bool { return h.app.selectedID.Peek() != "" && h.tt.HasText("@bob") })
		h.waitToken()
		if h.tt.HasText("Starting stream…") {
			t.Errorf("Beta should not show Alpha's Starting status; texts: %q", h.tt.Texts())
		}
		if _, ok := h.tt.AccessByRole(ui.RoleProgress, "Stream operation in progress"); ok {
			t.Error("Beta should not show Alpha's stream spinner")
		}
		if h.button("Go Live").Disabled || h.button("Go Live").Busy {
			t.Errorf("Beta Go Live should be usable: %+v", h.button("Go Live"))
		}
		if h.button("Remove").Disabled {
			t.Errorf("Beta Remove should not be disabled by Alpha preview: %+v", h.button("Remove"))
		}

		h.click("Account: Alpha")
		h.waitFor("alpha selected again", func() bool { return h.tt.HasText("Starting stream…") })
		h.waitToken()
		if !h.button("Go Live").Disabled || !h.button("Go Live").Busy {
			t.Errorf("Alpha Go Live should restore pending busy state: %+v", h.button("Go Live"))
		}
		if _, ok := h.tt.AccessByRole(ui.RoleProgress, "Stream operation in progress"); !ok {
			t.Error("Alpha stream spinner not restored after switching back")
		}
		close(gate)
		h.waitDialog("Review your LIVE")
		h.click("Cancel")
		h.waitFor("review closed", func() bool {
			_, open := h.dialogInfo("Review your LIVE")
			return !open
		})
		h.checkClean()
	})

	t.Run("start busy", func(t *testing.T) {
		h := newHarness(t)
		a := h.seedAccount("tok-start-a", "alice", "Alpha", new(true), "approved")
		b := h.seedAccount("tok-start-b", "bob", "Beta", new(true), "approved")
		h.setDefaults(a.ID, store.Defaults{Title: "Alpha Start", Category: "Game", CategoryID: "1"})
		h.fb.setStartResult(&streamlabs.StartResult{ID: "stream-start-a", RTMP: "rtmp://live.example/start-a", Key: "start-a-key"})
		gate := make(chan struct{})
		h.fb.setStartGate(gate)
		h.start("")
		h.waitToken()

		h.click("Go Live")
		h.waitDialog("Review your LIVE")
		h.click("Go Live Now")
		h.waitFor("start pending", func() bool {
			calls, _, _, _ := h.fb.startInfo()
			return calls >= 1
		})
		h.app.selectAccount(b.ID)
		h.waitFor("beta selected, review closed", func() bool {
			_, open := h.dialogInfo("Review your LIVE")
			return h.app.selectedID.Peek() == b.ID && !open
		})
		h.waitToken()
		if h.tt.HasText("Starting stream…") {
			t.Errorf("Beta should not show Alpha's Starting status during start: %q", h.tt.Texts())
		}
		if _, ok := h.tt.AccessByRole(ui.RoleProgress, "Stream operation in progress"); ok {
			t.Error("Beta should not show Alpha's stream spinner during start")
		}
		if h.button("Go Live").Disabled || h.button("Go Live").Busy {
			t.Errorf("Beta Go Live should be usable during Alpha start: %+v", h.button("Go Live"))
		}

		h.app.selectAccount(a.ID)
		h.waitFor("alpha selected with pending start", func() bool {
			return h.app.selectedID.Peek() == a.ID && h.tt.HasText("Starting stream…")
		})
		if !h.button("Go Live").Disabled || !h.button("Go Live").Busy {
			t.Errorf("Alpha Go Live should restore pending start state: %+v", h.button("Go Live"))
		}
		if _, ok := h.tt.AccessByRole(ui.RoleProgress, "Stream operation in progress"); !ok {
			t.Error("Alpha stream spinner not restored after switching back")
		}
		if _, open := h.dialogInfo("Review your LIVE"); open {
			t.Error("Review dialog reopened on account switch")
		}
		close(gate)
		h.waitFor("alpha start completed", func() bool {
			acct := h.app.selected.Peek()
			return acct != nil && acct.Live != nil && !h.app.opBusy(opStart, a.ID)
		})
		if q := h.fieldValue("Stream URL"); q != "rtmp://live.example/start-a" {
			t.Errorf("Alpha Stream URL = %q", q)
		}
		h.checkClean()
	})

	t.Run("stop busy", func(t *testing.T) {
		h := newHarness(t)
		a := h.seedAccount("tok-stop-a", "alice", "Alpha", new(true), "approved")
		b := h.seedAccount("tok-stop-b", "bob", "Beta", new(true), "approved")
		h.setDefaults(a.ID, store.Defaults{Title: "Alpha Live", Category: "Game", CategoryID: "1"})
		h.setLive(a.ID, &store.LiveState{
			StreamID: "stream-stop-a", RTMP: "rtmp://live.example/stop-a", Key: "stop-a-key",
			Title: "Alpha Live", Category: "Game", StartedAt: "2026-12-20T12:00:00Z",
		})
		gate := make(chan struct{})
		h.fb.setEndGate(gate)
		h.start("")
		h.waitToken()
		_ = b

		h.click("End Live")
		h.waitDialog("End LIVE?")
		h.click("End Live Now")
		h.waitFor("alpha stopping", func() bool {
			calls, _ := h.fb.endInfo()
			return calls >= 1 && h.tt.HasText("Ending stream…")
		})
		if !h.button("End Live").Disabled || !h.button("End Live").Busy {
			t.Errorf("Alpha End Live should be disabled and busy while stopping: %+v", h.button("End Live"))
		}

		h.click("Account: Beta")
		h.waitFor("beta selected", func() bool { return h.app.selectedID.Peek() == b.ID })
		h.waitToken()
		if h.tt.HasText("Ending stream…") {
			t.Errorf("Beta should not show Alpha's Ending status; texts: %q", h.tt.Texts())
		}
		if _, ok := h.tt.AccessByRole(ui.RoleProgress, "Stream operation in progress"); ok {
			t.Error("Beta should not show Alpha's stream spinner while stopping")
		}
		if h.button("Go Live").Disabled || h.button("Go Live").Busy {
			t.Errorf("Beta Go Live should be usable during Alpha stop: %+v", h.button("Go Live"))
		}
		if !h.button("End Live").Disabled {
			t.Error("Beta End Live should be disabled since Beta is not live")
		}

		h.click("Account: Alpha")
		h.waitFor("alpha selected again", func() bool { return h.tt.HasText("Ending stream…") })
		h.waitToken()
		if !h.button("End Live").Disabled || !h.button("End Live").Busy {
			t.Errorf("Alpha End Live should restore pending busy state: %+v", h.button("End Live"))
		}
		if _, ok := h.tt.AccessByRole(ui.RoleProgress, "Stream operation in progress"); !ok {
			t.Error("Alpha stream spinner not restored after switching back")
		}
		if q := h.fieldValue("Stream URL"); q != "rtmp://live.example/stop-a" {
			t.Errorf("Alpha Stream URL while stopping = %q", q)
		}
		close(gate)
		h.waitFor("alpha stop completed", func() bool {
			acct := h.app.selected.Peek()
			return acct != nil && acct.Live == nil && !h.app.opBusy(opStop, a.ID)
		})
		h.checkClean()
	})
}

func TestAddDialogRefusesCloseWhileAddOrImportBusy(t *testing.T) {
	t.Run("add token pending", func(t *testing.T) {
		h := newHarness(t)
		h.seedAccount("tok-existing-add", "existing", "Existing", new(true), "approved")
		const token = "tok-blocked-add"
		h.seedInfo(token, "blockedadd", new(true), "approved")
		gate := make(chan struct{})
		h.setInfoGate(gate)
		h.start("")
		h.waitToken()

		h.click("Add Account")
		h.waitDialog("Add Account")
		h.openAdvanced()
		h.focus("Access Token")
		h.tt.Type(token)
		h.focus("Account Label")
		h.tt.Type("Blocked")
		h.click("Add Token")
		h.waitFor("add busy", func() bool { return h.app.addBusy.Peek() })

		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		h.tt.Frame()
		if _, open := h.dialogInfo("Add Account"); !open {
			t.Fatal("Escape dismissed Add Account while add is pending")
		}
		h.click("Close")
		h.tt.Frame()
		h.tt.Frame()
		if _, open := h.dialogInfo("Add Account"); !open {
			t.Fatal("Close dismissed Add Account while add is pending")
		}
		if h.app.tokenDraft.Peek() != token {
			t.Errorf("draft was cleared while add pending: %q", h.app.tokenDraft.Peek())
		}
		close(gate)
		h.waitFor("blocked account added", func() bool {
			_, open := h.dialogInfo("Add Account")
			return !open && h.tt.HasText("Account added: Blocked")
		})
		if accounts, _ := h.st.ListAccounts(); len(accounts) != 2 {
			t.Errorf("accounts = %d, want 2", len(accounts))
		}
		h.assertNoSecret(token)
		h.checkClean()
	})

	t.Run("import pending", func(t *testing.T) {
		h := newHarness(t)
		h.seedAccount("tok-existing-import", "existing", "Existing", new(true), "approved")
		const token = "tok-blocked-import"
		h.seedInfo(token, "imported", new(true), "approved")
		h.setScanTokens(token)
		gate := make(chan struct{})
		h.setScanGate(gate)
		h.start("")
		h.waitToken()

		h.click("Add Account")
		h.waitDialog("Add Account")
		h.click("Import from Streamlabs Desktop")
		h.waitFor("import busy", func() bool { return h.app.importBusy.Peek() })

		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		h.tt.Frame()
		if _, open := h.dialogInfo("Add Account"); !open {
			t.Fatal("Escape dismissed Add Account while import is pending")
		}
		h.click("Close")
		h.tt.Frame()
		h.tt.Frame()
		if _, open := h.dialogInfo("Add Account"); !open {
			t.Fatal("Close dismissed Add Account while import is pending")
		}
		close(gate)
		h.waitFor("import completed", func() bool {
			_, open := h.dialogInfo("Add Account")
			return !open && h.tt.HasText("Loaded 1 account(s) from Streamlabs Desktop.")
		})
		if accounts, _ := h.st.ListAccounts(); len(accounts) != 2 {
			t.Errorf("accounts = %d, want 2", len(accounts))
		}
		h.assertNoSecret(token)
		h.checkClean()
	})
}

func TestCopyKeyFallbackWarningAndRecovery(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-copy-fallback", "fallback", "Main", new(true), "approved")
	const streamKey = "fallback-secret-key"
	h.setLive(acct.ID, &store.LiveState{
		StreamID: "stream-fallback", RTMP: "rtmp://live.example/fallback", Key: streamKey,
		Title: "Fallback", Category: "Game", StartedAt: "2026-12-20T12:00:00Z",
	})
	oldWrite := writeConcealedText
	t.Cleanup(func() { writeConcealedText = oldWrite })
	writeConcealedText = func(text string) error { return errors.New("concealed clipboard unavailable") }
	h.start("")
	h.waitToken()

	const msg = "Stream key copied (concealed clipboard unavailable)."
	h.tt.UseScreenReader()
	h.tt.Frame()
	h.click("Copy Key")
	h.waitFor("fallback warning", func() bool { return h.tt.HasText(msg) })
	if _, ok := h.tt.AccessByRole(ui.RoleStatus, msg); !ok {
		t.Errorf("fallback warning should be RoleStatus; statuses: %v", statusNames(h.tt.AccessAll()))
	}
	if _, ok := h.tt.AccessByRole(ui.RoleAlert, msg); ok {
		t.Error("fallback warning should not be RoleAlert")
	}
	if got := h.tt.Clipboard(); got != streamKey {
		t.Errorf("fallback clipboard = %q, want stream key", got)
	}
	ann := h.tt.Announcements()
	if countAccessItemsContaining(ann, msg) != 1 {
		t.Errorf("fallback announcements = %q, want message once", ann)
	}
	h.assertNoSecret(streamKey)

	writeConcealedText = func(text string) error { return nil }
	h.click("Copy Key")
	h.waitFor("concealed copy succeeded", func() bool {
		return h.tt.HasText("Stream key copied (concealed).") && !h.tt.HasText(msg)
	})
	h.checkClean()
}

func TestLongContentAndManyAccountsResize(t *testing.T) {
	h := newHarness(t)
	var last store.Account
	for i := range 22 {
		label := fmt.Sprintf("アカウント-%02d-very-long-account-label-for-testing", i+1)
		username := fmt.Sprintf("user_%02d_abcdefghijklmnop", i+1)
		acct := h.seedAccount(fmt.Sprintf("tok-many-%02d", i+1), username, label, new(true), "approved")
		last = acct
	}
	h.setDefaults(last.ID, store.Defaults{
		Title:      "A very long stream title with Unicode 配信 and more words to test wrapping and truncation behavior",
		Category:   "A very long category name that should not break the layout",
		CategoryID: "123456",
	})
	h.start("")
	h.waitToken()

	for _, size := range []struct{ w, h float32 }{{900, 640}, {guiMinWidth, guiMinHeight}} {
		h.tt.Resize(size.w, size.h)
		h.tt.Frame()
		for _, name := range []string{"Help", "Check for Updates", "Add Account", "Refresh", "Make Active", "Remove", "Search", "Save Defaults", "Go Live", "End Live"} {
			info := h.button(name)
			if info.Bounds.W <= 0 || info.Bounds.H <= 0 {
				t.Errorf("%s has zero bounds at %vx%v: %+v", name, size.w, size.h, info.Bounds)
			}
		}
	}

	h.focus("Accounts list")
	h.tt.Key(0, ui.KeyEnd)
	h.waitFor("last account selected", func() bool { return h.app.selectedID.Peek() == last.ID })
	if got := h.fieldValue("Stream Title"); !strings.HasPrefix(got, "A very long stream title") {
		t.Errorf("last account title = %q", got)
	}
	if got := h.fieldValue("Category"); got != "A very long category name that should not break the layout" {
		t.Errorf("last account category = %q", got)
	}
	if !h.tt.HasText("@user_22_abcdefghijklmnop") {
		t.Errorf("last account username not shown; texts: %q", h.tt.Texts())
	}
	h.checkClean()
}
