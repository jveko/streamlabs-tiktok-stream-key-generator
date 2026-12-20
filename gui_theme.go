package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	guiWindowWidth  = 1120
	guiWindowHeight = 800
	guiMinWidth     = 960
	guiMinHeight    = 640
	guiSidebarWidth = 300
)

// Semantic colors of the Operations Console. Foregrounds are accessible on
// their paired tinted backgrounds; LIVE is a solid danger surface with white
// text. The brand accents are the violet pair used by installAppTheme.
var (
	colorTextSecondary = s.LightDark(s.Hex("#52525b"), s.Hex("#a1a1aa"))
	colorSuccessFg     = s.LightDark(s.Hex("#166534"), s.Hex("#4ade80"))
	colorSuccessBg     = s.LightDark(s.Hex("#e7f6ec"), s.Hex("#12301e"))
	colorWarningFg     = s.LightDark(s.Hex("#92400e"), s.Hex("#fbbf24"))
	colorWarningBg     = s.LightDark(s.Hex("#fdf1e3"), s.Hex("#3a2a0c"))
	colorDangerFg      = s.LightDark(s.Hex("#b91c1c"), s.Hex("#f87171"))
	colorDangerBg      = s.LightDark(s.Hex("#fdeaea"), s.Hex("#3b1414"))
	colorInfoFg        = s.LightDark(s.Hex("#1d4ed8"), s.Hex("#93c5fd"))
	colorInfoBg        = s.LightDark(s.Hex("#e8f0fe"), s.Hex("#15233f"))
	colorLiveBg        = s.Hex("#b91c1c")
	colorLiveFg        = s.Hex("#ffffff")

	accentLight = s.Hex("#6e56cf")
	accentDark  = s.Hex("#a78bfa")
)

// appThemes returns the light and dark themes of the Operations Console. The
// brand accent, accessible semantic colors, secondary text, strong borders,
// focus ring and control radius are set on each theme, then desktop
// preferences (accent, high contrast, text scale) are applied over them.
func appThemes(p ui.Preferences) (*ui.Theme, *ui.Theme) {
	black, white := s.RGB(0, 0, 0), s.RGB(255, 255, 255)

	light := ui.LightTheme()
	light.Accent = accentLight
	light.AccentHover = accentLight.Mix(black, 0.12)
	light.AccentPressed = accentLight.Mix(black, 0.25)
	light.AccentText = white
	light.Selection = accentLight.Alpha(0.25)
	light.Focus = accentLight
	light.Success = s.Hex("#166534")
	light.Warning = s.Hex("#92400e")
	light.Danger = s.Hex("#b91c1c")
	light.TextMuted = s.Hex("#52525b")
	light.BorderStrong = s.Hex("#71717a")
	light.Radius = 6

	dark := ui.DarkTheme()
	dark.Accent = accentDark
	dark.AccentHover = accentDark.Mix(white, 0.2)
	dark.AccentPressed = accentDark.Mix(black, 0.15)
	dark.AccentText = s.Hex("#18181b")
	dark.Selection = accentDark.Alpha(0.4)
	dark.Focus = accentDark
	dark.Success = s.Hex("#4ade80")
	dark.Warning = s.Hex("#fbbf24")
	dark.Danger = s.Hex("#f87171")
	dark.TextMuted = s.Hex("#a1a1aa")
	dark.BorderStrong = s.Hex("#a1a1aa")
	dark.Radius = 6

	return light.WithPreferences(p), dark.WithPreferences(p)
}

// installAppTheme configures the window's light/dark themes with the brand
// accent, accessible success/warning/danger/focus/border-strong colors, radius
// 6, and follows the desktop's preferences. Call it from the view inside
// ui.Effect so OS appearance, accent and text-scale changes apply live:
//
//	ui.Effect(func() { installAppTheme(ui.Current()) })
func installAppTheme(c *ui.Context) {
	light, dark := appThemes(c.Preferences())
	c.SetThemes(light, dark)
}
