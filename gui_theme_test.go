package main

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestInstallAppTheme(t *testing.T) {
	var ctx *ui.Context
	tt := ui.NewTester(func() {
		c := ui.Current()
		if ctx == nil {
			ctx = c
		}
		ui.Effect(func() { installAppTheme(ui.Current()) })
		ui.Text("Theme probe")
	}, 200, 200)

	light := ctx.Theme()
	if light.Dark {
		t.Fatalf("initial theme is dark, want light")
	}
	check := func(name string, got, want s.Color) {
		t.Helper()
		if got != want {
			t.Errorf("%s = %+v, want %+v", name, got, want)
		}
	}
	check("light Accent", light.Accent, s.Hex("#6e56cf"))
	check("light AccentText", light.AccentText, s.Hex("#ffffff"))
	check("light Success", light.Success, s.Hex("#166534"))
	check("light Warning", light.Warning, s.Hex("#92400e"))
	check("light Danger", light.Danger, s.Hex("#b91c1c"))
	check("light Focus", light.Focus, s.Hex("#6e56cf"))
	check("light BorderStrong", light.BorderStrong, s.Hex("#71717a"))
	check("light TextMuted", light.TextMuted, s.Hex("#52525b"))
	if light.Radius != 6 {
		t.Errorf("light Radius = %v, want 6", light.Radius)
	}

	tt.SetDark(true)
	dark := ctx.Theme()
	if !dark.Dark {
		t.Fatalf("after SetDark(true), theme is light, want dark")
	}
	check("dark Accent", dark.Accent, s.Hex("#a78bfa"))
	check("dark AccentText", dark.AccentText, s.Hex("#18181b"))
	check("dark Success", dark.Success, s.Hex("#4ade80"))
	check("dark Warning", dark.Warning, s.Hex("#fbbf24"))
	check("dark Danger", dark.Danger, s.Hex("#f87171"))
	check("dark Focus", dark.Focus, s.Hex("#a78bfa"))
	check("dark BorderStrong", dark.BorderStrong, s.Hex("#a1a1aa"))
	check("dark TextMuted", dark.TextMuted, s.Hex("#a1a1aa"))
	if dark.Radius != 6 {
		t.Errorf("dark Radius = %v, want 6", dark.Radius)
	}

	tt.SetDark(false)
	baseFont := ctx.Theme().FontSize
	osAccent := s.Hex("#2563eb")
	tt.SetPreferences(ui.Preferences{Accent: osAccent, TextScale: 1.25})
	tt.Frame()
	got := ctx.Theme()
	check("OS Accent", got.Accent, osAccent)
	if want := baseFont * 1.25; got.FontSize != want {
		t.Errorf("FontSize with TextScale 1.25 = %v, want %v", got.FontSize, want)
	}

	if u := tt.Untracked(); len(u) != 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if got := tt.StaticEffects(); len(got) != 0 {
		t.Errorf("static effects: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) != 0 {
		t.Errorf("owned writes: %v", got)
	}
}
