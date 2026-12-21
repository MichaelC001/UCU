//go:build e2e

package e2e

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func launchPopup(t *testing.T, x, y float64) (string, int) {
	app := fixtureApp("EvalPopup", "popup.swift")
	statePath := filepath.Join(work, fmt.Sprintf("popup-%d.json", time.Now().UnixNano()))
	pid, _ := launch(t, app, app+"/Contents/MacOS/EvalPopup "+statePath, statePath,
		ftoa(x), ftoa(y), "360", "180")
	return statePath, pid
}

// TestCoveredPopupSilentSelect verifies that setting a covered native NSPopUpButton to an
// ASCII-alphanumeric option uses silent type-ahead without opening the menu or stealing
// focus.
func TestCoveredPopupSilentSelect(t *testing.T) {
	statePath, pid := launchPopup(t, originX, originY)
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

// TestUnownedPopupHostLookup verifies that passing an unowned popup/popover window id
// (outside normal layer-0 AXWindows) resolves back to its host main window instead of
// failing with "no window matching".
func TestUnownedPopupHostLookup(t *testing.T) {
	statePath, pid := launchPopup(t, originX, originY)
	since := time.Now()
	app := strconv.Itoa(pid)

	st := getState(t, app)
	btn := st.find(t, "button", "Show Popover")
	call(t, "click", map[string]any{"app": app, "element": btn.ID})
	eventually(t, "popover opened", eq(statePath, "popoverOpen", true))

	var popWid, mainWid int
	eventually(t, "popover window id reported", func() bool {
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
	if !strings.Contains(out, wantNote) && !strings.Contains(out, "Apply Popover") {
		t.Fatalf("expected popup window %d to resolve to host %d or show popover content, got:\n%s", popWid, mainWid, out)
	}
	t.Logf("resolved popup %d -> main %d:\n%s", popWid, mainWid, strings.SplitN(out, "\n", 6)[0])

	assertUndisturbed(t, since, []int{pid}, nil)
}
