package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"ucu/internal/platform"
)

// Sublime Text acts where the user's own pointer is, whatever place a click names: a click sent
// to line 4 selected the line under the pointer, the text typed next replaced it, and both were
// "confirmed" (2026-12-12). UCU_TEST_SUBLIME is the sublime_text.exe to use when it is not
// installed; it runs in safe mode, which has settings of its own and begins with a notice. A
// Return for that notice went into the text under it, and Ctrl+W under its question whether to
// save asked once more (2026-12-12).
func TestSublimeTextInBackground(t *testing.T) {
	program := os.Getenv("UCU_TEST_SUBLIME")
	if program == "" {
		program = filepath.Join(os.Getenv("ProgramFiles"), "Sublime Text", "sublime_text.exe")
	}
	if _, err := os.Stat(program); err != nil {
		t.Skip("Sublime Text is not installed; name its sublime_text.exe in UCU_TEST_SUBLIME")
	}
	e, call := testEngine(t)
	other := startForm(t)
	path := filepath.Join(t.TempDir(), "ucu lines.txt")
	lines := strings.Repeat("a line of its own\n", 100)
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(program, "--safe-mode", "--new-window", path)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	var win platform.Window
	if !within(30*time.Second, func() bool {
		wins, _ := platform.Windows(pid)
		for _, w := range wins {
			if strings.Contains(w.Title, "ucu lines") {
				win = w
			}
		}
		return win.ID != 0
	}) {
		t.Fatal("Sublime Text did not open the file in a window of its own")
	}
	class := func(wid uint32) string {
		name := make([]uint16, 256)
		n, _ := windows.GetClassName(windows.HWND(wid), &name[0], int32(len(name)))
		return windows.UTF16ToString(name[:n])
	}
	t.Logf("the class of its window is %q", class(win.ID))
	dialogs := func() (found []platform.Window) {
		wins, _ := platform.Windows(pid)
		for _, w := range wins {
			if class(w.ID) == "#32770" {
				found = append(found, w)
			}
		}
		return found
	}
	back := func() {
		t.Helper()
		_ = platform.Activate(other.pid, other.window)
		if !within(3*time.Second, func() bool { return platform.KeyboardWindow() == other.window }) {
			t.Fatal("the window that stands for the user's did not come to the front")
		}
	}
	do := func(tool string, args map[string]any) string {
		t.Helper()
		return call(tool, onWindow(pid, win.ID, args))
	}
	refused := func(why, tool string, args map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(onWindow(pid, win.ID, args))
		r := e.Call("test", "test", tool, raw)
		t.Logf("%s: %s", tool, r.Text)
		if !r.IsError || !strings.Contains(r.Text, why) {
			t.Errorf("%s %v was not refused with %q", tool, args, why)
		}
	}
	answer := func(d platform.Window, key string) {
		t.Helper()
		call("press_key", onWindow(pid, d.ID, map[string]any{"key": key}))
		if !within(5*time.Second, func() bool { return len(dialogs()) == 0 }) {
			t.Fatalf("%s did not close %q", key, d.Title)
		}
	}
	win = windowSize(pid, win.ID)
	x, y := NewView(win.X, win.Y, win.W, win.H).ToPixel(win.X+win.W/2, win.Y+win.H/2)
	if within(10*time.Second, func() bool { return len(dialogs()) > 0 }) {
		// What was in front once leaves the focus behind.
		_ = platform.Activate(pid, win.ID)
		time.Sleep(time.Second)
		back()
		refused("until window", "press_key", map[string]any{"key": "Return"})
		refused("until window", "click", map[string]any{"x": x, "y": y, "foreground": true})
		answer(dialogs()[0], "Return") // the text is as it was, or the file is not below
	} else {
		t.Log("it began without a notice")
	}
	back()
	holds := func(is func(text string) bool, want string) {
		t.Helper()
		do("press_key", map[string]any{"key": "ctrl+s"})
		var got []byte
		if !within(5*time.Second, func() bool {
			got, _ = os.ReadFile(path)
			return is(string(got))
		}) {
			t.Errorf("the file begins with %q, want %s", got[:min(len(got), 80)], want)
		}
	}

	fronts, stop := watchFront()
	defer stop()
	do("press_key", map[string]any{"key": "ctrl+Home"})
	for tool, args := range map[string]map[string]any{
		"click":  {"x": x, "y": y},
		"scroll": {"x": x, "y": y, "direction": "down", "amount": 3},
		"drag":   {"from_x": x, "from_y": y, "to_x": x + 60, "to_y": y + 60},
	} {
		refused("the user's own pointer", tool, args)
	}
	// The caret is still where the keys put it, and nothing is selected.
	do("type_text", map[string]any{"text": "X"})
	holds(func(text string) bool { return text == "X"+lines }, "an X and the lines as they were")
	stop()
	neverInFront(t, *fronts, win.ID)

	do("type_text", map[string]any{"text": "Z"})
	do("press_key", map[string]any{"key": "ctrl+w"})
	if within(5*time.Second, func() bool { return len(dialogs()) == 1 }) {
		refused("until window", "press_key", map[string]any{"key": "ctrl+w"})
		time.Sleep(time.Second)
		if n := len(dialogs()); n != 1 {
			t.Errorf("it asks whether to save %d times, want once", n)
		}
		answer(dialogs()[0], "Escape")
	} else {
		t.Errorf("ctrl+w on changed text asked nothing: %d dialogs", len(dialogs()))
	}
	back()

	do("click", map[string]any{"x": x, "y": y, "foreground": true})
	do("type_text", map[string]any{"text": "Y"})
	holds(func(text string) bool {
		return len(text) == len(lines)+3 && strings.HasPrefix(text, "XZa line of its own\n") && strings.Contains(text, "Y")
	}, fmt.Sprintf("a Y in the line at %d,%d", x, y))
}
