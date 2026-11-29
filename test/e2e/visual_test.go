//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// TestCursorDemo records the agent cursor gliding between two windows and writes a
// contact sheet to bin/cursor-motion.png for review. Opt in with UCU_E2E_RECORD=1.
func TestCursorDemo(t *testing.T) {
	if os.Getenv("UCU_E2E_RECORD") != "1" {
		t.Skip("set UCU_E2E_RECORD=1 to record the cursor demo")
	}
	_, notesPID, _ := launchNotes(t)
	_, calcPID, _ := launchCalc(t, originX+480, originY)
	notes, calcApp := strconv.Itoa(notesPID), strconv.Itoa(calcPID)
	ns, cs := getState(t, notes), getState(t, calcApp)

	movie := filepath.Join(work, "cursor.mov")
	region := fmt.Sprintf("%d,%d,%d,%d", int(originX)-10, int(originY)-10, 780, 460)
	rec := exec.Command("screencapture", "-x", "-v", "-V", "9", "-R", region, movie)
	if err := rec.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	call(t, "click", map[string]any{"app": notes, "element": ns.find(t, "button", "Add").ID})
	call(t, "click", map[string]any{"app": calcApp, "element": cs.find(t, "button", "7").ID})
	call(t, "click", map[string]any{"app": calcApp, "element": cs.find(t, "button", "=").ID})
	call(t, "type_text", map[string]any{"app": notes, "element": ns.find(t, "textarea", "Body").ID, "text": "hi"})
	call(t, "click", map[string]any{"app": calcApp, "element": cs.find(t, "button", "1").ID})
	if err := rec.Wait(); err != nil {
		t.Fatalf("recording: %v", err)
	}

	tool := filepath.Join(work, "frames")
	if out, err := exec.Command("swiftc", "-O", filepath.Join(root, "test/visual/frames.swift"), "-o", tool).CombinedOutput(); err != nil {
		t.Fatalf("swiftc frames: %v %s", err, out)
	}
	sheet := filepath.Join(root, "bin", "cursor-motion.png")
	out, err := exec.Command(tool, movie, sheet, "20", "1", "6", "8").CombinedOutput()
	if err != nil {
		t.Fatalf("frames: %v %s", err, out)
	}
	_ = os.Rename(movie, filepath.Join(root, "bin", "cursor-motion.mov"))
	t.Logf("%s", out)
}
