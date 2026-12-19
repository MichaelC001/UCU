//go:build e2e

package e2e

import (
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"ucu/internal/browser"
	"ucu/internal/platform"
)

// webElement finds the number of a page element by its role and name, as browser_read lists it.
func webElement(t *testing.T, page, role, name string) int {
	t.Helper()
	m := regexp.MustCompile(`(?m)^\[(\d+)\] ` + regexp.QuoteMeta(role+` "`+name+`"`)).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no %s %q in the page:\n%s", role, name, page)
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// tabLine is the line of browser_tabs for the tab on the fixture page ?host=host.
func tabLine(t *testing.T, host string) string {
	t.Helper()
	return regexp.MustCompile(`(?m)^tab \d+: .*host=` + host + `( .*)?$`).FindString(call(t, "browser_tabs", map[string]any{}))
}

// tabOf is the number of the tab on the fixture page ?host=host.
func tabOf(t *testing.T, host string) int {
	t.Helper()
	m := regexp.MustCompile(`^tab (\d+):`).FindStringSubmatch(tabLine(t, host))
	if m == nil {
		t.Fatalf("no tab on host=%s:\n%s", host, call(t, "browser_tabs", map[string]any{}))
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// linkExtension starts a Chrome for Testing with the extension loaded and this build as its
// native messaging host, on a profile named name, and waits until it reaches the daemon.
// What the user does by hand, the test does through the DevTools it returns.
func linkExtension(t *testing.T, name string, args ...string) *devtools {
	t.Helper()
	appPath := chromePath(t)
	// A browser started with its own data folder reads the host registration from there.
	profile := filepath.Join(work, name)
	if err := browser.WriteHostManifest(filepath.Join(profile, "NativeMessagingHosts"), ucuBin); err != nil {
		t.Fatal(err)
	}
	chrome := exec.Command(filepath.Join(appPath, "Contents/MacOS/Google Chrome for Testing"), append([]string{
		"--user-data-dir=" + profile, "--load-extension=" + filepath.Join(root, "bin/chrome-extension"),
		"--no-first-run", "--no-default-browser-check"}, args...)...)
	user := pipeDevtools(t, chrome)
	if err := chrome.Start(); err != nil {
		t.Fatal(err)
	}
	user.started(chrome)
	t.Cleanup(func() { endProcesses(profile); _ = chrome.Wait() })

	// Chrome has to start, the extension's worker to connect, and the host to find the daemon.
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
		if _, linked := callMaybe(t, "browser_tabs", map[string]any{}); linked {
			return user
		}
	}
	t.Fatal("the extension did not link to the daemon")
	return nil
}

// The browser extension end to end, in a headless browser: nothing here takes focus. The
// browser starts on a page of the user's; popups are allowed, as on a site the user
// allowed them on (Chrome blocks a script's popup from a click that is not the user's).
func TestBrowserExtension(t *testing.T) {
	links := strings.Replace(webURL, "index.html", "links.html", 1)
	user := linkExtension(t, "extension-profile", "--headless=new", "--disable-popup-blocking", links+"?host=user")
	newTabsStayBehind(t, links)

	page := call(t, "browser_open", map[string]any{"url": webURL + "?host=extension"})
	m := regexp.MustCompile(`Tab (\d+): "Eval Fixture"`).FindStringSubmatch(page)
	if m == nil || !strings.Contains(page, "## Eval Fixture") {
		t.Fatalf("browser_open must return the page:\n%s", page)
	}
	tab, _ := strconv.Atoi(m[1])
	if !strings.Contains(page, "in your tab group") {
		t.Errorf("the tab goes into the session's group:\n%s", page)
	}
	if out := call(t, "browser_tabs", map[string]any{}); !regexp.MustCompile(`(?m)^tab ` + m[1] + `: .*host=extension \(opened by you, in your tab group\)$`).MatchString(out) {
		t.Errorf("the tab list says which tabs the agent opened:\n%s", out)
	}
	sessionTabsClose(t, user, links)
	pressesInPages(t)

	// Acting returns only what changed; the numbers of the other elements still hold.
	inc := webElement(t, page, "button", "Increment")
	out := call(t, "browser_click", map[string]any{"tab_id": tab, "element": inc})
	if !strings.Contains(out, "Changed") || !strings.Contains(out, "\n1\n") || strings.Contains(out, "Name field") {
		t.Errorf("a click reports the changed lines only:\n%s", out)
	}
	eventually(t, "the page saw the click", func() bool { return events.count("extension", "click") == 1 })

	out = call(t, "browser_type", map[string]any{"tab_id": tab, "element": webElement(t, page, "textfield", "Name field"), "text": "héllo 你好"})
	if !strings.Contains(out, `textfield "Name field" = "héllo 你好"`) {
		t.Errorf("typing reports the field's new value:\n%s", out)
	}
	eventually(t, "the page saw the input", func() bool { return events.count("extension", "input") == 1 })

	if out = call(t, "browser_click", map[string]any{"tab_id": tab, "element": inc}); !strings.Contains(out, "\n2\n") {
		t.Errorf("the button's number still works after other actions:\n%s", out)
	}

	// The same server under another host name is another site: approved, read, and the
	// tab list shows both only because this client may use every site.
	other := strings.Replace(webURL, "127.0.0.1", "localhost", 1)
	if out = call(t, "browser_navigate", map[string]any{"tab_id": tab, "url": other + "?host=extension2"}); !strings.Contains(out, "localhost") || !strings.Contains(out, `button "Increment"`) {
		t.Errorf("navigating returns the new page:\n%s", out)
	}
	if out = call(t, "browser_tabs", map[string]any{}); !strings.Contains(out, "tab "+strconv.Itoa(tab)+":") {
		t.Errorf("the tab is listed:\n%s", out)
	}
	if out, ok := callMaybe(t, "browser_open", map[string]any{"url": "chrome://settings"}); ok || !strings.Contains(out, "http") {
		t.Errorf("only web pages can be opened:\n%s", out)
	}
	call(t, "browser_close", map[string]any{"tab_id": tab})
	if out, ok := callMaybe(t, "browser_read", map[string]any{"tab_id": tab}); ok || !strings.Contains(out, "does not exist") {
		t.Errorf("a closed tab is gone:\n%s", out)
	}
	lastTabsKeepWindow(t, user)
}

// Drags and long presses made in a page reach what pages build from pointer and mouse
// events (a slider that captures the pointer, a long press) and a drag and drop; a native
// control that takes only real input is left as it was, and the result says how to retry.
func pressesInPages(t *testing.T) {
	page := call(t, "browser_open", map[string]any{"url": strings.Replace(webURL, "index.html", "drag.html", 1) + "?host=drag"})
	tab, _ := strconv.Atoi(regexp.MustCompile(`Tab (\d+):`).FindStringSubmatch(page)[1])
	left := func() string { return strings.Join(events.values("drag", "slider", "left"), ", ") }

	call(t, "browser_drag", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "Handle"), "dx": 200})
	eventually(t, "the slider moved", func() bool { return strings.HasPrefix(left(), "200 ") })
	call(t, "browser_drag", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "Handle"), "dx": -150, "path": "human", "jitter": true})
	eventually(t, "the slider moved back", func() bool { return strings.HasSuffix(left(), ", 50 (trusted false)") })

	out := call(t, "browser_drag", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "Card"), "to_element": webElement(t, page, "button", "Bin")})
	if !strings.Contains(out, "a drop target accepted it") || !strings.Contains(out, `button "Got card"`) {
		t.Errorf("the card is dropped on the bin:\n%s", out)
	}
	eventually(t, "the bin got the card", func() bool { return events.count("drag", "drop") == 1 })

	// The tab is not showing: the page's half-second timer runs on the next whole second.
	out = call(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "Long press"), "hold": 1.5})
	if !strings.Contains(out, `button "Held"`) || !strings.Contains(out, "once a second") {
		t.Errorf("a long press is held:\n%s", out)
	}
	if out = call(t, "browser_drag", map[string]any{"tab_id": tab, "element": webElement(t, page, "textfield", "Range"), "dx": 100}); !strings.Contains(out, "mode=window") {
		t.Errorf("a range takes only real input; the result says how to retry:\n%s", out)
	}
	if n := events.count("drag", "range"); n != 0 {
		t.Errorf("a range does not move for events made in the page: %d", n)
	}
	call(t, "browser_close", map[string]any{"tab_id": tab})
}

// The tabs a page opens when an agent clicks in it stay behind the tab the user is
// looking at, and go into the agent's tab group: the extension opens a link or form meant
// for a new tab in the background itself, and gives the window back its tab when the
// page's script opens one.
func newTabsStayBehind(t *testing.T, links string) {
	t.Helper()
	eventually(t, "the user's page", func() bool { return events.count("user", "load") == 1 })
	user := tabOf(t, "user")
	page := call(t, "browser_open", map[string]any{"url": links + "?host=agent"})
	agent := tabOf(t, "agent")

	// Each click opens the page it names once, in a tab of the agent's group in the
	// background; the user's tab stays in front, on its page and in no group.
	opens := func(tab int, page, role, name, host string) {
		t.Helper()
		out := call(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, role, name)})
		if !regexp.MustCompile(`Opened tab \d+ in the background, in your tab group: "Eval Fixture" — \S*host=` + host).MatchString(out) {
			t.Errorf("clicking %q says which tab it opened:\n%s", name, out)
		}
		eventually(t, "the new tab's page", func() bool { return events.count(host, "load") > 0 })
		if line := tabLine(t, host); !strings.HasSuffix(line, "(opened by you, in your tab group)") {
			t.Errorf("the tab %q opened is in the agent's group, behind: %s", name, line)
		}
		if line := tabLine(t, "user"); !strings.Contains(line, "links.html?host=user (the tab the user is looking at)") {
			t.Errorf("after clicking %q the user still sees their page: %s\n%s", name, line, call(t, "browser_tabs", map[string]any{}))
		}
		if n := events.count(host, "load"); n != 1 {
			t.Errorf("clicking %q opened its page %d times", name, n)
		}
	}
	opens(agent, page, "link", "New tab link", "agent-blank")
	opens(agent, page, "button", "Button in a link", "agent-wrapped")
	opens(agent, page, "button", "Search in a new tab", "agent-form")
	opens(agent, page, "button", "Pop up", "agent-popup")
	eventually(t, "the page's own handlers get each click", func() bool { return events.count("agent", "click") == 4 })
	// The agent operating the tab the user is looking at.
	opens(user, call(t, "browser_read", map[string]any{"tab_id": user}), "link", "New tab link", "user-blank")

	// A link for the same tab still goes there.
	out := call(t, "browser_click", map[string]any{"tab_id": agent, "element": webElement(t, page, "link", "Same tab link")})
	if strings.Contains(out, "Opened tab") || !strings.Contains(out, "host=agent-same") {
		t.Errorf("a link for the same tab navigates it:\n%s", out)
	}
}

// An MCP session's tabs are in a group titled with the agent's name. When the session
// ends, the tabs it opened that are still in the group close, the one its click opened
// too, and the group goes with them; a tab the user dragged out of the group, and the
// user's tab that the agent operated, stay open.
func sessionTabsClose(t *testing.T, user *devtools, links string) {
	t.Helper()
	c := startMCP(t, "Group Agent")
	page := c.text(t, "browser_open", map[string]any{"url": links + "?host=group"})
	c.text(t, "browser_open", map[string]any{"url": webURL + "?host=group-kept"})
	c.text(t, "browser_click", map[string]any{"tab_id": tabOf(t, "group"), "element": webElement(t, page, "link", "New tab link")})
	c.text(t, "browser_scroll", map[string]any{"tab_id": tabOf(t, "user")})
	for _, host := range []string{"group", "group-kept", "group-blank"} {
		if line := tabLine(t, host); !strings.HasSuffix(line, `(in the tab group "Group Agent")`) {
			t.Errorf("another session's tab shows in that session's group: %s", line)
		}
	}
	user.eval(t, fmt.Sprintf("chrome.tabs.ungroup(%d)", tabOf(t, "group-kept")), nil)

	c.end()
	eventually(t, "the session's tabs close when it ends", func() bool { return tabLine(t, "group") == "" && tabLine(t, "group-blank") == "" })
	if line := tabLine(t, "group-kept"); line == "" || strings.Contains(line, "tab group") {
		t.Errorf("the tab the user dragged out of the group stays open: %q", line)
	}
	if line := tabLine(t, "user"); !strings.Contains(line, "links.html?host=user (the tab the user is looking at)") {
		t.Errorf("the user's tab the agent operated stays open: %q", line)
	}
}

// When a session's tabs are all its window has left, closing them would close the
// window: a new tab is left in it.
func lastTabsKeepWindow(t *testing.T, user *devtools) {
	t.Helper()
	c := startMCP(t, "Window Agent")
	c.text(t, "browser_open", map[string]any{"url": webURL + "?host=alone"})
	alone := tabOf(t, "alone")
	var closed int
	user.eval(t, fmt.Sprintf(`(async () => {
		const tab = await chrome.tabs.get(%d);
		const others = (await chrome.tabs.query({ windowId: tab.windowId })).filter((other) => other.id !== tab.id);
		await chrome.tabs.remove(others.map((other) => other.id));
		return others.length;
	})()`, alone), &closed)
	if closed == 0 {
		t.Fatal("the window had no other tabs to close")
	}

	c.end()
	var windows [][]string // the tabs of each window
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		user.eval(t, `chrome.windows.getAll({ populate: true }).then((list) => list.map((w) => w.tabs.map((tab) => tab.pendingUrl || tab.url)))`, &windows)
		if len(windows) == 1 && len(windows[0]) == 1 && windows[0][0] == "chrome://newtab/" {
			return
		}
	}
	t.Fatalf("the session's tab closes and its window stays, with a new tab; the windows have %q", windows)
}

// The agent cursor on a web page: browser_click and browser_type glide it onto the element,
// in the tab its window shows, where the page's accessibility tree puts that element. A tab
// of the agent's that no window shows takes no cursor. Once the tab is in a window of its own
// (staged for keys), the cursor goes onto that window, known by its number: it lies in the same
// place as the user's window and shows the same page, and on 2026-12-19 the cursor was matched
// to a window by place and title, so it went nowhere. Chrome activates itself as it opens a
// window, so this needs the Mac to itself.
func TestBrowserCursor(t *testing.T) {
	needsFocus(t)
	if err := browser.WriteHostManifest(filepath.Join(work, "cursor-profile", "NativeMessagingHosts"), ucuBin); err != nil {
		t.Fatal(err)
	}
	pid, _, _ := openChrome(t, "cursor-profile", "--load-extension="+filepath.Join(root, "bin/chrome-extension"),
		fmt.Sprintf("--window-position=%d,%d", int(originX+760), int(originY)), "--window-size=640,700", webURL+"?host=cursor")
	eventually(t, "the page", func() bool { return events.count("cursor", "load") > 0 })

	tab := 0
	for deadline := time.Now().Add(30 * time.Second); tab == 0 && time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		out, _ := callMaybe(t, "browser_tabs", map[string]any{})
		if m := regexp.MustCompile(`tab (\d+): .*host=cursor`).FindStringSubmatch(out); m != nil {
			tab, _ = strconv.Atoi(m[1])
		}
	}
	if tab == 0 {
		t.Fatal("the extension did not link, or the tab is not listed")
	}
	app := strconv.Itoa(pid)
	// landed checks that the cursor points at the element of window wid, as accessibility has it.
	landed := func(wid uint32, role, label string) {
		t.Helper()
		time.Sleep(500 * time.Millisecond) // the spring settles
		st := parseState(call(t, "get_app_state", map[string]any{"app": app, "window": strconv.Itoa(int(wid))}))
		var win platform.Window
		wins, _ := platform.Windows(pid)
		for _, w := range wins {
			if w.ID == wid {
				win = w
			}
		}
		el := st.find(t, role, label)
		want := toGlobal(win, st, el.X, el.Y)
		tip, ok := cursorTip()
		if !ok {
			t.Fatalf("no cursor window on screen after acting on %s %q", role, label)
		}
		if d := math.Hypot(tip[0]-want[0], tip[1]-want[1]); d > 6 {
			t.Errorf("the cursor landed at %.0f,%.0f, %.0f pt from %s %q at %.0f,%.0f", tip[0], tip[1], d, role, label, want[0], want[1])
		}
	}
	ids := func() map[uint32]bool {
		wins, _ := platform.Windows(pid)
		m := map[uint32]bool{}
		for _, w := range wins {
			if w.W > 300 && w.H > 300 && w.Title != "" {
				m[w.ID] = true
			}
		}
		return m
	}
	before := ids()
	if len(before) != 1 {
		t.Fatalf("the browser has %d windows, not one", len(before))
	}
	var user uint32
	for id := range before {
		user = id
	}

	page := call(t, "browser_read", map[string]any{"tab_id": tab})
	call(t, "browser_click", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "Increment")})
	landed(user, "button", "Increment")
	call(t, "browser_type", map[string]any{"tab_id": tab, "element": webElement(t, page, "textfield", "Name field"), "text": "abc"})
	landed(user, "textfield", "Name field")

	// The agent's own tab, behind the user's in the same window: nobody sees it, nor the cursor.
	mine := openedTab(t, call(t, "browser_open", map[string]any{"url": webURL + "?host=cursor-agent"}))
	eventually(t, "the agent's page", func() bool { return events.count("cursor-agent", "load") > 0 })
	still, _ := cursorTip()
	page = call(t, "browser_read", map[string]any{"tab_id": mine})
	call(t, "browser_click", map[string]any{"tab_id": mine, "element": webElement(t, page, "button", "Increment")})
	time.Sleep(500 * time.Millisecond)
	if tip, ok := cursorTip(); ok && math.Hypot(tip[0]-still[0], tip[1]-still[1]) > 1 {
		t.Errorf("the cursor went to %.0f,%.0f for a tab no window shows", tip[0], tip[1])
	}

	// Keys stage the tab in a window of its own; the cursor follows it there.
	call(t, "browser_key", map[string]any{"tab_id": mine, "key": "Tab"})
	var staged uint32
	for id := range ids() {
		if !before[id] {
			staged = id
		}
	}
	if staged == 0 {
		t.Fatal("the agent's tab was not given a window of its own")
	}
	call(t, "browser_type", map[string]any{"tab_id": mine, "element": webElement(t, page, "textarea", "Notes area"), "text": "x"})
	landed(staged, "textarea", "Notes area")
}

// cursorTip is where the test daemon's cursor points: its window is 132 pt square with
// the tip at 61.9, 61.9 (internal/platform/cursor.m).
func cursorTip() ([2]float64, bool) {
	for _, p := range daemonPIDs() {
		wins, _ := platform.Windows(p)
		for _, w := range wins {
			if w.W == 132 && w.H == 132 && w.Onscreen {
				return [2]float64{w.X + 61.9, w.Y + 61.9}, true
			}
		}
	}
	return [2]float64{}, false
}
