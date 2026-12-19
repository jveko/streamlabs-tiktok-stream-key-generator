package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/auth"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/core"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/streamlabs"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/update"
)

const (
	windowTitle    = "StreamLabs TikTok Stream Key Generator"
	liveMonitorURL = "https://livecenter.tiktok.com/live_monitor?lang=en-US"
	helpText       = "1. Connect your TikTok account in Streamlabs Desktop or use Load from PC / Login from Web.\n" +
		"2. Enter the stream title and category, then save your configuration.\n" +
		"3. Click Go Live to generate the stream URL and stream key.\n" +
		"4. Paste them into your streaming software and check your stream in TikTok LIVE Monitor."

	actionTimeout = 2 * time.Minute
	loginTimeout  = 5 * time.Minute
	updateTimeout = 15 * time.Second
)

// guiOptions carries the GUI's injectable collaborators and startup state.
type guiOptions struct {
	InitialAccount string
	Version        string
	Login          func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error)
	OpenBrowser    func(string) error
	CheckUpdate    func(ctx context.Context, current string) (*update.Release, error)
	Now            func() time.Time
}

// writeConcealedText writes text to the system clipboard marked confidential.
// It is a variable so tests can observe the concealed write without needing a
// running MyGo application.
var writeConcealedText = func(text string) error {
	return mygo.Clipboard.Write(transfer.TextData(text), mygo.ClipboardOptions{Concealed: true})
}

func copyConcealed(text string) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("concealed clipboard unavailable")
		}
	}()
	return writeConcealedText(text)
}

var (
	rootStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Direction(s.Vertical),
		s.Padding(12),
		s.Gap(10),
	)
	headerStyle = s.Of(
		s.Width(s.Fill),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(8),
	)
	titleStyle    = s.Of(s.FontSize(18), s.FontWeight(s.Bold))
	mutedStyle    = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	sectionStyle  = s.Of(s.FontSize(14), s.FontWeight(s.Semibold))
	floorText     = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	noticeStyle   = s.Of(s.FontSize(12), s.TextColor(s.Palette.Success))
	errorStyle    = s.Of(s.FontSize(12), s.TextColor(s.Palette.Danger))
	panelStyle    = s.Of(s.Padding(12), s.Gap(8), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(8))
	leftStyle     = s.Of(panelStyle, s.Width(360), s.NoShrink(true))
	rightStyle    = s.Of(panelStyle, s.Grow(1), s.MinWidth(0))
	rowStyle      = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8))
	wrapRowStyle  = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Wrap(true))
	accountRow    = s.Of(s.Padding(6, 8), s.Radius(6), s.Gap(4), s.Hover(s.Background(s.Palette.SurfaceHover)))
	accountChosen = s.Of(s.Background(s.Palette.Selection), s.Hover(s.Background(s.Palette.Selection)))
	mainRowStyle  = s.Of(s.Grow(1), s.Direction(s.Horizontal), s.Align(s.Stretch), s.Gap(12))
	fieldStyle    = s.Of(s.Width(s.Fill))
	liveBadge     = s.Of(s.Background(s.Palette.Danger), s.TextColor(s.Palette.AccentText))
)

type categorySuggestion struct {
	Category streamlabs.Category
	Key      string
}

type tokenCheckKey struct {
	ID  string
	Seq int
}

// app holds the GUI's model signals and its service.
type app struct {
	svc  *core.Service
	opts guiOptions

	accounts   *ui.Signal[[]store.Account]
	activeID   *ui.Signal[string]
	selectedID *ui.Signal[string]
	selected   *ui.Signal[*store.Account]
	hasToken   *ui.Signal[bool]
	tokenTick  *ui.Signal[int]

	// Add-account form.
	tokenDraft *ui.Signal[string]
	labelDraft *ui.Signal[string]
	addNotice  *ui.Signal[string]
	addError   *ui.Signal[string]
	addBusy    *ui.Signal[bool]
	importBusy *ui.Signal[bool]
	loginBusy  *ui.Signal[bool]
	loginURL   *ui.Signal[string]

	// Account info actions.
	refreshBusy   *ui.Signal[bool]
	defaultBusy   *ui.Signal[bool]
	removeArmed   *ui.Signal[bool]
	removeBusy    *ui.Signal[bool]
	accountNotice *ui.Signal[string]
	accountError  *ui.Signal[string]

	// Stream details.
	title        *ui.Signal[string]
	category     *ui.Signal[string]
	categoryID   *ui.Signal[string]
	mature       *ui.Signal[bool]
	suggestions  *ui.Signal[[]categorySuggestion]
	searchBusy   *ui.Signal[bool]
	searchNote   *ui.Signal[string]
	searchError  *ui.Signal[string]
	configBusy   *ui.Signal[bool]
	configNotice *ui.Signal[string]
	configError  *ui.Signal[string]

	// Stream control/output.
	liveBusy     *ui.Signal[bool]
	stopBusy     *ui.Signal[bool]
	streamURL    *ui.Signal[string]
	streamKey    *ui.Signal[string]
	streamNotice *ui.Signal[string]
	streamError  *ui.Signal[string]
	copyNotice   *ui.Signal[string]

	// Update check and inline help.
	updateBusy   *ui.Signal[bool]
	updateNotice *ui.Signal[string]
	updateError  *ui.Signal[string]
	updateURL    *ui.Signal[string]
	helpOpen     *ui.Signal[bool]

	// Main-thread coordination state.
	searchCancel     context.CancelFunc
	searchGen        int
	selectionEpoch   int
	loginCancel      context.CancelFunc
	loginGen         int
	setActiveAccount func(id string) error
}

// newApp builds the GUI model from the store and injects defaults.
func newApp(svc *core.Service, opts guiOptions) *app {
	if opts.Login == nil {
		opts.Login = auth.Login
	}
	if opts.OpenBrowser == nil {
		opts.OpenBrowser = auth.OpenBrowser
	}
	if opts.CheckUpdate == nil {
		opts.CheckUpdate = update.CheckLatest
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if svc.Now == nil {
		svc.Now = opts.Now
	}
	a := &app{
		svc:  svc,
		opts: opts,
		setActiveAccount: func(id string) error {
			return svc.Store.SetActiveAccount(id)
		},

		accounts:   ui.NewSignalFunc([]store.Account{}, nil),
		activeID:   ui.NewSignal(""),
		selectedID: ui.NewSignal(""),
		selected:   ui.NewSignal[*store.Account](nil),
		hasToken:   ui.NewSignal(false),
		tokenTick:  ui.NewSignal(0),

		tokenDraft: ui.NewSignal(""),
		labelDraft: ui.NewSignal(""),
		addNotice:  ui.NewSignal(""),
		addError:   ui.NewSignal(""),
		addBusy:    ui.NewSignal(false),
		importBusy: ui.NewSignal(false),
		loginBusy:  ui.NewSignal(false),
		loginURL:   ui.NewSignal(""),

		refreshBusy:   ui.NewSignal(false),
		defaultBusy:   ui.NewSignal(false),
		removeArmed:   ui.NewSignal(false),
		removeBusy:    ui.NewSignal(false),
		accountNotice: ui.NewSignal(""),
		accountError:  ui.NewSignal(""),

		title:        ui.NewSignal(""),
		category:     ui.NewSignal(""),
		categoryID:   ui.NewSignal(""),
		mature:       ui.NewSignal(false),
		suggestions:  ui.NewSignalFunc([]categorySuggestion{}, nil),
		searchBusy:   ui.NewSignal(false),
		searchNote:   ui.NewSignal(""),
		searchError:  ui.NewSignal(""),
		configBusy:   ui.NewSignal(false),
		configNotice: ui.NewSignal(""),
		configError:  ui.NewSignal(""),

		liveBusy:     ui.NewSignal(false),
		stopBusy:     ui.NewSignal(false),
		streamURL:    ui.NewSignal(""),
		streamKey:    ui.NewSignal(""),
		streamNotice: ui.NewSignal(""),
		streamError:  ui.NewSignal(""),
		copyNotice:   ui.NewSignal(""),

		updateBusy:   ui.NewSignal(false),
		updateNotice: ui.NewSignal(""),
		updateError:  ui.NewSignal(""),
		updateURL:    ui.NewSignal(""),
		helpOpen:     ui.NewSignal(false),
	}

	accounts, active, err := a.storeSnapshot()
	a.applyAccounts(accounts, active, opts.InitialAccount, true)
	if err != nil {
		a.accountError.Set(userError(err))
	}
	return a
}

func (a *app) storeSnapshot() ([]store.Account, string, error) {
	accounts, err := a.svc.Store.ListAccounts()
	if err != nil {
		return nil, "", err
	}
	active, err := a.svc.Store.ActiveAccount()
	if err != nil {
		return accounts, "", err
	}
	return accounts, active, nil
}

func findAccountExact(accounts []store.Account, id string) (store.Account, bool) {
	for i := range accounts {
		if accounts[i].ID == id {
			return accounts[i], true
		}
	}
	return store.Account{}, false
}

func findAccountSelector(accounts []store.Account, selector string) (store.Account, bool) {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return store.Account{}, false
	}
	if acct, ok := findAccountExact(accounts, selector); ok {
		return acct, true
	}
	for i := range accounts {
		if accounts[i].Label != "" && strings.EqualFold(accounts[i].Label, selector) {
			return accounts[i], true
		}
	}
	sel := strings.TrimPrefix(selector, "@")
	for i := range accounts {
		if accounts[i].Identity.Username != "" && strings.EqualFold(accounts[i].Identity.Username, sel) {
			return accounts[i], true
		}
	}
	return store.Account{}, false
}

// applyAccounts replaces the account list and active marker. selectID is an
// explicit selector (ID, label, or username); when empty or unmatched the
// current selection, active account, or first account is kept.
func (a *app) applyAccounts(accounts []store.Account, active, selectID string, resetDrafts bool) {
	if accounts == nil {
		accounts = []store.Account{}
	}
	a.accounts.Set(accounts)
	a.activeID.Set(active)

	trySelect := func(acct store.Account) bool {
		same := acct.ID == a.selectedID.Peek()
		if !same || resetDrafts {
			a.loadAccount(acct)
			return true
		}
		cp := acct
		a.selected.Set(&cp)
		return true
	}

	if selectID != "" {
		if acct, ok := findAccountSelector(accounts, selectID); ok {
			if trySelect(acct) {
				return
			}
		}
	}
	if cur := a.selectedID.Peek(); cur != "" {
		if acct, ok := findAccountExact(accounts, cur); ok {
			trySelect(acct)
			return
		}
	}
	if active != "" {
		if acct, ok := findAccountExact(accounts, active); ok {
			if trySelect(acct) {
				return
			}
		}
	}
	if len(accounts) > 0 {
		trySelect(accounts[0])
		return
	}
	a.clearSelection()
}

// refreshSelectedPointer updates the selected account copy from the list
// without changing drafts or selection.
func (a *app) refreshSelectedPointer(accounts []store.Account, active string) {
	if accounts == nil {
		accounts = []store.Account{}
	}
	a.accounts.Set(accounts)
	a.activeID.Set(active)
	id := a.selectedID.Peek()
	if id == "" {
		return
	}
	if acct, ok := findAccountExact(accounts, id); ok {
		cp := acct
		a.selected.Set(&cp)
		return
	}
	a.clearSelection()
}

// reconcileStreamFields refreshes the displayed stream URL/key from the
// persisted live state of the selected account. It reports whether the
// completed account is still selected.
func (a *app) reconcileStreamFields(accounts []store.Account, accountID string) bool {
	if a.selectedID.Peek() != accountID {
		return false
	}
	acct, ok := findAccountExact(accounts, accountID)
	if !ok || acct.Live == nil {
		a.streamURL.Set("")
		a.streamKey.Set("")
		return true
	}
	a.streamURL.Set(acct.Live.RTMP)
	a.streamKey.Set(acct.Live.Key)
	return true
}

func (a *app) loadAccount(acct store.Account) {
	a.selectionEpoch++
	a.cancelSearch()
	cp := acct
	a.selectedID.Set(cp.ID)
	a.selected.Set(&cp)
	a.hasToken.Set(false)
	a.tokenTick.Update(func(n int) int { return n + 1 })
	a.removeArmed.Set(false)
	a.accountNotice.Set("")
	a.accountError.Set("")
	a.streamNotice.Set("")
	a.streamError.Set("")
	a.copyNotice.Set("")
	a.searchNote.Set("")
	a.searchError.Set("")
	a.searchBusy.Set(false)
	a.suggestions.Set([]categorySuggestion{})
	a.configNotice.Set("")
	a.configError.Set("")
	a.configBusy.Set(false)

	title := cp.Defaults.Title
	if title == "" && cp.Live != nil {
		title = cp.Live.Title
	}
	category := cp.Defaults.Category
	categoryID := cp.Defaults.CategoryID
	audience := cp.Defaults.AudienceType
	if category == "" && cp.Live != nil {
		category = cp.Live.Category
	}
	if categoryID == "" && cp.Live != nil {
		categoryID = cp.Live.CategoryID
	}
	if audience == "" && cp.Live != nil {
		audience = cp.Live.AudienceType
	}
	a.title.Set(title)
	a.category.Set(category)
	a.categoryID.Set(categoryID)
	a.mature.Set(audience == "1")
	if cp.Live != nil {
		a.streamURL.Set(cp.Live.RTMP)
		a.streamKey.Set(cp.Live.Key)
	} else {
		a.streamURL.Set("")
		a.streamKey.Set("")
	}
}

func (a *app) clearSelection() {
	a.selectionEpoch++
	a.cancelSearch()
	a.selectedID.Set("")
	a.selected.Set(nil)
	a.title.Set("")
	a.category.Set("")
	a.categoryID.Set("")
	a.mature.Set(false)
	a.suggestions.Set([]categorySuggestion{})
	a.searchNote.Set("")
	a.searchError.Set("")
	a.searchBusy.Set(false)
	a.streamURL.Set("")
	a.streamKey.Set("")
	a.removeArmed.Set(false)
	a.removeBusy.Set(false)
	a.refreshBusy.Set(false)
	a.accountNotice.Set("")
	a.accountError.Set("")
	a.streamNotice.Set("")
	a.streamError.Set("")
	a.copyNotice.Set("")
	a.configNotice.Set("")
	a.configError.Set("")
	a.configBusy.Set(false)
	a.hasToken.Set(false)
	a.tokenTick.Update(func(n int) int { return n + 1 })
}

func (a *app) cancelSearch() {
	if a.searchCancel != nil {
		a.searchCancel()
		a.searchCancel = nil
	}
	a.searchGen++
	a.searchBusy.Set(false)
}

func (a *app) selectAccount(id string) {
	if id == a.selectedID.Peek() {
		return
	}
	if acct, ok := findAccountExact(a.accounts.Peek(), id); ok {
		a.loadAccount(acct)
	}
}

func accountTitle(a store.Account) string {
	if strings.TrimSpace(a.Label) != "" {
		return a.Label
	}
	if a.Identity.Username != "" {
		return a.Identity.Username
	}
	return a.ID
}

func usernameText(a store.Account) string {
	if a.Identity.Username == "" {
		return "unknown"
	}
	return "@" + a.Identity.Username
}

func statusText(a store.Account) string {
	if a.Eligibility.ApplicationStatus == "" {
		return "unknown"
	}
	return a.Eligibility.ApplicationStatus
}

func canGoLiveText(acct *store.Account) string {
	if acct == nil || acct.Eligibility.CanBeLive == nil {
		return "Can go live: unknown"
	}
	if *acct.Eligibility.CanBeLive {
		return "Can go live: yes"
	}
	return "Can go live: no"
}

func eligibilityShort(a store.Account) string {
	if a.Eligibility.CanBeLive == nil {
		return "eligibility unknown"
	}
	if *a.Eligibility.CanBeLive {
		return "eligible"
	}
	return "not eligible"
}

func accountCanGoLive(a *store.Account) bool {
	return a != nil && (a.Eligibility.CanBeLive == nil || *a.Eligibility.CanBeLive)
}

func userError(err error) string {
	if err == nil {
		return ""
	}
	var ae *apperr.Error
	if errors.As(err, &ae) {
		if ae.Hint != "" {
			return ae.Message + " (" + ae.Hint + ")"
		}
		return ae.Message
	}
	return err.Error()
}

func makeSuggestions(categories []streamlabs.Category) []categorySuggestion {
	limit := len(categories)
	if limit > 8 {
		limit = 8
	}
	out := make([]categorySuggestion, 0, limit)
	for i := 0; i < limit; i++ {
		c := categories[i]
		out = append(out, categorySuggestion{
			Category: c,
			Key:      fmt.Sprintf("%d:%s:%s", i, c.FullName, c.GameMaskID),
		})
	}
	return out
}

func (a *app) message(sig *ui.Signal[string], st s.Attr) {
	ui.Show(func() bool { return sig.Get() != "" }, func() {
		ui.Text(sig).Style(st)
	})
}

// view makes the window's interface once. State is observed through
// bindings and handlers.
func (a *app) view() {
	ui.Watch(func() tokenCheckKey {
		return tokenCheckKey{ID: a.selectedID.Get(), Seq: a.tokenTick.Get()}
	}, func(k, _ tokenCheckKey) {
		a.watchSelectionToken(k.ID)
	})
	ui.Column().Style(rootStyle).Children(func() {
		ui.Row().Style(headerStyle).Children(func() {
			ui.Text(windowTitle).Style(titleStyle)
			if a.opts.Version != "" {
				ui.Text("v" + a.opts.Version).Style(mutedStyle)
			}
			ui.Spacer()
			ui.Button("Help").OnClick(func() { a.helpOpen.Set(true) })
			ui.Button("Open Live Monitor").OnClick(func() { ui.Current().OpenURL(liveMonitorURL) })
			ui.Button("Check for Updates").Disabled(func() bool { return a.updateBusy.Get() }).OnClick(a.checkForUpdates)
		})
		ui.Show(a.helpOpen, func() {
			ui.Column().Style(s.Padding(10), s.Gap(6), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(8)).Children(func() {
				ui.Text(helpText).Style(s.FontSize(12))
				ui.Row().Style(wrapRowStyle).Children(func() {
					ui.Button("Close Help").OnClick(func() { a.helpOpen.Set(false) })
				})
			})
		})
		ui.Show(func() bool { return a.updateError.Get() != "" }, func() {
			ui.Text(a.updateError).Style(errorStyle)
		})
		ui.Show(func() bool { return a.updateNotice.Get() != "" }, func() {
			ui.Row().Style(wrapRowStyle).Children(func() {
				ui.Text(a.updateNotice).Style(noticeStyle)
				ui.Show(func() bool { return a.updateURL.Get() != "" }, func() {
					ui.Button("Open Update Page").OnClick(func() {
						if url := a.updateURL.Peek(); url != "" {
							ui.Current().OpenURL(url)
						}
					})
				})
			})
		})
		ui.Row().Style(mainRowStyle).Children(func() {
			a.accountsPanel()
			a.rightPanel()
		})
	})
}

// watchSelectionToken verifies that the selected account still has a token.
func (a *app) watchSelectionToken(id string) {
	if id == "" {
		a.hasToken.Set(false)
		return
	}
	a.hasToken.Set(false)
	c := ui.Current()
	go func() {
		_, err := a.svc.Store.Token(id)
		ok := err == nil
		c.Post(func() {
			if a.selectedID.Peek() == id {
				a.hasToken.Set(ok)
			}
		})
	}()
}

func (a *app) accountsPanel() {
	ui.Column().Style(leftStyle).Children(func() {
		ui.Text("Accounts").Style(sectionStyle)
		ui.Show(func() bool { return len(a.accounts.Get()) == 0 }, func() {
			ui.Text("No accounts yet — add one below.").Style(mutedStyle)
		}, func() {
			ui.Column().Style(s.Gap(4)).Children(func() {
				ui.For(a.accounts, func(acct store.Account) string { return acct.ID }, func(acct store.Account) {
					a.accountRow(acct)
				})
			})
		})

		ui.Text("Add Account").Style(sectionStyle)
		ui.TextInput(a.tokenDraft).
			Password(true).
			Placeholder("Access token (hidden)").
			Label("Access Token").
			Key("token-input").
			Style(fieldStyle)
		ui.TextInput(a.labelDraft).
			Placeholder("Label (optional)").
			Label("Account Label").
			Key("label-input").
			Style(fieldStyle)
		ui.Row().Style(wrapRowStyle).Children(func() {
			ui.PrimaryButton("Add Token").
				Disabled(func() bool { return a.addBusy.Get() || a.importBusy.Get() || a.loginBusy.Get() }).
				OnClick(a.addToken)
			ui.Button("Load from PC").
				Disabled(func() bool { return a.addBusy.Get() || a.importBusy.Get() || a.loginBusy.Get() }).
				OnClick(a.loadFromPC)
			ui.Button("Login from Web").
				Disabled(func() bool { return a.addBusy.Get() || a.importBusy.Get() || a.loginBusy.Get() }).
				OnClick(a.loginFromWeb)
		})
		a.message(a.addNotice, noticeStyle)
		a.message(a.addError, errorStyle)
		ui.Show(func() bool { return a.loginURL.Get() != "" }, func() {
			ui.Column().Style(s.Gap(2)).Children(func() {
				ui.Text("If your browser did not open, open or copy this URL:").Style(floorText)
				ui.Text(a.loginURL).Style(s.FontSize(11))
			})
		})
		ui.Show(a.loginBusy, func() {
			ui.Button("Cancel Login").OnClick(a.cancelLogin)
		})

		ui.Text("Account Info").Style(sectionStyle)
		ui.Show(func() bool { return a.selected.Get() != nil }, func() {
			ui.Column().Style(s.Gap(2)).Children(func() {
				ui.Text(func() string {
					acct := a.selected.Get()
					if acct == nil {
						return ""
					}
					return "Username: " + usernameText(*acct)
				})
				ui.Text(func() string {
					acct := a.selected.Get()
					if acct == nil {
						return ""
					}
					return "Application status: " + statusText(*acct)
				})
				ui.Text(func() string {
					return canGoLiveText(a.selected.Get())
				})
				ui.Text(func() string {
					acct := a.selected.Get()
					if acct == nil {
						return ""
					}
					return "Account ID: " + acct.ID
				})
			})
			ui.Row().Style(wrapRowStyle).Children(func() {
				ui.Button("Refresh").
					Disabled(func() bool {
						acct := a.selected.Get()
						return acct == nil || a.refreshBusy.Get()
					}).
					OnClick(a.refreshAccount)
				ui.Button("Set as Default").
					Disabled(func() bool {
						acct := a.selected.Get()
						return acct == nil || a.activeID.Get() == acct.ID || a.defaultBusy.Get()
					}).
					OnClick(a.setDefault)
				ui.Button(func() string {
					if a.removeArmed.Get() {
						return "Confirm Remove"
					}
					return "Remove"
				}).
					Disabled(func() bool {
						acct := a.selected.Get()
						return acct == nil || a.removeBusy.Get()
					}).
					OnClick(a.removeSelected)
			})
		}, func() {
			ui.Text("Select or add an account to see its details.").Style(mutedStyle)
		})
		a.message(a.accountNotice, noticeStyle)
		a.message(a.accountError, errorStyle)
	})
}

func (a *app) accountRow(acct store.Account) {
	title := accountTitle(acct)
	ui.Row().Style(accountRow, s.When(func() bool {
		return a.selectedID.Get() == acct.ID
	}, accountChosen)).
		Label("Account: " + title).
		Key("account-" + acct.ID).
		OnClick(func() { a.selectAccount(acct.ID) }).
		Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				ui.Row().Style(wrapRowStyle).Children(func() {
					ui.Text(title).Style(s.FontWeight(s.Medium))
					if acct.Identity.Username != "" {
						ui.Text(usernameText(acct)).Style(floorText)
					}
				})
				ui.Row().Style(wrapRowStyle).Children(func() {
					ui.Show(func() bool { return a.activeID.Get() == acct.ID }, func() {
						ui.Badge("Default")
					})
					if acct.Live != nil {
						ui.Badge("LIVE").Style(liveBadge)
					}
					ui.Text(eligibilityShort(acct)).Style(floorText)
				})
			})
		})
}

func (a *app) rightPanel() {
	ui.Column().Style(rightStyle).Children(func() {
		ui.Text("Stream Details").Style(sectionStyle)
		ui.Column().Style(s.Gap(8)).Children(func() {
			ui.TextInput(a.title).
				Placeholder("Stream title").
				Label("Stream Title").
				Key("title-input").
				Style(fieldStyle)
			ui.Row().Style(rowStyle).Children(func() {
				ui.TextInput(a.category).
					Placeholder("Category name").
					OnChange(func() {
						a.categoryID.Set("")
						a.cancelSearch()
						a.suggestions.Set([]categorySuggestion{})
						a.searchNote.Set("")
						a.searchError.Set("")
					}).
					Label("Category").
					Key("category-input").
					Style(s.Grow(1), s.MinWidth(0))
				ui.Button("Search").
					Disabled(func() bool {
						acct := a.selected.Get()
						return acct == nil || a.searchBusy.Get()
					}).
					OnClick(a.searchCategories)
			})
			a.message(a.searchNote, floorText)
			a.message(a.searchError, errorStyle)
			ui.Show(func() bool { return len(a.suggestions.Get()) > 0 }, func() {
				ui.Row().Style(wrapRowStyle).Children(func() {
					ui.For(a.suggestions, func(sug categorySuggestion) string { return sug.Key }, func(sug categorySuggestion) {
						ui.Button(sug.Category.FullName).
							Key("suggestion-" + sug.Key).
							OnClick(func() { a.chooseCategory(sug.Category) })
					})
				})
			})
			ui.Checkbox(a.mature, "Enable mature content").Key("mature-checkbox")
			ui.Button("Save Config").
				Disabled(func() bool {
					acct := a.selected.Get()
					return acct == nil || a.configBusy.Get()
				}).
				OnClick(a.saveConfig)
			a.message(a.configNotice, noticeStyle)
			a.message(a.configError, errorStyle)
		})

		ui.Text("Stream Control").Style(sectionStyle)
		ui.Column().Style(s.Gap(8)).Children(func() {
			ui.Row().Style(wrapRowStyle).Children(func() {
				ui.PrimaryButton("Go Live").
					Disabled(func() bool { return !a.canGoLive() }).
					OnClick(a.goLive)
				ui.Button("End Live").
					Disabled(func() bool { return !a.canEndLive() }).
					OnClick(a.endLive)
			})
			ui.Row().Style(rowStyle).Children(func() {
				ui.TextInput(a.streamURL).
					ReadOnly(true).
					Placeholder("Stream URL").
					Label("Stream URL").
					Key("stream-url").
					Style(s.Grow(1), s.MinWidth(0))
				ui.Button("Copy URL").
					Disabled(func() bool { return a.streamURL.Get() == "" }).
					OnClick(a.copyURL)
			})
			ui.Row().Style(rowStyle).Children(func() {
				ui.TextInput(a.streamKey).
					ReadOnly(true).
					Placeholder("Stream Key").
					Label("Stream Key").
					Key("stream-key").
					Style(s.Grow(1), s.MinWidth(0))
				ui.Button("Copy Key").
					Disabled(func() bool { return a.streamKey.Get() == "" }).
					OnClick(a.copyKey)
			})
			a.message(a.streamNotice, noticeStyle)
			a.message(a.streamError, errorStyle)
			a.message(a.copyNotice, noticeStyle)
		})
	})
}

func (a *app) canGoLive() bool {
	acct := a.selected.Get()
	if acct == nil || !a.hasToken.Get() || a.liveBusy.Get() || a.stopBusy.Get() || acct.Live != nil {
		return false
	}
	return accountCanGoLive(acct)
}

func (a *app) canEndLive() bool {
	acct := a.selected.Get()
	if acct == nil || acct.Live == nil || a.liveBusy.Get() || a.stopBusy.Get() {
		return false
	}
	return true
}

func (a *app) addToken() {
	if a.addBusy.Peek() {
		return
	}
	token := strings.TrimSpace(a.tokenDraft.Peek())
	label := strings.TrimSpace(a.labelDraft.Peek())
	if token == "" {
		a.addNotice.Set("")
		a.addError.Set("Token is required.")
		return
	}
	c := ui.Current()
	epoch := a.selectionEpoch
	a.addNotice.Set("")
	a.addError.Set("")
	a.addBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		added, addErr := a.svc.AddAccount(ctx, token, core.AddOptions{Label: label, Source: "token"})
		var accounts []store.Account
		var active string
		err := addErr
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.addBusy.Set(false)
			if err != nil {
				a.addError.Set(userError(err))
				return
			}
			a.tokenDraft.Set("")
			a.labelDraft.Set("")
			title := accountTitle(added.Account)
			msg := "Account updated: " + title
			if added.Created {
				msg = "Account added: " + title
			}
			if len(added.Warnings) > 0 {
				msg += " (" + added.Warnings[0].Message + ")"
			}
			a.addNotice.Set(msg)
			if epoch != a.selectionEpoch {
				a.applyAccounts(accounts, active, a.selectedID.Peek(), false)
				return
			}
			a.applyAccounts(accounts, active, added.Account.ID, true)
		})
	}()
}

func (a *app) loadFromPC() {
	if a.importBusy.Peek() {
		return
	}
	c := ui.Current()
	epoch := a.selectionEpoch
	a.addNotice.Set("")
	a.addError.Set("")
	a.importBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		res, err := a.svc.ImportLocal(ctx, core.ImportOptions{})
		var accounts []store.Account
		var active string
		if err == nil {
			if len(res.Added) > 0 {
				if act, actErr := a.svc.Store.ActiveAccount(); actErr == nil && act == "" {
					if setErr := a.svc.Store.SetActiveAccount(res.Added[0].Account.ID); setErr != nil {
						err = setErr
					}
				}
			}
			if err == nil {
				accounts, active, err = a.storeSnapshot()
			}
		}
		c.Post(func() {
			a.importBusy.Set(false)
			if err != nil {
				a.addError.Set(userError(err))
				return
			}
			switch {
			case len(res.Added) > 0:
				msg := fmt.Sprintf("Loaded %d account(s) from Streamlabs Desktop.", len(res.Added))
				if len(res.Invalid) > 0 {
					msg += fmt.Sprintf(" %d token(s) could not be imported.", len(res.Invalid))
				}
				a.addNotice.Set(msg)
				target := res.Added[0].Account.ID
				if epoch != a.selectionEpoch {
					a.applyAccounts(accounts, active, a.selectedID.Peek(), false)
					return
				}
				a.applyAccounts(accounts, active, target, true)
			case len(res.Invalid) > 0:
				a.addError.Set("Could not import local token(s): " + res.Invalid[0].Message)
				a.applyAccounts(accounts, active, a.selectedID.Peek(), false)
			default:
				a.addNotice.Set("No Streamlabs Desktop tokens found.")
				a.applyAccounts(accounts, active, a.selectedID.Peek(), false)
			}
		})
	}()
}

func (a *app) loginFromWeb() {
	if a.loginBusy.Peek() {
		return
	}
	c := ui.Current()
	epoch := a.selectionEpoch
	label := strings.TrimSpace(a.labelDraft.Peek())
	if a.loginCancel != nil {
		a.loginCancel()
		a.loginCancel = nil
	}
	a.loginGen++
	gen := a.loginGen
	ctx, cancel := context.WithTimeout(context.Background(), loginTimeout)
	a.loginCancel = cancel
	a.loginURL.Set("")
	a.addNotice.Set("Complete the login in your browser, then return here.")
	a.addError.Set("")
	a.loginBusy.Set(true)
	cfg := auth.Config{OpenBrowser: a.opts.OpenBrowser}
	opts := auth.LoginOptions{
		Timeout: loginTimeout,
		OnURL: func(url string) {
			c.Post(func() {
				if gen != a.loginGen || !a.loginBusy.Peek() {
					return
				}
				a.loginURL.Set(url)
				a.addNotice.Set("If your browser did not open, open or copy the login URL below.")
			})
		},
	}
	go func() {
		defer cancel()
		res, err := a.opts.Login(ctx, cfg, opts)
		var added *core.AddedAccount
		var accounts []store.Account
		var active string
		if err == nil {
			if res == nil || strings.TrimSpace(res.Token) == "" {
				err = apperr.New(apperr.CodeAuthRequired, "login did not return a token")
			} else {
				added, err = a.svc.AddAccount(ctx, res.Token, core.AddOptions{
					Label:            label,
					Source:           "web_login",
					PlatformID:       res.PlatformID,
					PlatformUsername: res.PlatformUsername,
				})
			}
		}
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			if gen != a.loginGen {
				return
			}
			a.loginCancel = nil
			a.loginBusy.Set(false)
			a.loginURL.Set("")
			if err != nil {
				a.addNotice.Set("")
				a.addError.Set(userError(err))
				return
			}
			a.labelDraft.Set("")
			title := accountTitle(added.Account)
			a.addNotice.Set("Logged in: " + title)
			if epoch != a.selectionEpoch {
				a.applyAccounts(accounts, active, a.selectedID.Peek(), false)
				return
			}
			a.applyAccounts(accounts, active, added.Account.ID, true)
		})
	}()
}

func (a *app) cancelLogin() {
	if !a.loginBusy.Peek() {
		return
	}
	a.loginGen++
	if a.loginCancel != nil {
		a.loginCancel()
		a.loginCancel = nil
	}
	a.loginBusy.Set(false)
	a.loginURL.Set("")
	a.addError.Set("")
	a.addNotice.Set("Login cancelled.")
}

func (a *app) refreshAccount() {
	if a.refreshBusy.Peek() {
		return
	}
	acct := a.selected.Peek()
	if acct == nil {
		return
	}
	id := acct.ID
	c := ui.Current()
	epoch := a.selectionEpoch
	a.accountNotice.Set("")
	a.accountError.Set("")
	a.refreshBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		_, err := a.svc.RefreshAccount(ctx, id)
		var accounts []store.Account
		var active string
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.refreshBusy.Set(false)
			if err != nil {
				if epoch == a.selectionEpoch {
					a.accountError.Set(userError(err))
				}
				return
			}
			if epoch != a.selectionEpoch {
				a.refreshSelectedPointer(accounts, active)
				return
			}
			a.applyAccounts(accounts, active, id, false)
			a.accountNotice.Set("Account refreshed.")
		})
	}()
}

func (a *app) setDefault() {
	acct := a.selected.Peek()
	if acct == nil || a.defaultBusy.Peek() {
		return
	}
	id := acct.ID
	if a.activeID.Peek() == id {
		return
	}
	c := ui.Current()
	epoch := a.selectionEpoch
	a.accountNotice.Set("")
	a.accountError.Set("")
	a.defaultBusy.Set(true)
	go func() {
		err := a.setActiveAccount(id)
		var accounts []store.Account
		var active string
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.defaultBusy.Set(false)
			if err != nil {
				if epoch == a.selectionEpoch && a.selectedID.Peek() == id {
					a.accountError.Set(userError(err))
				}
				return
			}
			if epoch != a.selectionEpoch {
				a.refreshSelectedPointer(accounts, active)
				if a.selectedID.Peek() == id {
					a.accountNotice.Set("Set as default account.")
				}
				return
			}
			a.applyAccounts(accounts, active, id, false)
			a.accountNotice.Set("Set as default account.")
		})
	}()
}

func (a *app) removeSelected() {
	acct := a.selected.Peek()
	if acct == nil || a.removeBusy.Peek() {
		return
	}
	if !a.removeArmed.Peek() {
		a.removeArmed.Set(true)
		a.accountError.Set("")
		a.accountNotice.Set("Click Confirm Remove to remove this account.")
		return
	}
	a.removeArmed.Set(false)
	id := acct.ID
	c := ui.Current()
	epoch := a.selectionEpoch
	a.accountNotice.Set("")
	a.accountError.Set("")
	a.removeBusy.Set(true)
	go func() {
		err := a.svc.DeleteAccount(id, false)
		var accounts []store.Account
		var active string
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.removeBusy.Set(false)
			if err != nil {
				if epoch == a.selectionEpoch {
					a.accountError.Set(userError(err))
				}
				return
			}
			if epoch != a.selectionEpoch {
				a.applyAccounts(accounts, active, a.selectedID.Peek(), false)
				a.accountNotice.Set("Account removed.")
				return
			}
			a.applyAccounts(accounts, active, "", true)
			a.accountNotice.Set("Account removed.")
		})
	}()
}

func (a *app) chooseCategory(cat streamlabs.Category) {
	a.category.Set(cat.FullName)
	a.categoryID.Set(cat.GameMaskID)
	a.searchError.Set("")
	a.searchNote.Set("Category selected: " + cat.FullName)
}

func (a *app) searchCategories() {
	acct := a.selected.Peek()
	if acct == nil {
		a.searchNote.Set("")
		a.searchError.Set("Select an account first.")
		return
	}
	query := strings.TrimSpace(a.category.Peek())
	a.searchNote.Set("")
	a.searchError.Set("")
	if query == "" {
		a.searchError.Set("Enter a category name to search.")
		return
	}
	if a.searchBusy.Peek() {
		return
	}
	a.cancelSearch()
	ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
	gen := a.searchGen
	a.searchCancel = cancel
	a.searchBusy.Set(true)
	a.searchNote.Set("Searching…")
	a.suggestions.Set([]categorySuggestion{})
	accountID := acct.ID
	c := ui.Current()
	go func() {
		defer cancel()
		cats, err := a.svc.SearchCategories(ctx, accountID, query)
		c.Post(func() {
			if gen != a.searchGen {
				return
			}
			a.searchCancel = nil
			a.searchBusy.Set(false)
			if err != nil {
				a.searchNoticeError(userError(err))
				return
			}
			a.suggestions.Set(makeSuggestions(cats))
			if len(cats) == 0 {
				a.searchNote.Set("No categories found.")
			} else {
				a.searchNote.Set(fmt.Sprintf("%d category result(s). Click a suggestion to select it.", len(cats)))
			}
		})
	}()
}

func (a *app) searchNoticeError(msg string) {
	a.searchNote.Set("")
	a.searchError.Set(msg)
}

func (a *app) saveConfig() {
	acct := a.selected.Peek()
	if acct == nil || a.configBusy.Peek() {
		return
	}
	id := acct.ID
	title := strings.TrimSpace(a.title.Peek())
	category := strings.TrimSpace(a.category.Peek())
	categoryID := strings.TrimSpace(a.categoryID.Peek())
	audience := "0"
	if a.mature.Peek() {
		audience = "1"
	}
	c := ui.Current()
	epoch := a.selectionEpoch
	a.configNotice.Set("")
	a.configError.Set("")
	a.configBusy.Set(true)
	go func() {
		updated, err := a.svc.Store.UpdateAccount(id, func(acct *store.Account) error {
			acct.Defaults.Title = title
			acct.Defaults.Category = category
			acct.Defaults.CategoryID = categoryID
			acct.Defaults.AudienceType = audience
			return nil
		})
		var accounts []store.Account
		var active string
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.configBusy.Set(false)
			if err != nil {
				if epoch == a.selectionEpoch {
					a.configError.Set(userError(err))
				}
				return
			}
			if epoch != a.selectionEpoch {
				a.refreshSelectedPointer(accounts, active)
				return
			}
			a.applyAccounts(accounts, active, updated.ID, false)
			a.configNotice.Set("Stream configuration saved.")
		})
	}()
}

func (a *app) goLive() {
	acct := a.selected.Peek()
	if acct == nil || a.liveBusy.Peek() || a.stopBusy.Peek() {
		return
	}
	id := acct.ID
	req := core.StartRequest{
		Title:      strings.TrimSpace(a.title.Peek()),
		Category:   strings.TrimSpace(a.category.Peek()),
		CategoryID: strings.TrimSpace(a.categoryID.Peek()),
		Mature:     a.mature.Peek(),
		MatureSet:  true,
	}
	c := ui.Current()
	epoch := a.selectionEpoch
	a.streamNotice.Set("")
	a.streamError.Set("")
	a.copyNotice.Set("")
	a.liveBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		outcome, err := a.svc.StartStream(ctx, id, req)
		var accounts []store.Account
		var active string
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.liveBusy.Set(false)
			if err != nil {
				if epoch == a.selectionEpoch || a.selectedID.Peek() == id {
					a.streamError.Set(userError(err))
				}
				return
			}
			if epoch != a.selectionEpoch {
				a.refreshSelectedPointer(accounts, active)
				if a.reconcileStreamFields(accounts, id) {
					if outcome.AlreadyLive {
						a.streamNotice.Set("Stream is already live.")
					} else {
						a.streamNotice.Set("You are live. Copy the URL and key into your streaming software.")
					}
				}
				return
			}
			a.applyAccounts(accounts, active, id, false)
			a.reconcileStreamFields(accounts, id)
			if outcome.AlreadyLive {
				a.streamNotice.Set("Stream is already live.")
			} else {
				a.streamNotice.Set("You are live. Copy the URL and key into your streaming software.")
			}
		})
	}()
}

func (a *app) endLive() {
	acct := a.selected.Peek()
	if acct == nil || acct.Live == nil || a.stopBusy.Peek() || a.liveBusy.Peek() {
		return
	}
	id := acct.ID
	c := ui.Current()
	epoch := a.selectionEpoch
	a.streamNotice.Set("")
	a.streamError.Set("")
	a.copyNotice.Set("")
	a.stopBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		out, err := a.svc.StopStream(ctx, id, "")
		var accounts []store.Account
		var active string
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.stopBusy.Set(false)
			if err != nil {
				if epoch == a.selectionEpoch || a.selectedID.Peek() == id {
					a.streamError.Set(userError(err))
				}
				return
			}
			if epoch != a.selectionEpoch {
				a.refreshSelectedPointer(accounts, active)
				if a.reconcileStreamFields(accounts, id) {
					if out != nil && out.AlreadyStopped {
						a.streamNotice.Set("Stream was already stopped.")
					} else {
						a.streamNotice.Set("Stream ended.")
					}
				}
				return
			}
			a.applyAccounts(accounts, active, id, false)
			a.reconcileStreamFields(accounts, id)
			if out != nil && out.AlreadyStopped {
				a.streamNotice.Set("Stream was already stopped.")
			} else {
				a.streamNotice.Set("Stream ended.")
			}
		})
	}()
}

func (a *app) copyURL() {
	url := a.streamURL.Peek()
	if url == "" {
		return
	}
	ui.Current().Clipboard().SetText(url)
	a.copyNotice.Set("Stream URL copied.")
}

func (a *app) copyKey() {
	key := a.streamKey.Peek()
	if key == "" {
		return
	}
	if err := copyConcealed(key); err != nil {
		ui.Current().Clipboard().SetText(key)
		a.copyNotice.Set("Stream key copied (concealed clipboard unavailable).")
		return
	}
	a.copyNotice.Set("Stream key copied (concealed).")
}

func (a *app) checkForUpdates() {
	if a.updateBusy.Peek() {
		return
	}
	c := ui.Current()
	a.updateNotice.Set("")
	a.updateError.Set("")
	a.updateURL.Set("")
	a.updateBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
		defer cancel()
		release, err := a.opts.CheckUpdate(ctx, a.opts.Version)
		c.Post(func() {
			a.updateBusy.Set(false)
			if err != nil {
				a.updateError.Set(userError(err))
				return
			}
			if release == nil {
				a.updateError.Set("Update check returned no result.")
				return
			}
			if release.UpdateAvailable {
				a.updateNotice.Set(fmt.Sprintf("Update available: %s (current %s).", release.Latest, release.Current))
				a.updateURL.Set(release.URL)
				return
			}
			current := release.Current
			if current == "" {
				current = a.opts.Version
			}
			a.updateNotice.Set(fmt.Sprintf("You are up to date (%s).", current))
		})
	}()
}
