package platform

// The apps and the websites agents may always or never operate (approvals.m): two lists a
// segmented control switches between, with a "Manage" mode to delete several at once. A
// website's decision can cover its whole domain, from its menu or a button shown while the
// pointer is over the row; above the websites, a switch allows every website. + denies an
// app, or adds a website typed in a field under the list.

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// approvalsUI is what the window keeps of the lists while it is open. Main thread only.
type approvalsUI struct {
	tab      *ui.Signal[int] // 0 the apps, 1 the websites
	managing *ui.Signal[bool]
	selected *ui.Signal[string] // the row picked for "−"
	checked  *ui.Signal[map[string]bool]
	adding   *ui.Signal[bool] // a field to type a website in, under the websites
	draft    *ui.Signal[string]
	refused  *ui.Signal[bool]    // the field's text cannot be added: its border is red until it changes
	shake    *ui.Signal[float32] // the field's offset while it shakes
	allSites *ui.Signal[bool]
	icons    map[string]*ui.Bitmap
}

func newApprovalsUI() *approvalsUI {
	a := &approvalsUI{tab: ui.NewSignal(0), managing: ui.NewSignal(false), selected: ui.NewSignal(""),
		checked: ui.NewSignalFunc(map[string]bool{}, nil), adding: ui.NewSignal(false), draft: ui.NewSignal(""),
		refused: ui.NewSignal(false), shake: ui.NewSignal(float32(0)), allSites: ui.NewSignal(gui.state.Peek().AllSites),
		icons: map[string]*ui.Bitmap{}}
	ui.Watch(func() bool { return gui.state.Get().AllSites }, func(v, _ bool) { a.allSites.Set(v) })
	ui.Watch(a.allSites.Get, func(v, _ bool) {
		switch {
		case v == gui.state.Peek().AllSites:
		case v:
			a.confirmAllSites()
		default:
			uiSend("all_sites", "off")
		}
	})
	ui.Watch(a.draft.Get, func(string, string) { a.refused.Set(false) })
	ui.Watch(a.tab.Get, func(int, int) {
		a.checked.Set(map[string]bool{})
		a.selected.Set("")
	})
	ui.Watch(func() bool { // with nothing left to delete the mode ends
		return len(a.listed(gui.state.Get(), a.tab.Get() == 1)) == 0
	}, func(empty, _ bool) {
		if empty {
			a.managing.Set(false)
		}
	})
	return a
}

// listed are the approvals in one of the two lists.
func (a *approvalsUI) listed(st uiState, sites bool) []uiApproval {
	var list []uiApproval
	for _, ap := range st.Approvals {
		if isSiteKey(ap.Key) == sites {
			list = append(list, ap)
		}
	}
	return list
}

func (a *approvalsUI) section() {
	redrawOn(func() any {
		st := gui.state.Get()
		return []any{st.Approvals, st.AllSites, a.tab.Get(), a.managing.Get(), a.selected.Get(), a.checked.Get(), a.adding.Get()}
	}, a.draw)
}

func isSiteKey(key string) bool { return strings.HasPrefix(key, "site:") }

func isWholeDomain(key string) bool { return strings.HasPrefix(key, "site:*.") }

func (a *approvalsUI) draw(st uiState) {
	sites := a.tab.Peek() == 1
	list := a.listed(st, sites)
	managing := a.managing.Peek() && len(list) > 0
	adding := a.adding.Peek() && sites && !managing
	head := func() {
		ui.Row().Style(s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.MarginX(sectionInset))).Children(func() {
			ui.Text(tr("Apps and Websites")).Style(s.FontSize(13), s.FontWeight(s.Bold))
			ui.Spacer()
			if len(list) > 0 {
				label := tr("Manage")
				if managing {
					label = tr("Done")
				}
				ui.Button(label).OnClick(a.toggleManage)
			}
		})
		ui.Row().Style(s.Of(s.Direction(s.Horizontal), s.Justify(s.Center), s.Width(s.Fill), s.MarginTop(1), s.MarginBottom(3))).Children(func() {
			ui.Box().Style(s.Width(200)).Children(func() { ui.Segmented(a.tab, tr("Apps"), tr("Websites")).FillEqually() })
		})
	}
	note := tr("Applies to every agent.")
	if !sites {
		note = tr("Applies to every agent. Click + to choose an app agents may not see or use.")
	}
	sectionWith(head, note, func() {
		if sites {
			group(1, func(int) {
				formRow(func() {
					if st.AllSites {
						symbol("exclamationmark.triangle.fill", rowIconSide, s.Palette.Warning).Style(s.Width(rowIconSide), s.Height(rowIconSide), s.NoShrink(true))
					} else {
						rowSymbol("globe")
					}
				}, tr("Allow All Websites"), "", func() { ui.Switch(a.allSites, "").Label(tr("Allow All Websites")) })
			})
		}
		rows := len(list)
		empty := rows == 0 && !adding
		if empty {
			rows = 1
		}
		if adding {
			rows++
		}
		group(rows+1, func(i int) {
			switch {
			case empty && i == 0:
				if sites {
					detail := tr("Agents ask you the first time they open a website")
					if st.AllSites {
						detail = ""
					}
					formRow(nil, tr("No websites are always allowed or denied yet"), detail, nil)
				} else {
					formRow(nil, tr("No apps are always allowed or denied yet"), tr("Agents ask you the first time they use an app"), nil)
				}
			case i < len(list):
				a.row(list[i], managing)
			case i < rows:
				a.siteEntry()
			case managing:
				a.manageBar(list)
			default:
				a.listBar(sites, list)
			}
		})
	})
}

func (a *approvalsUI) row(ap uiApproval, managing bool) {
	detail := ""
	if isWholeDomain(ap.Key) {
		detail = tr("Including subdomains")
	}
	decision := tr("Always Deny")
	if ap.Allow {
		decision = tr("Always Allow")
	}
	checked := a.checked.Peek()[ap.Key]
	leading := func() {
		if managing {
			if checked {
				symbol("checkmark.circle.fill", 18, s.Palette.Accent).Style(s.Width(28), s.Height(rowIconSide), s.NoShrink(true))
			} else {
				symbol("circle", 18, s.Palette.TextMuted).Style(s.Width(28), s.Height(rowIconSide), s.NoShrink(true), s.Opacity(0.6))
			}
		}
		a.icon(ap.Key)
	}
	trailing := func() {
		if managing {
			ui.Text(decision).Style(muted13)
			return
		}
		if ap.Domain != "" {
			change := tr("Change to All of %@", ap.Domain)
			if isWholeDomain(ap.Key) {
				change = tr("Change to Only %@", ap.Domain)
			}
			ui.Button(change).Style(s.Opacity(0), s.GroupHover(s.Opacity(1)), s.NoShrink(true)).OnClick(func() { uiSend("whole_domain", ap.Key) })
		}
		ui.MenuButton(decision, func(m *ui.Menu) {
			m.Item(tr("Always Allow")).Checked(ap.Allow).OnClick(func() { uiSend("allow", ap.Key) })
			m.Item(tr("Always Deny")).Checked(!ap.Allow).OnClick(func() { uiSend("deny", ap.Key) })
			if ap.Domain != "" {
				m.Separator()
				m.Item(tr("All of %@", ap.Domain)).Checked(isWholeDomain(ap.Key)).OnClick(func() { uiSend("whole_domain", ap.Key) })
			}
		}).Style(s.NoShrink(true))
	}
	row := formRow(leading, ap.Label, detail, trailing).Group()
	if !managing && a.selected.Peek() == ap.Key {
		row.Style(rowPicked)
	}
	row.OnClick(func() {
		if managing {
			a.checked.Update(func(m map[string]bool) map[string]bool {
				next := map[string]bool{}
				for k, v := range m {
					next[k] = v
				}
				next[ap.Key] = !next[ap.Key]
				return next
			})
			return
		}
		if a.selected.Peek() == ap.Key {
			a.selected.Set("")
		} else {
			a.selected.Set(ap.Key)
		}
	})
}

// icon is an approved app's icon, or a symbol for a website, the whole screen or window titles.
func (a *approvalsUI) icon(key string) {
	switch {
	case isSiteKey(key), key == "browser":
		rowSymbol("globe")
		return
	case key == "desktop":
		rowSymbol("display")
		return
	case key == "window_titles":
		rowSymbol("macwindow.on.rectangle")
		return
	}
	b, ok := a.icons[key]
	if !ok {
		if info, found := identified(key); found {
			b = appIcon(info.Path)
		}
		a.icons[key] = b
	}
	if b == nil {
		rowSymbol("app")
		return
	}
	ui.Image(b).Style(s.Width(rowIconSide), s.Height(rowIconSide), s.NoShrink(true))
}

// listBar is + and − under the list, as System Settings has them.
func (a *approvalsUI) listBar(sites bool, list []uiApproval) {
	picked := false
	for _, ap := range list {
		picked = picked || ap.Key == a.selected.Peek()
	}
	bar := s.Of(s.Width(24), s.Height(22), s.Padding(0), s.Background(s.Transparent), s.BorderWidth(0))
	ui.Row().Style(s.Of(s.Direction(s.Horizontal), s.Gap(4), s.Padding(4, 2, 6, 0))).Children(func() {
		addLabel := tr("Deny an App")
		if sites {
			addLabel = tr("Add a Website")
		}
		ui.Button("").Label(addLabel).Style(bar).OnClick(func() {
			if sites {
				a.draft.Set("")
				a.refused.Set(false)
				a.adding.Set(true)
			} else {
				denyApp()
			}
		}).Children(func() { symbol("plus", 13, s.Palette.TextMuted) })
		ui.Button("").Label(tr("Remove")).Style(bar).Disabled(!picked).OnClick(func() {
			uiSend("revoke", a.selected.Peek())
			a.selected.Set("")
		}).Children(func() { symbol("minus", 13, s.Palette.TextMuted) })
	})
}

// manageBar is under the list in the mode: select all, and delete what is checked.
func (a *approvalsUI) manageBar(list []uiApproval) {
	var keys []string
	for _, ap := range list {
		if a.checked.Peek()[ap.Key] {
			keys = append(keys, ap.Key)
		}
	}
	all := len(keys) > 0 && len(keys) == len(list)
	ui.Row().Style(s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill), s.Padding(6, 8, 8, 6))).Children(func() {
		label := tr("Select All")
		if all {
			label = tr("Deselect All")
		}
		ui.Button(label).OnClick(func() {
			next := map[string]bool{}
			if !all {
				for _, ap := range list {
					next[ap.Key] = true
				}
			}
			a.checked.Set(next)
		})
		ui.Spacer()
		del := tr("Delete")
		if len(keys) > 0 {
			del = tr("Delete (%lu)", fmt.Sprint(len(keys)))
		}
		ui.Button(del).Style(s.TextColor(s.Palette.Danger)).Disabled(len(keys) == 0).OnClick(func() {
			uiSend("revoke", strings.Join(keys, "\n"))
			a.checked.Set(map[string]bool{})
		})
	})
}

func (a *approvalsUI) toggleManage() {
	a.managing.Set(!a.managing.Peek())
	a.checked.Set(map[string]bool{})
	a.selected.Set("")
}

// siteEntry is the row a website is typed in: an address or a domain, or *.domain for a
// whole domain. What cannot be added is kept, in a red border, with a shake like a wrong
// password.
func (a *approvalsUI) siteEntry() {
	ui.Shortcut(0, ui.KeyEscape, a.cancelSite)
	ui.Row().Style(rowBox).Children(func() {
		rowSymbol("globe")
		field := ui.TextInput(a.draft).Placeholder(tr("Website or domain")).OnSubmit(a.confirmSite)
		field.Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Dynamic(func() s.Attr {
			at := s.X(a.shake.Get())
			if a.refused.Get() {
				return s.Of(at, s.BorderWidth(1.5), s.BorderColor(s.Palette.Danger))
			}
			return at
		}))
		ui.Current().Post(func() { field.Focus() })
		ui.Button(tr("Cancel")).OnClick(a.cancelSite)
		ui.Button(tr("Add")).OnClick(a.confirmSite)
	})
}

func (a *approvalsUI) cancelSite() {
	a.adding.Set(false)
	a.draft.Set("")
}

// confirmSite adds the website typed in; one already listed, itself or by its whole domain,
// is selected instead.
func (a *approvalsUI) confirmSite() {
	text := strings.TrimSpace(a.draft.Peek())
	if text == "" {
		return
	}
	handlersMu.Lock()
	f := siteInput
	handlersMu.Unlock()
	if f == nil {
		return
	}
	key, listed := f(text)
	if key == "" {
		a.refused.Set(true)
		a.shakeField()
		return
	}
	if !listed {
		uiSend("add_site", key)
	}
	a.adding.Set(false)
	a.draft.Set("")
	a.selected.Set(key)
}

func (a *approvalsUI) shakeField() {
	offsets := []float32{0, -7, 7, -5, 5, -2, 2, 0}
	const length = 0.32
	var t float64
	ui.OnFrame(func(f ui.Frame) bool {
		t += f.Delta.Seconds()
		u := min(t/length, 1) * float64(len(offsets)-1)
		i := min(int(u), len(offsets)-2)
		k := float32(u - float64(i))
		a.shake.Set(offsets[i] + (offsets[i+1]-offsets[i])*k)
		return t < length
	})
}

// confirmAllSites asks before every website is allowed; Cancel keeps things as they were.
func (a *approvalsUI) confirmAllSites() {
	parent := mainWin
	go func() {
		r, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent: parent, Type: mygo.MessageWarning,
			Message: tr("Allow All Websites?"),
			Detail:  tr("Agents can read and operate any website without asking, including accounts you are signed in to. Websites you denied stay denied."),
			Buttons: []string{tr("Allow All Websites"), tr("Cancel")}, DefaultButton: 1, CancelButton: 1, DestructiveButtons: []int{0},
		})
		if err == nil && r.Button == 0 {
			uiSend("all_sites", "on")
			return
		}
		mygo.RunOnMain(func() { a.allSites.Set(false) })
	}()
}

// denyApp asks for a program no agent may see or use.
func denyApp() {
	parent := mainWin
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: parent, Title: tr("Choose an app no agent may see or use."), ButtonLabel: tr("Deny"),
			DefaultPath: `C:\Program Files`, Filters: []mygo.FileFilter{{Name: tr("Programs"), Extensions: []string{"exe"}}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		info, _, _ := program(paths[0])
		uiSend("deny", Identity(info.BundleID, info.Path))
	}()
}
