package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/streamlabs"
)

func isInteractiveAccessRole(role ui.AccessRole) bool {
	switch role {
	case ui.RoleButton, ui.RoleLink, ui.RoleCheckBox, ui.RoleSwitch, ui.RoleSlider,
		ui.RoleRadio, ui.RoleComboBox, ui.RoleTextField, ui.RoleList, ui.RoleListItem,
		ui.RoleMenuButton, ui.RolePopUpButton, ui.RoleMenuItem, ui.RoleMenuItemCheckBox,
		ui.RoleMenuItemRadio, ui.RoleTab, ui.RoleOption, ui.RoleToggleButton,
		ui.RoleDisclosure, ui.RoleStepper, ui.RoleColorWell, ui.RoleTreeItem,
		ui.RoleToolbar:
		return true
	}
	return false
}

func checkAccessibleControls(t *testing.T, h *harness) {
	t.Helper()
	for _, info := range h.tt.AccessAll() {
		if isInteractiveAccessRole(info.Role) && info.Name == "" {
			t.Errorf("interactive role %v at %+v has no accessible name", info.Role, info.Bounds)
		}
		if info.Role == ui.RoleHeading && (info.Name == "" || info.Level < 1) {
			t.Errorf("heading has name %q level %d, want non-empty name and level >= 1", info.Name, info.Level)
		}
	}
}

func checkVisibleInteractiveBounds(t *testing.T, h *harness, width, height float32) {
	t.Helper()
	const tolerance = 0.5
	for _, info := range h.tt.AccessAll() {
		if !isInteractiveAccessRole(info.Role) || info.Offscreen {
			continue
		}
		if info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			t.Errorf("interactive %v %q has non-positive bounds %+v", info.Role, info.Name, info.Bounds)
			continue
		}
		if info.Bounds.X < -tolerance || info.Bounds.Y < -tolerance ||
			info.Bounds.X+info.Bounds.W > width+tolerance ||
			info.Bounds.Y+info.Bounds.H > height+tolerance {
			t.Errorf("interactive %v %q bounds %+v outside %.0fx%.0f window", info.Role, info.Name, info.Bounds, width, height)
		}
	}
}

func countAccessItemsContaining(items []string, want string) int {
	n := 0
	for _, item := range items {
		if strings.Contains(item, want) {
			n++
		}
	}
	return n
}

func TestHardeningAccessibleNamesRolesAndStatuses(t *testing.T) {
	h := newHarness(t)
	acct := h.seedAccount("tok-a11y", "a11yuser", "Main", new(true), "approved")
	h.setDefaults(acct.ID, store.Defaults{Title: "A11y Stream", Category: "Just Chatting", CategoryID: "509658"})
	h.setLive(acct.ID, &store.LiveState{
		StreamID:  "stream-a11y",
		RTMP:      "rtmp://live.example/a11y",
		Key:       "a11y-stream-key",
		Title:     "A11y Stream",
		Category:  "Just Chatting",
		StartedAt: "2026-12-20T12:00:00Z",
	})
	h.start("")
	h.waitToken()

	checkAccessibleControls(t, h)

	for _, want := range []struct {
		name  string
		level int
	}{
		{windowTitle, 1},
		{"Accounts", 2},
		{"Main", 2},
		{"Stream Details", 3},
		{"Stream Control", 3},
	} {
		info, ok := h.tt.AccessByRole(ui.RoleHeading, want.name)
		if !ok {
			t.Errorf("missing heading %q", want.name)
			continue
		}
		if info.Level != want.level {
			t.Errorf("heading %q level = %d, want %d", want.name, info.Level, want.level)
		}
	}

	list, ok := h.tt.AccessByRole(ui.RoleList, "Accounts list")
	if !ok {
		t.Fatal("missing accessible account list")
	}
	if !list.Focusable {
		t.Error("account list should be focusable for keyboard selection")
	}
	rows, selected := 0, 0
	for _, info := range h.tt.AccessAll() {
		if info.Role != ui.RoleListItem || !strings.HasPrefix(info.Name, "Account: ") {
			continue
		}
		rows++
		if !info.Selectable {
			t.Errorf("account row %q should be selectable", info.Name)
		}
		if info.Selected {
			selected++
			if info.Name != "Account: Main" {
				t.Errorf("selected row = %q, want Account: Main", info.Name)
			}
		}
	}
	if rows != 1 || selected != 1 {
		t.Errorf("account list rows=%d selected=%d, want 1 and 1", rows, selected)
	}

	if _, ok := h.tt.AccessByRole(ui.RoleTimer, "Live elapsed time"); !ok {
		t.Error("missing accessible live elapsed timer")
	}
	liveStatus, ok := h.tt.AccessByRole(ui.RoleStatus, "You're live. Paste the stream URL and key into your streaming software.")
	if !ok {
		t.Errorf("missing accessible stream status; statuses present: %v", statusNames(h.tt.AccessAll()))
	} else if liveStatus.Name == "" {
		t.Error("stream status has no accessible name")
	}

	h.tt.UseScreenReader()
	h.click("Remove")
	const refusal = "Stop the live stream before removing this account."
	h.waitFor("live remove refusal alert", func() bool {
		return h.tt.HasText(refusal)
	})
	if _, ok := h.tt.AccessByRole(ui.RoleAlert, ""); !ok {
		t.Error("missing RoleAlert for account error banner")
	}
	alerts := h.tt.Alerts()
	if countAccessItemsContaining(alerts, refusal) != 1 {
		t.Errorf("alerts = %q, want live remove refusal once", alerts)
	}
	if !h.tt.HasText(refusal) {
		t.Errorf("missing refusal text; texts: %q", h.tt.Texts())
	}
	h.checkClean()
}

func statusNames(all []ui.AccessInfo) []string {
	var names []string
	for _, info := range all {
		if info.Role == ui.RoleStatus {
			names = append(names, info.Name)
		}
	}
	return names
}

func TestHardeningAccountListKeyboardDetailsAndEnter(t *testing.T) {
	h := newHarness(t)
	a := h.seedAccount("tok-kb-a", "alice", "Alpha", new(true), "approved")
	b := h.seedAccount("tok-kb-b", "bob", "Beta", new(true), "approved")
	c := h.seedAccount("tok-kb-c", "carol", "Gamma", new(true), "approved")
	h.setDefaults(a.ID, store.Defaults{Title: "Alpha Title", Category: "Alpha Game", CategoryID: "1"})
	h.setDefaults(b.ID, store.Defaults{Title: "Beta Title", Category: "Beta Game", CategoryID: "2"})
	h.setDefaults(c.ID, store.Defaults{Title: "Gamma Title", Category: "Gamma Game", CategoryID: "3"})
	h.start("")
	h.waitToken()

	h.focus("Accounts list")
	if !h.tt.Focused("Accounts list") {
		t.Fatal("account list did not take focus")
	}

	checkSelected := func(wantLabel, wantTitle, wantStatus string) {
		t.Helper()
		selected := 0
		selectedName := ""
		for _, info := range h.tt.AccessAll() {
			if info.Role == ui.RoleListItem && strings.HasPrefix(info.Name, "Account: ") && info.Selected {
				selected++
				selectedName = info.Name
			}
		}
		if selected != 1 {
			t.Errorf("selected rows = %d, want 1", selected)
		}
		if want := "Account: " + wantLabel; selectedName != want {
			t.Errorf("selected row = %q, want %q", selectedName, want)
		}
		if got := h.fieldValue("Stream Title"); got != wantTitle {
			t.Errorf("Stream Title = %q, want %q", got, wantTitle)
		}
		if !h.tt.HasText(wantStatus) {
			t.Errorf("missing status summary %q; texts: %q", wantStatus, h.tt.Texts())
		}
	}

	h.tt.Key(0, ui.KeyDown)
	h.waitFor("down selects Beta", func() bool { return h.app.selectedID.Peek() == b.ID })
	checkSelected("Beta", "Beta Title", "@bob · Eligible")
	if got := h.fieldValue("Category"); got != "Beta Game" {
		t.Errorf("Beta Category = %q", got)
	}

	h.tt.Key(0, ui.KeyEnd)
	h.waitFor("end selects Gamma", func() bool { return h.app.selectedID.Peek() == c.ID })
	checkSelected("Gamma", "Gamma Title", "@carol · Eligible")
	if got := h.fieldValue("Category"); got != "Gamma Game" {
		t.Errorf("Gamma Category = %q", got)
	}

	h.tt.Key(0, ui.KeyHome)
	h.waitFor("home selects Alpha", func() bool { return h.app.selectedID.Peek() == a.ID })
	checkSelected("Alpha", "Alpha Title", "@alice · Eligible")
	if got := h.fieldValue("Category"); got != "Alpha Game" {
		t.Errorf("Alpha Category = %q", got)
	}

	h.tt.Key(0, ui.KeyUp)
	h.tt.Frame()
	if h.app.selectedID.Peek() != a.ID {
		t.Errorf("Up moved selection past first row to %q", h.app.selectedID.Peek())
	}
	h.tt.Key(0, ui.KeyDown)
	h.waitFor("down selects Beta again", func() bool { return h.app.selectedID.Peek() == b.ID })

	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if h.app.selectedID.Peek() != b.ID {
		t.Errorf("Enter changed selection to %q, want Beta", h.app.selectedID.Peek())
	}
	if _, open := h.dialogInfo("Review your LIVE"); open {
		t.Error("Enter on the account list triggered Go Live instead of activating the row")
	}
	if calls, _, _, _ := h.fb.startInfo(); calls != 0 {
		t.Errorf("StartStream calls after Enter on list = %d, want 0", calls)
	}
	checkSelected("Beta", "Beta Title", "@bob · Eligible")
	h.checkClean()
}

func TestHardeningDialogSemanticsFocusAndEscape(t *testing.T) {
	t.Run("remove account alert", func(t *testing.T) {
		h := newHarness(t)
		h.seedAccount("tok-remove-sem", "removeme", "Main", new(true), "approved")
		h.start("")
		h.waitToken()

		h.focus("Remove")
		h.click("Remove")
		h.waitDialog("Remove account?")
		info, ok := h.tt.AccessByRole(ui.RoleAlertDialog, "Remove account?")
		if !ok {
			t.Fatal("Remove account? is not an AlertDialog role")
		}
		if !strings.Contains(info.Description, "Main (@removeme)") ||
			!strings.Contains(info.Description, "This deletes the saved token and settings for Main (@removeme) from this computer. Your Streamlabs and TikTok accounts are not affected.") {
			t.Errorf("remove dialog description = %q", info.Description)
		}
		if !h.button("Cancel").Focused {
			t.Error("Remove alert should initially focus safe Cancel button")
		}
		if h.button("Remove Account").Focused {
			t.Error("Remove alert should not focus destructive Remove Account button")
		}
		h.tt.Key(0, ui.KeyEscape)
		h.waitFor("remove escaped", func() bool {
			_, open := h.dialogInfo("Remove account?")
			return !open
		})
		if accounts, _ := h.st.ListAccounts(); len(accounts) != 1 {
			t.Errorf("account deleted after Escape; accounts = %v", accounts)
		}
		if !h.tt.Focused("Remove") {
			t.Error("focus was not restored to Remove after Escape")
		}
		h.checkClean()
	})

	t.Run("end live alert", func(t *testing.T) {
		h := newHarness(t)
		acct := h.seedAccount("tok-end-sem", "liveuser", "Main", new(true), "approved")
		h.setDefaults(acct.ID, store.Defaults{Title: "Live Show", Category: "Game", CategoryID: "1"})
		h.setLive(acct.ID, &store.LiveState{
			StreamID: "stream-end-sem", RTMP: "rtmp://live.example/end", Key: "end-sem-key",
			Title: "Live Show", Category: "Game", StartedAt: "2026-12-20T12:00:00Z",
		})
		h.start("")
		h.waitToken()

		h.focus("End Live")
		h.click("End Live")
		h.waitDialog("End LIVE?")
		info, ok := h.tt.AccessByRole(ui.RoleAlertDialog, "End LIVE?")
		if !ok {
			t.Fatal("End LIVE? is not an AlertDialog role")
		}
		if !strings.Contains(info.Description, "Stream: Live Show — Main (@liveuser)") ||
			!strings.Contains(info.Description, "Viewers are disconnected now. The stream key stops working; your next LIVE gets a new key.") {
			t.Errorf("End LIVE dialog description = %q", info.Description)
		}
		if !h.button("Keep Streaming").Focused {
			t.Error("End LIVE alert should initially focus safe Keep Streaming button")
		}
		if h.button("End Live Now").Focused {
			t.Error("End LIVE alert should not focus destructive End Live Now button")
		}
		h.tt.Key(0, ui.KeyEscape)
		h.waitFor("end dialog escaped", func() bool {
			_, open := h.dialogInfo("End LIVE?")
			return !open
		})
		if calls, _ := h.fb.endInfo(); calls != 0 {
			t.Errorf("StopStream calls after Escape = %d, want 0", calls)
		}
		if stored, err := h.st.GetAccount(acct.ID); err != nil || stored.Live == nil {
			t.Fatalf("live state cleared after Escape: %+v (err %v)", stored, err)
		}
		if !h.tt.Focused("End Live") {
			t.Error("focus was not restored to End Live after Escape")
		}
		h.checkClean()
	})

	t.Run("review live dialog", func(t *testing.T) {
		h := newHarness(t)
		acct := h.seedAccount("tok-review-sem", "reviewer", "Main", new(true), "approved")
		h.setDefaults(acct.ID, store.Defaults{Title: "Review Show", Category: "Game", CategoryID: "1"})
		h.start("")
		h.waitToken()

		h.focus("Go Live")
		h.click("Go Live")
		h.waitDialog("Review your LIVE")
		info, ok := h.tt.AccessByRole(ui.RoleDialog, "Review your LIVE")
		if !ok {
			t.Fatal("Review your LIVE is not a named Dialog role")
		}
		if _, ok := h.tt.AccessByRole(ui.RoleAlertDialog, "Review your LIVE"); ok {
			t.Error("Review your LIVE should be a regular dialog, not an alert dialog")
		}
		if info.Name != "Review your LIVE" {
			t.Errorf("review dialog name = %q", info.Name)
		}
		if !h.button("Cancel").Focused {
			t.Error("Review dialog should initially focus safe Cancel button")
		}
		if h.button("Go Live Now").Focused {
			t.Error("Review dialog should not initially focus Go Live Now")
		}
		h.tt.Key(0, ui.KeyEscape)
		h.waitFor("review escaped", func() bool {
			_, open := h.dialogInfo("Review your LIVE")
			return !open && h.app.review.Peek() == nil
		})
		if calls, _, _, _ := h.fb.startInfo(); calls != 0 {
			t.Errorf("StartStream calls after Escape = %d, want 0", calls)
		}
		if !h.tt.Focused("Go Live") {
			t.Error("focus was not restored to Go Live after Escape")
		}
		h.checkClean()
	})

	t.Run("help dialog", func(t *testing.T) {
		h := newHarness(t)
		h.start("")

		h.focus("Help")
		h.click("Help")
		h.waitDialog("Help")
		if _, ok := h.tt.AccessByRole(ui.RoleDialog, "Help"); !ok {
			t.Fatal("Help is not a named Dialog role")
		}
		if !h.tt.HasExactText(helpText) {
			t.Errorf("help dialog missing help text; texts: %q", h.tt.Texts())
		}
		h.tt.Key(0, ui.KeyEscape)
		h.waitFor("help escaped", func() bool {
			_, open := h.dialogInfo("Help")
			return !open
		})
		if urls := h.tt.OpenedURLs(); len(urls) != 0 {
			t.Errorf("Help opened URLs: %v", urls)
		}
		if !h.tt.Focused("Help") {
			t.Error("focus was not restored to Help after Escape")
		}
		h.checkClean()
	})

	t.Run("add account dialog", func(t *testing.T) {
		h := newHarness(t)
		h.seedAccount("tok-add-sem", "adder", "Main", new(true), "approved")
		h.start("")
		h.waitToken()

		h.focus("Add Account")
		h.click("Add Account")
		h.waitDialog("Add Account")
		if _, ok := h.tt.AccessByRole(ui.RoleDialog, "Add Account"); !ok {
			t.Fatal("Add Account is not a named Dialog role")
		}
		if _, ok := h.tt.AccessByRole(ui.RoleAlertDialog, "Add Account"); ok {
			t.Error("Add Account should be a regular dialog, not an alert dialog")
		}
		h.openAdvanced()
		h.focus("Access Token")
		h.tt.Type("draft-secret")
		h.tt.Key(0, ui.KeyEscape)
		h.waitFor("add dialog escaped", func() bool {
			_, open := h.dialogInfo("Add Account")
			return !open
		})
		if accounts, _ := h.st.ListAccounts(); len(accounts) != 1 {
			t.Errorf("accounts after Escape = %d, want 1", len(accounts))
		}
		if h.app.tokenDraft.Peek() != "" || h.app.advancedOpen.Peek() {
			t.Errorf("draft state not reset on Escape: token=%q advanced=%v", h.app.tokenDraft.Peek(), h.app.advancedOpen.Peek())
		}
		if !h.tt.Focused("Add Account") {
			t.Error("focus was not restored to Add Account after Escape")
		}
		h.assertNoSecret("draft-secret")
		h.checkClean()
	})
}

func TestHardeningFieldValidationAssociationAndAnnouncement(t *testing.T) {
	t.Run("empty token", func(t *testing.T) {
		h := newHarness(t)
		h.start("")
		h.tt.UseScreenReader()
		h.openAdvanced()
		h.click("Add Token")
		h.waitFor("token required", func() bool { return h.tt.HasText("Token is required.") })

		field := h.fieldInfo("Access Token")
		if !field.Invalid {
			t.Errorf("Access Token should be invalid: %+v", field)
		}
		if !strings.Contains(field.Description, "Token is required.") {
			t.Errorf("Access Token description = %q, want error", field.Description)
		}
		if countAccessItemsContaining(field.ErrorMessage, "Token is required.") != 1 {
			t.Errorf("Access Token ErrorMessage = %v, want associated error text", field.ErrorMessage)
		}
		if !h.tt.HasExactText("Token is required.") {
			t.Errorf("missing inline error text; texts: %q", h.tt.Texts())
		}
		if accounts, _ := h.st.ListAccounts(); len(accounts) != 0 {
			t.Errorf("accounts created with empty token: %v", accounts)
		}

		alerts := h.tt.Alerts()
		announcements := h.tt.Announcements()
		announced := append(append([]string(nil), alerts...), announcements...)
		if got := countAccessItemsContaining(announced, "Token is required."); got != 1 {
			t.Errorf("validation error announced %d times (alerts %q, announcements %q), want once", got, alerts, announcements)
		}

		h.focus("Access Token")
		h.tt.Type("tok-later")
		h.waitFor("invalid cleared on typing", func() bool {
			return !h.fieldInfo("Access Token").Invalid && !h.tt.HasText("Token is required.")
		})
		cleared := h.fieldInfo("Access Token")
		if strings.Contains(cleared.Description, "Token is required.") || len(cleared.ErrorMessage) != 0 {
			t.Errorf("cleared field still has error association: %+v", cleared)
		}
		if got := countAccessItemsContaining(append(h.tt.Alerts(), h.tt.Announcements()...), "Token is required."); got != 0 {
			t.Errorf("cleared validation error announced again %d times", got)
		}
		h.checkClean()
	})

	t.Run("invalid token rejected", func(t *testing.T) {
		h := newHarness(t)
		const token = "tok-invalid-server"
		h.fb.setInfoErr(errors.New("invalid token: access denied"))
		h.start("")
		h.tt.UseScreenReader()
		h.openAdvanced()
		h.focus("Access Token")
		h.tt.Type(token)
		h.click("Add Token")
		h.waitFor("service validation error", func() bool {
			return h.tt.HasText("invalid token: access denied")
		})
		if _, ok := h.tt.AccessByRole(ui.RoleAlert, ""); !ok {
			t.Error("missing RoleAlert for rejected token")
		}
		alerts := h.tt.Alerts()
		if countAccessItemsContaining(alerts, "invalid token: access denied") != 1 {
			t.Errorf("alerts = %q, want invalid token error once", alerts)
		}
		if accounts, _ := h.st.ListAccounts(); len(accounts) != 0 {
			t.Errorf("accounts created with invalid token: %v", accounts)
		}
		h.assertNoSecret(token)

		h.focus("Access Token")
		h.tt.Type("x")
		h.waitFor("service error cleared on typing", func() bool {
			return !h.tt.HasText("invalid token: access denied")
		})
		if got := countAccessItemsContaining(append(h.tt.Alerts(), h.tt.Announcements()...), "invalid token: access denied"); got != 0 {
			t.Errorf("cleared service error announced again %d times", got)
		}
		h.assertNoSecret(token)
		h.checkClean()
	})
}

func TestHardeningBusyStateAccessibilityAndNoDuplicateWrites(t *testing.T) {
	t.Run("start stream", func(t *testing.T) {
		h := newHarness(t)
		acct := h.seedAccount("tok-busy-start", "busyuser", "Main", new(true), "approved")
		h.setDefaults(acct.ID, store.Defaults{Title: "Busy Stream", Category: "Game", CategoryID: "1"})
		h.fb.setStartResult(&streamlabs.StartResult{
			ID: "stream-busy", RTMP: "rtmp://live.example/busy", Key: "busy-start-key",
		})
		gate := make(chan struct{})
		h.fb.setStartGate(gate)
		h.start("")
		h.waitToken()

		h.click("Go Live")
		h.waitDialog("Review your LIVE")
		h.focus("Go Live Now")
		if !h.button("Go Live Now").Focused {
			t.Fatal("Go Live Now did not take focus")
		}
		h.click("Go Live Now")
		h.waitFor("start in flight", func() bool {
			calls, _, _, _ := h.fb.startInfo()
			return calls >= 1
		})

		if _, open := h.dialogInfo("Review your LIVE"); !open {
			t.Fatal("review dialog closed while start is pending")
		}
		if _, ok := h.tt.AccessByRole(ui.RoleProgress, "Starting stream"); !ok {
			t.Error("missing pending spinner role for stream start")
		}
		if !h.tt.HasText("Starting stream…") {
			t.Errorf("missing pending start text; texts: %q", h.tt.Texts())
		}
		for _, name := range []string{"Cancel", "Go Live Now"} {
			info := h.button(name)
			if !info.Disabled {
				t.Errorf("%s should be temporarily disabled while start is pending: %+v", name, info)
			}
		}

		all := h.tt.AccessAll()
		focused := 0
		busy := false
		for _, info := range all {
			if info.Focused {
				focused++
			}
			if info.Busy {
				busy = true
			}
		}
		goNow := h.button("Go Live Now")
		if focused == 0 {
			t.Error("focus was lost while stream start is pending")
		}
		if !busy && !goNow.Focusable {
			t.Errorf("pending start exposes neither Busy state nor focus-preserving AccessDisabled: %+v (focused=%d)", goNow, focused)
		}

		_ = h.tt.Click("Go Live Now")
		if calls, _, _, _ := h.fb.startInfo(); calls != 1 {
			t.Errorf("StartStream calls while busy = %d, want 1", calls)
		}

		close(gate)
		h.waitFor("start finished", func() bool {
			acct := h.app.selected.Peek()
			return !h.app.liveBusy.Peek() && acct != nil && acct.Live != nil
		})
		h.checkClean()
	})

	t.Run("end live", func(t *testing.T) {
		h := newHarness(t)
		acct := h.seedAccount("tok-busy-end", "busyend", "Main", new(true), "approved")
		h.setDefaults(acct.ID, store.Defaults{Title: "Ending Stream", Category: "Game", CategoryID: "1"})
		h.setLive(acct.ID, &store.LiveState{
			StreamID: "stream-busy-end", RTMP: "rtmp://live.example/end-busy", Key: "busy-end-key",
			Title: "Ending Stream", Category: "Game", StartedAt: "2026-12-20T12:00:00Z",
		})
		gate := make(chan struct{})
		h.fb.setEndGate(gate)
		h.start("")
		h.waitToken()

		h.focus("End Live")
		h.click("End Live")
		h.waitDialog("End LIVE?")
		h.focus("End Live Now")
		if !h.button("End Live Now").Focused {
			t.Fatal("End Live Now did not take focus")
		}
		h.click("End Live Now")
		h.waitFor("end in flight", func() bool {
			calls, _ := h.fb.endInfo()
			return calls >= 1
		})

		if !h.tt.HasText("Ending stream…") {
			t.Errorf("missing pending end status; texts: %q", h.tt.Texts())
		}
		if _, ok := h.tt.AccessByRole(ui.RoleProgress, "Stream operation in progress"); !ok {
			t.Error("missing pending spinner role for stream end")
		}
		endLive := h.button("End Live")
		if !endLive.Disabled {
			t.Errorf("End Live should be disabled while stop is pending: %+v", endLive)
		}
		all := h.tt.AccessAll()
		focused := 0
		busy := false
		for _, info := range all {
			if info.Focused {
				focused++
			}
			if info.Busy {
				busy = true
			}
		}
		if focused == 0 {
			t.Error("focus was lost while stream end is pending")
		}
		if !busy && !endLive.Focusable {
			t.Errorf("pending end exposes neither Busy state nor focus-preserving AccessDisabled: %+v (focused=%d)", endLive, focused)
		}

		_ = h.tt.Click("End Live")
		if calls, _ := h.fb.endInfo(); calls != 1 {
			t.Errorf("StopStream calls while busy = %d, want 1", calls)
		}

		close(gate)
		h.waitFor("end finished", func() bool {
			acct := h.app.selected.Peek()
			return !h.app.stopBusy.Peek() && acct != nil && acct.Live == nil
		})
		h.checkClean()
	})
}

func TestHardeningAnnouncementsCopyKeyAndKeychainWarning(t *testing.T) {
	t.Run("keychain warning role and announcement", func(t *testing.T) {
		h := newHarness(t)
		const token = "tok-warn-role"
		h.seedInfo(token, "warnuser", new(true), "approved")
		h.start("")
		h.tt.UseScreenReader()
		h.addTokenViaOnboarding(token, "Main")
		h.waitFor("account added", func() bool {
			return h.tt.HasText("Account added: Main") && h.app.selectedID.Peek() != ""
		})
		h.waitToken()

		const warning = "token stored in a fallback file because the system keyring is unavailable"
		alerts := h.tt.Alerts()
		announcements := h.tt.Announcements()
		if countAccessItemsContaining(announcements, warning) != 1 {
			t.Errorf("keychain warning announcements = %q, want warning once", announcements)
		}
		if countAccessItemsContaining(alerts, warning) != 0 {
			t.Errorf("keychain warning should be status not alert, alerts = %q", alerts)
		}
		if _, ok := h.tt.AccessByRole(ui.RoleStatus, "Account added: Main"); !ok {
			t.Errorf("missing RoleStatus for account added notice; statuses: %v", statusNames(h.tt.AccessAll()))
		}
		if _, ok := h.tt.AccessByRole(ui.RoleStatus, warning); !ok {
			t.Errorf("missing RoleStatus for keychain fallback warning; statuses: %v", statusNames(h.tt.AccessAll()))
		}
		if _, ok := h.tt.AccessByRole(ui.RoleAlert, ""); ok {
			t.Error("keychain fallback warning should not be presented as an alert")
		}
		h.assertNoSecret(token)
		h.checkClean()
	})

	t.Run("copy key and end live announcements", func(t *testing.T) {
		h := newHarness(t)
		acct := h.seedAccount("tok-copy-key", "copyuser", "Main", new(true), "approved")
		h.setDefaults(acct.ID, store.Defaults{Title: "Copy Stream", Category: "Game", CategoryID: "1"})
		const streamKey = "copy-key-super-secret-value"
		h.fb.setStartResult(&streamlabs.StartResult{
			ID: "stream-copy", RTMP: "rtmp://live.example/copy", Key: streamKey,
		})
		h.start("")
		h.waitToken()
		h.tt.UseScreenReader()
		h.goLiveSelected()
		h.waitToken()
		if got := h.tt.Announcements(); countAccessItemsContaining(got, "You are live.") != 1 {
			t.Errorf("go live announcements = %q, want You are live. once", got)
		}

		oldWrite := writeConcealedText
		t.Cleanup(func() { writeConcealedText = oldWrite })
		writeConcealedText = func(text string) error {
			if text != streamKey {
				t.Errorf("concealed clipboard text = %q, want stream key", text)
			}
			return nil
		}
		h.tt.UseScreenReader()
		h.click("Copy Key")
		h.waitFor("copy key toast", func() bool {
			return h.tt.HasText("Stream key copied (concealed).")
		})
		announcements := h.tt.Announcements()
		alerts := h.tt.Alerts()
		if countAccessItemsContaining(announcements, "Stream key copied (concealed).") != 1 {
			t.Errorf("copy key announcements = %q, want concealed copy once", announcements)
		}
		if countAccessItemsContaining(announcements, streamKey) != 0 || countAccessItemsContaining(alerts, streamKey) != 0 {
			t.Errorf("stream key leaked in announcements %q or alerts %q", announcements, alerts)
		}
		h.assertNoSecret(streamKey)

		h.tt.UseScreenReader()
		h.click("End Live")
		h.waitDialog("End LIVE?")
		h.click("End Live Now")
		h.waitFor("live ended", func() bool {
			acct := h.app.selected.Peek()
			return acct != nil && acct.Live == nil && h.tt.HasText("LIVE ended.")
		})
		if got := h.tt.Announcements(); countAccessItemsContaining(got, "LIVE ended.") != 1 {
			t.Errorf("end live announcements = %q, want LIVE ended. once", got)
		}
		h.assertNoSecret(streamKey)

		h.tt.UseScreenReader()
		h.fb.setInfoErr(errors.New("upstream preview failed"))
		h.click("Go Live")
		h.waitFor("preview error alert", func() bool {
			return h.tt.HasText("upstream preview failed")
		})
		if _, ok := h.tt.AccessByRole(ui.RoleAlert, ""); !ok {
			t.Error("missing RoleAlert for go live preflight error")
		}
		if got := h.tt.Alerts(); countAccessItemsContaining(got, "upstream preview failed") != 1 {
			t.Errorf("go live error alerts = %q, want error once", got)
		}
		h.assertNoSecret(streamKey)
		h.checkClean()
	})
}

func TestHardeningUnicodeRTLDarkLayoutAndListScroll(t *testing.T) {
	h := newHarness(t)
	specials := []string{
		"حساب البث المباشر — Live",
		"🚀 Rocket Streamer 🎥",
		"中文直播账号",
		"Стрим-аккаунт",
		"Compte très long avec des accents éàüç et des emojis 🎮🎤 — " + strings.Repeat("long ", 4),
	}
	var last store.Account
	lastLabel := ""
	const totalAccounts = 24
	for i := range totalAccounts {
		label := fmt.Sprintf("حساب-%02d 🚀 配信-%02d", i+1, i+1)
		if i < len(specials) {
			label = specials[i]
		} else if i == totalAccounts-1 {
			label = "آخر حساب 🚀 — بث مباشر طويل جداً " + strings.Repeat("طويل ", 4)
		}
		username := fmt.Sprintf("user_%02d_long_handle", i+1)
		acct := h.seedAccount(fmt.Sprintf("tok-unicode-%02d", i+1), username, label, new(true), "approved")
		last = acct
		lastLabel = label
	}
	longTitle := "بث مباشر 🚀 — 配信タイトル — " + strings.Repeat("very long title ", 5)
	longCategory := "لعبة 🎮 الفئة الطويلة جداً " + strings.Repeat("category ", 4)
	h.setDefaults(last.ID, store.Defaults{
		Title:        longTitle,
		Category:     longCategory,
		CategoryID:   "999",
		AudienceType: "1",
	})
	longError := "فشل الاتصال 🚀 — 接続エラー — " + strings.Repeat("network timeout details ", 5)
	h.fb.mu.Lock()
	h.fb.categoriesErr = errors.New(longError)
	h.fb.mu.Unlock()

	h.start("")
	h.waitToken()
	h.tt.SetDark(true)
	h.tt.SetPreferences(ui.Preferences{TextScale: 1.2})
	h.tt.Resize(900, 640)
	h.tt.Frame()
	checkAccessibleControls(t, h)
	checkVisibleInteractiveBounds(t, h, 900, 640)

	for _, name := range []string{"Help", "Check for Updates", "Add Account", "Refresh", "Make Active", "Remove", "Search", "Save Defaults", "Go Live", "End Live"} {
		info := h.button(name)
		if info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			t.Errorf("%s has zero bounds at 900x640: %+v", name, info.Bounds)
		}
	}

	h.focus("Accounts list")
	h.tt.Key(0, ui.KeyEnd)
	h.waitFor("last account selected", func() bool { return h.app.selectedID.Peek() == last.ID })
	row, ok := h.tt.AccessNamed("Account: " + lastLabel)
	if !ok {
		t.Fatalf("missing last account row label")
	}
	if !row.Selected {
		t.Error("last account row should be selected after End")
	}
	if row.Bounds.W <= 0 || row.Bounds.H <= 0 || row.Bounds.Y+row.Bounds.H > 640 {
		t.Errorf("last account row not brought into view: bounds %+v", row.Bounds)
	}
	selected := 0
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleListItem && strings.HasPrefix(info.Name, "Account: ") && info.Selected {
			selected++
		}
	}
	if selected != 1 {
		t.Errorf("selected rows after End = %d, want 1", selected)
	}
	if got := h.fieldValue("Stream Title"); got != longTitle {
		t.Errorf("last account Stream Title = %q, want %q", got, longTitle)
	}
	if got := h.fieldValue("Category"); got != longCategory {
		t.Errorf("last account Category = %q, want %q", got, longCategory)
	}
	if !h.tt.HasText("@user_24_long_handle") {
		t.Errorf("last account username not shown; texts: %q", h.tt.Texts())
	}
	if !h.tt.Checked("Enable mature content") {
		t.Error("last account mature checkbox should be checked")
	}

	h.focus("Category")
	h.tt.Type("query")
	h.click("Search")
	h.waitFor("unicode category error", func() bool { return h.tt.HasText(longError) })
	if _, ok := h.tt.AccessByRole(ui.RoleAlert, ""); !ok {
		t.Error("missing RoleAlert for unicode error banner")
	}
	h.tt.Resize(900, 640)
	h.tt.Frame()
	checkVisibleInteractiveBounds(t, h, 900, 640)

	h.focus("Accounts list")
	h.tt.Key(0, ui.KeyHome)
	h.waitFor("home selects first account", func() bool { return h.app.selectedID.Peek() != last.ID })
	h.tt.Key(0, ui.KeyEnd)
	h.waitFor("end selects last account again", func() bool { return h.app.selectedID.Peek() == last.ID })
	row, ok = h.tt.AccessNamed("Account: " + lastLabel)
	if !ok || !row.Selected || row.Bounds.W <= 0 || row.Bounds.H <= 0 {
		t.Errorf("last account row after re-scroll = %+v (ok %v)", row, ok)
	}
	h.checkClean()
}

func TestHardeningSecretHygieneMaskedKeyRevealAndToken(t *testing.T) {
	t.Run("token draft and add flow", func(t *testing.T) {
		h := newHarness(t)
		const token = "tok-secret-hygiene-value"
		h.seedInfo(token, "secretuser", new(true), "approved")
		h.start("")
		h.tt.UseScreenReader()
		h.openAdvanced()
		h.focus("Access Token")
		h.tt.Type(token)
		h.focus("Account Label")
		h.tt.Type("Main")

		field := h.fieldInfo("Access Token")
		if !field.Password {
			t.Error("Access Token field should be masked")
		}
		if field.Value != "" {
			t.Errorf("masked Access Token exposed value %q", field.Value)
		}
		h.assertNoSecret(token)
		if got := append(h.tt.Alerts(), h.tt.Announcements()...); countAccessItemsContaining(got, token) != 0 {
			t.Errorf("token leaked in alerts/announcements: %q", got)
		}

		h.click("Add Token")
		h.waitFor("account added", func() bool {
			return h.app.selectedID.Peek() != "" && h.tt.HasText("Account added: Main")
		})
		h.waitToken()
		h.assertNoSecret(token)
		announcements := h.tt.Announcements()
		alerts := h.tt.Alerts()
		if countAccessItemsContaining(announcements, token) != 0 || countAccessItemsContaining(alerts, token) != 0 {
			t.Errorf("token leaked after add: announcements=%q alerts=%q", announcements, alerts)
		}
		if countAccessItemsContaining(announcements, "Account added: Main") != 1 {
			t.Errorf("account added announcements = %q, want once", announcements)
		}
		h.checkClean()
	})

	t.Run("masked stream key reveal and reset", func(t *testing.T) {
		h := newHarness(t)
		a := h.seedAccount("tok-secret-a", "secretuser", "Main", new(true), "approved")
		b := h.seedAccount("tok-secret-b", "otheruser", "Other", new(true), "approved")
		const key = "stream-key-super-secret-hygiene"
		h.setLive(a.ID, &store.LiveState{
			StreamID: "stream-secret", RTMP: "rtmp://live.example/secret", Key: key,
			Title: "Secret Stream", Category: "Game", StartedAt: "2026-12-20T12:00:00Z",
		})
		h.start("")
		h.waitToken()
		h.tt.UseScreenReader()

		keyField := h.fieldInfo("Stream Key")
		if !keyField.Password {
			t.Error("Stream Key should be masked by default")
		}
		if keyField.Value != "" {
			t.Errorf("masked Stream Key exposed value %q", keyField.Value)
		}
		h.assertNoSecret(key)
		if got := append(h.tt.Alerts(), h.tt.Announcements()...); countAccessItemsContaining(got, key) != 0 {
			t.Errorf("masked stream key leaked in alerts/announcements: %q", got)
		}

		oldWrite := writeConcealedText
		t.Cleanup(func() { writeConcealedText = oldWrite })
		var concealed string
		writeConcealedText = func(text string) error {
			concealed = text
			return nil
		}
		h.click("Copy Key")
		h.waitFor("copy key toast", func() bool {
			return h.tt.HasText("Stream key copied (concealed).")
		})
		if concealed != key {
			t.Errorf("concealed clipboard got %q, want stream key", concealed)
		}
		if got := append(h.tt.Alerts(), h.tt.Announcements()...); countAccessItemsContaining(got, key) != 0 {
			t.Errorf("stream key leaked in copy announcements: %q", got)
		}
		h.assertNoSecret(key)

		h.click("Show")
		h.waitFor("key revealed", func() bool {
			info := h.fieldInfo("Stream Key")
			return !info.Password && info.Value == key
		})
		if _, ok := h.tt.AccessByRole(ui.RoleButton, "Hide"); !ok {
			t.Error("Show did not switch to Hide button")
		}
		h.click("Hide")
		h.waitFor("key masked again", func() bool {
			info := h.fieldInfo("Stream Key")
			return info.Password && info.Value == ""
		})
		if _, ok := h.tt.AccessByRole(ui.RoleButton, "Show"); !ok {
			t.Error("Hide did not switch back to Show button")
		}

		h.click("Show")
		h.waitFor("key revealed before switch", func() bool {
			return h.fieldInfo("Stream Key").Value == key
		})
		h.click("Account: Other")
		h.waitFor("other selected", func() bool { return h.app.selectedID.Peek() == b.ID })
		if h.app.revealKey.Peek() {
			t.Error("reveal state did not reset on account switch")
		}
		if _, ok := h.tt.AccessByRole(ui.RoleTextField, "Stream Key"); ok {
			t.Error("stream key field should not remain for non-live account")
		}
		h.checkClean()
	})
}
