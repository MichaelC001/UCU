//go:build e2e

package e2e

import (
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"ucu/internal/platform"
)

// launchNotesElsewhere opens the AppKit fixture on a desktop the user is not looking at,
// without switching desktops. Skips when this Mac has no other desktop.
func launchNotesElsewhere(t *testing.T) (string, int, platform.Window) {
	t.Helper()
	statePath, pid, win := launchNotes(t, "UCU_TEST_OTHER_SPACE=1")
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			t.Skip("this Mac has no other desktop")
		}
		wins, _ := platform.Windows(pid)
		for _, w := range wins {
			if w.ID == win.ID && !w.Onscreen {
				return statePath, pid, w
			}
		}
	}
	t.Fatal("the window stayed on this desktop")
	return "", 0, platform.Window{}
}

// A window on a desktop the user is not looking at takes the same background input as one
// on this desktop: presses, pointer events and keys.
func TestOtherSpace(t *testing.T) {
	statePath, pid, win := launchNotesElsewhere(t)
	since := time.Now()
	app := strconv.Itoa(pid)
	st := getState(t, app)

	add := st.find(t, "button", "Add")
	call(t, "click", map[string]any{"app": app, "element": add.ID})
	eventually(t, "count 1 after element click", eq(statePath, "count", 1))

	// The canvas has no accessibility element, so only a routed pointer event reaches it.
	w, _ := pixelSize(st)
	scale := float64(w) / win.W
	cx, cy := w/2, int((win.H-38)*scale)
	out := call(t, "click", map[string]any{"app": app, "x": cx, "y": cy})
	t.Log(strings.SplitN(out, "\n", 2)[0])
	eventually(t, "canvas received a background mouse event", eq(statePath, "canvas", 1))

	body := st.find(t, "textarea", "Body")
	call(t, "click", map[string]any{"app": app, "x": body.X, "y": body.Y})
	call(t, "type_text", map[string]any{"app": app, "text": "far"})
	call(t, "press_key", map[string]any{"app": app, "key": "Return"})
	eventually(t, "body text and newline", eq(statePath, "text", "far\n"))
	// Select All is a command of the app's menu, which acts in its key window only.
	call(t, "press_key", map[string]any{"app": app, "key": "cmd+a"})
	call(t, "type_text", map[string]any{"app": app, "text": "all"})
	eventually(t, "select all, then typing replaced the text", eq(statePath, "text", "all"))
	call(t, "press_key", map[string]any{"app": app, "key": "cmd+i"})
	eventually(t, "count 2 after the menu's key equivalent", eq(statePath, "count", 2))

	assertUndisturbed(t, since, []int{pid}, nil)
}

// With every window on another desktop, the panel the app has focus in is the one meant,
// and takes clicks there. (System Settings lists its open panel behind its window there;
// this fixture's panel stays listed in front, so the order is not what this shows.)
func TestOtherSpacePanel(t *testing.T) {
	statePath, pid, win := launchNotes(t, "UCU_TEST_PANEL_OTHER_SPACE=1")
	app := strconv.Itoa(pid)
	call(t, "invoke_menu", map[string]any{"app": app, "path": "Fixture > Open Panel"})
	var panel platform.Window
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			t.Skip("this Mac has no other desktop")
		}
		wins, _ := platform.Windows(pid)
		moved := 0
		for _, w := range wins {
			if (w.ID == win.ID || w.Title == "Choose") && !w.Onscreen {
				moved++
				if w.Title == "Choose" {
					panel = w
				}
			}
		}
		if moved == 2 {
			break
		}
		panel = platform.Window{}
	}
	if panel.ID == 0 {
		t.Fatal("the window and its panel did not go to the other desktop")
	}
	out := call(t, "get_app_state", map[string]any{"app": app})
	if !strings.Contains(out, fmt.Sprintf("Window %d:", panel.ID)) {
		t.Fatalf("not the panel (%d; the window is %d):\n%s", panel.ID, win.ID, out)
	}
	call(t, "click", map[string]any{"app": app, "target": "Done"})
	eventually(t, "the panel closed", eq(statePath, "panel", false))
}
