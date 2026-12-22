//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ucu/internal/platform"
)

func launchPopup(t *testing.T, x, y float64, extra ...string) (string, int, platform.Window) {
	app := fixtureApp("EvalPopup", "popup.swift")
	statePath := filepath.Join(work, fmt.Sprintf("popup-%d.json", time.Now().UnixNano()))
	cmdArgs := append([]string{statePath, ftoa(x), ftoa(y), "360", "200"}, extra...)
	pid, win := launch(t, app, app+"/Contents/MacOS/EvalPopup "+statePath, cmdArgs...)
	return statePath, pid, win
}

func callExpectErr(t *testing.T, tool string, args map[string]any) (string, error) {
	t.Helper()
	b, _ := json.Marshal(args)
	out, err := exec.Command(ucuBin, "call", tool, string(b)).CombinedOutput()
	return string(out), err
}

// TestCoveredPopupSilentSelect verifies that setting a covered native NSPopUpButton to an
// ASCII-alphanumeric option uses silent type-ahead without opening the menu or stealing
// focus.
func TestCoveredPopupSilentSelect(t *testing.T) {
	statePath, pid, _ := launchPopup(t, originX, originY)
	// Cover EvalPopup with a separate process's window at the exact same position.
	_, coverPID, _ := launchNotes(t)
	since := time.Now()
	app := strconv.Itoa(pid)

	st := getState(t, app)
	fruit := st.find(t, "popup", "Fruit")

	call(t, "set_value", map[string]any{"app": app, "element": fruit.ID, "value": "Cherry"})
	eventually(t, "selected Cherry silently", eq(statePath, "selected", "Cherry"))
	if got := fmt.Sprint(readJSON(statePath)["menuOpens"]); got != "0" {
		t.Fatalf("expected menuOpens == 0 for silent covered selection, got %s", got)
	}

	call(t, "set_value", map[string]any{"app": app, "element": fruit.ID, "value": "Delta"})
	eventually(t, "selected Delta silently", eq(statePath, "selected", "Delta"))
	if got := fmt.Sprint(readJSON(statePath)["menuOpens"]); got != "0" {
		t.Fatalf("expected menuOpens == 0 after second silent selection, got %s", got)
	}

	assertUndisturbed(t, since, []int{pid, coverPID}, nil)
}

// TestCoveredPopupFocusRefusedDoesNotCorruptTextField verifies that when another text
// field refuses to yield keyboard focus, setting a covered native NSPopUpButton never
// types the option's prefix into that text field.
func TestCoveredPopupFocusRefusedDoesNotCorruptTextField(t *testing.T) {
	statePath, pid, _ := launchPopup(t, originX, originY, "--sticky-field")
	_, coverPID, _ := launchNotes(t)
	since := time.Now()
	app := strconv.Itoa(pid)

	st := getState(t, app)
	sticky := st.find(t, "textfield", "Sticky")
	// Make the sticky field's editor active with "KEEP_ME" selected so it holds focus.
	call(t, "click", map[string]any{"app": app, "element": sticky.ID})
	call(t, "press_key", map[string]any{"app": app, "key": "cmd+a"})
	fruit := st.find(t, "popup", "Fruit")

	out, err := callExpectErr(t, "set_value", map[string]any{"app": app, "element": fruit.ID, "value": "Cherry"})
	after := readJSON(statePath)
	t.Logf("after set_value with sticky field: err=%v out=%s state=%v", err, strings.SplitN(out, "\n", 4)[0], after)
	if got := fmt.Sprint(after["stickyText"]); got != "KEEP_ME" {
		t.Fatalf("sticky text field was corrupted by popup type-ahead: got %q, want %q", got, "KEEP_ME")
	}
	if got := fmt.Sprint(after["menuOpens"]); got != "0" {
		t.Fatalf("expected menuOpens == 0, got %s", got)
	}
	if got := fmt.Sprint(after["fallbackPresses"]); got == "0" && !strings.Contains(out, "the user is typing or using the mouse") {
		t.Fatalf("expected silent select to fall back to menu-open AXPress, got fallbackPresses=0 out=%s", out)
	}

	assertUndisturbed(t, since, []int{pid, coverPID}, nil)
}

// TestUnownedPopupHostLookup verifies both:
//  1. Reading a popover window id still returns its content and host main window note.
//  2. For a popup-level window not listed among layer-0 windows, reading borrows its host
//     main window while manage_window (move, resize, close) refuses and preserves mainWid.
func TestUnownedPopupHostLookup(t *testing.T) {
	// Part 1: standard NSPopover content reading is preserved.
	statePath1, pid1, _ := launchPopup(t, originX, originY)
	since := time.Now()
	app1 := strconv.Itoa(pid1)

	st1 := getState(t, app1)
	call(t, "click", map[string]any{"app": app1, "element": st1.find(t, "button", "Show Popover").ID})
	eventually(t, "popover opened", eq(statePath1, "popoverOpen", true))
	var popWid1, mainWid1 int
	eventually(t, "popover window id reported", func() bool {
		m := readJSON(statePath1)
		if v, ok := m["popoverWid"].(float64); ok && v > 0 {
			popWid1 = int(v)
		}
		if v, ok := m["mainWid"].(float64); ok && v > 0 {
			mainWid1 = int(v)
		}
		return popWid1 > 0 && mainWid1 > 0 && popWid1 != mainWid1
	})
	out1 := call(t, "get_app_state", map[string]any{"app": app1, "window": strconv.Itoa(popWid1), "screenshot": false})
	if !strings.Contains(out1, "Apply Popover") {
		t.Fatalf("expected popover content \"Apply Popover\" when reading popup %d, got:\n%s", popWid1, out1)
	}

	// Part 2: popup-level window outside layer-0 borrows host only for reading; manage_window
	// refuses to redirect move, resize, or close to the host main window.
	statePath, pid, _ := launchPopup(t, originX+380, originY, "--floating-popover")
	app := strconv.Itoa(pid)

	st := getState(t, app)
	btn := st.find(t, "button", "Show Popover")
	call(t, "click", map[string]any{"app": app, "element": btn.ID})
	eventually(t, "floating popover opened", eq(statePath, "popoverOpen", true))

	var popWid, mainWid int
	eventually(t, "floating popover window id reported", func() bool {
		m := readJSON(statePath)
		if v, ok := m["popoverWid"].(float64); ok && v > 0 {
			popWid = int(v)
		}
		if v, ok := m["mainWid"].(float64); ok && v > 0 {
			mainWid = int(v)
		}
		return popWid > 0 && mainWid > 0 && popWid != mainWid
	})

	out := call(t, "get_app_state", map[string]any{"app": app, "window": strconv.Itoa(popWid), "screenshot": false})
	wantNote := fmt.Sprintf("belongs to main window %d", mainWid)
	if !strings.Contains(out, wantNote) {
		t.Fatalf("expected popup window %d to note %q, got:\n%s", popWid, wantNote, out)
	}
	t.Logf("resolved floating popup %d -> main %d:\n%s", popWid, mainWid, strings.SplitN(out, "\n", 6)[0])

	before := readJSON(statePath)
	for _, tc := range []map[string]any{
		{"app": app, "window": strconv.Itoa(popWid), "action": "move", "x": originX + 500, "y": originY + 80},
		{"app": app, "window": strconv.Itoa(popWid), "action": "resize", "width": 520, "height": 340},
		{"app": app, "window": strconv.Itoa(popWid), "action": "close"},
	} {
		mout, merr := callExpectErr(t, "manage_window", tc)
		if merr == nil {
			t.Fatalf("manage_window %v on popup %d succeeded instead of refusing:\n%s", tc["action"], popWid, mout)
		}
		t.Logf("manage_window %v on popup %d refused: %s", tc["action"], popWid, strings.TrimSpace(mout))
	}
	after := readJSON(statePath)
	if after["mainClosed"] == true {
		t.Fatalf("main window %d was closed when closing popup %d", mainWid, popWid)
	}
	if after["mainX"] != before["mainX"] || after["mainY"] != before["mainY"] ||
		after["mainW"] != before["mainW"] || after["mainH"] != before["mainH"] {
		t.Fatalf("main window %d frame changed from (%v,%v %vx%v) to (%v,%v %vx%v)",
			mainWid, before["mainX"], before["mainY"], before["mainW"], before["mainH"],
			after["mainX"], after["mainY"], after["mainW"], after["mainH"])
	}

	assertUndisturbed(t, since, []int{pid1, pid}, nil)
}
