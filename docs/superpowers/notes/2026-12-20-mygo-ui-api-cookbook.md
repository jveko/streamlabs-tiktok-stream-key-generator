# MyGo v1.0.0-beta.14 UI API cookbook (for the GUI redesign)

## ui.List
`func List[T any, K comparable, V ListValue[T]](items V, key func(T) K, row func(T, ListRow)) *ListElement[T,K]`
- `items`: slice, `*Signal[[]T]`, `*Memo[[]T]`, or `func() []T`; virtualized.
- Methods: `.Select(sel *Signal[K])`, `.SelectMany(set *Set[K])`, `.RowLabel(func(T) string)`, `.RowHeight(h float32)`, `.EstimatedRowHeight`, `.Overscan(n)`, `.OnActivate(func(T))`, `.RowStyle(style.Attr)`, `.Label(v)`, `.Role(r)`, `.Children(fn)` (empty state only while no items), `.Style(...)`, `.FollowEnd()`, `.ScrollTo(i, align, ...Animation)`.
- `ListRow` exposes `r.Index()`, `r.Selected()`, `r.Element()`.
- `OnActivate` fires on Enter or double-click. Selecting rows makes list one Tab stop; arrows/Home/End move selection, `RowLabel` enables type-ahead. No `OnSelect`; selection is the key signal. `Children` is empty-state content, not rows.

## ui.Form / ui.Field / TextInput
`func Form(fn func()) Element`, `func Field(label string, fn func()) *FieldElement`
```go
ui.Form(func() {
  ui.Field("Email", func() { ui.TextInput(email) }).
    Description("For receipts.").Error(emailError)
})
```
- `FieldElement`: `.Description(v)`, `.Error(v)` (below + invalid), `.Invalid(v)`, `.DescribedBy(Element)`, `.ErrorMessage(Element)`, `.Control()`, `.Style(...)`.
- Label association automatic; outside Form label sits above, inside Form aligned beside control.
- `TextInput(*Signal[string])`: `.Placeholder(v)`, `.OnSubmit(fn)`, `.OnChange(fn)`, `.OnTextKey`, `.ReadOnly(v)`, `.Password(v)` (accepts bool or `func() bool`), `.Search()`, `.MaxLength(n)`, `.OnPaste`, `.TextRanges`, etc.

## Dialog / DialogBase / AlertDialog
- `ui.Dialog(open *Signal[bool], fn func(panel Element))`; `ui.DialogBase(open *Signal[bool], fn func(backdrop, panel Element))`. Escape/outside press sets `open=false`; modal, focus-trapped, restores focus. Name via `panel.Label("Title")`; role `RoleDialog`.
- `ui.AlertDialog(open *Signal[bool], title, message, buttons ...ui.AlertButton)`;
  `type AlertButton struct { Label string; Destructive bool; OnClick func() }`.
  Default = **last non-destructive** button (focused, primary, Enter); destructive = Danger text, never default; Escape closes choosing nothing; outside press does nothing; RoleAlertDialog with Label=title, Description=message.

## Toolbar, Tooltip, Spinner, Toast, Toggle, Checkbox
- `ui.Toolbar(fn).Label("...")`: role toolbar, one Tab stop, arrows/Home/End, overflow menu, `ui.Spacer()`, `ui.ToolbarOverflow`.
- Tooltip: `.Tooltip(v)`, `.TooltipTruncated()`, `.TooltipPlacement(...)` (600ms hover; immediately on keyboard focus; sets accessible description).
- `ui.Spinner()`: role Progress, `.Label("Loading")`.
- `c := ui.Current()`: `c.Toast("Saved")`, `c.ToastAction("Deleted", "Undo", fn)`, `c.AddToast(ui.Toast{...}) string`, `c.CloseToast(id)`; default 4s, action 8s, timeout -1 sticky, newest 3. RoleStatus named title + description.
- `ui.Toggle(on *Signal[bool], label string)` (RoleToggleButton); `ui.Checkbox(checked *Signal[bool], label string)` (RoleCheckBox).

## Combobox / Autocomplete
- `ui.Combobox(sel *Signal[string], options ListValue[string]) *TextInputElement`
- `ui.Autocomplete(val *Signal[string], suggestions ListValue[string], opts ...ui.AutocompleteOptions)` (`AutocompleteOptions{OpenOnClick: true}`)
- Headless `ui.ComboboxBase(text)` with `.Input`, `.Popup`/`.Inline`, `.Item`, `.Empty`, `.Filter`, `.Open/.SetOpen/.Close`.
- `ui.SearchField(query)` returns `TextInputElement`. Accessible as RoleComboBox; options RoleListBox/RoleOption.

## ScrollView, Divider, Shortcut, motion
- `ui.ScrollView()` vertical; `.Children(fn)`; `.Style`. `ui.Divider()` role Separator.
- `ui.Shortcut(mods ui.Modifiers, key ui.Key, fn func())`; modifiers `ui.Shift`, `ui.Ctrl`, `ui.Alt`, `ui.Super`, `ui.Cmd` (Command on macOS, Control elsewhere; Cmd/Ctrl run while typing). `el.KeyShortcuts(ui.Cmd, ui.KeyK)` exposes to AT; `.Key("add")` automation-only.
- `ui.Animate(&ui.Transition{Animation: ui.Snappy, Position: true, Size: true})`; default animation covers paint-only props; reduced motion makes pose/position/size jump while colors/opacity still animate. `s.Enter(...)`/`s.Exit(...)`.

## Accessibility
- `.Role(ui.RoleHeading).Level(2)`, `.Role(ui.RoleStatus)`, `.Role(ui.RoleAlert)`, `.Role(ui.RoleList)/RoleListBox/RoleOption`, `.Role(ui.RoleDialog)/RoleAlertDialog`, `.Role(ui.RoleTimer)`, `.Role(ui.RoleRegion).Label("...")`.
- `.Label(v)`, `.AccessDisabled(v)` (AT-only disabled, keeps focus/pointer), `.Disabled(v)` (removes focus/input), `.Busy(v)`, `.AccessHidden(v)`, `.AccessSelected(v)`, `.Description(v)`, `.Invalid(v)`, `.Error(msg)`, `c.Announce(text)`.
- `.TooltipTruncated()` on `s.MaxLines(1)`/`s.NoWrap(true)` text.

## ui.Tester
- `NewTester(view,w,h)`, `NewTesterWith(view,w,h, ui.TesterOptions{Dark, ReduceMotion, Preferences, Now})`.
- Queries: `AccessAll()`, `AccessNamed(name)`, `AccessByRole(role, name)`, `Access().Focus`, `Texts()`, `HasText`, `HasExactText`, `Find`, `Checked`, `Focused`.
- Actions: `Click`, `Type`, `Key(ui.Cmd, ui.KeyS)`, `Focus`, `Resize`, `SetDark`, `SetPreferences(ui.Preferences{ReduceMotion:true, HighContrast:true, TextScale:1.25})`, `Advance`, `Frame`, `Timers`, `NextTimer`, `Clipboard`, `UseScreenReader`, `Announcements`, `Alerts`, `Untracked`, `StaticEffects`, `OwnedWrites`, `StoreWrites`.
- Toasts: verify via `tt.HasText(title)`/`Find`; `tt.Advance(4*time.Second)` expires; hovering pauses. `Click`/`Focus` search layers (dialogs/toasts) first; fails if a match is covered by a modal backdrop.
