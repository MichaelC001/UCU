//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Record three actions, restart the daemon so every element id changes, replay: the
// steps find their elements again by role and label.
func TestRecordReplay(t *testing.T) {
	statePath, pid, _ := launchNotes(t)
	app := strconv.Itoa(pid)
	ucu := func(args ...string) string {
		out, err := exec.Command(ucuBin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("ucu %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	st := parseState(call(t, "get_app_state", map[string]any{"app": app, "screenshot": false}))
	ucu("record", "start", "replay-test")
	call(t, "click", map[string]any{"app": app, "element": st.find(t, "button", "Add").ID})
	call(t, "type_text", map[string]any{"app": app, "element": st.find(t, "textarea", "Body").ID, "text": "ab"})
	call(t, "invoke_menu", map[string]any{"app": app, "path": "Fixture > Increment"})
	if out := ucu("record", "stop"); !strings.Contains(out, "(3 steps)") {
		t.Fatalf("record stop: %s", out)
	}
	eventually(t, "recorded actions ran", eq(statePath, "count", 2))
	dirs, _ := filepath.Glob(filepath.Join(home, "recordings", "replay-test-*"))
	if len(dirs) != 1 {
		t.Fatalf("recording folder: %v", dirs)
	}
	if shots, _ := filepath.Glob(filepath.Join(dirs[0], "step-*.png")); len(shots) != 3 {
		t.Errorf("screenshots saved: %d", len(shots))
	}

	ucu("stop") // new daemon, new element ids
	out := ucu("replay", "replay-test")
	if strings.Count(out, "\n") != 3 || strings.Contains(out, "stopped") {
		t.Fatalf("replay:\n%s", out)
	}
	eventually(t, "replayed clicks and menu", eq(statePath, "count", 4))
	eventually(t, "replayed typing", eq(statePath, "text", "abab"))
	_ = os.RemoveAll(dirs[0])
}

func TestReplayStopsBeforeNextClick(t *testing.T) {
	for _, partial := range []bool{false, true} {
		name := "failed-write"
		if partial {
			name = "unconfirmed-write"
		}
		t.Run(name, func(t *testing.T) {
			path, pid, _ := launchNotes(t, "UCU_TEST_REPLAY=1")
			app := strconv.Itoa(pid)
			st := parseState(call(t, "get_app_state", map[string]any{"app": app, "screenshot": false}))
			add := st.find(t, "button", "Add").ID
			field := st.find(t, "slider", "Level").ID
			value := "999"
			if partial {
				value = "42"
			}
			if out, err := exec.Command(ucuBin, "record", "start", name).CombinedOutput(); err != nil {
				t.Fatalf("start: %s", out)
			}
			out, ok := callMaybe(t, "set_value", map[string]any{"app": app, "element": field, "value": value, "screenshot": false})
			call(t, "click", map[string]any{"app": app, "element": add, "screenshot": false})
			if b, err := exec.Command(ucuBin, "record", "stop").CombinedOutput(); err != nil {
				t.Fatalf("stop: %s", b)
			}
			if ok != partial {
				t.Fatalf("unexpected recorded write: %s", out)
			}
			eventually(t, "one recorded click", eq(path, "count", 1))
			if partial {
				plan, err := exec.Command(ucuBin, "replay", name, "--dry-run").CombinedOutput()
				if err != nil || !strings.Contains(string(plan), "set_value") {
					t.Fatalf("slider not recorded: %s", plan)
				}
			}
			result, err := exec.Command(ucuBin, "replay", name).CombinedOutput()
			want := "uncertain when recorded"
			if partial {
				want = "could not be read back"
			}
			if err == nil || !strings.Contains(string(result), want) || !eq(path, "count", 1)() {
				t.Fatalf("replay continued or stopped for the wrong reason: %s", result)
			}
		})
	}
}

func recordAddBeforeRelaunch(t *testing.T, name string, env ...string) bool {
	t.Helper()
	return t.Run("record", func(t *testing.T) {
		state, pid, _ := launchNotes(t, env...)
		app := strconv.Itoa(pid)
		add := getState(t, app).find(t, "button", "Add")
		if out, err := exec.Command(ucuBin, "record", "start", name).CombinedOutput(); err != nil {
			t.Fatalf("start: %s", out)
		}
		call(t, "click", map[string]any{"app": app, "element": add.ID, "screenshot": false})
		if out, err := exec.Command(ucuBin, "record", "stop").CombinedOutput(); err != nil {
			t.Fatalf("stop: %s", out)
		}
		eventually(t, "recorded click", eq(state, "count", 1))
	})
}

func TestReplayDocument(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "first draft.txt")
	other := filepath.Join(dir, "second draft.txt")
	for _, path := range []string{original, other} {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	const name = "document-test"
	if !recordAddBeforeRelaunch(t, name, "UCU_TEST_DOCUMENT="+original, "UCU_TEST_TITLE=First") {
		return
	}
	for _, tc := range []struct {
		name, title, path string
		allow             bool
	}{
		{"different document", "Second", other, false},
		{"same title", "First", other, false},
		{"same document renamed window", "Changed title", original, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, _, _ := launchNotes(t, "UCU_TEST_DOCUMENT="+tc.path, "UCU_TEST_TITLE="+tc.title)
			out, err := exec.Command(ucuBin, "replay", name).CombinedOutput()
			if tc.allow {
				if err != nil {
					t.Fatalf("could not replay on original document: %s", out)
				}
				eventually(t, "replayed click", eq(state, "count", 1))
			} else if err == nil || !strings.Contains(string(out), "could not find its target") || !eq(state, "count", 0)() {
				t.Fatalf("replay did not stop before clicking another document: %s", out)
			}
		})
	}
}

func TestReplayWindowWithoutDocument(t *testing.T) {
	const name = "window-test"
	const title = "UCU_TEST_TITLE=Inbox"
	if !recordAddBeforeRelaunch(t, name, title) {
		return
	}
	t.Run("unique title", func(t *testing.T) {
		state, _, _ := launchNotes(t, title)
		if out, err := exec.Command(ucuBin, "replay", name).CombinedOutput(); err != nil {
			t.Fatalf("replay after relaunch: %s", out)
		}
		eventually(t, "replayed click", eq(state, "count", 1))
	})
	t.Run("duplicate title", func(t *testing.T) {
		first, _, _ := launchNotes(t, title)
		second, _, _ := launchNotes(t, title)
		out, err := exec.Command(ucuBin, "replay", name).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "could not find its target") || !eq(first, "count", 0)() || !eq(second, "count", 0)() {
			t.Fatalf("ambiguous window accepted: %s", out)
		}
	})
	t.Run("document with same title", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "Inbox")
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		state, _, _ := launchNotes(t, title, "UCU_TEST_DOCUMENT="+path)
		out, err := exec.Command(ucuBin, "replay", name).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "could not find its target") || !eq(state, "count", 0)() {
			t.Fatalf("a document took the place of the recorded window: %s", out)
		}
	})
}
