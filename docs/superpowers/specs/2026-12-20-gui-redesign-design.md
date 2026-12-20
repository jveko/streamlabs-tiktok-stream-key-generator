# GUI Redesign — Operations Console

Date: 2026-12-20
Status: approved (Option 2)

## Intent

Turn the functional two-column form in `app.go` into a production-grade
native desktop operations console for managing TikTok LIVE stream keys across
multiple accounts. Research came from six librarian slices: current-UI audit,
production desktop patterns, visual design system, MyGo v1.0.0-beta.14
widget audit, accessibility/resilience, and onboarding/live-flow research.

The core CLI, store, auth, and Streamlabs client are unchanged. Only the GUI
surface, its tests, and its screenshot/docs change.

## Goals

- One clear primary action per state; progressive disclosure instead of an
  always-visible form wall.
- Keyboard- and screen-reader-operable account list with visible selection and
  scrolling at any supported window size.
- Stateful LIVE experience: preflight review, live status with elapsed time,
  masked stream key with reveal, concealed copy, deliberate End LIVE.
- Safe destructive actions via confirmation dialogs (Remove account, End LIVE).
- Production visual system: measured accessible contrast, hierarchy, theme
  following light/dark via `c.SetThemes`, visible labels, consistent
  spacing/typography, inline field errors, toasts for transient success.
- Keep all existing functionality: multi-account add (token paste, local
  import, web PKCE login + cancel), refresh, make active, remove, category
  search, mature toggle, save defaults, Go Live, End Live, copy URL/key,
  Open Live Monitor, Help, update check.

## Non-goals

- No CLI/core/store behavior changes.
- No command palette (`⌘K`), no scheduling UI, no fake OBS deep-links.
- No new Go dependencies or web frontend.
- No new MyGo version upgrade.

## Principles

1. **Progressive disclosure** — first-run onboarding, add-account dialog when
   accounts exist, preflight review before going live.
2. **Specific confirmations** — destructive dialogs name the account and state
   consequences; default button is safe.
3. **Visibility of status** — LIVE band with elapsed time, eligibility chips,
   busy spinners/labels, disabled reasons, persistent selected account.
4. **Secrets are handled visibly** — masked stream key with Show/Hide,
   concealed clipboard, no token display, keychain fallback warnings shown.
5. **Accessible by construction** — roles, labels, focus order, announcements,
   keyboard-operable list, target sizes, measured contrast.

## Information architecture & flows

```
Launch
├─ 0 accounts → Onboarding card (centered, max ~560)
│                ├─ Sign in with browser (primary) → waiting (URL/Copy/Cancel) → workspace
│                ├─ Import from Streamlabs Desktop → workspace / inline error
│                └─ Advanced: paste a token → fields + Add Token → workspace
├─ accounts exist → Operations console
│                ├─ Sidebar: scrollable accounts list + Add Account button
│                ├─ Main: account band → Stream Details card → Stream Control card
│                ├─ Go Live → preflight Review dialog → Start → LIVE state
│                ├─ LIVE → LIVE band + timer + masked credentials; End Live → confirm
│                └─ Remove account → confirm dialog (or inline refusal if live)
└─ update check → inline notice + Open Update Page
```

### Shell

- Window 1120×800, minimum 960×640; `StateKey` stays `main`.
- **Header (52px)**: title (`StreamLabs TikTok Stream Key Generator`) + version
  badge; right side `Help` and `Check for Updates` buttons. Open Live Monitor
  lives in the LIVE band.
- **Body**: sidebar (300px, `NoShrink`, Surface background + 1px right border,
  its own `ScrollView`) + main pane (`Grow(1) MinWidth(0)`, own `ScrollView`).
- **Status bar (28px)**: selected account summary and state on the left
  (e.g. `@user · Eligible` / `No account selected`), version/platform or
  connection info on the right.
- Theme applied with `installAppTheme(c)` in `gui_theme.go` using
  `c.SetThemes(...)` + preferences so OS light/dark/accent/text-scale apply.

### Onboarding (zero accounts)

Centered card (width capped ~560):
- Heading `Connect your first account`.
- Intro: `This app uses your Streamlabs login to create TikTok LIVE stream
  keys. Your token stays on this computer.`
- Three ranked actions:
  1. Primary `Sign in with browser` — starts web PKCE login; pending state
     shows spinner + `Waiting for browser sign-in…`, read-only login URL,
     `Copy Login Link`, `Open Login Link`, and `Cancel Login`.
  2. Secondary `Import from Streamlabs Desktop` — runs local import, shows
     pending `Looking for a saved Streamlabs login…` and results/errors.
  3. Secondary `Advanced: paste a token` — reveals `Access Token` (masked)
     and `Account Label` fields plus `Add Token` button and inline error/notice.
- Inline errors/notices in the card, never modals.

### Add Account (accounts exist)

`Add Account` button in sidebar opens a dialog titled `Add Account` (with a
`Close` action) containing the same three add methods/controls as onboarding.
Closing/canceling resets transient errors and draft state. Login pending can
be canceled while the dialog is open.

### Accounts sidebar

- Section heading `Accounts` + `Add Account` button.
- Keyboard- and screen-reader-operable account rows (use `ui.List` or
  equivalent focusable list rows with list/option role and selection state):
  - monogram/initial tile, label/username, trailing status chip:
    `LIVE` (red dot + word), `Active`, eligibility state (`Eligible`,
    `Not eligible`, `Checking…`), attention indicator for errors.
  - Selected row has leading accent bar + selection background; rows are
    56px min height; selected state announced.
  - Keep row order stable; no live-sorting.
  - Row accessible label/key preserves `Account: <title>` so tests and
    automation can target rows; visually show label and `@username`.
  - Scroll when overflowing; at 20+ accounts everything remains reachable.
- With zero accounts the sidebar is hidden and onboarding fills the main area.

### Main pane (account selected)

**Account band** (inside/above main content):
- `@username` / label heading, Active chip if active.
- Eligibility chip + human-readable status: `Eligible` (green),
  `Not eligible` (amber/red), `Not checked` (neutral), plus last-checked
  timestamp when present; raw `applicationStatus` may appear as supporting text.
- Actions: `Refresh`, `Make Active` (disabled/hidden when already active),
  `Remove`.
- Remove when live: refuse inline (`Stop the live stream before removing this
  account.`) without opening a dialog. Otherwise open confirmation dialog:
  - Title `Remove account?`, body naming the account and consequences
    (`This deletes the saved token and settings for @user from this computer.
    Your Streamlabs and TikTok accounts are not affected.`).
  - Buttons `Cancel` (default focus) and destructive `Remove Account`.

**Stream Details card**:
- Heading `Stream Details`; fields with visible labels (keep accessible names
  `Stream Title`, `Category`, checkbox `Enable mature content`):
  - `Stream Title` input, placeholder `Stream title`.
  - `Category` input + `Search` button; suggestions list with category names
    (clicking selects, sets categoryID, clears suggestion list; editing text
    clears categoryID and cancels in-flight searches). Selected category is
    visible persistently (chip/field) so users see what will be sent.
  - Mature checkbox + helper `Viewers under 18 won't see this LIVE.`
- `Save Defaults` (secondary) writes title/category/categoryID/audienceType to
  selected account; disabled without account/token; success toast/notice
  `Saved for @user.`; inline error/notice area.

**Stream Control card**:
- Heading `Stream Control`; a status/reason line above actions:
  - no token: `Add a token for this account to go live.`
  - ineligible (`can_be_live=false`): `This account can't go live: TikTok
    LIVE access isn't approved.`
  - eligibility unknown: `Eligibility not checked. Refresh to confirm.` (Go
    Live remains available; preflight verifies fresh Info).
  - busy: `Starting stream…` / `Ending stream…` with spinner.
  - live: `You're live. Paste the stream URL and key into your streaming
    software.`
- Buttons `Go Live` (primary when idle) and `End Live` (destructive/secondary
  when live). Disabled state explains itself via the status line and tooltip;
  use `Disabled` only where truly unavailable, avoiding lost focus on busy
  where practical.
- **Preflight Review dialog**: `Go Live` calls `svc.PreviewStart` (read-only
  network) and opens a dialog titled `Review your LIVE` showing account,
  title, category, audience (`Everyone`/`18+`), eligibility, and note
  `Starts now. This creates a new TikTok LIVE room and generates a stream key;
  any previous key stops working.` Buttons `Cancel` and `Go Live Now` (primary).
  Confirming calls `svc.StartStream` (existing semantics); success closes
  dialog and enters LIVE state; failure keeps dialog/inputs and shows inline
  error. `PreviewStart` errors show inline in stream control.
- **LIVE band**: red dot + `LIVE` + elapsed timer (`HH:MM:SS`, derived from
  `Live.StartedAt` and `opts.Now`, ticking via `c.After` and cleaned up) +
  `Open Live Monitor` button. If persisted live state was restored on launch,
  show a subtle note `Restored live session started <time>`.
- **Credentials**: `Stream URL` read-only monospace field; `Stream Key`
  read-only, masked by default with `Password(func() bool { return
  !revealKey.Get() })` and `Show`/`Hide` toggle; `Copy URL` and `Copy Key`
  buttons (concealed clipboard for key). Copy success uses toast/notice
  (`Stream URL copied.` / `Stream key copied (concealed).`) and announces.
  Reveal resets to hidden on account switch / live start / end.
- **End Live confirmation**: opens dialog `End LIVE?` with account/title and
  consequence (`Viewers are disconnected now. The stream key stops working;
  your next LIVE gets a new key.`), buttons `Keep Streaming` (default) and
  destructive `End Live Now`. Confirming calls `svc.StopStream`; success
  clears live state/credentials and shows toast `LIVE ended.`; error keeps
  state and shows inline error.
- Help and Update Check:
  - `Help` opens a dialog (title `Help`) with the existing 4-line helpText and
    `Close Help` button; no external URL.
  - `Check for Updates` shows busy state, then inline notice/toast with
    `Open Update Page` when available, or up-to-date/error message; never
    pushes layout destructively.
- Account notices/errors appear near the owning region (account band, stream
  details, stream control) with roles; no detached footer text.

### Feedback, dialogs, toasts

- Use `c.Toast` / inline `RoleStatus` / `RoleAlert` for successes and errors;
  field validation shown near the field (or in the owning card).
- Dialogs trap focus, default to safe buttons, Escape cancels where supported.
- Every interactive element has an accessible name; add roles for headings,
  status/alerts, dialogs; announce key state changes (`c.Announce`) without
  double-announcing field errors.

## Visual system

- **Spacing**: 4-DIP base (`s.Padding/Gap` multiples of 4); root padding 20,
  sidebar/panel padding 16, section gaps 24, field/row gaps 8–12, input min
  height 30, list row 56, card radius 10, control radius theme default (6).
- **Typography**: hierarchy derived from theme font size where practical:
  display ~20 Semibold, section ~14–15 Semibold, body ~13–14, labels ~12–13
  Medium, secondary/meta ~11–12, monospace for URL/key. Avoid fixed 10px.
- **Surfaces**: canvas Background; sidebar Surface + right border; cards
  Surface + 1px Border + radius 10, no heavy shadows; status bar subtle border.
- **Semantic colors**: define in `gui_theme.go` (light/dark pairs via
  `s.LightDark`): success `#15803d`/`#4ade80` on `#e7f6ec`/`#12301e`; warning
  `#92400e`/`#fbbf24` on `#fdf1e3`/`#3a2a0c`; danger `#b91c1c`/`#f87171` on
  `#fdeaea`/`#3b1414`; info `#1d4ed8`/`#93c5fd` on `#e8f0fe`/`#15233f`;
  LIVE solid `#b91c1c` with white text; secondary text `#52525b`/`#a1a1aa`.
  Brand accent violet `#6e56cf` (light, white text) / `#a78bfa` (dark,
  `#18181b` text). Theme install also sets accessible Success/Warning/Danger/
  Focus/BorderStrong values and applies `WithPreferences(c.Preferences())`.
- **Chips**: 20px min height, padding 2×8, radius 999, 11–12px medium, non-
  wrapping; dot + word for state, never color alone.
- **Buttons**: one primary per region; secondary default; destructive uses
  danger color (solid only in confirm/destructive dialog action); header
  actions are compact/secondary. No stretched full-width Save button.
- **Notices**: tinted background + icon/dot + text, role status/alert; fixed
  padding and avoid layout jumps where practical.
- **Motion**: optional subtle transitions (ui.Transition/Snappy) limited to
  banners/rows and respecting reduced motion; no animation on keyboard-driven
  critical actions.

## Accessibility & keyboard requirements

- Account list: focusable, keyboard selection (Up/Down/Home/End/Enter), list/
  option roles with selected state, visible focus ring; labels include
  `Account: <title>`.
- Dialogs: named dialogs, focus trap, Escape cancel, destructive button not
  default focus (Cancel/Keep Streaming default).
- Headings/levels for main heading, cards, dialog titles; roles for status
  and alerts; `Announce` on add/refresh/login/live/copy/remove events.
- Inputs keep accessible labels (`Access Token`, `Account Label`,
  `Stream Title`, `Category`, `Stream URL`, `Stream Key`); visible captions
  may be separate `ui.Text` or `ui.Field`.
- Checkbox target min height 24; buttons ≥24 height; focus ring visible.
- No keyboard shortcut for Go Live/End Live; Escape closes dialogs/help.
- Window resize 960×640, 20+ accounts, long labels/titles/errors, Unicode
  must remain usable (scrollable panes, wrapping/truncation with tooltip).
- `ui.NewTester`: `Untracked()`, `StaticEffects()`, `OwnedWrites()`,
  `StoreWrites()` remain empty; add accessibility assertions.

## Preserved functionality & data contracts

- Existing `core.Service` calls and result handling unchanged: Store tokens,
  `PreviewStart`/`StartStream`/`StopStream`, `ImportLocal`, `AddAccount`,
  `RefreshAccount`, `SetActiveAccount`, `DeleteAccount`, update checker,
  auth.Login, localtoken scanner, category search.
- Existing helper seams for tests remain injectable (`guiOptions`,
  `svc.NewAPI`, `svc.ScanTokens`, `setActiveAccount`,
  `writeConcealedText`).
- Keys preserved: `token-input`, `label-input`, `account-<id>`, `stream-url`,
  `stream-key`, etc.
- CLI/README/AGENTS behavior claims stay accurate; README GUI copy updated for
  renamed controls; `docs/assets/gui.png` replaced with redesigned screenshot.
- `main.go` window dimensions updated by controller to 1120×800 min 960×640.

## Testing strategy

- Rewrite/update `app_test.go` flows for new labels/dialogs and state model.
- Add `gui_redesign_test.go` for independent hardening: accessibility roles/
  names, keyboard list navigation, dialog focus/Escape, masked key reveal,
  preflight/End LIVE/Remove confirmations, dark theme, 900×640 with many
  accounts, long/Unicode content, busy states, toasts/announcements.
- `go test ./...`, `CGO_ENABLED=0 go test ./...`, `-race` root,
  `go tool mygo vet .`; real-window Xvfb automation smoke + screenshot;
  production `go tool mygo build`; restart the VNC/noVNC service and open the
  redesigned GUI via Rex.
