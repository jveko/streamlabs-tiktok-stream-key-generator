package main

import (
	"fmt"
	"runtime"
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
)

type noticeTone int

const (
	toneNeutral noticeTone = iota
	toneSuccess
	toneWarning
	toneInfo
	toneError
)

func noticeToneColors(tone noticeTone) (fg, bg s.Color, role ui.AccessRole) {
	switch tone {
	case toneSuccess:
		return colorSuccessFg, colorSuccessBg, ui.RoleStatus
	case toneWarning:
		return colorWarningFg, colorWarningBg, ui.RoleStatus
	case toneInfo:
		return colorInfoFg, colorInfoBg, ui.RoleStatus
	case toneError:
		return colorDangerFg, colorDangerBg, ui.RoleAlert
	default:
		return s.Palette.TextMuted, s.Palette.SurfacePressed, ui.RoleStatus
	}
}

var (
	rootStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Direction(s.Vertical),
		s.Background(s.Palette.Background),
	)
	headerStyle = s.Of(
		s.Width(s.Fill),
		s.Height(52),
		s.NoShrink(true),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(8),
		s.Padding(0, 20),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(s.Palette.Border),
	)
	headerTitleStyle = s.Of(
		s.FontSize(15),
		s.FontWeight(s.Semibold),
		s.NoWrap(true),
	)
	versionPillStyle = s.Of(
		s.FontSize(11),
		s.FontWeight(s.Medium),
		s.TextColor(s.Palette.TextMuted),
		s.Padding(2, 6),
		s.Radius(999),
		s.Background(s.Palette.SurfacePressed),
		s.NoShrink(true),
	)
	bodyStyle = s.Of(
		s.Grow(1),
		s.MinHeight(0),
		s.Direction(s.Horizontal),
		s.Align(s.Stretch),
	)
	sidebarStyle = s.Of(
		s.Width(guiSidebarWidth),
		s.NoShrink(true),
		s.Height(s.Fill),
		s.Direction(s.Vertical),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 1, 0, 0),
		s.BorderColor(s.Palette.Border),
	)
	sidebarHeaderStyle = s.Of(
		s.Width(s.Fill),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(8),
		s.Padding(12, 16),
	)
	listRowStyle = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Padding(0, 12),
		s.Gap(10),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	)
	mainScrollStyle = s.Of(
		s.Grow(1),
		s.MinWidth(0),
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
	)
	mainContentStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(16, 20),
		s.Gap(16),
	)
	cardStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(14, 16),
		s.Gap(10),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(10),
	)
	onboardingCardStyle = s.Of(
		cardStyle,
		s.Width(560),
		s.MaxWidth(560),
		s.Padding(24),
		s.Gap(14),
	)
	rowStyle = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(8),
	)
	wrapRowStyle = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(8),
		s.Wrap(true),
	)
	fieldStyle          = s.Of(s.Width(s.Fill), s.MinHeight(30))
	fieldFillStyle      = s.Of(s.Width(s.Fill), s.MinWidth(0))
	monoStyle           = s.Of(s.Font("monospace"), s.FontSize(12))
	bodyTextStyle       = s.Of(s.FontSize(13), s.TextColor(s.Palette.Text))
	secondaryTextStyle  = s.Of(s.FontSize(12), s.TextColor(colorTextSecondary))
	metaStyle           = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	sectionHeadingStyle = s.Of(s.FontSize(14), s.FontWeight(s.Semibold))
	cardHeadingStyle    = s.Of(s.FontSize(15), s.FontWeight(s.Semibold))
	accountHeadingStyle = s.Of(s.FontSize(20), s.FontWeight(s.Semibold), s.MaxLines(2))
	dialogTitleStyle    = s.Of(s.FontSize(16), s.FontWeight(s.Semibold))
	timerStyle          = s.Of(s.Font("monospace"), s.FontSize(13), s.FontWeight(s.Medium))
	monogramStyle       = s.Of(
		s.Width(36),
		s.Height(36),
		s.Radius(999),
		s.NoShrink(true),
		s.Background(s.Palette.SurfacePressed),
		s.Align(s.Center),
		s.Justify(s.Center),
	)
	monogramTextStyle = s.Of(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
	liveBandStyle     = s.Of(
		s.Width(s.Fill),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(10),
		s.Padding(8, 12),
		s.Radius(8),
		s.Background(colorDangerBg),
		s.BorderWidth(1),
		s.BorderColor(colorDangerFg),
	)
	statusBarStyle = s.Of(
		s.Width(s.Fill),
		s.Height(28),
		s.NoShrink(true),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(12),
		s.Padding(0, 20),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
	)
	statusBarTextStyle    = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.NoWrap(true))
	selectedCategoryStyle = s.Of(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colorInfoFg))
)

// view makes the window's interface once. State is observed through
// bindings and handlers.
func (a *app) view() {
	ui.Effect(func() { installAppTheme(ui.Current()) })
	ui.Watch(func() tokenCheckKey {
		return tokenCheckKey{ID: a.selectedID.Get(), Seq: a.tokenTick.Get()}
	}, func(k, _ tokenCheckKey) {
		a.watchSelectionToken(k.ID)
	})
	ui.Watch(func() bool { return a.addDialogOpen.Get() }, func(open, prev bool) {
		if open || !prev {
			return
		}
		if a.addBusy.Peek() || a.importBusy.Peek() {
			a.addDialogOpen.Set(true)
			return
		}
		a.resetAddState()
	})
	ui.Watch(func() bool { return a.reviewOpen.Get() }, func(open, prev bool) {
		if open || !prev {
			return
		}
		if a.reviewAllowClose {
			a.reviewAllowClose = false
			return
		}
		if a.reviewStartBusy() {
			a.reviewOpen.Set(true)
			return
		}
		a.review.Set(nil)
		a.reviewError.Set("")
	})
	ui.Column().Style(rootStyle).Children(func() {
		a.headerView()
		a.updateBar()
		a.bodyView()
		a.statusBar()
		a.dialogsView()
	})
}

func (a *app) headerView() {
	ui.Row().Style(headerStyle).Children(func() {
		ui.Text(windowTitle).
			Style(headerTitleStyle).
			Role(ui.RoleHeading).
			Level(1).
			TooltipTruncated()
		if a.opts.Version != "" {
			ui.Text("v" + a.opts.Version).Style(versionPillStyle)
		}
		ui.Spacer()
		ui.Show(a.updateBusy, func() {
			ui.Spinner().Label("Checking for updates")
		})
		ui.Button("Help").
			Tooltip("Show help for this app.").
			OnClick(func() { a.helpOpen.Set(true) })
		ui.Button("Check for Updates").
			Disabled(a.updateBusy).
			Tooltip(func() string {
				if a.updateBusy.Get() {
					return "Checking for updates…"
				}
				return "Check for a newer release."
			}).
			OnClick(a.checkForUpdates)
	})
}

func (a *app) updateBar() {
	ui.Show(func() bool {
		return a.updateNotice.Get() != "" || a.updateError.Get() != ""
	}, func() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(8, 20),
			s.Gap(6),
			s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
		).Children(func() {
			a.banner(a.updateError, toneError)
			ui.Show(func() bool { return a.updateNotice.Get() != "" }, func() {
				fg, bg, role := noticeToneColors(toneInfo)
				ui.Row().
					Style(
						s.Width(s.Fill),
						s.Direction(s.Horizontal),
						s.Align(s.Center),
						s.Gap(8),
						s.Padding(8, 12),
						s.Radius(8),
						s.Background(bg),
					).Children(func() {
					ui.Box().AccessHidden(true).Style(s.Width(8), s.Height(8), s.Radius(999), s.Background(fg), s.NoShrink(true))
					ui.Text(a.updateNotice).
						Role(role).
						Style(s.Of(s.FontSize(12), s.TextColor(fg), s.Grow(1)))
					ui.Show(func() bool { return a.updateURL.Get() != "" }, func() {
						ui.Button("Open Update Page").
							Tooltip("Open the release page in your browser.").
							OnClick(func() {
								if url := a.updateURL.Peek(); url != "" {
									ui.Current().OpenURL(url)
								}
							})
					})
				})
			})
		})
	})
}

func (a *app) bodyView() {
	ui.Show(func() bool { return len(a.accounts.Get()) == 0 }, func() {
		a.onboardingView()
	}, func() {
		ui.Row().Style(bodyStyle).Children(func() {
			a.sidebarView()
			a.mainPane()
		})
	})
}

func (a *app) onboardingView() {
	ui.ScrollView().
		Style(s.Grow(1), s.Background(s.Palette.Background)).
		Children(func() {
			ui.Column().
				Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(28, 20), s.Gap(16)).
				Children(func() {
					ui.Column().Style(onboardingCardStyle).Children(func() {
						ui.Text("Connect your first account").
							Style(accountHeadingStyle).
							Role(ui.RoleHeading).
							Level(2)
						ui.Text("This app uses your Streamlabs login to create TikTok LIVE stream keys. Your token stays on this computer.").
							Style(bodyTextStyle)
						a.banner(a.accountError, toneError)
						a.banner(a.accountWarning, toneWarning)
						a.addAccountControls()
					})
				})
		})
}

func (a *app) addAccountControls() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.PrimaryButton("Sign in with browser").
			Disabled(func() bool { return a.addBusy.Get() || a.importBusy.Get() || a.loginBusy.Get() }).
			Tooltip(func() string {
				switch {
				case a.loginBusy.Get():
					return "Waiting for browser sign-in…"
				case a.addBusy.Get() || a.importBusy.Get():
					return "Another account action is still running."
				}
				return "Open your browser to sign in to Streamlabs."
			}).
			OnClick(a.loginFromWeb)
		ui.Show(a.loginBusy, func() { a.pendingLoginView() })
		ui.Button("Import from Streamlabs Desktop").
			Disabled(func() bool { return a.addBusy.Get() || a.importBusy.Get() || a.loginBusy.Get() }).
			Tooltip(func() string {
				switch {
				case a.importBusy.Get():
					return "Looking for a saved Streamlabs login…"
				case a.addBusy.Get() || a.loginBusy.Get():
					return "Another account action is still running."
				}
				return "Import a saved login from Streamlabs Desktop on this computer."
			}).
			OnClick(a.loadFromPC)
		ui.Show(a.importBusy, func() {
			ui.Row().Style(rowStyle).Children(func() {
				ui.Spinner().Label("Looking for Streamlabs Desktop login")
				ui.Text("Looking for a saved Streamlabs login…").Style(metaStyle)
			})
		})
		ui.Button("Advanced: paste a token").
			Expanded(a.advancedOpen).
			Tooltip("Show or hide the access token form.").
			OnClick(func() { a.advancedOpen.Set(!a.advancedOpen.Peek()) })
		ui.Show(a.advancedOpen, func() {
			ui.Column().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
				ui.Field("Access Token", func() {
					ui.TextInput(a.tokenDraft).
						Password(true).
						Placeholder("Access token (hidden)").
						Key("token-input").
						Style(fieldStyle).
						OnChange(func() {
							a.tokenFieldErr.Set("")
							a.addError.Set("")
						})
				}).Error(a.tokenFieldErr).Style(fieldFillStyle)
				ui.Field("Account Label", func() {
					ui.TextInput(a.labelDraft).
						Placeholder("Label (optional)").
						Key("label-input").
						Style(fieldStyle)
				}).Style(fieldFillStyle)
				ui.Row().Style(wrapRowStyle).Children(func() {
					ui.PrimaryButton("Add Token").
						Disabled(func() bool { return a.addBusy.Get() || a.importBusy.Get() || a.loginBusy.Get() }).
						Tooltip(func() string {
							switch {
							case a.addBusy.Get():
								return "Adding account…"
							case a.importBusy.Get() || a.loginBusy.Get():
								return "Another account action is still running."
							}
							return "Save this access token as an account."
						}).
						OnClick(a.addToken)
				})
			})
		})
		a.banner(a.addNotice, toneSuccess)
		a.banner(a.addWarning, toneWarning)
		a.banner(a.addError, toneError)
	})
}

func (a *app) pendingLoginView() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.Spinner().Label("Waiting for browser sign-in")
			ui.Text("Waiting for browser sign-in…").Style(bodyTextStyle)
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Text("If your browser did not open, copy or open this URL:").Style(metaStyle)
			ui.Field("Login URL", func() {
				ui.TextInput(a.loginURL).
					ReadOnly(true).
					Key("login-url").
					Style(s.Of(fieldStyle, monoStyle))
			}).Style(fieldFillStyle)
			ui.Row().Style(wrapRowStyle).Children(func() {
				ui.Button("Copy Login Link").
					Disabled(func() bool { return a.loginURL.Get() == "" }).
					Tooltip("Copy the sign-in link.").
					OnClick(a.copyLoginURL)
				ui.Button("Open Login Link").
					Disabled(func() bool { return a.loginURL.Get() == "" }).
					Tooltip("Open the sign-in link in your browser.").
					OnClick(a.openLoginURL)
			})
		})
		ui.Row().Style(wrapRowStyle).Children(func() {
			ui.Button("Cancel Login").
				Tooltip("Cancel browser sign-in.").
				OnClick(a.cancelLogin)
		})
	})
}

func (a *app) sidebarView() {
	ui.Column().Style(sidebarStyle).Children(func() {
		ui.Row().Style(sidebarHeaderStyle).Children(func() {
			ui.Text("Accounts").
				Style(sectionHeadingStyle).
				Role(ui.RoleHeading).
				Level(2)
			ui.Spacer()
			ui.Button("Add Account").
				Tooltip("Add another account.").
				OnClick(func() { a.addDialogOpen.Set(true) })
		})
		ui.List(a.accounts, func(acct store.Account) string { return acct.ID }, func(acct store.Account, r ui.ListRow) {
			a.accountRow(acct, r)
		}).
			Select(a.selectedID).
			RowLabel(func(acct store.Account) string { return "Account: " + accountTitle(acct) }).
			RowHeight(56).
			RowStyle(listRowStyle).
			SelectionColor(s.Palette.Selection).
			OnActivate(func(acct store.Account) { a.selectAccount(acct.ID) }).
			Label("Accounts list").
			Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).
			OnChange(func() { a.selectAccount(a.selectedID.Peek()) })
	})
}

func (a *app) accountRow(acct store.Account, r ui.ListRow) {
	r.Element().Description(func() string { return a.accountRowDescription(acct) })
	ui.Row().
		Key("account-"+acct.ID).
		Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10)).
		Children(func() {
			ui.Box().AccessHidden(true).Style(
				s.Width(3),
				s.Height(30),
				s.Radius(2),
				s.NoShrink(true),
				s.When(r.Selected, s.Background(s.Palette.Accent)),
			)
			ui.Box().AccessHidden(true).Style(monogramStyle).Children(func() {
				ui.Text(monogram(acct)).Style(monogramTextStyle)
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(accountTitle(acct)).
					Style(s.Of(s.FontSize(13), s.FontWeight(s.Medium), s.NoWrap(true))).
					TooltipTruncated()
				if acct.Identity.Username != "" {
					ui.Text(usernameText(acct)).
						Style(s.Of(s.FontSize(11), s.TextColor(colorTextSecondary), s.NoWrap(true))).
						TooltipTruncated()
				}
			})
			ui.Column().Style(s.Align(s.End), s.Gap(3), s.NoShrink(true)).Children(func() {
				ui.Show(func() bool { return acct.Live != nil || a.activeID.Get() == acct.ID }, func() {
					ui.Row().Style(s.Gap(4)).Children(func() {
						if acct.Live != nil {
							liveChip()
						}
						ui.Show(func() bool { return a.activeID.Get() == acct.ID }, func() {
							activeChip()
						})
					})
				})
				ui.Show(
					func() bool { return a.opBusyView(opRefresh, acct.ID) },
					func() { statusChip("Checking…", colorInfoFg, colorInfoBg) },
					func() { eligibilityChipFor(acct) },
				)
				ui.Show(func() bool {
					return a.selectedID.Get() == acct.ID && a.accountError.Get() != ""
				}, func() {
					ui.Box().
						AccessHidden(true).
						Style(s.Width(8), s.Height(8), s.Radius(999), s.Background(colorDangerFg), s.NoShrink(true))
				})
			})
		})
}

func (a *app) accountRowDescription(acct store.Account) string {
	parts := []string{handleText(acct)}
	label, _ := eligibilityInfo(&acct)
	parts = append(parts, label)
	if a.activeID.Get() == acct.ID {
		parts = append(parts, "Active")
	}
	if acct.Live != nil {
		parts = append(parts, "LIVE")
	}
	if a.opBusyView(opRefresh, acct.ID) {
		parts = append(parts, "Checking")
	}
	if a.selectedID.Get() == acct.ID && a.accountError.Get() != "" {
		parts = append(parts, "Account error")
	}
	return strings.Join(parts, " · ")
}

func (a *app) mainPane() {
	ui.ScrollView().Style(mainScrollStyle).Children(func() {
		ui.Column().Style(mainContentStyle).Children(func() {
			ui.Show(func() bool { return a.selected.Get() != nil }, func() {
				a.accountBand()
				a.streamDetailsCard()
				a.streamControlCard()
			}, func() {
				ui.Text("Select or add an account to see its details.").Style(metaStyle)
			})
		})
	})
}

func (a *app) secondaryUsername() string {
	acct := a.selected.Get()
	if acct == nil || strings.TrimSpace(acct.Label) == "" || acct.Identity.Username == "" {
		return ""
	}
	return "@" + acct.Identity.Username
}

func (a *app) accountBand() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(wrapRowStyle).Children(func() {
			ui.Text(func() string {
				acct := a.selected.Get()
				if acct == nil {
					return ""
				}
				return accountHeading(*acct)
			}).
				Style(accountHeadingStyle).
				Role(ui.RoleHeading).
				Level(2).
				TooltipTruncated()
			ui.Show(func() bool { return a.secondaryUsername() != "" }, func() {
				ui.Text(func() string { return a.secondaryUsername() }).Style(secondaryTextStyle)
			})
			ui.Show(func() bool {
				acct := a.selected.Get()
				return acct != nil && a.activeID.Get() == acct.ID
			}, func() {
				activeChip()
			})
		})
		ui.Row().Style(wrapRowStyle).Children(func() {
			a.eligibilityChip()
			ui.Show(func() bool {
				acct := a.selected.Get()
				return accountMeta(acct) != ""
			}, func() {
				ui.Text(func() string {
					acct := a.selected.Get()
					return accountMeta(acct)
				}).Style(metaStyle)
			})
		})
		ui.Row().Style(wrapRowStyle).Children(func() {
			ui.Button("Refresh").
				Disabled(func() bool {
					acct := a.selected.Get()
					return acct == nil || a.opBusyView(opRefresh, acct.ID)
				}).
				Tooltip(func() string {
					acct := a.selected.Get()
					if acct != nil && a.opBusyView(opRefresh, acct.ID) {
						return "Refreshing account info…"
					}
					return "Refresh this account's info and eligibility."
				}).
				OnClick(a.refreshAccount)
			ui.Button("Make Active").
				Disabled(func() bool {
					acct := a.selected.Get()
					return acct == nil || a.activeID.Get() == acct.ID || a.opBusyView(opDefault, acct.ID)
				}).
				Tooltip(func() string {
					acct := a.selected.Get()
					switch {
					case acct != nil && a.opBusyView(opDefault, acct.ID):
						return "Updating the active account…"
					case acct != nil && a.activeID.Get() == acct.ID:
						return "This account is already active."
					}
					return "Use this account by default."
				}).
				OnClick(a.setDefault)
			ui.Button("Remove").
				Disabled(func() bool {
					acct := a.selected.Get()
					return acct == nil
				}).
				AccessDisabled(func() bool {
					acct := a.selected.Get()
					if acct == nil {
						return true
					}
					return a.opBusyView(opRemove, acct.ID) || a.streamBusyView(acct.ID)
				}).
				Busy(func() bool {
					acct := a.selected.Get()
					return acct != nil && (a.opBusyView(opRemove, acct.ID) || a.streamBusyView(acct.ID))
				}).
				Tooltip(func() string {
					acct := a.selected.Get()
					switch {
					case acct != nil && a.opBusyView(opRemove, acct.ID):
						return "Removing account…"
					case acct != nil && a.streamBusyView(acct.ID):
						return "Wait for the current stream action to finish."
					}
					return "Remove this account from this computer."
				}).
				OnClick(a.requestRemove)
		})
		a.banner(a.accountNotice, toneSuccess)
		a.banner(a.accountWarning, toneWarning)
		a.banner(a.accountError, toneError)
	})
}

func (a *app) eligibilityChip() ui.Element {
	colors := func() (string, s.Color, s.Color) {
		label, tone := eligibilityInfo(a.selected.Get())
		fg, bg, _ := noticeToneColors(tone)
		return label, fg, bg
	}
	return ui.Row().Style(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(4),
		s.MinHeight(20),
		s.Padding(2, 8),
		s.Radius(999),
		s.NoShrink(true),
		s.Background(func() s.Color { _, _, bg := colors(); return bg }),
	).Children(func() {
		ui.Box().AccessHidden(true).Style(
			s.Width(6),
			s.Height(6),
			s.Radius(999),
			s.NoShrink(true),
			s.Background(func() s.Color { _, fg, _ := colors(); return fg }),
		)
		ui.Text(func() string { label, _, _ := colors(); return label }).Style(
			s.FontSize(11),
			s.FontWeight(s.Medium),
			s.NoWrap(true),
			s.TextColor(func() s.Color { _, fg, _ := colors(); return fg }),
		)
	})
}

func (a *app) banner(sig *ui.Signal[string], tone noticeTone) {
	fg, bg, role := noticeToneColors(tone)
	ui.Show(func() bool { return sig.Get() != "" }, func() {
		ui.Row().
			Style(
				s.Width(s.Fill),
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Gap(8),
				s.Padding(8, 12),
				s.Radius(8),
				s.Background(bg),
			).Children(func() {
			ui.Box().AccessHidden(true).Style(s.Width(8), s.Height(8), s.Radius(999), s.Background(fg), s.NoShrink(true))
			ui.Text(sig).Role(role).Style(s.Of(s.FontSize(12), s.TextColor(fg), s.Grow(1)))
		})
	})
}

func statusChip(label string, fg, bg s.Color) ui.Element {
	return ui.Row().Style(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(4),
		s.MinHeight(20),
		s.Padding(2, 8),
		s.Radius(999),
		s.Background(bg),
		s.NoShrink(true),
	).Children(func() {
		ui.Box().AccessHidden(true).Style(s.Width(6), s.Height(6), s.Radius(999), s.Background(fg), s.NoShrink(true))
		ui.Text(label).Style(
			s.FontSize(11),
			s.FontWeight(s.Medium),
			s.TextColor(fg),
			s.NoWrap(true),
		)
	})
}

func eligibilityChipFor(acct store.Account) ui.Element {
	label, tone := eligibilityInfo(&acct)
	fg, bg, _ := noticeToneColors(tone)
	return statusChip(label, fg, bg)
}

func liveChip() ui.Element {
	return ui.Row().Style(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(4),
		s.MinHeight(20),
		s.Padding(2, 8),
		s.Radius(999),
		s.Background(colorLiveBg),
		s.NoShrink(true),
	).Children(func() {
		ui.Box().AccessHidden(true).Style(s.Width(6), s.Height(6), s.Radius(999), s.Background(colorLiveFg), s.NoShrink(true))
		ui.Text("LIVE").Style(
			s.FontSize(11),
			s.FontWeight(s.Medium),
			s.TextColor(colorLiveFg),
			s.NoWrap(true),
		)
	})
}

func activeChip() ui.Element {
	fg, bg, _ := noticeToneColors(toneInfo)
	return statusChip("Active", fg, bg)
}

func monogram(acct store.Account) string {
	source := strings.TrimSpace(acct.Label)
	if source == "" {
		source = strings.TrimSpace(acct.Identity.Username)
	}
	for _, r := range source {
		return strings.ToUpper(string(r))
	}
	for _, r := range accountTitle(acct) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return strings.ToUpper(string(r))
		}
	}
	return "?"
}

func (a *app) streamDetailsCard() {
	ui.Column().Style(cardStyle).Children(func() {
		ui.Text("Stream Details").
			Style(cardHeadingStyle).
			Role(ui.RoleHeading).
			Level(3)
		ui.Row().
			Style(s.Direction(s.Horizontal), s.Align(s.End), s.Gap(12), s.Wrap(true), s.Width(s.Fill)).
			Children(func() {
				ui.Field("Stream Title", func() {
					ui.TextInput(a.title).
						Placeholder("Stream title").
						Key("title-input").
						Style(fieldStyle)
				}).Style(s.Of(fieldFillStyle, s.Grow(1), s.MinWidth(220)))
				ui.Row().
					Style(s.Direction(s.Horizontal), s.Align(s.End), s.Gap(8), s.Grow(1), s.MinWidth(260)).
					Children(func() {
						ui.Field("Category", func() {
							ui.TextInput(a.category).
								Placeholder("Category name").
								Key("category-input").
								OnChange(a.categoryEdited).
								Style(s.Of(fieldStyle, s.Grow(1), s.MinWidth(0)))
						}).Style(s.Of(fieldFillStyle, s.Grow(1), s.MinWidth(0)))
						ui.Button("Search").
							Disabled(func() bool {
								acct := a.selected.Get()
								return acct == nil || a.searchBusy.Get()
							}).
							Tooltip(func() string {
								if a.searchBusy.Get() {
									return "Searching categories…"
								}
								return "Search TikTok LIVE categories."
							}).
							OnClick(a.searchCategories)
					})
			})
		ui.Show(func() bool { return a.categoryID.Get() != "" }, func() {
			fg, bg, _ := noticeToneColors(toneInfo)
			ui.Row().
				Style(
					s.AlignSelf(s.Start),
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.Gap(4),
					s.MinHeight(20),
					s.Padding(2, 8),
					s.Radius(999),
					s.Background(bg),
				).Children(func() {
				ui.Box().AccessHidden(true).Style(s.Width(6), s.Height(6), s.Radius(999), s.Background(fg), s.NoShrink(true))
				ui.Text(func() string { return "Selected category: " + a.category.Get() }).
					Style(selectedCategoryStyle)
			})
		})
		a.banner(a.searchError, toneError)
		ui.Show(func() bool { return a.searchNote.Get() != "" }, func() {
			ui.Text(a.searchNote).Style(metaStyle)
		})
		ui.Show(func() bool { return len(a.suggestions.Get()) > 0 }, func() {
			ui.Row().Style(wrapRowStyle).Children(func() {
				ui.For(a.suggestions, func(sug categorySuggestion) string { return sug.Key }, func(sug categorySuggestion) {
					ui.Button(sug.Category.FullName).
						Key("suggestion-" + sug.Key).
						OnClick(func() { a.chooseCategory(sug.Category) })
				})
			})
		})
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Checkbox(a.mature, "Enable mature content").
				Key("mature-checkbox").
				Style(s.MinHeight(24))
			ui.Text("Viewers under 18 won't see this LIVE.").Style(metaStyle)
		})
		ui.Row().Style(wrapRowStyle).Children(func() {
			ui.Button("Save Defaults").
				Disabled(func() bool {
					acct := a.selected.Get()
					return acct == nil || !a.hasToken.Get()
				}).
				AccessDisabled(func() bool {
					acct := a.selected.Get()
					return acct != nil && a.opBusyView(opSave, acct.ID)
				}).
				Busy(func() bool {
					acct := a.selected.Get()
					return acct != nil && a.opBusyView(opSave, acct.ID)
				}).
				Tooltip(func() string {
					acct := a.selected.Get()
					switch {
					case acct != nil && a.opBusyView(opSave, acct.ID):
						return "Saving stream defaults…"
					case !a.hasToken.Get():
						return "Add a token for this account to save defaults."
					}
					return "Save stream defaults for this account."
				}).
				OnClick(a.saveConfig)
		})
		a.banner(a.configError, toneError)
	})
}

func (a *app) streamControlCard() {
	ui.Column().Style(cardStyle).Children(func() {
		ui.Text("Stream Control").
			Style(cardHeadingStyle).
			Role(ui.RoleHeading).
			Level(3)
		ui.Row().Style(rowStyle).Children(func() {
			ui.Show(func() bool {
				acct := a.selected.Get()
				return acct != nil && a.streamBusyView(acct.ID)
			}, func() {
				ui.Spinner().Label("Stream operation in progress")
			})
			ui.Text(func() string { return a.controlStatus() }).
				Style(bodyTextStyle).
				Role(ui.RoleStatus)
		})
		ui.Row().Style(wrapRowStyle).Children(func() {
			ui.PrimaryButton("Go Live").
				Disabled(func() bool {
					acct := a.selected.Get()
					return acct == nil || !a.hasToken.Get() || acct.Live != nil || !accountCanGoLive(acct)
				}).
				AccessDisabled(func() bool {
					acct := a.selected.Get()
					return acct != nil && a.streamBusyView(acct.ID)
				}).
				Busy(func() bool {
					acct := a.selected.Get()
					return acct != nil && (a.opBusyView(opPreview, acct.ID) || a.opBusyView(opStart, acct.ID))
				}).
				Tooltip(func() string { return a.goLiveTooltip() }).
				OnClick(a.goLive)
			ui.Button("End Live").
				Disabled(func() bool {
					acct := a.selected.Get()
					return acct == nil || acct.Live == nil
				}).
				AccessDisabled(func() bool {
					acct := a.selected.Get()
					return acct != nil && a.streamBusyView(acct.ID)
				}).
				Busy(func() bool {
					acct := a.selected.Get()
					return acct != nil && a.opBusyView(opStop, acct.ID)
				}).
				Tooltip(func() string { return a.endLiveTooltip() }).
				Style(s.When(func() bool { return a.canEndLive() }, s.TextColor(s.Palette.Danger))).
				OnClick(a.requestEndLive)
		})
		a.banner(a.streamError, toneError)
		a.banner(a.streamWarning, toneWarning)
		a.banner(a.streamNotice, toneInfo)
		ui.Show(func() bool {
			acct := a.selected.Get()
			return acct != nil && acct.Live != nil
		}, func() {
			a.liveSection()
		})
	})
}

func (a *app) controlStatus() string {
	id := a.selectedID.Get()
	if id != "" {
		switch {
		case a.opBusyView(opStop, id):
			return statusEnding
		case a.opBusyView(opPreview, id) || a.opBusyView(opStart, id):
			return statusStarting
		}
	}
	acct := a.selected.Get()
	if acct == nil {
		return "Select or add an account."
	}
	if a.streamError.Get() != "" {
		return statusFailed
	}
	if acct.Live != nil {
		return statusLive
	}
	switch {
	case !a.hasToken.Get():
		return "Add a token for this account to go live."
	case acct.Eligibility.CanBeLive != nil && !*acct.Eligibility.CanBeLive:
		return "This account can't go live: TikTok LIVE access isn't approved."
	case acct.Eligibility.CanBeLive == nil:
		return "Eligibility not checked. Refresh to confirm."
	default:
		return statusReady
	}
}

func (a *app) goLiveTooltip() string {
	acct := a.selected.Get()
	if acct == nil {
		return "Select an account first."
	}
	id := acct.ID
	switch {
	case a.opBusyView(opPreview, id) || a.opBusyView(opStart, id):
		return "Starting stream…"
	case a.opBusyView(opStop, id):
		return "Ending the current stream…"
	case acct.Live != nil:
		return "This account is already live."
	case !a.hasToken.Get():
		return "Add a token for this account to go live."
	case acct.Eligibility.CanBeLive != nil && !*acct.Eligibility.CanBeLive:
		return "This account can't go live: TikTok LIVE access isn't approved."
	}
	return "Review and start a LIVE stream."
}

func (a *app) endLiveTooltip() string {
	acct := a.selected.Get()
	if acct == nil || acct.Live == nil {
		return "No active LIVE stream."
	}
	id := acct.ID
	switch {
	case a.opBusyView(opStop, id):
		return "Ending stream…"
	case a.opBusyView(opPreview, id) || a.opBusyView(opStart, id):
		return "A stream action is still running."
	}
	return "End the current LIVE stream."
}

func (a *app) liveSection() {
	a.startLiveTicker()
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(liveBandStyle).Children(func() {
			liveChip()
			ui.Row().
				Role(ui.RoleTimer).
				Label("Live elapsed time").
				Value(func() string { return a.elapsedText() }).
				Style(s.Gap(4), s.Align(s.Center)).
				Children(func() {
					ui.Text(func() string { return a.elapsedText() }).Style(timerStyle)
				})
			ui.Spacer()
			ui.Button("Open Live Monitor").
				Tooltip("Open TikTok LIVE Monitor in your browser.").
				OnClick(func() { ui.Current().OpenURL(liveMonitorURL) })
		})
		ui.Show(func() bool {
			acct := a.selected.Get()
			return acct != nil && acct.Live != nil && a.restoredLive[acct.ID]
		}, func() {
			ui.Text(func() string { return a.restoredLiveNote() }).Style(metaStyle)
		})
		a.credentialsSection()
	})
}

func (a *app) startLiveTicker() {
	c := ui.Current()
	var cancel func()
	stopped := false
	var tick func()
	tick = func() {
		if stopped {
			return
		}
		a.liveTick.Update(func(n int) int { return n + 1 })
		cancel = c.After(time.Second, tick)
	}
	cancel = c.After(time.Second, tick)
	ui.OnCleanup(func() {
		stopped = true
		if cancel != nil {
			cancel()
		}
	})
}

func (a *app) elapsedText() string {
	_ = a.liveTick.Get()
	acct := a.selected.Get()
	if acct == nil || acct.Live == nil {
		return "00:00:00"
	}
	started, err := time.Parse(time.RFC3339, acct.Live.StartedAt)
	if err != nil {
		return "00:00:00"
	}
	d := a.opts.Now().Sub(started)
	if d < 0 {
		d = 0
	}
	total := int64(d / time.Second)
	hours := total / 3600
	minutes := (total % 3600) / 60
	seconds := total % 60
	return fmt.Sprintf("%02d:%02d:%02d", hours, minutes, seconds)
}

func (a *app) restoredLiveNote() string {
	acct := a.selected.Get()
	if acct == nil || acct.Live == nil || !a.restoredLive[acct.ID] {
		return ""
	}
	return "Restored live session started " + formatTimestamp(acct.Live.StartedAt)
}

func (a *app) credentialsSection() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Row().
			Style(s.Direction(s.Horizontal), s.Align(s.End), s.Gap(8), s.Width(s.Fill)).
			Children(func() {
				ui.Field("Stream URL", func() {
					ui.TextInput(a.streamURL).
						ReadOnly(true).
						Key("stream-url").
						Style(s.Of(fieldStyle, monoStyle))
				}).Style(s.Of(fieldFillStyle, s.Grow(1), s.MinWidth(0)))
				ui.Button("Copy URL").
					Disabled(func() bool { return a.streamURL.Get() == "" }).
					Tooltip("Copy the stream URL.").
					OnClick(a.copyURL)
			})
		ui.Row().
			Style(s.Direction(s.Horizontal), s.Align(s.End), s.Gap(8), s.Width(s.Fill)).
			Children(func() {
				ui.Field("Stream Key", func() {
					ui.TextInput(a.streamKey).
						ReadOnly(true).
						Password(func() bool { return !a.revealKey.Get() }).
						Key("stream-key").
						Style(s.Of(fieldStyle, monoStyle))
				}).Style(s.Of(fieldFillStyle, s.Grow(1), s.MinWidth(0)))
				ui.Button(func() string {
					if a.revealKey.Get() {
						return "Hide"
					}
					return "Show"
				}).
					Key("reveal-key").
					Disabled(func() bool { return a.streamKey.Get() == "" }).
					Tooltip(func() string {
						if a.revealKey.Get() {
							return "Hide the stream key."
						}
						return "Show the stream key."
					}).
					OnClick(func() { a.revealKey.Set(!a.revealKey.Peek()) })
				ui.Button("Copy Key").
					Disabled(func() bool { return a.streamKey.Get() == "" }).
					Tooltip("Copy the stream key using the concealed clipboard.").
					OnClick(a.copyKey)
			})
	})
}

func (a *app) statusBar() {
	ui.Row().Style(statusBarStyle).Children(func() {
		ui.Text(func() string { return a.statusSummary() }).
			Style(statusBarTextStyle).
			TooltipTruncated()
		ui.Spacer()
		ui.Text(a.statusRightText()).Style(statusBarTextStyle)
	})
}

func (a *app) statusSummary() string {
	acct := a.selected.Get()
	if acct == nil {
		return "No account selected"
	}
	label, _ := eligibilityInfo(acct)
	summary := handleText(*acct) + " · " + label
	if acct.Live != nil {
		summary += " · LIVE"
	}
	return summary
}

func (a *app) statusRightText() string {
	parts := make([]string, 0, 2)
	if a.opts.Version != "" {
		parts = append(parts, "v"+a.opts.Version)
	}
	parts = append(parts, runtime.GOOS)
	return strings.Join(parts, " · ")
}

func (a *app) dialogsView() {
	a.addAccountDialog()
	a.helpDialog()
	a.reviewDialog()
	a.removeDialog()
	a.endLiveDialog()
}

func (a *app) addAccountDialog() {
	ui.Dialog(a.addDialogOpen, func(panel ui.Element) {
		panel.Label("Add Account").Style(s.Width(480), s.Padding(24), s.Gap(12))
		ui.Text("Add Account").
			Style(dialogTitleStyle).
			Role(ui.RoleHeading).
			Level(2)
		a.addAccountControls()
		ui.Row().
			Style(s.Direction(s.Horizontal), s.Justify(s.End), s.Width(s.Fill)).
			Children(func() {
				ui.Button("Close").
					AccessDisabled(func() bool { return a.addBusy.Get() || a.importBusy.Get() }).
					Busy(func() bool { return a.addBusy.Get() || a.importBusy.Get() }).
					Tooltip(func() string {
						if a.addBusy.Get() || a.importBusy.Get() {
							return "Wait for the current account action to finish."
						}
						return "Close this dialog."
					}).
					OnClick(func() { a.addDialogOpen.Set(false) })
			})
	})
}

func (a *app) helpDialog() {
	ui.Dialog(a.helpOpen, func(panel ui.Element) {
		panel.Label("Help").Style(s.Width(480), s.Padding(24), s.Gap(12))
		ui.Text("Help").
			Style(dialogTitleStyle).
			Role(ui.RoleHeading).
			Level(2)
		ui.Text(helpText).Style(bodyTextStyle)
		ui.Row().
			Style(s.Direction(s.Horizontal), s.Justify(s.End), s.Width(s.Fill)).
			Children(func() {
				ui.Button("Close Help").
					Tooltip("Close help.").
					OnClick(func() { a.helpOpen.Set(false) })
			})
	})
}

func reviewRow(label, value string) ui.Element {
	return ui.Row().
		Style(s.Direction(s.Horizontal), s.Align(s.Start), s.Gap(12), s.Width(s.Fill)).
		Children(func() {
			ui.Text(label).Style(s.Of(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colorTextSecondary), s.Width(92), s.NoShrink(true)))
			ui.Text(value).Style(s.Of(s.FontSize(13), s.TextColor(s.Palette.Text), s.Grow(1)))
		})
}

func (a *app) reviewDialog() {
	ui.Dialog(a.reviewOpen, func(panel ui.Element) {
		panel.Label("Review your LIVE").
			Style(s.Width(480), s.Padding(24), s.Gap(12)).
			Busy(func() bool { return a.reviewStartBusyView() })
		ui.Dynamic(func() {
			rv := a.review.Get()
			if rv == nil {
				return
			}
			id := rv.AccountID
			ui.Text("Review your LIVE").
				Style(dialogTitleStyle).
				Role(ui.RoleHeading).
				Level(2)
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				reviewRow("Account", rv.AccountTitle)
				reviewRow("Title", rv.Title)
				reviewRow("Category", rv.Category)
				reviewRow("Audience", rv.Audience)
				reviewRow("Eligibility", rv.Eligibility)
			})
			ui.Text("Starts now. This creates a new TikTok LIVE room and generates a stream key; any previous key stops working.").
				Style(metaStyle)
			a.banner(a.reviewError, toneError)
			ui.Show(func() bool { return a.opBusyView(opStart, id) }, func() {
				ui.Row().Style(rowStyle).Children(func() {
					ui.Spinner().Label("Starting stream")
					ui.Text(statusStarting).Role(ui.RoleStatus).Style(bodyTextStyle)
				})
			})
			ui.Row().
				Style(s.Direction(s.Horizontal), s.Justify(s.End), s.Gap(8), s.Wrap(true), s.Width(s.Fill)).
				Children(func() {
					ui.Button("Cancel").
						AccessDisabled(func() bool { return a.opBusyView(opStart, id) }).
						Tooltip("Close without going live.").
						OnClick(a.cancelReview)
					ui.PrimaryButton("Go Live Now").
						AccessDisabled(func() bool { return a.opBusyView(opStart, id) }).
						Busy(func() bool { return a.opBusyView(opStart, id) }).
						Tooltip("Create the LIVE room and generate the stream key.").
						OnClick(a.confirmGoLive)
				})
		})
	})
}

func (a *app) removeDialog() {
	ui.AlertDialog(
		a.removeOpen,
		"Remove account?",
		func() string {
			acct := a.selected.Get()
			name := "this account"
			if acct != nil {
				name = accountDescriptor(*acct)
			}
			return "This deletes the saved token and settings for " + name +
				" from this computer. Your Streamlabs and TikTok accounts are not affected."
		},
		ui.AlertButton{Label: "Cancel"},
		ui.AlertButton{Label: "Remove Account", Destructive: true, OnClick: a.confirmRemove},
	)
}

func (a *app) endLiveDialog() {
	ui.AlertDialog(
		a.endOpen,
		"End LIVE?",
		func() string {
			acct := a.selected.Get()
			account := "this account"
			title := "this stream"
			if acct != nil {
				account = accountDescriptor(*acct)
				if acct.Live != nil && strings.TrimSpace(acct.Live.Title) != "" {
					title = acct.Live.Title
				} else if acct.Live != nil && strings.TrimSpace(acct.Defaults.Title) != "" {
					title = acct.Defaults.Title
				}
			}
			return "Stream: " + title + " — " + account + ". " +
				"Viewers are disconnected now. The stream key stops working; your next LIVE gets a new key."
		},
		ui.AlertButton{Label: "Keep Streaming"},
		ui.AlertButton{Label: "End Live Now", Destructive: true, OnClick: a.confirmEndLive},
	)
}
