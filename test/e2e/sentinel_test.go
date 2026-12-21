//go:build e2e

package e2e

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"ucu/internal/platform"
)

// TestSentinelBackgroundChecks exercises the expanded zero-disturbance sentinel
// (focus, activation, Z-order raise, clipboard, Space switch, input source, pointer)
// during a non-focus background session without touching the user's foreground.
func TestSentinelBackgroundChecks(t *testing.T) {
	statePath, pid, win := launchCalc(t, originX, originY)
	since := time.Now()
	app := strconv.Itoa(pid)

	st := getState(t, app)
	nine := st.find(t, "button", "9")
	call(t, "click", map[string]any{"app": app, "element": nine.ID})
	call(t, "click", map[string]any{"app": app, "element": st.find(t, "button", "+").ID})
	call(t, "click", map[string]any{"app": app, "element": st.find(t, "button", "3").ID})
	call(t, "click", map[string]any{"app": app, "element": st.find(t, "button", "=").ID})
	eventually(t, "9 + 3 = 12", eq(statePath, "display", "12"))

	note := st.find(t, "textfield", "Note")
	call(t, "set_value", map[string]any{"app": app, "element": note.ID, "value": "sentinel-ok"})
	eventually(t, "note committed", eq(statePath, "note", "sentinel-ok"))

	assertUndisturbed(t, since, []int{pid}, [][2]float64{toGlobal(win, st, nine.X, nine.Y)})
}

// TestSentinelDualUseTyping runs the "shared desktop" sentinel for unattended isolated VM
// runs (UCU_E2E_FOCUS=1): a foreground user window continuously receives real HID
// keystrokes while UCU operates a background window concurrently. Verifies zero dropped
// user characters, zero cross-window leakage, and all 8 zero-disturbance sentinel checks.
func TestSentinelDualUseTyping(t *testing.T) {
	needsFocus(t)
	userState, userPID, userWin := launchNotes(t)
	bgState, bgPID, bgWin := launchCalc(t, originX+480, originY)

	// Bring the simulated user's window to front and focus its text field.
	if err := platform.Activate(userPID, userWin.ID); err != nil {
		t.Fatalf("activate simulated user window: %v", err)
	}
	userApp := strconv.Itoa(userPID)
	nameField := getState(t, userApp).find(t, "textfield", "Name")
	call(t, "click", map[string]any{"app": userApp, "element": nameField.ID, "screenshot": false})
	eventually(t, "user window focused", func() bool {
		return platform.FrontmostPID() == userPID && platform.KeyboardPID() == userPID
	})

	since := time.Now()
	var wg sync.WaitGroup
	// Concurrently stream real keystrokes into the foreground "user" window.
	// Use static US-ANSI virtual keycodes rather than platform.Keymap(), because
	// ucu_keymap_json dispatches synchronously to the main Cocoa queue which is not
	// pumped in a Go test binary.
	const userWord = "user0123456789"
	usANSI := map[rune]int{
		'u': 32, 's': 1, 'e': 14, 'r': 15,
		'0': 29, '1': 18, '2': 19, '3': 20, '4': 21,
		'5': 23, '6': 22, '7': 26, '8': 28, '9': 25,
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for _, ch := range userWord {
			if code, ok := usANSI[ch]; ok {
				platform.HIDCombo(code, 0)
			}
			time.Sleep(120 * time.Millisecond)
		}
	}()

	// Concurrently run background UCU operations on EvalCalc.
	bgApp := strconv.Itoa(bgPID)
	bg := getState(t, bgApp)
	call(t, "click", map[string]any{"app": bgApp, "element": bg.find(t, "button", "4").ID, "screenshot": false})
	call(t, "click", map[string]any{"app": bgApp, "element": bg.find(t, "button", "+").ID, "screenshot": false})
	call(t, "click", map[string]any{"app": bgApp, "element": bg.find(t, "button", "5").ID, "screenshot": false})
	call(t, "click", map[string]any{"app": bgApp, "element": bg.find(t, "button", "=").ID, "screenshot": false})
	note := bg.find(t, "textfield", "Note")
	call(t, "set_value", map[string]any{"app": bgApp, "element": note.ID, "value": "bg-only", "screenshot": false})

	wg.Wait()
	eventually(t, "background calc display 9", eq(bgState, "display", "9"))
	eventually(t, "background note intact", eq(bgState, "note", "bg-only"))
	eventually(t, "user window kept every typed character", func() bool {
		got := fmt.Sprint(readJSON(userState)["field"])
		return got == userWord
	})
	if bgGot := fmt.Sprint(readJSON(bgState)["note"]); strings.Contains(bgGot, "user") {
		t.Errorf("user keystrokes leaked into background window: %q", bgGot)
	}

	assertUndisturbed(t, since, []int{bgPID}, [][2]float64{toGlobal(bgWin, bg, note.X, note.Y)})
}
