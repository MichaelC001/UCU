package engine

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"ucu/internal/platform"
)

type urlArgs struct {
	appArgs
	URL    string `json:"url"`
	NewTab bool   `json:"new_tab"`
}

// openURL opens a page. In a running browser the front tab is navigated by writing its
// address bar through accessibility, entirely in the background. A new tab (the browser's
// own button) and launching a browser make the browser activate itself, so those wait
// for the user to pause and then put the user's app back in front.
func (e *Engine) openURL(session string, a urlArgs) Result {
	a.URL = withScheme(a.URL)
	if a.App != "" {
		if t, err := resolveTarget(a.App, a.Window); err == nil {
			if a.NewTab {
				if err := e.inUserPause(func() error { return newTab(t) }); err != nil {
					return errorResult("%v", err)
				}
			}
			return e.navigateCurrent(session, a, t)
		}
	}
	var pid int
	err := e.inUserPause(func() error {
		var err error
		pid, err = platform.OpenURL(a.URL, a.App)
		time.Sleep(800 * time.Millisecond)
		return err
	})
	if err != nil {
		return errorResult("%v", err)
	}
	t, err := resolveTarget(strconv.Itoa(pid), "")
	if err != nil {
		return Result{Text: fmt.Sprintf("Opened %s (pid %d).", a.URL, pid)}
	}
	return e.state(t, fmt.Sprintf("Opened %s in %s; your app was put back in front.", a.URL, t.app.Name), a.optsFor(session, true))
}

// inUserPause runs a step that may make another app activate itself: it waits for the
// user to pause, and afterwards gives the keyboard back to the app that had it.
func (e *Engine) inUserPause(step func() error) error {
	e.fg.Lock() // like foreground mode, this moves the user's keyboard for a moment
	defer e.fg.Unlock()
	if err := waitUserIdle(); err != nil {
		return err
	}
	prev := platform.KeyboardPID()
	err := step()
	if now := platform.KeyboardPID(); prev != 0 && now != prev {
		_ = platform.Activate(prev, 0)
	}
	return err
}

// newTab presses the browser's new-tab button: the first button after the last tab of
// the tab strip (tabs are radio buttons; the close buttons inside them are skipped).
func newTab(t target) error {
	snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
	if err != nil {
		return err
	}
	last := -1
	for i, n := range snap.Nodes {
		if n.Role == "AXRadioButton" && !n.Web {
			last = i
		}
	}
	if last >= 0 {
		tabDepth := snap.Nodes[last].Depth
		for _, n := range snap.Nodes[last+1:] {
			if n.Depth > tabDepth {
				continue
			}
			if n.Role == "AXButton" && n.HasAction("Press") {
				if err := platform.AXPerform(t.app.PID, t.win.ID, n.ID, "AXPress"); err != nil {
					return err
				}
				time.Sleep(500 * time.Millisecond)
				return nil
			}
			break
		}
	}
	return fmt.Errorf("could not find the new-tab button of %s; leave out new_tab to reuse the front tab", t.app.Name)
}

// withScheme adds http:// for local addresses and https:// elsewhere.
func withScheme(u string) string {
	if strings.Contains(u, "://") {
		return u
	}
	host := strings.SplitN(u, "/", 2)[0]
	if strings.HasPrefix(host, "localhost") || strings.HasPrefix(host, "127.") || net.ParseIP(strings.Split(host, ":")[0]) != nil {
		return "http://" + u
	}
	return "https://" + u
}

func (e *Engine) navigateCurrent(session string, a urlArgs, t target) Result {
	snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
	if err != nil {
		return errorResult("%v", err)
	}
	field := addressField(snap.Nodes)
	if field == nil {
		return errorResult("no address field found in the toolbar of %s; leave out app to open the address in the default browser", t.app.Name)
	}
	if err := yieldToUser(t.app.PID, t.app.Name); err != nil {
		return errorResult("%v", err)
	}
	opt := a.optsFor(session, true)
	e.begin(t, 0, 0, false, &opt)
	e.moveCursor(session, field.X+field.W/2, field.Y+field.H/2, t.win.ID)
	_ = platform.AXFocus(t.app.PID, t.win.ID, field.ID)
	if err := platform.AXSetValue(t.app.PID, t.win.ID, field.ID, a.URL); err != nil {
		e.cursorFail(session)
		return errorResult("could not write the address: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	pressCombo(t.app.PID, KeyCombo{Code: 36})
	time.Sleep(700 * time.Millisecond)
	return e.state(t, fmt.Sprintf("Navigated the current tab of %s to %s.", t.app.Name, a.URL), opt)
}

// addressField finds a browser's address bar: the first text field outside the page,
// which holds across languages and browsers.
func addressField(nodes []platform.Node) *platform.Node {
	for i, n := range nodes {
		if n.TextInput && !n.Web && !n.Menu {
			return &nodes[i]
		}
	}
	return nil
}
