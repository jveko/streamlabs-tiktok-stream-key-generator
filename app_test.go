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

	infos   map[string]*streamlabs.Info
	infoErr error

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
	return f.b.info(f.token)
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
	err := f.b.startErr
	gate := f.b.startGate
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
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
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
	h.svc.Now = func() time.Time { return h.now }

	h.opts = guiOptions{
		Version:     "0.1.0",
		Login:       h.fakeLogin,
		OpenBrowser: h.fakeOpenBrowser,
		CheckUpdate: h.fakeUpdate,
		Now:         func() time.Time { return h.now },
	}
	return h
}

func (h *harness) fakeScan(patterns []string) ([]string, localtoken.Stats, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.scanCalls++
	if h.scanErr != nil {
		return nil, localtoken.Stats{}, h.scanErr
	}
	tokens := append([]string(nil), h.scanTokens...)
	return tokens, localtoken.Stats{FilesScanned: 1, FilesMatched: len(tokens)}, nil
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

func (h *harness) start(initial string) {
	h.t.Helper()
	opts := h.opts
	opts.InitialAccount = initial
	h.app = newApp(h.svc, opts)
	h.tt = ui.NewTester(h.app.view, 1100, 760)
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

func (h *harness) fieldValue(name string) string {
	h.t.Helper()
	info, ok := h.tt.AccessNamed(name)
	if !ok {
		h.t.Fatalf("no accessible element named %q; texts: %q", name, h.tt.Texts())
	}
	return info.Value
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
	if err := h.tt.Focus(name); err != nil {
		h.t.Fatalf("focus %q: %v", name, err)
	}
}

func (h *harness) assertNoSecret(secret string) {
	h.t.Helper()
	for _, text := range h.tt.Texts() {
		if strings.Contains(text, secret) {
			h.t.Errorf("secret %q leaked in shown text %q", secret, text)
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

	if !h.tt.HasText("No accounts yet — add one below.") {
		t.Errorf("missing empty state; texts: %q", h.tt.Texts())
	}
	if !h.tt.HasText("Select or add an account to see its details.") {
		t.Errorf("missing account info empty state; texts: %q", h.tt.Texts())
	}
	if !h.button("Go Live").Disabled {
		t.Error("Go Live should be disabled with no account")
	}
	if !h.button("End Live").Disabled {
		t.Error("End Live should be disabled with no account")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleDialog, ""); ok {
		t.Error("startup should not show a dialog or popup")
	}
	h.checkClean()
}

func TestAddAccountTokenFlow(t *testing.T) {
	h := newHarness(t)
	const token = "tok-main-secret-value"
	h.seedInfo(token, "mainuser", new(true), "approved")
	h.start("")

	h.focus("Access Token")
	h.tt.Type(token)
	h.focus("Account Label")
	h.tt.Type("Main")
	h.click("Add Token")

	h.waitFor("account added", func() bool {
		return h.tt.HasText("Account added: Main") &&
			h.tt.HasText("Username: @mainuser") &&
			h.tt.HasText("Application status: approved") &&
			h.tt.HasText("Can go live: yes")
	})
	h.waitToken()

	if h.tt.HasText("No accounts yet — add one below.") {
		t.Error("empty state still shown after adding an account")
	}
	if h.app.tokenDraft.Peek() != "" {
		t.Errorf("token draft not cleared: %q", h.app.tokenDraft.Peek())
	}
	h.assertNoSecret(token)
	if h.tt.HasText(token) {
		t.Error("token shown in UI")
	}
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
	h.checkClean()
}

func TestAddIneligibleAccountDisablesGoLive(t *testing.T) {
	h := newHarness(t)
	const token = "tok-ineligible"
	h.seedInfo(token, "nolive", new(false), "rejected")
	h.start("")

	h.focus("Access Token")
	h.tt.Type(token)
	h.click("Add Token")
	h.waitFor("ineligible account added", func() bool {
		return h.tt.HasText("Account added: nolive") &&
			h.tt.HasText("Can go live: no") &&
			h.tt.HasText("not eligible")
	})
	h.waitToken()
	if !h.button("Go Live").Disabled {
		t.Error("Go Live should be disabled for an ineligible account")
	}
	h.assertNoSecret(token)
	h.checkClean()
}

func TestLoadFromPC(t *testing.T) {
	h := newHarness(t)
	const tok1 = "tok-local-one"
	const tok2 = "tok-local-two"
	h.seedInfo(tok1, "localone", new(true), "approved")
	h.seedInfo(tok2, "localtwo", new(true), "approved")
	h.setScanTokens(tok1, tok2)
	h.start("")

	h.click("Load from PC")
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

func TestGoLiveEndLiveAndCopyKey(t *testing.T) {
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
	h.waitFor("stream live", func() bool {
		return h.tt.HasText("You are live") && h.app.selected.Peek() != nil && h.app.selected.Peek().Live != nil
	})
	if got := h.fieldValue("Stream URL"); got != "rtmp://live.example/app" {
		t.Errorf("stream URL field = %q", got)
	}
	if got := h.fieldValue("Stream Key"); got != "super-secret-stream-key" {
		t.Errorf("stream key field = %q", got)
	}
	if !h.button("Go Live").Disabled {
		t.Error("Go Live should be disabled while live")
	}
	if h.button("End Live").Disabled {
		t.Error("End Live should be enabled while live")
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
		t.Error("missing copy URL notice")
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
	if got := h.tt.Clipboard(); got != "super-secret-stream-key" {
		t.Errorf("clipboard after Copy Key = %q", got)
	}
	if !h.tt.HasText("Stream key copied (concealed).") {
		t.Error("missing concealed copy notice")
	}

	h.click("End Live")
	h.waitFor("stream ended", func() bool {
		return h.tt.HasText("Stream ended.") && h.app.selected.Peek() != nil && h.app.selected.Peek().Live == nil
	})
	if got := h.fieldValue("Stream URL"); got != "" {
		t.Errorf("stream URL after end = %q", got)
	}
	if got := h.fieldValue("Stream Key"); got != "" {
		t.Errorf("stream key after end = %q", got)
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

func TestGoLiveFailureShowsInlineError(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-fail", "failuser", "Main", new(true), "approved")
	h.setDefaults(acct.ID, store.Defaults{Title: "Title", Category: "Game", CategoryID: "1"})
	h.fb.setStartErr(apperr.New(apperr.CodeEligibilityDenied, "TikTok says you cannot go live"))
	h.start("")
	h.waitToken()

	h.click("Go Live")
	h.waitFor("live error", func() bool { return h.tt.HasText("TikTok says you cannot go live") })
	if h.app.selected.Peek().Live != nil {
		t.Error("live state set after failed start")
	}
	if h.app.liveBusy.Peek() {
		t.Error("live busy stuck true")
	}
	if h.button("Go Live").Disabled {
		t.Error("Go Live should be enabled again after failure")
	}
	h.checkClean()
}

func TestConcurrentAccountStreamIsolation(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-aa", "alpha", "Alpha", new(true), "approved")
	b := h.seedAccount("tok-bb", "beta", "Beta", new(true), "approved")
	h.setDefaults(a.ID, store.Defaults{Title: "Alpha Stream", Category: "Game A", CategoryID: "1"})
	h.setDefaults(b.ID, store.Defaults{Title: "Beta Stream", Category: "Game B", CategoryID: "2"})
	h.start("")
	h.waitToken()

	h.click("Go Live")
	h.waitFor("alpha live", func() bool {
		return h.app.selected.Peek() != nil && h.app.selected.Peek().Live != nil
	})
	rtmpA := h.fieldValue("Stream URL")
	keyA := h.fieldValue("Stream Key")

	h.click("Account: Beta")
	h.waitFor("beta selected", func() bool { return h.app.selectedID.Peek() == b.ID })
	h.waitToken()
	if got := h.fieldValue("Stream Title"); got != "Beta Stream" {
		t.Errorf("beta title = %q", got)
	}
	if got := h.fieldValue("Stream URL"); got != "" {
		t.Errorf("beta stream URL should be empty, got %q", got)
	}
	if !h.button("End Live").Disabled {
		t.Error("beta End Live should be disabled before its own stream starts")
	}
	if h.button("Go Live").Disabled {
		t.Error("beta Go Live should be enabled")
	}

	h.click("Go Live")
	h.waitFor("beta live", func() bool {
		return h.app.selected.Peek() != nil && h.app.selected.Peek().Live != nil
	})
	rtmpB := h.fieldValue("Stream URL")
	keyB := h.fieldValue("Stream Key")
	if rtmpB == "" || keyB == "" || rtmpB == rtmpA || keyB == keyA {
		t.Errorf("streams not isolated: A=(%q,%q) B=(%q,%q)", rtmpA, keyA, rtmpB, keyB)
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
	if got := h.fieldValue("Stream Key"); got != keyA {
		t.Errorf("alpha key = %q, want %q", got, keyA)
	}
	if h.button("End Live").Disabled {
		t.Error("alpha End Live should be enabled")
	}

	h.click("End Live")
	h.waitFor("alpha ended", func() bool {
		stored, _ := h.st.GetAccount(a.ID)
		return stored.Live == nil && h.app.selected.Peek() != nil && h.app.selected.Peek().Live == nil
	})
	storedB, _ = h.st.GetAccount(b.ID)
	if storedB.Live == nil {
		t.Fatal("ending alpha cleared beta's live state")
	}
	if got := h.fieldValue("Stream URL"); got != "" {
		t.Errorf("alpha URL after end = %q", got)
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

func TestSaveConfigPersistsDefaults(t *testing.T) {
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

	h.click("Save Config")
	h.waitFor("config saved", func() bool { return h.tt.HasText("Stream configuration saved.") })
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

func TestRemoveAccountTwoClickConfirm(t *testing.T) {
	h := newHarness(t)
	h.seedAccount("tok-remove", "removeme", "Main", new(true), "approved")
	h.start("")
	h.waitToken()

	h.click("Remove")
	if !h.tt.HasText("Click Confirm Remove to remove this account.") {
		t.Errorf("missing confirm notice; texts: %q", h.tt.Texts())
	}
	accounts, _ := h.st.ListAccounts()
	if len(accounts) != 1 {
		t.Fatal("account removed before confirmation")
	}
	h.click("Confirm Remove")
	h.waitFor("account removed", func() bool {
		return h.tt.HasText("No accounts yet — add one below.") && h.tt.HasText("Account removed.")
	})
	accounts, _ = h.st.ListAccounts()
	if len(accounts) != 0 {
		t.Errorf("accounts after remove = %v", accounts)
	}
	if h.app.selectedID.Peek() != "" {
		t.Errorf("selection after remove = %q", h.app.selectedID.Peek())
	}
	h.checkClean()
}

func TestRemoveRefusesLiveAccount(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-live-remove", "liveremove", "Main", new(true), "approved")
	h.setDefaults(acct.ID, store.Defaults{Title: "Live Title", Category: "Game", CategoryID: "1"})
	h.start("")
	h.waitToken()
	h.click("Go Live")
	h.waitFor("live", func() bool {
		return h.app.selected.Peek() != nil && h.app.selected.Peek().Live != nil
	})

	h.click("Remove")
	h.click("Confirm Remove")
	h.waitFor("live remove error", func() bool {
		return h.app.accountError.Peek() != "" && h.tt.HasText("active stream")
	})
	stored, _ := h.st.GetAccount(acct.ID)
	if stored == nil || stored.Live == nil {
		t.Fatal("live account was removed despite refusal")
	}
	if h.app.selected.Peek() == nil || h.app.selected.Peek().Live == nil {
		t.Error("selection lost live state after refused remove")
	}

	h.click("End Live")
	h.waitFor("ended", func() bool {
		return h.app.selected.Peek() != nil && h.app.selected.Peek().Live == nil
	})
	h.click("Remove")
	h.click("Confirm Remove")
	h.waitFor("removed after end", func() bool {
		return h.tt.HasText("No accounts yet — add one below.") && h.tt.HasText("Account removed.")
	})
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
		return h.tt.HasText("Username: @newuser") &&
			h.tt.HasText("Application status: rejected") &&
			h.tt.HasText("Can go live: no") &&
			h.tt.HasText("Account refreshed.")
	})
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

func TestSetAsDefault(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-one", "one", "Main", new(true), "approved")
	b := h.seedAccount("tok-two", "two", "Alt", new(true), "approved")
	h.start("")
	h.waitToken()

	h.click("Account: Alt")
	h.waitFor("alt selected", func() bool { return h.app.selectedID.Peek() == b.ID })
	h.waitToken()
	if h.app.activeID.Peek() != a.ID {
		t.Fatalf("active before set = %q, want %q", h.app.activeID.Peek(), a.ID)
	}
	if h.button("Set as Default").Disabled {
		t.Fatal("Set as Default should be enabled for a non-active account")
	}
	h.click("Set as Default")
	h.waitFor("default changed", func() bool { return h.app.activeID.Peek() == b.ID })
	active, _ := h.st.ActiveAccount()
	if active != b.ID {
		t.Errorf("stored active = %q, want %q", active, b.ID)
	}
	if !h.tt.HasText("Set as default account.") {
		t.Error("missing set-default notice")
	}
	if !h.button("Set as Default").Disabled {
		t.Error("Set as Default should be disabled for the active account")
	}
	h.checkClean()
}

func TestLoginFromWebAddsAccount(t *testing.T) {
	h := newHarness(t)
	const token = "tok-web-secret-value"
	h.seedInfo(token, "webuser", new(true), "approved")
	h.setLoginResult(&auth.ExchangeResult{
		Token:            token,
		PlatformID:       "pid-77",
		PlatformUsername: "webuser",
	})
	h.start("")

	h.focus("Account Label")
	h.tt.Type("Web")
	h.click("Login from Web")
	h.waitFor("logged in", func() bool {
		return h.tt.HasText("Logged in: Web") &&
			h.tt.HasText("Username: @webuser") &&
			h.tt.HasText("Can go live: yes")
	})
	h.waitToken()

	calls, cfg, opts := h.loginSnapshot()
	if calls != 1 {
		t.Errorf("login calls = %d", calls)
	}
	if cfg.OpenBrowser == nil {
		t.Error("login config missing OpenBrowser")
	}
	if opts.NoBrowser {
		t.Error("GUI login should allow opening the browser")
	}
	if h.app.labelDraft.Peek() != "" {
		t.Errorf("label draft not cleared: %q", h.app.labelDraft.Peek())
	}
	h.assertNoSecret(token)

	accounts, err := h.st.ListAccounts()
	if err != nil || len(accounts) != 1 {
		t.Fatalf("accounts = %v (err %v)", accounts, err)
	}
	got := accounts[0]
	if got.Label != "Web" || got.Identity.Source != "web_login" || got.Identity.PlatformID != "pid-77" || got.Identity.Username != "webuser" {
		t.Errorf("stored account = %+v", got)
	}
	if tok, err := h.st.Token(got.ID); err != nil || tok != token {
		t.Errorf("stored token = %q, %v", tok, err)
	}
	if h.button("Go Live").Disabled {
		t.Error("Go Live should be enabled after web login")
	}
	h.checkClean()
}

func TestLoginFromWebFailureShowsInlineError(t *testing.T) {
	h := newHarness(t)
	h.setLoginErr(apperr.New(apperr.CodeAuthRequired, "login was cancelled"))
	h.start("")

	h.click("Login from Web")
	h.waitFor("login error", func() bool { return h.tt.HasText("login was cancelled") })
	if h.app.loginBusy.Peek() {
		t.Error("login busy stuck true")
	}
	if h.button("Login from Web").Disabled {
		t.Error("Login from Web should be enabled again after failure")
	}
	accounts, _ := h.st.ListAccounts()
	if len(accounts) != 0 {
		t.Errorf("accounts created on failed login: %v", accounts)
	}
	h.checkClean()
}

func TestHelpLiveMonitorAndUpdateCheck(t *testing.T) {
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
	if !h.tt.HasExactText(helpText) {
		t.Errorf("help text not shown; texts: %q", h.tt.Texts())
	}
	if urls := h.tt.OpenedURLs(); len(urls) != 0 {
		t.Errorf("Help opened URLs: %v", urls)
	}
	h.click("Close Help")
	if h.tt.HasExactText(helpText) {
		t.Error("help text still shown after Close Help")
	}

	h.click("Open Live Monitor")
	urls := h.tt.OpenedURLs()
	if len(urls) != 1 || urls[0] != "https://livecenter.tiktok.com/live_monitor?lang=en-US" {
		t.Errorf("opened urls after Open Live Monitor = %v", urls)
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
	urls = h.tt.OpenedURLs()
	if len(urls) != 2 || urls[1] != updateURL {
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

	h.setUpdateErr(errors.New("update service unavailable"))
	h.click("Check for Updates")
	h.waitFor("update error", func() bool { return h.tt.HasText("update service unavailable") })
	if h.app.updateBusy.Peek() {
		t.Error("update busy stuck true")
	}
	if h.button("Check for Updates").Disabled {
		t.Error("Check for Updates should be enabled again after failure")
	}
	h.checkClean()
}

func TestInitialStoreLoadErrorStaysVisible(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permission errors")
	}
	h := newHarness(t)
	accountsDir := filepath.Join(h.st.Dir(), "accounts")
	if err := os.Chmod(accountsDir, 0); err != nil {
		t.Skipf("cannot make accounts dir unreadable: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(accountsDir, 0o700)
	})

	h.start("")
	if !h.tt.HasText("cannot list accounts") {
		t.Errorf("initial store error not shown; texts: %q", h.tt.Texts())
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
	h.waitFor("start in flight", func() bool {
		calls, _, _, _ := h.fb.startInfo()
		return calls >= 1
	})

	h.click("Account: Beta")
	h.waitFor("switched to beta", func() bool { return h.app.selectedID.Peek() == b.ID })
	h.click("Account: Alpha")
	h.waitFor("switched back to alpha", func() bool { return h.app.selectedID.Peek() == a.ID })
	if got := h.fieldValue("Stream URL"); got != "" {
		t.Errorf("stream URL before completion = %q, want empty", got)
	}

	close(gate)
	h.waitFor("go live completed after switch", func() bool {
		return h.app.streamURL.Peek() == "rtmp://live.example/inflight"
	})
	if got := h.fieldValue("Stream URL"); got != "rtmp://live.example/inflight" {
		t.Errorf("stream URL field = %q", got)
	}
	if got := h.fieldValue("Stream Key"); got != "inflight-key" {
		t.Errorf("stream key field = %q", got)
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
	h.fb.setStartResult(&streamlabs.StartResult{
		ID:   "stream-end-inflight",
		RTMP: "rtmp://live.example/end-inflight",
		Key:  "end-inflight-key",
	})
	h.start("")
	h.waitToken()
	h.click("Go Live")
	h.waitFor("live before end", func() bool {
		return h.app.selected.Peek() != nil && h.app.selected.Peek().Live != nil
	})

	gate := make(chan struct{})
	h.fb.setEndGate(gate)
	h.click("End Live")
	h.waitFor("end in flight", func() bool {
		calls, _ := h.fb.endInfo()
		return calls >= 1
	})

	h.click("Account: Beta")
	h.waitFor("switched to beta", func() bool { return h.app.selectedID.Peek() == b.ID })
	h.click("Account: Alpha")
	h.waitFor("switched back to alpha", func() bool { return h.app.selectedID.Peek() == a.ID })
	if got := h.fieldValue("Stream URL"); got != "rtmp://live.example/end-inflight" {
		t.Fatalf("stream URL while end is in flight = %q", got)
	}

	close(gate)
	h.waitFor("end live completed after switch", func() bool {
		return h.app.streamURL.Peek() == "" && h.app.selected.Peek() != nil && h.app.selected.Peek().Live == nil
	})
	if got := h.fieldValue("Stream URL"); got != "" {
		t.Errorf("stream URL field after end = %q", got)
	}
	if got := h.fieldValue("Stream Key"); got != "" {
		t.Errorf("stream key field after end = %q", got)
	}
	stored, err := h.st.GetAccount(a.ID)
	if err != nil || stored.Live != nil {
		t.Fatalf("stored live after end = %+v (err %v)", stored, err)
	}
	if !h.button("End Live").Disabled {
		t.Error("End Live should be disabled after end completed")
	}
	if !h.tt.HasText("Stream ended.") {
		t.Errorf("missing stream ended notice; texts: %q", h.tt.Texts())
	}
	h.checkClean()
}

func TestWebLoginShowsURLCancelsAndAllowsRetry(t *testing.T) {
	h := newHarness(t)
	const loginURL = "https://streamlabs.com/slobs/login?state=abc&code_challenge=xyz"
	h.setLoginOnURL(loginURL)
	gate := make(chan struct{})
	h.setLoginGate(gate)
	h.start("")

	h.click("Login from Web")
	h.waitFor("login URL shown", func() bool {
		return h.tt.HasText(loginURL) &&
			h.tt.HasText("If your browser did not open, open or copy this URL:")
	})
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Cancel Login"); !ok {
		t.Fatalf("Cancel Login button not shown; texts: %q", h.tt.Texts())
	}
	if !h.button("Login from Web").Disabled {
		t.Error("Login from Web should be disabled while login is pending")
	}

	h.click("Cancel Login")
	h.waitFor("login cancelled", func() bool {
		return !h.app.loginBusy.Peek() && h.tt.HasText("Login cancelled.")
	})
	if h.tt.HasText(loginURL) {
		t.Error("login URL still shown after cancel")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Cancel Login"); ok {
		t.Error("Cancel Login button still shown after cancel")
	}
	if h.button("Login from Web").Disabled {
		t.Error("Login from Web should be enabled after cancel")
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
	h.click("Login from Web")
	h.waitFor("retry logged in", func() bool {
		return h.tt.HasText("Logged in: webretry") &&
			h.tt.HasText("Username: @webretry") &&
			!h.app.loginBusy.Peek()
	})
	calls, _, _ := h.loginSnapshot()
	if calls != 2 {
		t.Errorf("login calls = %d, want 2", calls)
	}
	h.waitToken()
	h.assertNoSecret(token)
	h.checkClean()
}

func TestWebLoginCompletionClearsURL(t *testing.T) {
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

	h.click("Login from Web")
	h.waitFor("login URL shown", func() bool { return h.tt.HasText(loginURL) })
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Cancel Login"); !ok {
		t.Fatal("Cancel Login button not shown while pending")
	}
	close(gate)
	h.waitFor("login completed", func() bool {
		return h.tt.HasText("Logged in: webdone") &&
			!h.app.loginBusy.Peek() &&
			h.app.loginURL.Peek() == ""
	})
	if h.tt.HasText(loginURL) {
		t.Error("login URL still shown after completion")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Cancel Login"); ok {
		t.Error("Cancel Login button still shown after completion")
	}
	if h.button("Login from Web").Disabled {
		t.Error("Login from Web should be enabled after completion")
	}
	h.waitToken()
	h.assertNoSecret(token)
	h.checkClean()
}

func TestSetAsDefaultInFlightGuardsAndIgnoresStaleSelection(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-default-a", "alpha", "Main", new(true), "approved")
	b := h.seedAccount("tok-default-b", "beta", "Alt", new(true), "approved")
	h.start("")
	h.waitToken()

	h.click("Account: Alt")
	h.waitFor("alt selected", func() bool { return h.app.selectedID.Peek() == b.ID })
	h.waitToken()

	var mu sync.Mutex
	calls := 0
	gate := make(chan struct{})
	h.app.setActiveAccount = func(id string) error {
		mu.Lock()
		calls++
		mu.Unlock()
		<-gate
		return h.st.SetActiveAccount(id)
	}

	h.click("Set as Default")
	h.waitFor("default write started", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return calls >= 1
	})
	if !h.button("Set as Default").Disabled {
		t.Error("Set as Default should be disabled while the write is in flight")
	}
	// A second call while busy must be ignored.
	h.app.setDefault()
	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("set-default calls = %d, want 1", gotCalls)
	}

	// Switch away while the write for Alt is still in flight.
	h.click("Account: Main")
	h.waitFor("main selected", func() bool { return h.app.selectedID.Peek() == a.ID })
	close(gate)
	h.waitFor("default write finished", func() bool { return !h.app.defaultBusy.Peek() })

	active, err := h.st.ActiveAccount()
	if err != nil || active != b.ID {
		t.Fatalf("stored active = %q (err %v), want %q", active, err, b.ID)
	}
	if h.app.activeID.Peek() != b.ID {
		t.Errorf("active marker = %q, want %q", h.app.activeID.Peek(), b.ID)
	}
	if h.app.selectedID.Peek() != a.ID {
		t.Errorf("selection changed to %q, want %q", h.app.selectedID.Peek(), a.ID)
	}
	if h.app.accountNotice.Peek() != "" || h.tt.HasText("Set as default account.") {
		t.Errorf("stale set-default notice on Main: %q", h.app.accountNotice.Peek())
	}
	if h.app.accountError.Peek() != "" {
		t.Errorf("stale set-default error on Main: %q", h.app.accountError.Peek())
	}
	if h.button("Set as Default").Disabled {
		t.Error("Main should be selectable as default now that Alt is active")
	}
	mu.Lock()
	gotCalls = calls
	mu.Unlock()
	if gotCalls != 1 {
		t.Errorf("duplicate set-default write ran: calls = %d", gotCalls)
	}
	h.checkClean()
}
