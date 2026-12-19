//go:build e2e

package e2e

import (
	"fmt"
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
// changes, so the Mac has to be free.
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
		for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			wins, _ := platform.Windows(pid)
			shown := false
			for _, w := range wins {
				shown = shown || w.Title != "" && w.Onscreen
			}
			if !shown && platform.FrontmostPID() == standIn {
				return
			}
		}
		t.Fatal("the browser is still on the user's desktop")
	}
	tools := func(t *testing.T, run string) {
		mx, my := platform.MouseLocation()
		mine := openedTab(t, call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "board", run)}))
		eventually(t, "the agent's page", func() bool { return events.count(run, "load") == 1 })
		if out, ok := callMaybe(t, "browser_show", map[string]any{"tab_id": mine}); !ok {
			t.Errorf("not shown in its window: %s", out)
		}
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
	}

	away()
	t.Run("Windows", func(t *testing.T) { tools(t, "windows") })
	for _, w := range windows {
		user.eval(t, fmt.Sprintf(`chrome.windows.update(%d, { state: "fullscreen" }).then(() => true)`, w), new(bool))
		time.Sleep(2500 * time.Millisecond)
	}
	away()
	t.Run("FullScreen", func(t *testing.T) { tools(t, "full") })
}
