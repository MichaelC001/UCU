package engine

import (
	"fmt"
	"math"
	"net/url"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"

	"ucu/internal/browser"
	"ucu/internal/platform"
)

// Finding the dialog a page has open among what its browser shows, and reading it (webdialog.go).

// browserWindows are the windows a browser had before an action; nil when that is not known.
type browserWindows struct{ ids map[uint32]bool }

func (w *browserWindows) had(id uint32) bool { return w == nil || w.ids[id] }

// opened is whether the browser shows a window it did not have then.
func (w *browserWindows) opened(pid int) bool {
	if w == nil {
		return false
	}
	wins, _ := platform.DialogWindows(pid)
	return slices.ContainsFunc(wins, func(now platform.Window) bool { return now.Onscreen && !w.had(now.ID) })
}

// stalled looks for what holds up a command in a page: a dialog, as a *dialogError. before are
// the windows there were when the command was sent.
func (e *Engine) stalled(session string, at browser.At, before *browserWindows) error {
	tab, err := e.Browser.For(e.ctx, nil, nil).Tab(at.TabID)
	if err != nil || !tab.Active {
		return nil
	}
	d, sure := e.findDialog(session, tab, before)
	// Another window's dialog holds up nothing here: this page answers.
	if d == nil || !sure && !e.heldUp(at) {
		return nil
	}
	elsewhere := tab.Origin != at.ExpectOrigin && !e.siteAllowed(session, tab.Origin)
	return &dialogError{tab: tab.ID, dialog: *d, elsewhere: elsewhere, session: session}
}

// How long a page that answers nothing is waited for: less when the browser shows a window
// that was not there before, probably a dialog that findDialog cannot tell. A page may keep
// its script busy for a while, and then only its own answer says what was done.
const (
	unknownWindowWait = 3 * time.Second
	busyPageWait      = 10 * time.Second
)

// unanswered gives up a command in a page that shows and has stopped answering anything, with
// no dialog found for it (stalled). A page that is on its way elsewhere is waited for.
func (e *Engine) unanswered(at browser.At, command string, waited time.Duration, before *browserWindows) error {
	if waited < unknownWindowWait || command == "navigate" {
		return nil
	}
	tab, err := e.Browser.For(e.ctx, nil, nil).Tab(at.TabID)
	if err != nil || !tab.Active {
		return nil
	}
	pid := e.Browser.PIDOf(at.TabID)
	opened := before.opened(pid)
	if main := browserWindow(pid, tab.Window); !opened && main.win.ID != 0 {
		inside, _ := dialogsInside(pid, main.win.ID)
		opened = len(inside) > 0
	}
	// Probe twice back-to-back: a single probe can time out during brief script GC or a
	// navigation transition, whereas two consecutive timeouts confirm the page is blocked.
	if !opened && (waited < busyPageWait || tab.Loading) || !e.heldUp(at) || !e.heldUp(at) {
		return nil
	}
	why := "Its script may be busy."
	if opened {
		why = "The browser shows a window or dialog that may be what the page waits for, and it cannot be told whether it is the page's: browser_show, then get_app_state, shows it."
	}
	return &browser.Error{Code: "timeout", Message: fmt.Sprintf("the page has not answered %s in %.0f s, nor anything else. %s", command, waited.Seconds(), why)}
}

// dialogStillOpen is the dialog that was found in this tab, while it is there. Commands sent
// now would pile up behind it and all run once it is answered.
func (e *Engine) dialogStillOpen(session string, tab browser.TabNow) *pageDialog {
	v, ok := webDialogs.Load(tab.ID)
	if !ok {
		return nil
	}
	if tab.Active {
		if d, _ := e.findDialog(session, tab, nil); d != nil {
			return d
		}
	}
	// The user answered it, or the page is gone.
	webDialogs.CompareAndDelete(tab.ID, v)
	return nil
}

// findDialog finds the dialog of the page a window of the browser shows: in a small window
// other than the browser's own. Its title names the page's host, and it lies on the window, or
// it was found in this tab before. The question before leaving names no host, and where the
// window cannot be told from another of the browser a dialog may be that one's: those are
// taken for this tab's only when they opened after the action that is waited for. sure is
// whether it can be no other tab's; one that was open before and may be another window's is
// left out, as nothing tells whose it is.
func (e *Engine) findDialog(session string, tab browser.TabNow, before *browserWindows) (d *pageDialog, sure bool) {
	pid := e.Browser.PIDOf(tab.ID)
	if pid == 0 {
		return nil, false
	}
	main := browserWindow(pid, tab.Window)
	wins, err := platform.DialogWindows(pid)
	if err != nil {
		return nil, false
	}
	known := uint32(0)
	if v, ok := webDialogs.Load(tab.ID); ok {
		known = v.(*heldDialog).dialog.window.ID
	}
	hosts := []string{tab.Origin}
	for _, site := range tab.Frames {
		if e.siteAllowed(session, site) {
			hosts = append(hosts, site)
		}
	}
	hosts = hostsShown(hosts)
	var found []pageDialog
	for _, w := range wins {
		if w.Owner == 0 && (main.win.ID == w.ID || main.win.ID == 0 && w.Onscreen) {
			inside, _ := dialogsInside(pid, w.ID)
			for _, in := range inside {
				if namesHost(in.title, hosts) {
					if d := readDialog(in.nodes, platform.Window{ID: w.ID, Title: in.title}, true); d != nil {
						d.key = in.key
						found = append(found, *d)
					}
				}
			}
		}
	}
	if len(found) == 1 {
		return &found[0], main.win.ID != 0
	}
	for _, w := range wins {
		if !dialogOf(w, main.win, hosts, known, before) {
			continue
		}
		named := namesHost(w.Title, hosts)
		alone := w.Owner != 0 && w.Owner == main.win.ID || !slices.ContainsFunc(wins, func(o platform.Window) bool {
			return o.ID != w.ID && o.ID != main.win.ID && o.Onscreen && o.W >= 400 && o.H >= 300 && o.H > w.H && over(o, w)
		})
		if w.ID != known && !alone && (before == nil || before.had(w.ID)) {
			continue
		}
		snap, err := platform.AXSnapshot(pid, w.ID, 80, 0, 0)
		if err != nil {
			continue
		}
		if d := readDialog(snap.Nodes, w, named); d != nil {
			return d, w.ID == known || named && alone
		}
	}
	return nil, false
}

// insideDialog is a window listed among the elements of a browser's window.
type insideDialog struct {
	title, key string
	nodes      []platform.Node
}

// dialogsInside are those a browser's window has, where browsers show dialogs so. Edge lists
// them after the whole page (159, 2026-12-14).
func dialogsInside(pid int, wid uint32) ([]insideDialog, error) {
	if !platform.DialogsInside {
		return nil, nil
	}
	snap, err := platform.AXSnapshot(pid, wid, 10*maxNodes, 0, 0)
	if err != nil {
		return nil, err
	}
	return insideDialogs(snap.Nodes, wid), nil
}

func insideDialogs(nodes []platform.Node, wid uint32) (found []insideDialog) {
	for i, n := range nodes {
		if n.Role != "AXWindow" || n.Web || n.Key == "" || n.Window != wid {
			continue
		}
		end := i + 1
		for end < len(nodes) && nodes[end].Depth > n.Depth {
			end++
		}
		found = append(found, insideDialog{n.Label, n.Key, nodes[i+1 : end]})
	}
	return found
}

// dialogOf is whether a window may be a dialog of the page in main, whose ID is 0 when that
// window cannot be told (findDialog).
func dialogOf(w, main platform.Window, hosts []string, known uint32, before *browserWindows) bool {
	scale := platform.BrowserScale(w.ID)
	if w.ID == main.ID || w.Popup || w.W < 150*scale || w.H < 60*scale || w.W > 1000*scale || w.H > 900*scale ||
		w.Owner != 0 && main.ID != 0 && w.Owner != main.ID {
		return false
	}
	if w.ID == known {
		return true
	}
	fresh := !before.had(w.ID)
	if !namesHost(w.Title, hosts) {
		return fresh && w.Onscreen
	}
	if main.ID == 0 {
		return fresh
	}
	return !(main.Onscreen && w.Onscreen) || over(main, w)
}

// namesHost is whether a dialog's title names one of the hosts, not one that only ends or begins
// like it.
func namesHost(title string, hosts []string) bool {
	part := func(r rune) bool {
		return r == '.' || r == '-' || r == ':' || unicode.IsLetter(r) && r < 0x2E80 || unicode.IsDigit(r)
	}
	for _, host := range hosts {
		for at := 0; ; {
			i := strings.Index(title[at:], host)
			if i < 0 {
				break
			}
			i += at
			last, _ := utf8.DecodeLastRuneInString(title[:i])
			next, _ := utf8.DecodeRuneInString(title[i+len(host):])
			if !part(last) && (!part(next) || next == ':' && !hasPort(title[i+len(host):])) {
				return true
			}
			at = i + len(host)
		}
	}
	return false
}

// hasPort is whether what follows a host is a port of its own.
func hasPort(rest string) bool { return len(rest) > 1 && rest[1] >= '0' && rest[1] <= '9' }

// over is whether the middle of a dialog lies on the window.
func over(w, dialog platform.Window) bool {
	x := dialog.X + dialog.W/2
	return x > w.X && x < w.X+w.W && dialog.Y+dialog.H > w.Y && dialog.Y < w.Y+w.H
}

// hostsShown are the hosts (with their ports) of sites, as Chrome writes them in a dialog's
// title.
func hostsShown(origins []string) []string {
	var hosts []string
	for _, origin := range origins {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" {
			continue
		}
		hosts = append(hosts, u.Host)
		if shown, err := idna.ToUnicode(u.Host); err == nil && shown != u.Host {
			hosts = append(hosts, shown)
		}
	}
	return hosts
}

// readDialog reads a window as a page's dialog: some text, one or two buttons in a row and
// perhaps one field. named is whether its title names the page's host, as that of an alert, a
// confirm and a prompt does; without it only the question before leaving is recognized, which
// has two buttons and no field, and a title only if that is its first line or it is a window
// the browser's owns, and has no host in it, as another site's would.
func readDialog(nodes []platform.Node, w platform.Window, named bool) *pageDialog {
	d := &pageDialog{window: w}
	var texts []string
	titled := false // the window's title is one of its texts
	var buttons []platform.Node
	for _, n := range nodes {
		switch {
		case n.Web || n.Role == "AXWebArea":
			return nil
		case n.TextInput:
			if d.field != nil {
				return nil
			}
			field := n
			d.field, d.value = &field, asShown(n.Value)
		case n.Role == "AXButton":
			buttons = append(buttons, n)
		case n.Role == "AXStaticText":
			text := asShown(n.Value)
			if text == "" {
				text = strings.TrimSpace(n.Label)
			}
			titled = titled || text == w.Title
			if text != "" && text != w.Title && !slices.Contains(texts, text) {
				texts = append(texts, text)
			}
		}
	}
	if len(buttons) == 0 {
		return nil
	}
	// The answers stand in the lowest row; a title bar has a button of its own.
	lowest := slices.MaxFunc(buttons, func(a, b platform.Node) int { return int(a.Y - b.Y) })
	buttons = slices.DeleteFunc(buttons, func(n platform.Node) bool { return math.Abs(n.Y-lowest.Y) > 8 })
	sort.Slice(buttons, func(i, j int) bool { return buttons[i].X < buttons[j].X })
	d.text = strings.Join(texts, "\n")
	if d.text == "" && d.field != nil { // on Windows a prompt's text is only its field's name
		d.text = strings.TrimSpace(d.field.Label)
	}
	switch {
	case len(buttons) > 2 || !named && (len(buttons) != 2 || d.field != nil || d.text == "" || w.Title != "" && !titled && w.Owner == 0 || hostLike.MatchString(w.Title)):
		return nil
	case !named:
		d.kind = "leave"
	case d.field != nil:
		d.kind = "prompt"
	case len(buttons) == 2:
		d.kind = "confirm"
	default:
		d.kind = "alert"
	}
	for _, b := range buttons {
		d.buttons = append(d.buttons, b.Label)
	}
	// macOS has the button that goes on at the right, Windows at the left.
	d.dismiss, d.accept = buttons[0], buttons[len(buttons)-1]
	if runtime.GOOS == "windows" {
		d.dismiss, d.accept = d.accept, d.dismiss
	}
	return d
}

// hostLike is a host in a dialog's title, "shop.example", "localhost:80" or an address.
var hostLike = regexp.MustCompile(`(?i)[\p{L}\d-]+\.[\p{L}\d-]+|localhost`)
