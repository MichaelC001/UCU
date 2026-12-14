package engine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ucu/internal/platform"
)

// VS Code keeps what it shows out of the elements, so text that had arrived in its editor was
// reported as failed, and a real agent typed it twice; text for its terminal was "confirmed"
// and never arrived; a file clicked in its list opened without the list getting the keys
// (2026-12-12). A file's name selected to be typed over was kept, with the new one behind it,
// "confirmed" (2026-12-12). After a click in the editor all typing was refused: the field that
// takes it has no width (2026-12-12). The files tell here what arrived. UCU_TEST_VSCODE is the
// Code.exe to use when it is not installed; it runs with settings and a folder of its own.
func TestCodeEditorInBackground(t *testing.T) {
	program := os.Getenv("UCU_TEST_VSCODE")
	if program == "" {
		program = filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Microsoft VS Code", "Code.exe")
	}
	if _, err := os.Stat(program); err != nil {
		t.Skip("VS Code is not installed; name its Code.exe in UCU_TEST_VSCODE")
	}
	_, call := testEngine(t)
	other := startForm(t)
	root := t.TempDir()
	// A copy with a data folder beside it ("portable") uses that one, whatever --user-data-dir
	// says, unless this variable names another.
	portable := filepath.Join(root, "portable")
	folder, data := filepath.Join(root, "ucu code"), filepath.Join(portable, "user-data")
	write := func(path, text string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(folder, "first.txt"), "one\ntwo\n")
	write(filepath.Join(folder, "notes.txt"), "one\ntwo\n")
	write(filepath.Join(data, "User", "settings.json"), `{"workbench.startupEditor": "none", "update.mode": "none", "telemetry.telemetryLevel": "off",
		"files.eol": "\n", "terminal.integrated.confirmOnExit": "never", "chat.disableAIFeatures": true, "workbench.secondarySideBar.defaultVisibility": "hidden"}`)

	cmd := exec.Command(program, "--user-data-dir="+data, "--extensions-dir="+filepath.Join(root, "extensions"), "--disable-extensions",
		"--disable-workspace-trust", "--skip-welcome", "--skip-release-notes", "--new-window", folder)
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "ELECTRON_RUN_AS_NODE=") }), // from a terminal of VS Code's
		"VSCODE_PORTABLE="+portable)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	var window uint32
	t.Cleanup(func() {
		if window != 0 {
			_ = platform.AXWindow(pid, window, "close", 0, 0, 0, 0)
			time.Sleep(3 * time.Second)
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		time.Sleep(2 * time.Second)
	})
	if !within(60*time.Second, func() bool {
		wins, _ := platform.Windows(pid)
		for _, w := range wins {
			if strings.Contains(w.Title, "ucu code") {
				window = w.ID
			}
		}
		return window != 0
	}) {
		t.Fatal("VS Code did not open")
	}
	time.Sleep(5 * time.Second)
	_ = platform.Activate(other.pid, other.window)
	if !within(3*time.Second, func() bool { return platform.KeyboardWindow() == other.window }) {
		t.Fatal("the window that stands for the user's did not come to the front")
	}
	do := func(tool string, args map[string]any) string {
		t.Helper()
		return call(tool, onWindow(pid, window, args))
	}
	// Each step stands on its own, so one that fails does not hide the others.
	now := t
	step := func(name string, run func()) {
		t.Run(name, func(sub *testing.T) {
			now = sub
			defer func() { now = t }()
			run()
		})
	}
	behind := func(run func()) {
		fronts, stop := watchFront()
		defer func() {
			stop()
			neverInFront(now, *fronts, window)
		}()
		run()
	}
	// tell logs what the window shows, for a step that failed.
	tell := func() {
		snap, err := platform.AXSnapshot(pid, window, maxNodes, 0, 0)
		if err != nil {
			now.Logf("the window cannot be read: %v", err)
			return
		}
		for _, n := range snap.Nodes {
			if n.TextInput || n.Focused || n.Role == "AXRow" || n.Label != "" && n.W > 300 && n.H > 200 {
				now.Logf("%s %q = %q, focused %v, classes %q, %.0fx%.0f at %.0f,%.0f", n.Role, n.Label, fmt.Sprint(n.Value), n.Focused, n.Classes, n.W, n.H, n.X, n.Y)
			}
		}
	}
	// shows waits for an element, and returns it.
	shows := func(what string, is func(n platform.Node) bool) (found platform.Node) {
		now.Helper()
		if !within(15*time.Second, func() bool {
			snap, err := platform.AXSnapshot(pid, window, maxNodes, 0, 0)
			if err != nil {
				return false
			}
			for _, n := range snap.Nodes {
				if is(n) {
					found = n
					return true
				}
			}
			return false
		}) {
			tell()
			now.Fatalf("VS Code does not show %s", what)
		}
		return found
	}
	file := func(name string) func(platform.Node) bool {
		return func(n platform.Node) bool { return n.Role == "AXRow" && strings.HasPrefix(n.Label, name) }
	}
	editorField := func(n platform.Node) bool { return relays(&n) && n.Focused }
	// atEnd opens notes.txt and puts the caret at its end, with a click below the text.
	atEnd := func() {
		now.Helper()
		row := shows("the file to write in", file("notes.txt"))
		do("click", map[string]any{"element": row.ID})
		pane := shows("the editor", func(n platform.Node) bool {
			return n.Role == "AXGroup" && strings.HasPrefix(n.Label, "notes.txt") && n.W > 300 && n.H > 200
		})
		w := windowSize(pid, window)
		x, y := NewView(w.X, w.Y, w.W, w.H).ToPixel(pane.X+pane.W/2, pane.Y+pane.H*3/4)
		do("click", map[string]any{"x": x, "y": y})
	}
	typed := func(args map[string]any) string {
		now.Helper()
		said := do("type_text", args)
		if !strings.Contains(said, "not certain") {
			now.Errorf("typing where nothing can be read back is reported as: %s", said)
		}
		return said
	}
	// holds waits until the saved file is as it should be.
	holds := func(is func(text string) bool, want string) {
		now.Helper()
		do("press_key", map[string]any{"key": "ctrl+s"})
		var got []byte
		if !within(5*time.Second, func() bool {
			got, _ = os.ReadFile(filepath.Join(folder, "notes.txt"))
			return is(string(got))
		}) {
			now.Errorf("notes.txt holds %q, want %s", got, want)
			tell()
		}
	}

	step("a file renamed", func() {
		behind(func() {
			// A click on a file gives its list the keys.
			row := shows("the file to rename", file("first.txt"))
			do("click", map[string]any{"element": row.ID})
			do("press_key", map[string]any{"key": "F2"})
			name := shows("the field for the new name", func(n platform.Node) bool { return n.TextInput && strings.Contains(fmt.Sprint(n.Value), "first.txt") })
			do("press_key", map[string]any{"key": "ctrl+a"})
			if said := do("type_text", map[string]any{"element": name.ID, "text": "second.txt"}); strings.Contains(said, "Nothing the field held") {
				now.Errorf("the name selected was not replaced: %s", said)
			}
			do("press_key", map[string]any{"key": "Return"})
			shows("the new name", file("second.txt"))
		})
	})
	step("text after a click in the editor", func() {
		behind(func() {
			atEnd()
			typed(map[string]any{"text": "three"})
			holds(func(text string) bool { return text == "one\ntwo\nthree" }, `"three" on its last line`)
		})
	})
	step("text for the field that has the caret", func() {
		behind(func() {
			atEnd()
			do("press_key", map[string]any{"key": "Home"})
			typed(map[string]any{"element": shows("the field of the editor", editorField).ID, "text": "0"})
			holds(func(text string) bool { return strings.HasPrefix(text[strings.LastIndexByte(text, '\n')+1:], "0") }, "a 0 at the start of its last line")
		})
	})
	step("lines that begin with spaces", func() {
		behind(func() {
			atEnd()
			if said := typed(map[string]any{"text": "\n  four\nfive"}); !strings.Contains(said, "indented") {
				now.Errorf("lines that the editor may indent itself are reported as: %s", said)
			}
			holds(func(text string) bool { return strings.Contains(text, "\n  four\n") && strings.HasSuffix(text, "five") }, "the lines typed at its end")
		})
	})
	// After text was typed in front, keys from the background were lost until the next click.
	step("text in front, then behind", func() {
		atEnd()
		typed(map[string]any{"text": "F", "foreground": true})
		if !within(2*time.Second, func() bool { return platform.KeyboardWindow() == other.window }) {
			now.Error("the user's app is not back in front")
		}
		behind(func() {
			typed(map[string]any{"text": "B"})
			holds(func(text string) bool { return strings.HasSuffix(text, "FB") }, "both letters at its end")
		})
	})
	step("a command in the terminal", func() {
		behind(func() {
			do("press_key", map[string]any{"key": "ctrl+shift+`"})
			shows("the terminal", func(n platform.Node) bool { return editorField(n) && strings.HasPrefix(n.Label, "Terminal") })
			time.Sleep(5 * time.Second) // its shell starts
			typed(map[string]any{"text": "echo ucu > terminal.txt\n"})
			if !within(10*time.Second, func() bool { _, err := os.Stat(filepath.Join(folder, "terminal.txt")); return err == nil }) {
				now.Error("the terminal did not run the command typed")
				tell()
			}
		})
	})
}
