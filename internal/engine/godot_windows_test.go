package engine

import (
	"embed"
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

//go:embed testdata/godot
var godotProject embed.FS

// Godot dropped ! " # $ % & ' ( - . from text typed in the background, "confirmed", and its
// small windows were on no list of windows; once it had been in front, keys did not get to
// them any more (2026-12-12). Its buttons take a press only with the real pointer over their
// window; an agent is told so. UCU_TEST_GODOT is the program file of Godot to use, the one
// without "console" in its name; it runs the project in testdata/godot, which writes down
// what its fields hold.
func TestGodotInBackground(t *testing.T) {
	program := os.Getenv("UCU_TEST_GODOT")
	if program == "" {
		t.Skip("name the program file of Godot in UCU_TEST_GODOT")
	}
	_, call := testEngine(t)
	other := startForm(t)
	root := t.TempDir()
	if err := os.CopyFS(root, godotProject); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(root, "out.json")
	cmd := exec.Command(program, "--path", filepath.Join(root, "testdata", "godot"))
	cmd.Env = append(os.Environ(), "UCU_GODOT_OUT="+out, "APPDATA="+root, "LOCALAPPDATA="+root)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); time.Sleep(time.Second) })
	opened := func(title string) (found platform.Window) {
		within(30*time.Second, func() bool {
			wins, _ := platform.Windows(pid)
			for _, w := range wins {
				if strings.Contains(w.Title, title) {
					found = w
				}
			}
			return found.ID != 0
		})
		return found
	}
	win := opened("ucu godot")
	if win.ID == 0 {
		t.Fatal("Godot did not open the project")
	}
	type fields struct {
		Field, Inner string
		Open         bool
	}
	read := func() (f fields) {
		b, _ := os.ReadFile(out)
		_ = json.Unmarshal(b, &f)
		return f
	}
	holds := func(what string, is func(f fields) bool) {
		t.Helper()
		if !within(5*time.Second, func() bool { return is(read()) }) {
			t.Errorf("%s: it holds %+v", what, read())
		}
	}
	time.Sleep(3 * time.Second)
	back := func() {
		t.Helper()
		_ = platform.Activate(other.pid, other.window)
		if !within(3*time.Second, func() bool { return platform.KeyboardWindow() == other.window }) {
			t.Fatal("the window that stands for the user's did not come to the front")
		}
	}
	back()
	do := func(window uint32, tool string, args map[string]any) string {
		t.Helper()
		return call(tool, onWindow(pid, window, args))
	}
	at := func(part float64) map[string]any {
		win = windowSize(pid, win.ID)
		x, y := NewView(win.X, win.Y, win.W, win.H).ToPixel(win.X+win.W/2, win.Y+win.H*part)
		return map[string]any{"x": x, "y": y}
	}

	const signs = "a!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~ ucu-test 中文。😀"
	do(win.ID, "click", at(0.3))
	if said := do(win.ID, "type_text", map[string]any{"text": signs}); strings.Contains(said, "confirmed") {
		t.Errorf("text that cannot be read back is reported as: %s", said)
	}
	do(win.ID, "press_key", map[string]any{"key": "- . !"})
	holds("every sign", func(f fields) bool { return f.Field == signs+"-.!" })

	button := at(0.75)
	x, y := platform.MouseLocation()
	mine := windowSize(other.pid, other.window) // in front, so the pointer is over it there
	platform.WarpMouse(mine.X+mine.W/2, mine.Y+mine.H/2)
	if said := do(win.ID, "click", button); !strings.Contains(said, "no visible change") || !strings.Contains(said, "only while the real pointer") {
		t.Errorf("a press that the button does not take is reported as: %s", said)
	}
	platform.WarpMouse(x, y)
	button["foreground"] = true
	if said := do(win.ID, "click", button); !strings.Contains(said, "ucu small") {
		t.Errorf("the small window the button opened is not told of: %s", said)
	}
	back()
	small := opened("ucu small")
	if small.ID == 0 {
		t.Fatal("the small window is not among the app's windows")
	}
	do(small.ID, "type_text", map[string]any{"text": "ucu-test"})
	holds("text for the small window", func(f fields) bool { return f.Inner == "ucu-test" })
	// Once it was in front and went back, no window of it has the keyboard.
	do(small.ID, "type_text", map[string]any{"text": "-F", "foreground": true})
	holds("text typed in front", func(f fields) bool { return f.Inner == "ucu-test-F" })
	back()
	do(small.ID, "type_text", map[string]any{"text": "-B"})
	holds("text typed behind, after some in front", func(f fields) bool { return f.Inner == "ucu-test-F-B" })
	do(small.ID, "press_key", map[string]any{"key": "Escape"})
	holds("the small window closed", func(f fields) bool { return !f.Open })

	do(win.ID, "type_text", map[string]any{"text": "-f", "foreground": true})
	back()
	do(win.ID, "type_text", map[string]any{"text": "-b"})
	holds("the same in the main window", func(f fields) bool { return f.Field == signs+"-.!-f-b" })
	t.Log(fmt.Sprintf("it holds %+v", read()))
}
