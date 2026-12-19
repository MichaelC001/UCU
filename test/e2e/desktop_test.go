//go:build e2e

package e2e

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ucu/internal/platform"
)

// The agent's tab in a browser whose windows are all on a desktop the user is not looking
// at, as they are while the user works in an app full screen: the user stays in front, on
// their desktop, and the tab is shown in a window, pictured, sent keys and clicked through its
// window all the same. On 2026-12-19 the window was not found (two of the user's windows lay
// in the same place with the same title), keys went nowhere (the window was not made to take
// them off this desktop) and pictures were not drawn (the agent's window went on that desktop
// too); the user had to bring the browser over. The windows show on the screen and the desktop
// changes, so the Mac has to be free. On 2026-12-19 too, with every screen showing an app full
// screen, pictures of a tab the user's window had shown were not drawn, and a tab the agent
// opened went into the agent's window of another tab (a new tab group goes to the window
// Chrome takes for current).
func TestBrowserOtherDesktop(t *testing.T) {
	needsFocus(t)
	user := linkExtension(t, "desktop-profile", "--no-startup-window")
	window := func(run string) (w struct{ Tab, Window int }) {
		user.eval(t, fmt.Sprintf(`chrome.windows.create({ url: %q, focused: true, left: %d, top: %d, width: 900, height: 700 }).then((w) => ({ tab: w.tabs[0].id, window: w.id }))`,
			pageURL("127.0.0.1", "notice", run), int(originX)+40, int(originY)+40), &w)
		eventually(t, "the user's page", func() bool { return events.count(run, "load") == 1 })
		return w
	}
	windows := []int{window("first").Window, window("second").Window}
	pid := 0
	apps, _ := platform.Apps()
	for _, a := range apps {
		if strings.Contains(a.Path, "Google Chrome for Testing") {
			pid = a.PID
		}
	}
	_, standIn, standWin := launchNotes(t, "UCU_TEST_FULLSCREEN=1")
	away := func() {
		t.Helper()
		if err := platform.Activate(standIn, standWin.ID); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			wins, _ := platform.Windows(pid)
			shown := false
			for _, w := range wins {
				shown = shown || w.Title == "会员中心" && w.Onscreen // the user's, not the agent's own
			}
			if !shown && platform.FrontmostPID() == standIn {
				return
			}
		}
		t.Fatal("the browser is still on the user's desktop")
	}
	tools := func(t *testing.T, run string) int {
		mx, my := platform.MouseLocation()
		mine := openedTab(t, call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "board", run)}))
		eventually(t, "the agent's page", func() bool { return events.count(run, "load") == 1 })
		if out, ok := callMaybe(t, "browser_show", map[string]any{"tab_id": mine}); !ok {
			t.Errorf("not shown in its window: %s", out)
		}
		// Pictured before any key, which has the window take the browser's keys.
		if c := boardColor(t, mine); c != "red" {
			t.Errorf("the board pictured %s, not red", c)
		}
		// The page changes with no key sent to the window: the picture is new all the same.
		paint := func(color int) {
			user.eval(t, fmt.Sprintf(`chrome.scripting.executeScript({ target: { tabId: %d }, world: "MAIN", func: (c) => { color = c; }, args: [%d] }).then(() => true)`, mine, color), new(bool))
		}
		paint(2)
		if c := boardColor(t, mine); c != "blue" {
			t.Errorf("after the page turned blue the board pictured %s", c)
		}
		paint(0)
		sendKeys(t, run, mine)
		wins, _ := platform.Windows(standIn)
		on := false
		for _, w := range wins {
			on = on || w.ID == standWin.ID && w.Onscreen
		}
		if platform.FrontmostPID() != standIn || !on {
			t.Error("the user's app is no longer in front on their desktop")
		}
		if x, y := platform.MouseLocation(); x != mx || y != my {
			t.Error("the pointer moved")
		}
		return mine
	}

	away()
	t.Run("Windows", func(t *testing.T) { tools(t, "windows") })
	for _, w := range windows {
		user.eval(t, fmt.Sprintf(`chrome.windows.update(%d, { state: "fullscreen" }).then(() => true)`, w), new(bool))
		time.Sleep(3500 * time.Millisecond)
	}
	away()
	t.Run("FullScreen", func(t *testing.T) { tools(t, "full") })

	// Every screen shows an app full screen, as the user's three mostly do: no desktop shows
	// anywhere for the agent's window to go on. Releasing any prior key hold on Chrome before
	// creating the unfocused staged window lets Chrome accept it as its main/key window
	// afterwards (Chrome for Testing 154, macOS 27.2, 2026-12-19), so pictures, real keys,
	// switching back to an earlier staged tab, and window clicks all work undisturbed.
	t.Run("EveryScreen", func(t *testing.T) {
		screens, _ := platform.Screens()
		app := fixtureApp("EvalNotes", "notes.swift")
		for i, sc := range screens {
			if originX >= sc.X && originX < sc.X+sc.W && originY >= sc.Y && originY < sc.Y+sc.H {
				continue
			}
			state := filepath.Join(work, fmt.Sprintf("notes-screen-%d.json", i))
			launchEnv(t, []string{"UCU_TEST_FULLSCREEN=1"}, app, app+"/Contents/MacOS/EvalNotes "+state, state,
				ftoa(sc.X+80), ftoa(sc.Y+80), "460", "380")
		}
		for deadline := time.Now().Add(8 * time.Second); len(platform.DesktopScreens()) > 0; time.Sleep(200 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("screens still show a desktop: %v", platform.DesktopScreens())
			}
		}
		away()
		first := tools(t, "every")
		// A second tab staged right after, while the first tab's key hold is still active.
		tools(t, "every2")
		// Keys still reach the first staged tab after switching away to the second.
		call(t, "browser_key", map[string]any{"tab_id": first, "key": "j"})
		if c := boardColor(t, first); c != "blue" {
			t.Errorf("after second j the first board pictured %s, not blue", c)
		}
		// A direct window click on a fresh unstaged tab in the user's full-screen window.
		mx, my := platform.MouseLocation()
		page := call(t, "browser_open", map[string]any{"url": webURL + "?host=every-unstaged"})
		unstaged := openedTab(t, page)
		if out, ok := callMaybe(t, "browser_click", map[string]any{"tab_id": unstaged, "element": webElement(t, page, "button", "Increment"), "mode": "window"}); !ok {
			t.Errorf("unstaged window click: %s", out)
		}
		eventually(t, "the unstaged click", func() bool { return events.count("every-unstaged", "click") == 1 })
		wins, _ := platform.Windows(standIn)
		on := false
		for _, w := range wins {
			on = on || w.ID == standWin.ID && w.Onscreen
		}
		if platform.FrontmostPID() != standIn || !on {
			t.Error("the user's app is no longer in front after unstaged click")
		}
		if x, y := platform.MouseLocation(); x != mx || y != my {
			t.Error("the pointer moved during unstaged click")
		}
	})
}

// sendKeys has the agent close the board's dialog and press j through the tab's window, then
// click a link through it: each arrives as the user's own would.
func sendKeys(t *testing.T, run string, mine int) {
	t.Helper()
	if out, ok := callMaybe(t, "browser_key", map[string]any{"tab_id": mine, "key": "Escape"}); !ok {
		t.Fatalf("keys: %s", out)
	}
	eventually(t, "the dialog to close", func() bool { return reported(run, "closed") != nil })
	call(t, "browser_key", map[string]any{"tab_id": mine, "key": "j"})
	eventually(t, "the key", func() bool { ev := reported(run, "key"); return ev != nil && ev["key"] == "j" && ev["trusted"] == true })
	if c := boardColor(t, mine); c != "green" {
		t.Errorf("after j the board pictured %s, not green", c)
	}
	page := call(t, "browser_read", map[string]any{"tab_id": mine})
	if out, ok := callMaybe(t, "browser_click", map[string]any{"tab_id": mine, "element": webElement(t, page, "link", "笔记"), "mode": "window"}); !ok {
		t.Errorf("click through the window: %s", out)
	}
	eventually(t, "the click", func() bool { ev := reported(run, "clicked"); return ev != nil && ev["trusted"] == true })
}
