# GUI Redesign (Operations Console) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

**Goal:** Redesign the native MyGo GUI in `app.go` into the production-grade Operations Console approved in `docs/superpowers/specs/2026-12-20-gui-redesign-design.md`.

**Architecture:** Keep one `app` model in package main with existing `core.Service` behavior, split styling tokens into `gui_theme.go`, render the new shell/onboarding/console/live flows in `app.go` (optionally `gui_view.go`), and update `app_test.go` plus a new independent `gui_redesign_test.go`. Core/CLI packages untouched.

**Tech Stack:** Go 1.27.5, MyGo v1.0.0-beta.14 native `ui`/`style` packages, `ui.NewTester`.

**Spec:** `docs/superpowers/specs/2026-12-20-gui-redesign-design.md`

## Global Constraints

- Only GUI-owned files: `gui_theme.go` (Task 1), `app.go` + `app_test.go` (Task 3), `gui_redesign_test.go` (Task 4), controller owns `main.go`/`README.md`/`docs/assets/gui.png`. Do not touch CLI/core/store/api packages or go.mod.
- Native MyGo widgets only; no new dependencies; no web assets. Read MyGo docs/source in `/home/jveko/go/pkg/mod/github.com/egoist/mygo@v1.0.0-beta.14/docs/ui/` and the maintenance guide (`mise exec -- go tool mygo skills get maintenance`).
- Views run once; state in signals; never write signals in bindings/goroutines (use `c.Post`); structure uses `ui.Show`/`ui.For`/`ui.Dynamic`; tests use `ui.NewTester` with fake API/store (`store.Open(dir, store.WithoutKeyring())`), no real network/keyring, deterministic clock; `tt.Untracked()`, `tt.StaticEffects()`, `tt.OwnedWrites()`, `tt.StoreWrites()` empty.
- Secrets: never print tokens; stream key masked by default and copied with concealed clipboard (`writeConcealedText` path preserved); tokens never in UI text.
- Preserve existing user functionality and test seams: add token, import-local, web login + cancel, refresh, make active, remove, category search/suggestions, mature, save defaults, prefill Go Live, preflight+start, end live, copy URL/key, open live monitor, check updates, help. Keep keys `token-input`, `label-input`, `account-<id>`, `stream-url`, `stream-key`; keep `Account: <title>` row labels.
- Copy deck/accessibility names are contract; see design spec (e.g. `Sign in with browser`, `Import from Streamlabs Desktop`, `Advanced: paste a token`, `Add Token`, `Cancel Login`, `Add Account`, `Refresh`, `Make Active`, `Remove`, `Remove Account`, `Go Live`, `Go Live Now`, `End Live`, `End Live Now`, `Keep Streaming`, `Save Defaults`, `Copy URL`, `Copy Key`, `Show`/`Hide`, `Help`, `Close Help`, `Check for Updates`, `Open Update Page`, `Open LIVE Monitor`, `Close`).
- `mise exec -- go test ./...` must pass; `mise exec -- go tool mygo vet .` must pass; `gofmt` clean. Subagents do not git commit.

## Review Focus

- Hidden/unlabeled controls, pointer-only interaction, focus loss or focus traps, Escape/Enter behavior, and accessible names/roles for every interactive element.
- Secret leakage: tokens never shown/announced/copied; stream key masked by default, concealed copy, reveal resets on account switch/live transitions; copy/error messages never contain secrets.
- Dialog correctness: Remove, End LIVE, preflight Review, Add Account, Help; default safe button, cancel no-ops, busy/error states, double-submit guards.
- Layout resilience: 960×640 minimum, 20+ accounts with scrolling, long/Unicode labels/titles/errors, sidebar/header wrapping, no clipped actions or zero-size controls.
- Async correctness: epoch/cancel guards for account switch/search/login/live actions; stale responses cannot overwrite current account; live timer cleanup; warnings shown without losing input.

---

### Task 1: Theme tokens, semantic colors, theme installer (`gui_theme.go`)

**Files:** Create `gui_theme.go` (+ `gui_theme_test.go` if useful). Owned by ThemeSystem agent.

**Exports (same package main):**
```go
const (
    guiWindowWidth  = 1120
    guiWindowHeight = 800
    guiMinWidth     = 960
    guiMinHeight    = 640
    guiSidebarWidth = 300
)

var (
    colorTextSecondary = s.LightDark(s.Hex("#52525b"), s.Hex("#a1a1aa"))
    colorSuccessFg     = s.LightDark(s.Hex("#15803d"), s.Hex("#4ade80"))
    colorSuccessBg     = s.LightDark(s.Hex("#e7f6ec"), s.Hex("#12301e"))
    colorWarningFg     = s.LightDark(s.Hex("#92400e"), s.Hex("#fbbf24"))
    colorWarningBg     = s.LightDark(s.Hex("#fdf1e3"), s.Hex("#3a2a0c"))
    colorDangerFg      = s.LightDark(s.Hex("#b91c1c"), s.Hex("#f87171"))
    colorDangerBg      = s.LightDark(s.Hex("#fdeaea"), s.Hex("#3b1414"))
    colorInfoFg        = s.LightDark(s.Hex("#1d4ed8"), s.Hex("#93c5fd"))
    colorInfoBg        = s.LightDark(s.Hex("#e8f0fe"), s.Hex("#15233f"))
    colorLiveBg        = s.Hex("#b91c1c")
    colorLiveFg        = s.Hex("#ffffff")
)

// installAppTheme configures the window's light/dark themes with brand accent,
// accessible success/warning/danger/focus/border-strong colors, radius 6, and
// applies c.Preferences(). Call from the view via ui.Effect (or per docs).
func installAppTheme(c *ui.Context)
```
Verify exact type of `s.LightDark`/`s.Hex` compatibility with `style.Color` fields via MyGo source. `installAppTheme` must build light/dark from `ui.LightTheme()`/`ui.DarkTheme()`, override Accent/AccentHover/AccentPressed/AccentText, Success/Warning/Danger/Focus/BorderStrong (and TextMuted if needed) to meet measured contrast, set Radius 6, call `WithPreferences(c.Preferences())`, and `c.SetThemes(light, dark)` so OS light/dark works. Add a small `ui.NewTester` test if practical verifying `Theme().Dark`/accent/radius after mount; otherwise ensure `mygo vet` clean.

---

### Task 2: MyGo API cookbook (research, no code)

**Files:** none. Output in report only. Owned by ApiCookbook agent.

Extract exact signatures/usage/tests for: `ui.List` (select/RowLabel/RowHeight/OnActivate/Children/empty state), `ui.Sidebar`, `ui.Form`/`ui.Field` (`Error`, `Description`), `ui.Dialog`/`DialogBase`/`AlertDialog` (open signals, roles, Escape, buttons, destructive/default styling, nesting in tests), `ui.Combobox`/`Autocomplete` (or advise Search+chips), `ui.Toolbar`, `ui.Tooltip`, `ui.Spinner`, `ui.Toast`/`c.Toast`/`c.ToastAction`, `ui.Toggle`/`Checkbox`, `ui.Shortcut` (Cmd/Ctrl modifiers), `ui.Transition`/`ui.Animate`, `ui.ScrollView`, style state attrs (`s.FocusVisible`, `s.Disabled`, `Role`/`RoleHeading`/`RoleStatus`/`RoleAlert`/`RoleOption`/`RoleList`/`RoleDialog` etc.), `c.Announce`, `c.OpenURL`, `c.WriteClipboard`, `ui.TextInput.Password(func() bool)`, `tt.Access*`, `tt.SetDark`, `tt.Resize`, `tt.Advance`. Keep under ~800 words with code snippets.

---

### Task 3: Operations Console rewrite (`app.go`, `app_test.go`)

**Files:** Rewrite `app.go` (+ optionally new `gui_view.go` if splitting), update `app_test.go`. Owned by GuiRedesign agent.

**Interfaces preserved:** `guiOptions`, `newApp(svc *core.Service, opts guiOptions) *app`, `func (a *app) view()`, `writeConcealedText`, `setActiveAccount` hook, core service calls. Use tokens from `gui_theme.go`.

**Required UI behavior (see design spec for full details/copy):**
- Shell: header (title + version + `Help` + `Check for Updates`), sidebar (300px, scrollable) / main pane scrollable, status bar; call `installAppTheme(ui.Current())` in view.
- Zero accounts: centered onboarding card (`Connect your first account`) with primary `Sign in with browser`, secondary `Import from Streamlabs Desktop`, and `Advanced: paste a token` toggle revealing `Access Token` + `Account Label` + `Add Token`. Pending browser state: spinner, `Waiting for browser sign-in…`, login URL read-only text, `Copy Login Link`, `Open Login Link`, `Cancel Login`. Import pending/results inline. Errors inline.
- Accounts exist: sidebar heading `Accounts` + `Add Account` button opening Add Account dialog with same three methods + `Close`; account list scrollable and keyboard-operable (use `ui.List` or focusable option rows with roles/selection; row `Label("Account: "+title)`, monogram, label/@username, LIVE/Active/eligibility chip). Sidebar selection loads account info/defaults/live state; preserve epoch guards.
- Account band in main pane: `@username`/label, Active chip, eligibility chip (`Eligible`/`Not eligible`/`Not checked`), last checked/source support text, actions `Refresh`, `Make Active`, `Remove`. Remove dialog (`Remove account?` / `Cancel` default / destructive `Remove Account`); live accounts refused inline before dialog.
- Stream Details card: visible labels (keep accessible names/keys `Stream Title`, `Category`), title input, category input + `Search` + suggestion list (stable, scroll/popover or compact list; clicking selects; editing clears ID/suggestions/cancels search), mature checkbox `Enable mature content` + helper, `Save Defaults` secondary action + inline status/error; toast `Saved for @user.`.
- Stream Control card: status line explaining blockers/busy/live; `Go Live` + `End Live`. Go Live runs `svc.PreviewStart` then shows `Review your LIVE` dialog (account, title, category, audience, note, `Cancel` + `Go Live Now`); confirm runs `svc.StartStream`. Failure keeps dialog/inline error. Existing live state disables Go Live / enables End Live.
- LIVE state: band with red dot + `LIVE` + elapsed timer from `Live.StartedAt` (opts.Now, c.After ticker cleanup; testable with tt.Advance), `Open LIVE Monitor`; restored-session note when applicable. `Stream URL` read-only; `Stream Key` masked by default with `Password(func() bool { return !revealKey.Get() })` + `Show`/`Hide`; `Copy URL` and `Copy Key` (concealed, existing fallback) with toasts/announcements; reveal resets on switch/start/end.
- End Live: `End LIVE?` dialog naming account/title, consequence text, `Keep Streaming` default + destructive `End Live Now`; confirm calls StopStream; success clears live state and shows `LIVE ended.`; errors inline.
- Help dialog with original `helpText` + `Close Help`; update check shows busy + inline notice/toast with `Open Update Page`; no layout-destroying banners.
- Accessibility: roles/headings/status/alerts, `Announce` on key events, tooltips/disabled reason, checkbox min height 24, field labels visible + accessible names, keyboard-operable list, Escape closes dialogs (via MyGo dialogs), no Go Live keyboard shortcut.
- Keep durability: toasts/inline notes; never token in UI; keyring fallback warning shown distinctly (warning style) not as success.

**Tests (`app_test.go`):** Update all existing flows to new labels/dialogs and add tests for onboarding methods, add dialog, login pending/cancel, keyboard list selection, preflight cancel/confirm, preview error, start error, masked key + reveal reset, copy key concealed, live timer (tt.Advance), End Live cancel/confirm/error, Remove dialog cancel/confirm + live refusal, Make Active, Save Defaults, help dialog, update notice, category stale-search cancellation, long content/resize smoke, clean signals/effects.

Run `gofmt`, `mise exec -- go test -count=1 .`, `mise exec -- go vet .`, `mise exec -- go tool mygo vet .`, and `go test -race -count=1 .`. Report test output and any deviations.

---

### Task 4: Independent test hardening (`gui_redesign_test.go`)

**Files:** Create `gui_redesign_test.go` only. Owned by Tester/Hardening agent, after Task 3.

Add independent tests from AccessibilityUX checklist that don't duplicate `app_test.go`: accessible names/roles for all interactive elements; account list role/focus/keyboard selection + exactly one selected; dialog role/focus/Escape/default focus (Remove, End Live, Review, Help); empty/invalid token error association; busy state accessibility/focus; masked key + reveal; announcements on live/copy/keychain warning; 900×640 with 20 accounts (no zero-size/clipped interactive controls); long/Unicode labels/titles/errors; dark theme (`tt.SetDark(true)`) and text scale maybe; `Untracked/StaticEffects` empty; any bugs found reported with repro (do not fix app.go).

---

### Task 5: Integration, visual verification, docs, open GUI (controller)

- `main.go`: use `guiWindowWidth/Height`, `guiMinWidth/Height` constants (1120×800, min 960×640).
- Run full checks: `gofmt -l .`, `go vet ./...`, `go tool mygo vet .`, `go test -count=1 ./...`, `CGO_ENABLED=0 go test -count=1 ./...`, `-race .`/key pkgs, builds incl. windows cmd/sltk.
- Build `-tags e2e`; run real-window Xvfb automation smoke exercising onboarding, token-add with fake? (production binary has real API; e2e smoke can inspect layout/help; deep flows via Tester already). Capture fresh screenshot via `mygo-automation screenshot` or X11 root; replace `docs/assets/gui.png`; inspect visually.
- Update README GUI workflow/buttons copy and any AGENTS references; ensure claims match.
- `mise exec -- go tool mygo build`; restart `sltk-gui-vnc` service on `:110` with new production binary (clean env), verify screen has new design, reopen via Rex client `client.url.open` noVNC URL.
- Commit in logical commits; ledger updates.

---

### Task 6: Final review & fix pass

Dispatch fresh reviewer on the GUI redesign diff/spec; fix Critical/Important findings with regression tests; re-run full checks; final report.
