//go:build e2e

package e2e

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"ucu/internal/platform"
)

// A picture of a page, and keys the page takes as a person's, in a browser on the screen: the
// agent's tab shows in a window of its own behind the user's for them. The board's color is
// drawn anew every frame and told by nothing but the picture, so a picture of a window the
// browser stopped drawing keeps the old color. Nothing comes in front or moves the pointer,
// but the windows show on the screen, so the Mac has to be free.
func TestPagePicture(t *testing.T) {
	needsFocus(t)
	user := linkExtension(t, "picture-profile", "--no-startup-window")
	var theirs struct{ Tab, Window int }
	user.eval(t, fmt.Sprintf(`chrome.windows.create({ url: %q, focused: false, left: %d, top: %d, width: 900, height: 700 }).then((w) => ({ tab: w.tabs[0].id, window: w.id }))`,
		pageURL("127.0.0.1", "board", "theirs"), int(originX)+40, int(originY)+40), &theirs)
	eventually(t, "the user's page", func() bool { return events.count("theirs", "load") == 1 })
	var behind int
	user.eval(t, fmt.Sprintf(`chrome.tabs.create({ url: %q, active: false, windowId: %d }).then((tab) => tab.id)`,
		pageURL("127.0.0.1", "notice", "behind"), theirs.Window), &behind)
	eventually(t, "the user's other page", func() bool { return events.count("behind", "load") == 1 })
	standInForUser(t)
	front := platform.FrontmostPID()
	mx, my := platform.MouseLocation()
	undisturbed := func(t *testing.T) {
		t.Helper()
		if platform.FrontmostPID() != front {
			t.Error("the user's app is no longer in front")
		}
		if x, y := platform.MouseLocation(); x != mx || y != my {
			t.Error("the pointer moved")
		}
	}

	out := call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "board", "mine")})
	m := regexp.MustCompile(`Tab (\d+):`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no tab opened:\n%s", out)
	}
	mine, _ := strconv.Atoi(m[1])

	t.Run("OwnTab", func(t *testing.T) {
		if c := boardColor(t, mine); c != "red" {
			t.Errorf("the board pictured %s, not red", c)
		}
		var away bool
		user.eval(t, fmt.Sprintf(`chrome.tabs.get(%d).then((tab) => tab.windowId !== %d)`, mine, theirs.Window), &away)
		if !away {
			t.Error("the agent's tab did not go to a window of its own")
		}
		undisturbed(t)
	})

	t.Run("Keys", func(t *testing.T) {
		call(t, "browser_key", map[string]any{"tab_id": mine, "key": "Escape"})
		// Only the browser closes a modal dialog on Escape: a key made in the page does not.
		eventually(t, "the dialog to close", func() bool { return reported("mine", "closed") != nil })
		call(t, "browser_key", map[string]any{"tab_id": mine, "key": "j"})
		eventually(t, "the key", func() bool { ev := reported("mine", "key"); return ev != nil && ev["key"] == "j" })
		if ev := reported("mine", "key"); ev["trusted"] != true {
			t.Errorf("the page took the key as made by a script: %v", ev)
		}
		if c := boardColor(t, mine); c != "green" {
			t.Errorf("after j the board pictured %s, not green", c)
		}
		call(t, "browser_key", map[string]any{"tab_id": mine, "key": "pagedown"})
		eventually(t, "the page to scroll", func() bool { ev := reported("mine", "scrolled"); return ev != nil && ev["y"].(float64) > 0 })
		// Given an element, the keys go to the region it is in, not to the page.
		page := call(t, "browser_read", map[string]any{"tab_id": mine})
		call(t, "browser_key", map[string]any{"tab_id": mine, "key": "pagedown", "element": webElement(t, page, "link", "笔记")})
		eventually(t, "the notes to scroll", func() bool { ev := reported("mine", "notes"); return ev != nil && ev["y"].(float64) > 0 })
		if reported("theirs", "key") != nil {
			t.Error("a key reached the user's page")
		}
		undisturbed(t)
	})

	// The same from a program: a real key and a picture of the page, with no window of the tab's
	// asked for. 0.4.6: "a tab has no press", "a tab has no screenshot".
	t.Run("Program", func(t *testing.T) {
		out := call(t, "run_script", map[string]any{"code": fmt.Sprintf(`const t = tab(%d); t.press("j"); t.screenshot();`, mine)})
		eventually(t, "the key", func() bool { ev := reported("mine", "key"); return ev != nil && ev["color"] == float64(2) && ev["trusted"] == true })
		if n := strings.Count(out, "Screenshot: "); n != 1 {
			t.Errorf("the program sends one picture with its result, not %d:\n%s", n, out)
		}
		if c := boardColor(t, mine); c != "blue" {
			t.Errorf("after j the board pictured %s, not blue", c)
		}
		undisturbed(t)
	})

	t.Run("UsersTabs", func(t *testing.T) {
		var before int
		user.eval(t, fmt.Sprintf(`chrome.tabs.query({ windowId: %d }).then((tabs) => tabs.length)`, theirs.Window), &before)
		if c := boardColor(t, theirs.Tab); c != "red" {
			t.Errorf("the user's board pictured %s, not red", c)
		}
		out, ok := callMaybe(t, "browser_read", map[string]any{"tab_id": behind, "screenshot": true})
		if ok || !strings.Contains(out, "the user's") {
			t.Errorf("a tab of the user's that does not show is pictured or not refused as theirs:\n%s", out)
		}
		var after int
		var active int
		user.eval(t, fmt.Sprintf(`chrome.tabs.query({ windowId: %d }).then((tabs) => tabs.length)`, theirs.Window), &after)
		user.eval(t, fmt.Sprintf(`chrome.tabs.query({ windowId: %d, active: true }).then((tabs) => tabs[0].id)`, theirs.Window), &active)
		if after != before || active != theirs.Tab {
			t.Error("the user's window changed")
		}
		undisturbed(t)
	})
}

// boardColor pictures the tab and names the color in the middle of the board.
func boardColor(t *testing.T, tab int) string {
	t.Helper()
	out := call(t, "browser_read", map[string]any{"tab_id": tab, "screenshot": true})
	m := regexp.MustCompile(`Screenshot: (\S+)`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no picture:\n%s", out)
	}
	f, err := os.Open(m[1])
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return colorName(img, 150, 100)
}

func colorName(img image.Image, x, y int) string {
	r, g, b, _ := img.At(x, y).RGBA()
	switch {
	case r > 0xc000 && g < 0x4000 && b < 0x4000:
		return "red"
	case g > 0x9000 && r < 0x4000 && b < 0x4000:
		return "green"
	case b > 0xc000 && r < 0x4000 && g < 0x4000:
		return "blue"
	}
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}
