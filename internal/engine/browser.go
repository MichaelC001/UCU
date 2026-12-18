package engine

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"ucu/internal/platform"
)

type urlArgs struct {
	appArgs
	URL    string `json:"url"`
	NewTab bool   `json:"new_tab"`
	// Through is set when the call was let through without an approval of the browser, to
	// open the address with the extension and in no other way.
	Through bool `json:"through_extension"`
}

// openURL opens a page: through the extension where it is connected, in a background tab
// with the user asked for the site (throughExtension). Otherwise, in a running browser the front tab is navigated by writing its
// address bar through accessibility, entirely in the background. A new tab (the browser's
// own button) and launching a browser make the browser activate itself, so those wait
// for the user to pause and then put the user's app back in front.
func (e *Engine) openURL(session string, a urlArgs) Result {
	if a.Through {
		return e.webOpen(session, webOpenArgs{URL: withScheme(a.URL), NewTab: a.NewTab, Browser: a.App})
	}
	a.URL = withScheme(a.URL)
	if a.App != "" {
		if t, err := resolveTarget(a.App, a.Window); err == nil {
			return e.navigate(session, a, t)
		}
	}
	var pid int
	err := e.inUserPause(func() error {
		var err error
		pid, err = platform.OpenURL(a.URL, a.App)
		return err
	})
	if err != nil {
		return errorResult("%v", err)
	}
	if platform.Chromium(pid) {
		e.Browser.Expect()
	}
	t, err := resolveTarget(strconv.Itoa(pid), "")
	if err != nil {
		return Result{Text: fmt.Sprintf("Opened %s (pid %d).", a.URL, pid)}
	}
	if err := e.admitOpened(session, t.app); err != nil {
		return errorResult("%v", err)
	}
	return e.state(t, fmt.Sprintf("Opened %s in %s; your app was put back in front.", a.URL, t.app.Name), a.optsFor(session, true))
}

// inUserPause runs a step that may make another app activate itself: it waits for the
// user to pause, and afterwards gives the keyboard back to the app that had it.
func (e *Engine) inUserPause(step func() error) error {
	letGo, err := e.lockFront() // like foreground mode, this moves the user's keyboard for a moment
	if err != nil {
		return err
	}
	defer letGo()
	prev := frontNow()
	err = step()
	if frontNow() != prev {
		prev.restore()
	}
	return err
}

// newTab presses the browser's new-tab button: the first button after the last tab of
// the tab strip (tabs are radio buttons, on Windows tabs; the close buttons inside them are
// skipped).
func newTab(t target) error {
	snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
	if err != nil {
		return err
	}
	last := -1
	for i, n := range snap.Nodes {
		if (n.Role == "AXRadioButton" || n.Role == "AXTab") && !n.Web {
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
				if err := t.inputFor(&n).AXPerform(n.ID, "AXPress"); err != nil {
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

// browserPage reports an address of the browser's own, such as about:blank, which only a
// browser that is named can be taken to.
func browserPage(u string) bool { return len(u) > 6 && strings.EqualFold(u[:6], "about:") }

func localFileURL(u string) bool {
	scheme, _, ok := strings.Cut(strings.TrimSpace(u), ":")
	return ok && strings.EqualFold(scheme, "file")
}

// A bare host and port also start with a name and a colon. A short telephone
// number, unlike a port, must still go to the registered phone application.
func applicationLink(u string) bool {
	scheme, rest, ok := strings.Cut(u, ":")
	if !ok || strings.HasPrefix(rest, "//") || browserPage(u) || localFileURL(u) {
		return false
	}
	prefix, err := url.Parse(scheme + ":")
	if err != nil || prefix.Scheme == "" {
		return false
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	_, err = strconv.ParseUint(rest, 10, 16)
	return err != nil || prefix.Scheme == "tel"
}

func checkURLScheme(raw string) error {
	if strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return fmt.Errorf("URL contains a control character; remove it or percent-encode it")
	}
	u := strings.TrimSpace(raw)
	scheme, _, ok := strings.Cut(u, ":")
	if !ok || strings.ContainsAny(scheme, "/?#[]") || browserPage(u) {
		return nil
	}
	if strings.EqualFold(scheme, "javascript") {
		return fmt.Errorf("open_url cannot run JavaScript")
	}
	if applicationLink(u) {
		if u != raw || len(scheme) == 1 || strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https") {
			return fmt.Errorf("invalid application link; use a registered URL scheme")
		}
	}
	return nil
}

// withScheme adds http:// for local addresses and https:// elsewhere.
func withScheme(u string) string {
	if strings.Contains(u, "://") || browserPage(u) || localFileURL(u) || applicationLink(u) {
		return u
	}
	host := strings.SplitN(u, "/", 2)[0]
	if strings.HasPrefix(host, "localhost") || strings.HasPrefix(host, "127.") || net.ParseIP(strings.Split(host, ":")[0]) != nil {
		return "http://" + u
	}
	return "https://" + u
}

// navigate writes the address into the browser's front tab, or into one it opens for it.
// What forbids that is settled before the tab is opened: beside the user, a tab was opened
// and then left empty (Edge and Chrome on Windows, 2026-12-12).
func (e *Engine) navigate(session string, a urlArgs, t target) Result {
	t = e.bindInput(t)
	t.presses = e.guardPresses(session, t, nil)
	if err := t.yield(nil); err != nil {
		return errorResult("%v", err)
	}
	beside, err := e.takeFront(t, &a.appArgs, focusNeed{what: "Going to a page here", web: "browser_navigate"})
	if err != nil {
		return errorResult("%v", err)
	}
	if a.NewTab && !a.Foreground { // the browser comes forward for it
		if err := e.inUserPause(func() error { return newTab(t) }); err != nil {
			return errorResult("%v", err)
		}
	}
	opt := a.optsFor(session, true)
	e.begin(t, 0, 0, false, &opt)
	var before []string
	enter := func() error {
		if a.NewTab && a.Foreground {
			openTab := newTab
			if e.userExtensionPage {
				openTab = newExtensionTab
			}
			if err := openTab(t); err != nil {
				return err
			}
		}
		snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
		if err != nil {
			return err
		}
		field := addressField(snap.Nodes)
		if field == nil {
			if localFileURL(a.URL) {
				return fmt.Errorf("no address field found in %s. Specify a browser with a visible address bar", t.app.Name)
			}
			return fmt.Errorf("no address field found in the toolbar of %s; leave out app to open the address in the default browser", t.app.Name)
		}
		if !e.userExtensionPage {
			before = pageAddresses(t)
			if a.NewTab {
				before = append(before, "about:blank") // what it holds, whether it tells or not
			}
			e.moveCursor(session, field.X+field.W/2, field.Y+field.H/2, t.win.ID)
		}
		// Chrome on Windows, behind other windows, took the address but kept the focus in the
		// page, which then got the Return (2026-12-12).
		if err := focusElement(t, field); err != nil {
			return fmt.Errorf("could not focus the address field: %w", err)
		}
		t.field = field
		if err := t.inputFor(field).AXSetValue(field.ID, a.URL); err != nil {
			return fmt.Errorf("could not write the address: %w", err)
		}
		time.Sleep(80 * time.Millisecond)
		if a.Foreground {
			if err := t.beforeKey(platform.KeyReturn, true); err != nil {
				return fmt.Errorf("%w; the address is in the address field, and Return was not pressed", err)
			}
			platform.HIDCombo(platform.KeyReturn, 0)
		} else {
			to, err := t.keyRoute(platform.KeyReturn, false)
			if err != nil {
				return fmt.Errorf("%w; the address is in the address field, and Return was not pressed", err)
			}
			pressCombo(to, KeyCombo{Code: platform.KeyReturn})
		}
		return nil
	}
	if a.Foreground {
		err = e.inForeground(t, nil, enter)
	} else {
		err = enter()
	}
	if err != nil {
		if !e.userExtensionPage {
			e.cursorFail(session)
		}
		return errorResult("%v", err)
	}
	if e.userExtensionPage {
		return e.confirmExtensionPage(t, a.URL)
	}
	did := "Navigated the current tab of %s to %s."
	if a.NewTab {
		did = "Opened a new tab of %s at %s."
	}
	if shown := wentTo(t, before, a.URL); shown != pageNew {
		did = "Wrote into the address field of %s and pressed Return: %s."
		if a.NewTab {
			did = "Opened a new tab of %s, wrote into the address field and pressed Return: %s."
		}
		seen := "the window still shows the page it showed before"
		if shown == pageUntold {
			seen = "the browser does not tell whether it shows another page now"
		}
		opt.verdict = "Result: not confirmed: " + seen + ". It may be slow to load, or the address a download: look again before going on. If nothing comes of it, click in the page and open the address once more."
		opt.did = told(false)
	}
	time.Sleep(700 * time.Millisecond)
	return e.state(t, fmt.Sprintf(did, t.app.Name, a.URL)+beside, opt)
}

// browserTabIDs counts the browser chrome's tabs, excluding tab widgets within web pages.
func browserTabIDs(nodes []platform.Node) []int {
	var ids []int
	for _, n := range nodes {
		if browserChromeTab(n) {
			ids = append(ids, n.ID)
		}
	}
	return ids
}

func browserChromeTab(n platform.Node) bool {
	return !n.Web && !n.Menu && (n.Role == "AXTab" || n.Role == "AXRadioButton")
}

func browserOnboarding(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "chrome" && u.Scheme != "edge" {
		return false
	}
	switch u.Host {
	case "intro", "welcome", "signin", "fre":
		return true
	default:
		return false
	}
}

func newExtensionTab(t target) error {
	snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
	if err != nil {
		return err
	}
	before := browserTabIDs(snap.Nodes)
	key, ok := platform.Keymap()["t"]
	if !ok || len(before) == 0 {
		return errors.New("the browser's tab strip is not ready")
	}
	if err := t.beforeKey(key.Code, true); err != nil {
		return err
	}
	platform.HIDCombo(key.Code, platform.ShortcutFlag)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if err := t.ended(); err != nil {
			return err
		}
		if !platform.KeyboardStaysIn(t.app.PID, t.win.ID) {
			return errors.New("the browser lost the keyboard before the new tab opened")
		}
		snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
		if err != nil {
			continue
		}
		field := addressField(snap.Nodes)
		if field != nil && field.Focused && slices.ContainsFunc(snap.Nodes, func(n platform.Node) bool {
			return browserChromeTab(n) && n.Selected && !slices.Contains(before, n.ID)
		}) {
			return nil
		}
	}
	return errors.New("the browser did not confirm a new tab with the address bar focused")
}

func (e *Engine) confirmExtensionPage(t target, want string) Result {
	for deadline := time.Now().Add(4 * time.Second); ; time.Sleep(150 * time.Millisecond) {
		if err := e.ended(); err != nil {
			return errorResult("%v", err)
		}
		if extensionPageShown(want, pageAddresses(t)) {
			return Result{}
		}
		if time.Now().After(deadline) {
			return errorResult("the browser did not confirm that it opened the extensions page")
		}
	}
}

func extensionPageShown(want string, addresses []string) bool {
	return slices.ContainsFunc(addresses, func(at string) bool {
		return sameAddress(at, want) || want == "edge://extensions/" && sameAddress(at, "chrome://extensions/")
	})
}

// pageAddresses are the addresses of the pages a browser window shows: its tab's, and a side
// panel's. Pages inside a page are left out.
func pageAddresses(t target) []string {
	snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
	if err != nil {
		return nil
	}
	var found []string
	for _, n := range topLevelPages(snap.Nodes) {
		found = append(found, platform.AXWebURL(t.app.PID, t.win.ID, n.ID))
	}
	return found
}

func topLevelPages(nodes []platform.Node) []*platform.Node {
	var found []*platform.Node
	inside := -1
	for i, n := range nodes {
		if inside >= 0 && n.Depth > inside {
			continue
		}
		inside = -1
		if n.Role == "AXWebArea" {
			found, inside = append(found, &nodes[i]), n.Depth
		}
	}
	return found
}

// shownPage is what a window shows after an address was entered.
type shownPage int

const (
	pageOld    shownPage = iota
	pageNew              // another page than before, or the one asked for
	pageUntold           // the browser names no page, or named none before
)

// wentTo waits until the window shows the page asked for, or another than before: an address
// that stayed in the address field was reported as gone to (Edge and Chrome on Windows,
// 2026-12-12).
func wentTo(t target, before []string, url string) shownPage {
	for deadline := time.Now().Add(4 * time.Second); ; time.Sleep(150 * time.Millisecond) {
		shown := pageShown(before, pageAddresses(t), url)
		if shown == pageNew || time.Now().After(deadline) {
			return shown
		}
	}
}

// pageShown compares the addresses a window shows with those before. The page a new tab
// begins with may come a moment late, and is none to have gone to.
func pageShown(before, now []string, url string) shownPage {
	tells := func(addresses []string) bool {
		return slices.ContainsFunc(addresses, func(at string) bool { return at != "" })
	}
	if slices.ContainsFunc(now, func(at string) bool { return sameAddress(at, url) }) {
		return pageNew
	}
	if !tells(before) || !tells(now) {
		return pageUntold
	}
	if slices.ContainsFunc(now, func(at string) bool { return at != "" && !emptyTab(at) && !slices.Contains(before, at) }) {
		return pageNew
	}
	return pageOld
}

// emptyTab reports the address of the page a browser opens a new tab with. Edge's is a site.
func emptyTab(address string) bool {
	lower := strings.ToLower(address)
	if strings.HasPrefix(lower, "https://ntp.msn.com/") {
		return true
	}
	scheme, page, _ := strings.Cut(lower, ":")
	switch scheme {
	case "about":
		return page == "blank" || page == "newtab" || page == "home"
	case "http", "https", "file":
		return false
	}
	for _, name := range []string{"newtab", "new-tab", "-ntp", "startpage"} {
		if strings.Contains(page, name) {
			return true
		}
	}
	return false
}

// sameAddress compares addresses as a browser shows and as an agent writes them.
func sameAddress(a, b string) bool {
	plain := func(u string) string {
		u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
		return strings.TrimSuffix(strings.TrimPrefix(u, "www."), "/")
	}
	return plain(a) == plain(b)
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
