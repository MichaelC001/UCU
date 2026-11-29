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
