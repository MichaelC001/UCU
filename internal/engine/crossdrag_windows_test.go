package engine

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ucu/internal/platform"
)

//go:embed testdata/dropform.ps1
var dropFormScript []byte

type dropFormState struct {
	DroppedFiles []string `json:"droppedFiles"`
	DroppedText  string   `json:"droppedText"`
	PastedFiles  []string `json:"pastedFiles"`
	Enters       int      `json:"enters"`
}

func readDropState(path string) (s dropFormState) {
	b, _ := os.ReadFile(path)
	// PowerShell 5.1 UTF8 adds a BOM.
	b = []byte(strings.TrimPrefix(string(b), "\xef\xbb\xbf"))
	_ = json.Unmarshal(b, &s)
	return s
}

// TestCrossWindowDragOnWindows verifies dragging a real file from File Explorer into a
// separate .NET drop target window with the real pointer, restoring user foreground and
// pointer, and refusing when the destination is covered.
func TestCrossWindowDragOnWindows(t *testing.T) {
	e, call := testEngine(t)
	origX, origY := platform.MouseLocation()
	origPID, origWin := platform.FrontmostPID(), platform.KeyboardWindow()
	t.Cleanup(func() {
		platform.WarpMouse(origX, origY)
		_ = platform.Activate(origPID, origWin)
	})

	dir := t.TempDir()
	folderName := fmt.Sprintf("ucu-xdrag-%d", time.Now().UnixNano()%1e6)
	folder := filepath.Join(dir, folderName)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	const sampleName = "ucu-drag-sample.txt"
	if err := os.WriteFile(filepath.Join(folder, sampleName), []byte("cross-window drag\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	call("open_app", map[string]any{"app": folder})
	var expPID int
	var expWin uint32
	if !within(10*time.Second, func() bool {
		for _, a := range explorers(t) {
			wins, _ := platform.Windows(a.PID)
			for _, w := range wins {
				if strings.Contains(w.Title, folderName) {
					expPID, expWin = a.PID, w.ID
					return true
				}
			}
		}
		return false
	}) {
		t.Fatalf("Explorer window for %s did not open", folder)
	}
	wasExp := windowSize(expPID, expWin)
	t.Cleanup(func() {
		_ = platform.AXWindow(expPID, expWin, "resize", 0, 0, max(wasExp.W, 1280), max(wasExp.H, 860))
		_ = platform.AXWindow(expPID, expWin, "close", 0, 0, 0, 0)
	})
	if platform.AXWindowMinimized(expPID, expWin) {
		_ = platform.AXWindow(expPID, expWin, "unminimize", 0, 0, 0, 0)
		within(3*time.Second, func() bool { return !platform.AXWindowMinimized(expPID, expWin) })
	}
	screenW, screenH := 1920.0, 1080.0
	if screens, serr := platform.Screens(); serr == nil && len(screens) > 0 {
		screenW, screenH = screens[0].W, screens[0].H
	}
	expW := min(1150.0, screenW*0.44)
	expH := min(860.0, screenH*0.55)
	_ = platform.AXWindow(expPID, expWin, "move", 40, 60, 0, 0)
	_ = platform.AXWindow(expPID, expWin, "resize", 0, 0, expW, expH)
	time.Sleep(250 * time.Millisecond)

	dropX := expW + 120
	drop := showForm(t, dropFormScript, "ucu drop target", "-X", "760", "-Y", "80")
	_ = platform.AXWindow(drop.pid, drop.window, "move", dropX, 80, 0, 0)
	user := startForm(t)
	_ = platform.AXWindow(user.pid, user.window, "move", 80, min(expH+100, screenH-420), 0, 0)
	bringFront(t, user.pid, user.window)
	userWin := windowSize(user.pid, user.window)
	platform.WarpMouse(userWin.X+100, userWin.Y+100)
	time.Sleep(1200 * time.Millisecond) // satisfy user idle before foreground drag

	// Find the file item in Explorer.
	var fileID int
	if !within(5*time.Second, func() bool {
		snap, err := platform.AXSnapshot(expPID, expWin, 2000, 0, 0)
		if err != nil {
			return false
		}
		for _, n := range snap.Nodes {
			if (n.Label == sampleName || strings.HasPrefix(n.Label, strings.TrimSuffix(sampleName, ".txt"))) && n.W > 0 && n.H > 0 {
				fileID = n.ID
				return true
			}
		}
		return false
	}) {
		t.Fatalf("could not find %s in Explorer", sampleName)
	}
	dropSnap, err := platform.AXSnapshot(drop.pid, drop.window, 500, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var dropID int
	for _, n := range dropSnap.Nodes {
		if strings.Contains(n.Label, "Drop") && n.W > 0 && n.H > 0 {
			dropID = n.ID
			break
		}
	}
	if dropID == 0 {
		t.Fatalf("drop target label not found in %+v", dropSnap.Nodes)
	}

	raw, _ := json.Marshal(map[string]any{
		"app": fmt.Sprint(expPID), "window": fmt.Sprint(expWin),
		"from_element": fileID,
		"to_app":       fmt.Sprint(drop.pid), "to_window": fmt.Sprint(drop.window),
		"to_element": dropID,
		"screenshot": false,
	})
	res := e.Call("test", "test", "drag", raw)
	t.Logf("cross-window drag result (isErr=%v):\n%s", res.IsError, res.Text)
	if res.IsError {
		t.Fatalf("cross-window drag failed: %s", res.Text)
	}
	if !within(3*time.Second, func() bool {
		st := readDropState(drop.state)
		for _, f := range st.DroppedFiles {
			if strings.HasSuffix(strings.ToLower(f), sampleName) {
				return true
			}
		}
		return false
	}) {
		t.Errorf("drop target did not receive %s; state=%+v", sampleName, readDropState(drop.state))
	}
	if !strings.Contains(res.Text, "Source (") || !strings.Contains(res.Text, "Destination (") {
		t.Errorf("result should report both source and destination:\n%s", res.Text)
	}
	if platform.ModifiersHeld() != 0 {
		t.Errorf("modifiers left held: %#x", platform.ModifiersHeld())
	}
	if !within(2*time.Second, func() bool { return platform.KeyboardWindow() == user.window }) {
		t.Errorf("user foreground window was not restored")
	}

	// Covered destination must be refused before pressing.
	dropWin := windowSize(drop.pid, drop.window)
	_ = platform.AXWindow(expPID, expWin, "move", max(0.0, dropWin.X-40), max(0.0, dropWin.Y-20), 0, 0)
	time.Sleep(1200 * time.Millisecond)
	res2 := e.Call("test", "test", "drag", raw)
	t.Logf("covered destination result (isErr=%v): %s", res2.IsError, res2.Text)
	if !res2.IsError || !strings.Contains(res2.Text, "covered") {
		t.Errorf("expected covered refusal, got isErr=%v text=%q", res2.IsError, res2.Text)
	}
}

// TestClipboardFilePasteOnWindows verifies putting a file on the clipboard via PowerShell
// Set-Clipboard -Path and pasting it into a background window with Ctrl+V without taking
// the foreground.
func TestClipboardFilePasteOnWindows(t *testing.T) {
	_, call := testEngine(t)
	origPID, origWin := platform.FrontmostPID(), platform.KeyboardWindow()
	t.Cleanup(func() { _ = platform.Activate(origPID, origWin) })

	sample := filepath.Join(t.TempDir(), "ucu-clip-sample.txt")
	if err := os.WriteFile(sample, []byte("hello from Set-Clipboard\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	drop := showForm(t, dropFormScript, "ucu drop target", "-X", "760", "-Y", "80")
	user := startForm(t)
	bringFront(t, user.pid, user.window)

	ps := exec.Command("powershell.exe", "-NoProfile", "-Command", fmt.Sprintf("Set-Clipboard -Path '%s'", strings.ReplaceAll(sample, "'", "''")))
	if out, err := ps.CombinedOutput(); err != nil {
		t.Fatalf("Set-Clipboard -Path failed: %v\n%s", err, out)
	}

	fronts, stop := watchFront()
	call("press_key", onWindow(drop.pid, drop.window, map[string]any{"key": "ctrl+v"}))
	stop()

	if !within(3*time.Second, func() bool {
		st := readDropState(drop.state)
		for _, f := range st.PastedFiles {
			if strings.HasSuffix(strings.ToLower(f), "ucu-clip-sample.txt") {
				return true
			}
		}
		return false
	}) {
		t.Errorf("background Ctrl+V did not paste file; state=%+v", readDropState(drop.state))
	}
	neverInFront(t, *fronts, drop.window)
}
