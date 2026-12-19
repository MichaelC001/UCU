package platform

// The UCU window (window.m, form.m): a single page in the style of a grouped settings form.
// At the top the app and whether agents may act; then what agents are doing, controls, the
// apps and websites agents may always or never operate (ui_approvals_windows.go), password
// rules and connecting agents. Windows asks for no permissions, so the page has none.
// Each part redraws only when what it shows changed: an agent at work pushes the state
// every few seconds, and redrawing would close an open menu.

import (
	"encoding/json"
	"fmt"
	"log"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/sys/windows"

	"ucu/internal/fileutil"
	"ucu/internal/l10n"
)

const (
	winWidth     = 580
	winPad       = 20
	rowPad       = 12
	groupRadius  = 10
	rowIconSide  = 22
	sectionInset = 10 // titles and notes sit a little in from the group's edge
)

var (
	winContent   = s.Of(s.Width(s.Fill), s.Padding(8, winPad, 24, winPad), s.Gap(22))
	sectionBox   = s.Of(s.Width(s.Fill), s.Gap(7))
	sectionTitle = s.Of(s.FontSize(13), s.FontWeight(s.Bold), s.MarginLeft(sectionInset))
	sectionNote  = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.MarginLeft(sectionInset), s.MarginRight(sectionInset))
	groupBox     = s.Of(s.Width(s.Fill), s.Padding(2, rowPad-8), s.Radius(groupRadius), s.BorderWidth(1),
		s.Background(s.LightDark(s.RGBA(255, 255, 255, 0.5), s.RGBA(255, 255, 255, 0.06))),
		s.BorderColor(s.LightDark(s.RGBA(0, 0, 0, 0.05), s.RGBA(255, 255, 255, 0.07))))
	groupLine = s.Of(s.MarginX(8))
	rowBox    = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10), s.Padding(8), s.MinHeight(42), s.Width(s.Fill), s.Radius(6))
	rowPicked = s.Background(s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(255, 255, 255, 0.1)))
	rowText   = s.Of(s.Gap(1), s.Grow(1), s.Shrink(1), s.MinWidth(0))
	rowTitle  = s.Of(s.FontSize(13))
	rowDetail = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	muted13   = s.Of(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
	capsule   = s.Of(s.Radius(999), s.PaddingX(16), s.Height(30))
)

// ShowMainWindow opens the UCU window. Windows has no permissions to ask for, so
// autoRequest asks for nothing.
func ShowMainWindow(autoRequest bool) {
	gui.mu.Lock()
	ready := gui.ready
	if !ready {
		gui.window = true
	}
	gui.mu.Unlock()
	if ready {
		mygo.RunOnMain(showWindow)
	}
}

var mainWin *mygo.Window // main thread only

// showWindow opens the window in front: it is opened only when the user asks, but a
// daemon in the background may not take the front by itself (ucu open left it flashing
// in the taskbar: 2026-12-12).
func showWindow() {
	if mainWin != nil {
		mainWin.Show()
		mainWin.Focus()
		go forceForeground(hwnd(mainWin.NativeHandle()))
		return
	}
	area := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint()).WorkArea
	mainWin = mygo.NewWindow(mygo.WindowOptions{
		Title: "UCU", Width: winWidth, Height: min(760, area.Height-80),
		MinWidth: winWidth, MaxWidth: winWidth, MinHeight: 420,
		DisableMaximize: true, DisableFullScreen: true, Vibrancy: mygo.VibrancyMica,
		Content: ui.View(windowView),
	})
	_ = mainWin.SetIcon(ucuIconPNG) // the title bar's; the program file has none yet
	mainWin.OnClosed(func() { mainWin = nil })
	uiSend("agents_shown", "")
	go forceForeground(hwnd(mainWin.NativeHandle()))
}

func windowView() {
	c := ui.Current()
	c.Root().Style(s.Background(s.Transparent))
	ui.Shortcut(ui.Cmd, ui.KeyW, func() { mainWin.Close() })
	// The age of an activity ("Now", "1 min") and who counts as working change with time.
	clock := ui.NewSignal(time.Now().Unix())
	stop := make(chan struct{})
	ui.OnCleanup(func() { close(stop) })
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				c.Post(func() { clock.Set(time.Now().Unix()) })
			}
		}
	}()
	ap := newApprovalsUI()
	ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		ui.Column().Style(winContent).Children(func() {
			redrawOn(func() any { clock.Get(); st := gui.state.Get(); return []any{st.Paused, st.statusLine()} }, header)
			redrawOn(func() any { clock.Get(); st := gui.state.Get(); return []any{drawnWorking(st), st.Shortcut} }, workingSection)
			controlsSection()
			ap.section()
			redrawOn(func() any { return gui.state.Get().Rules }, rulesSection)
			redrawOn(func() any { return gui.state.Get().Integrations }, integrationsSection)
			redrawOn(func() any { st := gui.state.Get(); return []any{st.Version, st.Update, st.UpdateState, st.UpdateError} }, footer)
		})
	})
}

// redrawOn makes a part again when what key reads of the state, as JSON, changed.
func redrawOn(key func() any, part func(st uiState)) {
	ui.DynamicOn(func() string {
		b, _ := json.Marshal(key())
		return string(b)
	}, func(string) { part(gui.state.Peek()) })
}

func header(st uiState) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(4), s.MarginBottom(4))).Children(func() {
		if icon := ucuIcon(); icon != nil {
			ui.Image(icon).Style(s.Width(76), s.Height(76), s.MarginBottom(6))
		}
		ui.Text("UCU").Style(s.FontSize(20), s.FontWeight(s.Semibold))
		ui.Text(st.statusLine()).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.MarginBottom(10))
		label, action := tr("Pause All Agents"), "pause"
		if st.Paused {
			label, action = tr("Resume"), "resume"
		}
		ui.Button(label).Style(capsule).OnClick(func() { uiSend(action, "") })
	})
}

// drawnWorking is the working list as the page shows it, ages in words.
func drawnWorking(st uiState) [][4]string {
	var out [][4]string
	for _, a := range st.working() {
		out = append(out, [4]string{a.Name, a.Client, a.Verb, ago(a.At)})
	}
	return out
}

func ago(at int64) string {
	sec := time.Now().Unix() - at
	if sec < 60 {
		return tr("Now")
	}
	return tr("%lld min", fmt.Sprint(sec/60))
}

func workingSection(st uiState) {
	working := st.working()
	if len(working) == 0 {
		return
	}
	note := "" // not the Mac's "Run ucu log": the installer puts nothing in the PATH, and the log has its button below
	for _, o := range st.Shortcuts {
		if o[0] == st.Shortcut && o[0] != "off" {
			note = l10n.F("Pause anytime with %s.", o[1])
		}
	}
	section(tr("Working Now"), note, func() {
		group(len(working), func(i int) {
			a := working[i]
			formRow(func() { thingIcon(a.Icon, rowIconSide) }, a.Name, tr("%@ is %@", a.Client, a.Verb), func() {
				ui.Text(ago(a.At)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Opacity(0.75))
			})
		})
	})
}

// controlsSection's controls follow the state, and a change the user makes goes to the
// daemon; they are made once, so an open menu stays open as agents work.
func controlsSection() {
	st := gui.state.Peek()
	titleOf := func(value string) string {
		for _, o := range gui.state.Peek().Shortcuts {
			if o[0] == value {
				return o[1]
			}
		}
		return value
	}
	shortcut := ui.NewSignal(titleOf(st.Shortcut))
	ui.Watch(func() string { return titleOf(gui.state.Get().Shortcut) }, func(v, _ string) { shortcut.Set(v) })
	ui.Watch(shortcut.Get, func(v, _ string) {
		for _, o := range gui.state.Peek().Shortcuts {
			if o[1] == v && o[0] != gui.state.Peek().Shortcut {
				uiSend("shortcut", o[0])
			}
		}
	})
	confirm := ui.NewSignal(st.Confirm)
	ui.Watch(func() bool { return gui.state.Get().Confirm }, func(v, _ bool) { confirm.Set(v) })
	ui.Watch(confirm.Get, func(v, _ bool) {
		if v != gui.state.Peek().Confirm {
			uiSend("confirm", map[bool]string{true: "on", false: "off"}[v])
		}
	})
	titles := func() []string {
		var out []string
		for _, o := range gui.state.Get().Shortcuts {
			out = append(out, o[1])
		}
		return out
	}
	section(tr("Controls"), "", func() {
		group(4, func(i int) {
			switch i {
			case 0:
				formRow(func() { rowSymbol("pause.circle") }, tr("Pause Shortcut"), "", func() {
					ui.Select(shortcut, titles).Label(tr("Pause Shortcut"))
				})
			case 1:
				formRow(func() { rowSymbol("hand.raised") }, tr("Confirm Risky Actions"),
					tr("A 2-second countdown before deleting, sending or buying; payment pages need your approval"), func() {
						ui.Switch(confirm, "").Label(tr("Confirm Risky Actions"))
					})
			case 2:
				formRow(func() { rowSymbol("list.bullet") }, tr("Activity Log"), tr("Every step agents take, live in Terminal"), func() {
					ui.Button(tr("Show…")).OnClick(openLog)
				})
			case 3:
				redrawOn(func() any { return gui.state.Get().Extension }, extensionRow)
			}
		})
	})
}

// openLog follows the action log in a console window of its own. os/exec gives a child the
// null device where nothing else is set, and the window stayed empty (2026-12-12): started
// directly, the child writes to its new console.
func openLog() {
	exe, err := fileutil.Executable()
	if err != nil {
		return
	}
	cmd := utf16Ptr(windows.ComposeCommandLine([]string{fileutil.CommandLine(exe), "log", "-f"}))
	si := windows.StartupInfo{Title: utf16Ptr("UCU · " + tr("Activity Log"))}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(nil, cmd, nil, nil, false, windows.CREATE_NEW_CONSOLE, nil, nil, &si, &pi); err != nil {
		log.Printf("activity log: %v", err)
		return
	}
	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process)
}

// rulesSection lists the password dialogs filled in without asking, once there are any.
func rulesSection(st uiState) {
	if len(st.Rules) == 0 {
		return
	}
	section(tr("Passwords Filled In"), "", func() {
		group(len(st.Rules), func(i int) {
			r := st.Rules[i]
			formRow(func() { rowSymbol("key") }, r.Label, tr("Filled in when a system password dialog appears"), func() {
				ui.Button(tr("Remove")).OnClick(func() { uiSend("rule_remove", r.Key) })
			})
		})
	})
}

func integrationsSection(st uiState) {
	if len(st.Integrations) == 0 {
		return
	}
	section(tr("Agents"), "", func() {
		group(len(st.Integrations), func(i int) {
			in := st.Integrations[i]
			mark := agentMarks()[in.ID]
			if mark == nil {
				mark = agentMarks()[""]
			}
			formRow(func() {
				ui.Box().Style(s.Width(rowIconSide), s.Height(rowIconSide), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					ui.Icon(mark).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.TextMuted))
				})
			}, in.Name, in.where(), func() {
				switch {
				case in.Connecting:
					ui.Button("").Disabled(true).Children(func() {
						ui.Spinner().Style(s.Width(13), s.Height(13))
						ui.Text(l10n.T("Connecting"))
					})
				case in.Connected:
					stateMark(tr("Connected"))
				case in.Disabled:
					ui.Text(tr("Disabled")).Style(muted13)
				case in.Available:
					ui.Button(tr("Connect")).OnClick(func() { uiSend("connect", in.ID) })
				default:
					ui.Text(tr("Not Installed")).Style(muted13, s.Opacity(0.75))
				}
			})
		})
		// The installer puts nothing in the PATH, so the note gives the whole command.
		if exe, err := fileutil.Executable(); err == nil {
			ui.Text(l10n.F("Other apps that support MCP connect by running this command:\n%s mcp", fileutil.CommandLine(exe))).
				Selectable().Style(sectionNote)
		}
	})
}

func extensionRow(st uiState) {
	extension := st.Extension
	if extension.State == "" {
		extension.State = tr("Checking Extension…")
	}
	formRow(func() { rowSymbol("puzzlepiece.extension") }, tr("Browser Extension"), extension.State, func() {
		if extension.Button != "" {
			label := extension.Button
			ui.Button(label).Label(label).OnClick(func() { uiSend("extension_setup", extension.Action) })
		}
	})
}

func footer(st uiState) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(4))).Children(func() {
		ui.Row().Style(s.Of(s.Direction(s.Horizontal), s.Gap(8), s.Align(s.Center), s.Justify(s.Center), s.Width(s.Fill))).Children(func() {
			ui.Text(tr("Version %@", st.Version)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Opacity(0.75))
			if st.Update != "" {
				switch st.UpdateState {
				case "downloading":
					ui.Button("").Disabled(true).Children(func() {
						ui.Spinner().Style(s.Width(13), s.Height(13))
						ui.Text(tr("Downloading…"))
					})
				case "installing":
					ui.Button("").Disabled(true).Children(func() {
						ui.Spinner().Style(s.Width(13), s.Height(13))
						ui.Text(tr("Updating…"))
					})
				default:
					ver := st.Update
					ui.Button(tr("Update to %@", st.Update)).OnClick(func() { uiSend("update_now", ver) })
				}
			}
		})
		if errText := updateErrorText(st.UpdateError); st.Update != "" && errText != "" {
			ui.Text(errText).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
	})
}

// section is a titled part of the page: its groups, then a note.
func section(title, note string, groups func()) {
	sectionWith(func() { ui.Text(title).Style(sectionTitle) }, note, groups)
}

func sectionWith(head func(), note string, groups func()) {
	ui.Column().Style(sectionBox).Children(func() {
		head()
		groups()
		if note != "" {
			ui.Text(note).Style(sectionNote)
		}
	})
}

// group is a rounded box of n rows with lines between them.
func group(n int, row func(i int)) {
	ui.Column().Style(groupBox).Children(func() {
		for i := range n {
			if i > 0 {
				ui.Divider().Style(groupLine)
			}
			row(i)
		}
	})
}

// formRow is a row of a group: an icon, a title with a line under it, and a control.
func formRow(leading func(), title, detail string, trailing func()) ui.Element {
	return ui.Row().Style(rowBox).Children(func() {
		if leading != nil {
			leading()
		}
		ui.Column().Style(rowText).Children(func() {
			ui.Text(title).Style(rowTitle)
			if detail != "" {
				ui.Text(detail).Style(rowDetail)
			}
		})
		if trailing != nil {
			trailing()
		}
	})
}

func rowSymbol(name string) {
	symbol(name, rowIconSide, s.Palette.TextMuted).Style(s.Width(rowIconSide), s.Height(rowIconSide), s.NoShrink(true))
}

// stateMark is a check and a word: "Connected".
func stateMark(text string) {
	ui.Row().Style(s.Of(s.Direction(s.Horizontal), s.Gap(4), s.Align(s.Center), s.NoShrink(true))).Children(func() {
		symbol("checkmark", 13, s.Palette.TextMuted)
		ui.Text(text).Style(muted13)
	})
}
