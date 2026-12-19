package platform

// The Windows interface, written with MyGo after the macOS one: the tray icon and its
// panel (popover.m), the banners of agents' requests (panel.m, ui_banner_windows.go) and
// the UCU window (window.m, ui_window_windows.go). Views run on the main thread, in
// MyGo's loop; the state comes from StatusUpdate on any goroutine.

import (
	"encoding/json"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ucu/internal/l10n"
)

// uiState is control's status, by its JSON names.
type uiState struct {
	Paused            bool
	Shortcut          string
	Shortcuts         [][2]string
	Confirm           bool
	Approvals         []uiApproval
	AllSites          bool `json:"all_sites"`
	Activity          []uiActivity
	Rules             []uiRule
	Integrations      []uiIntegration
	Version           string
	Update            string
	UpdateState       string
	UpdateError       string
	ExtensionOutdated bool
	Extension         ExtensionView
}

type uiActivity struct {
	Client, Name, Icon, Verb string
	At                       int64
}

type uiApproval struct {
	Label, Key string
	Allow      bool
	Domain     string
}

type uiRule struct{ Label, Key string }

type uiIntegration struct {
	ID, Name                                                  string
	Connected, Disabled, Available, Connecting, ConnectFailed bool
	Places                                                    []struct{ Name, State string } // on a computer with WSL
}

// where says in a line where an agent is connected, or where it still is not.
func (in uiIntegration) where() string {
	names := map[string][]string{}
	for _, p := range in.Places {
		names[p.State] = append(names[p.State], p.Name)
	}
	list := func(of []string) string { return strings.Join(of, l10n.T(", ")) }
	if in.Connected {
		return list(names["connected"])
	}
	var parts []string
	if in.ConnectFailed {
		parts = append(parts, l10n.T("Connection failed"))
	}
	if n := names["disabled"]; n != nil {
		parts = append(parts, l10n.F("%s disabled", list(n)))
	} else if in.Disabled {
		parts = append(parts, l10n.T("Enable UCU in its settings"))
	}
	if n := names["missing"]; n != nil {
		parts = append(parts, l10n.F("%s not connected", list(n)))
	}
	if n := names["unseen"]; n != nil {
		parts = append(parts, l10n.F("%s not checked", list(n)))
	}
	return list(parts)
}

// workingSeconds: agents seen this recently count as working.
const workingSeconds = 120

// working lists the agents at work now; none while paused.
func (st uiState) working() []uiActivity {
	if st.Paused {
		return nil
	}
	now := time.Now().Unix()
	var out []uiActivity
	for _, a := range st.Activity {
		if now-a.At < workingSeconds {
			out = append(out, a)
		}
	}
	return out
}

// statusLine says in a line what agents do, for the tray icon's tooltip.
func (st uiState) statusLine() string {
	if st.Paused {
		return tr("All agents are paused")
	}
	switch w := st.working(); len(w) {
	case 0:
		return tr("No agents are working")
	case 1:
		return tr("%@ is working in the background", w[0].Client)
	case 2:
		return tr("Two agents are working in the background")
	default:
		return tr("%lu agents are working in the background", strconv.Itoa(len(w)))
	}
}

// tr translates a text of the macOS interface, whose arguments are %@, %d, %lld or %lu.
func tr(format string, args ...string) string {
	out := l10n.T(format)
	for _, a := range args {
		i, n := -1, 0
		for _, verb := range []string{"%@", "%lld", "%lu", "%d"} {
			if j := strings.Index(out, verb); j >= 0 && (i < 0 || j < i) {
				i, n = j, len(verb)
			}
		}
		if i < 0 {
			break
		}
		out = out[:i] + a + out[i+n:]
	}
	return out
}

var gui struct {
	mu     sync.Mutex
	latest uiState
	ready  bool
	window bool // ShowMainWindow before the interface was ready

	// The main thread's.
	state       *ui.Signal[uiState]
	tray        *mygo.Tray
	trayIcon    string // what the icon shows: "", "paused", with "+update"
	panel       *mygo.Window
	panelClosed time.Time
}

// InitApp sets up MyGo; the interface starts as RunApp runs its loop. MyGo's crash log goes
// in UCU's folder, dir, not in a folder of its own under the app's name.
func InitApp(dir string) {
	mygo.App.SetName("UCU")
	mygo.App.SetPath(mygo.PathLogs, dir)
	mygo.App.OnWindowAllClosed(func() {}) // the tray icon stays
	mygo.App.WhenReady(uiReady)
	go startApps()              // apps are named as it lists them; reading it takes a moment
	overlayDo(watchTaskButtons) // from the start: what is lit then is not UCU's doing
}

// RunApp runs MyGo's loop on the main thread until StopApp, then exits the process, as the
// macOS side does. Without a desktop to show windows on, the daemon runs on without them.
func RunApp() {
	if err := mygo.App.Run(); err != nil {
		log.Printf("no interface: %v", err)
		select {}
	}
	os.Exit(0)
}

// StopApp ends the main loop.
func StopApp() {
	if !mygo.App.IsReady() {
		os.Exit(0)
	}
	mygo.App.Quit()
}

func uiReady() {
	gui.state = ui.NewSignalFunc(uiState{}, nil)
	gui.mu.Lock()
	gui.ready = true
	open := gui.window
	gui.mu.Unlock()
	// A daemon of its own (tests) stays out of the user's tray.
	if os.Getenv("UCU_HOME") == "" {
		tray, err := mygo.NewTray(mygo.TrayOptions{ID: "ucu", Icon: trayIconPNG(false, false), IconIsTemplate: true, ToolTip: "UCU"})
		if err != nil {
			log.Printf("tray icon: %v", err)
		} else {
			// Windows names the icon by its first tooltip and reads it out with the current
			// one after it ("UCU · No agents… UCU · Command Line is working…": 2026-12-12),
			// so it is added now, as "UCU", and later tooltips say only what agents do.
			tray.Bounds()
			gui.tray = tray
			tray.OnClick(togglePanel)
			tray.OnRightClick(togglePanel)
			mygo.App.OnWillQuit(func(*mygo.QuitEvent) { tray.Destroy() })
		}
	}
	uiRefresh()
	if open {
		showWindow()
	}
}

// StatusUpdate refreshes the tray icon, its panel and the window from the state.
func StatusUpdate(state any) {
	b, err := json.Marshal(state)
	if err != nil {
		return
	}
	var st uiState
	if json.Unmarshal(b, &st) != nil {
		return
	}
	gui.mu.Lock()
	gui.latest = st
	ready := gui.ready
	gui.mu.Unlock()
	if ready {
		go mygo.RunOnMain(uiRefresh) // pushes do not wait for the interface
	}
}

// uiRefresh shows the latest state. Main thread.
func uiRefresh() {
	gui.mu.Lock()
	st := gui.latest
	gui.mu.Unlock()
	gui.state.Set(st)
	if gui.tray == nil {
		return
	}
	look := ""
	if st.Paused {
		look = "paused"
	}
	if st.Update != "" || st.ExtensionOutdated {
		look += "+update"
	}
	if look != gui.trayIcon {
		gui.trayIcon = look
		if err := gui.tray.SetIcon(trayIconPNG(st.Paused, st.Update != "" || st.ExtensionOutdated), true); err != nil {
			log.Printf("tray icon: %v", err)
		}
	}
	tip := st.statusLine()
	if st.Update != "" {
		tip += " · " + tr("Update Available")
	}
	gui.tray.SetToolTip(tip)
}

// uiSend hands a choice to the daemon, off the main thread, as ucuStatusAction does.
func uiSend(action, arg string) {
	handlersMu.Lock()
	f := statusAction
	handlersMu.Unlock()
	if f != nil {
		uiEvents <- func() { f(action, arg) }
	}
}

// togglePanel opens the tray icon's panel, or closes it. A click on the icon closes an open
// panel as a click outside it, before the icon hears it: that click does not open it again.
func togglePanel() {
	if gui.panel != nil {
		gui.panel.Close()
		return
	}
	if time.Since(gui.panelClosed) < 300*time.Millisecond {
		return
	}
	gui.panel = mygo.NewFlyout(mygo.FlyoutOptions{
		Tray:       gui.tray,
		Placement:  mygo.PlacementBottom,
		Gap:        6,
		Width:      popMinWidth,
		Height:     120,
		FitContent: true,
		MinWidth:   popMinWidth,
		MaxWidth:   popMaxWidth,
		Focusable:  true,
		Shadow:     true,
		Vibrancy:   mygo.VibrancyAcrylic,
		Content:    ui.View(panelView),
	})
	gui.panel.OnClosed(func() {
		gui.panel = nil
		gui.panelClosed = time.Now()
	})
}

func closePanel() {
	if gui.panel != nil {
		gui.panel.Close()
	}
}

// The panel, as popover.m lays it out: rows as in the system's own menus, groups told apart
// by space alone.
const (
	popMinWidth = 220
	popMaxWidth = 300
	popPad      = 5
	popGap      = 5
)

var (
	popBox      = s.Of(s.Width(s.Fill), s.Padding(popPad))
	popTitle    = s.Of(s.FontSize(13), s.FontWeight(s.Semibold))
	popText     = s.Of(s.FontSize(13), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
	popNote     = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
	popSection  = s.Of(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted))
	popWho      = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Opacity(0.75), s.NoShrink(true))
	popItem     = s.Of(popLine(24), s.Justify(s.Start), s.Radius(7), s.Hover(s.Background(s.Palette.Accent)))
	popItemText = s.Of(popText, s.GroupHover(s.TextColor(s.Palette.AccentText)))
	popGapAfter = s.MarginBottom(popGap)
)

func popLine(height float32) s.Attr {
	return s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.PaddingX(9), s.Height(height), s.Width(s.Fill))
}

func panelView() {
	ui.Current().Root().Style(s.Background(s.Transparent))
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() { closePanel(); showWindow() })
	ui.Shortcut(ui.Cmd, ui.KeyQ, func() { closePanel(); uiSend("quit", "") })
	on := ui.NewSignal(!gui.state.Peek().Paused)
	ui.Watch(func() bool { return !gui.state.Get().Paused }, func(v, _ bool) { on.Set(v) })
	ui.Watch(on.Get, func(v, _ bool) {
		if v == gui.state.Peek().Paused { // the user's flip, not the state's
			if v {
				uiSend("resume", "")
			} else {
				uiSend("pause", "")
			}
		}
	})
	ui.Column().Style(popBox).Children(func() {
		ui.Row().Style(popLine(30)).Children(func() {
			ui.Text("UCU").Style(popTitle)
			ui.Spacer()
			ui.Switch(on, "").Label(tr("Agents Can Work"))
		})
		ui.Dynamic(func() {
			st := gui.state.Get()
			if st.Paused {
				ui.Row().Style(popLine(22)).Children(func() {
					ui.Text(tr("Paused. Agents wait until you turn this on.")).Style(popNote)
				})
			}
			ui.Box().Style(popGapAfter)
			if working := st.working(); len(working) > 0 {
				ui.Row().Style(popLine(20)).Children(func() { ui.Text(tr("Working Now")).Style(popSection) })
				for _, a := range working[:min(4, len(working))] {
					ui.Row().Style(popLine(24)).Children(func() {
						thingIcon(a.Icon, 18)
						ui.Text(a.Name).Style(popText)
						ui.Spacer()
						ui.Text(a.Client).Style(popWho)
					})
				}
				ui.Box().Style(popGapAfter)
			}
			if st.ExtensionOutdated {
				ui.Text(l10n.T("Browser Extensions")).Style(popText)
				ui.Text(tr("Enable Developer mode")).Style(popText)
				ui.Text(tr("Switch UCU on and reload it")).Style(popText)
				ui.Box().Style(popGapAfter)
			}
			if st.Update != "" {
				errText := updateErrorText(st.UpdateError)
				rowStyle := popLine(30)
				if errText == "" {
					rowStyle = s.Of(rowStyle, popGapAfter)
				}
				ui.Row().Style(rowStyle).Children(func() {
					ui.Text(tr("Version %@ Available", st.Update)).Style(popText)
					ui.Spacer()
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
						ui.Button(tr("Update Now")).OnClick(func() { uiSend("update_now", ver) })
					}
				})
				if errText != "" {
					ui.Row().Style(s.Of(popLine(22), popGapAfter)).Children(func() {
						ui.Text(errText).Style(popNote)
					})
				}
			}
		})
		popItemRow(tr("Open UCU…"), func() { closePanel(); showWindow() })
		popItemRow(tr("Quit"), func() { closePanel(); uiSend("quit", "") })
	})
}

// popItemRow is a row that acts, highlighting under the pointer as a menu item does.
func popItemRow(title string, action func()) {
	ui.ButtonBase().Group().Label(title).Style(popItem).OnClick(action).Children(func() {
		ui.Text(title).Style(popItemText)
	})
}

func updateErrorText(kind string) string {
	switch kind {
	case "download":
		return tr("Download failed")
	case "verify":
		return tr("Update verification failed")
	case "install_start":
		return tr("Could not start installer")
	case "install_failed":
		return tr("Update did not complete")
	default:
		return ""
	}
}
