//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"image/png"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// screenshotPath is the PNG `ucu call` saved for a result.
func screenshotPath(t *testing.T, out string) string {
	t.Helper()
	m := regexp.MustCompile(`Screenshot: (\S+\.png)`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no screenshot in:\n%s", out)
	}
	return m[1]
}

// Finding, waiting and aiming by text, and several steps in one call.
func TestFindWaitBatch(t *testing.T) {
	statePath, pid, _ := launchNotes(t)
	since := time.Now()
	app := strconv.Itoa(pid)

	if out := call(t, "find", map[string]any{"app": app, "text": "add"}); !strings.Contains(out, `button "Add"`) {
		t.Fatalf("find by text:\n%s", out)
	}
	if out := call(t, "find", map[string]any{"app": app, "role": "textfield"}); !strings.Contains(out, "textfield") {
		t.Fatalf("find by role:\n%s", out)
	}
	if out := call(t, "find", map[string]any{"app": app, "text": "no such thing here", "ocr": false}); !strings.Contains(out, "No match") {
		t.Fatalf("find without a match:\n%s", out)
	}

	if out := call(t, "list_menus", map[string]any{"app": app}); !strings.Contains(out, "Fixture") {
		t.Fatalf("list_menus:\n%s", out)
	}
	if out := call(t, "list_menus", map[string]any{"app": app, "path": "Fixture"}); !strings.Contains(out, "Increment  ⌘I") {
		t.Fatalf("list_menus path:\n%s", out)
	}

	call(t, "click", map[string]any{"app": app, "target": "Add", "screenshot": false})
	eventually(t, "click by target", eq(statePath, "count", 1))
	call(t, "type_text", map[string]any{"app": app, "target": "Name", "text": "hi", "screenshot": false})
	eventually(t, "type by target", eq(statePath, "field", "hi"))

	// Steps in one call; the last one waits for the result of the others.
	steps := []map[string]any{
		{"tool": "click", "args": map[string]any{"app": app, "target": "Add", "role": "button"}},
		{"tool": "click", "args": map[string]any{"app": app, "target": "Add", "role": "button"}},
		{"tool": "wait_for", "args": map[string]any{"app": app, "text": "count=3", "timeout": 5}},
	}
	out := call(t, "batch", map[string]any{"steps": steps})
	if !strings.Contains(out, "1. click:") || !strings.Contains(out, "Appeared after") {
		t.Fatalf("batch:\n%s", out)
	}
	if out := call(t, "wait_for", map[string]any{"app": app, "text": "count=1", "gone": true, "timeout": 3}); !strings.Contains(out, "Gone after") {
		t.Fatalf("wait_for gone:\n%s", out)
	}
	if out, ok := callMaybe(t, "wait_for", map[string]any{"app": app, "text": "count=99", "timeout": 1}); ok || !strings.Contains(out, "did not appear") {
		t.Fatalf("wait_for timeout:\n%s", out)
	}
	if out, ok := callMaybe(t, "batch", map[string]any{"steps": []map[string]any{
		{"tool": "click", "args": map[string]any{"app": app, "target": "No Such Button"}},
		{"tool": "click", "args": map[string]any{"app": app, "target": "Add"}},
	}}); ok || !strings.Contains(out, "Stopped at step 1 of 2") {
		t.Fatalf("batch should stop at the failing step:\n%s", out)
	}
	if v := readJSON(statePath)["count"]; v != float64(3) {
		t.Fatalf("a step after the failure ran: count=%v", v)
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}

// Zoom returns a region at full resolution; annotate marks element boxes and ids.
func TestZoomAnnotate(t *testing.T) {
	_, pid, _ := launchNotes(t)
	app := strconv.Itoa(pid)
	plainOut := call(t, "get_app_state", map[string]any{"app": app})
	plain, _ := os.ReadFile(screenshotPath(t, plainOut))
	annotatedOut := call(t, "get_app_state", map[string]any{"app": app, "annotate": true})
	annotated, _ := os.ReadFile(screenshotPath(t, annotatedOut))
	a, err1 := png.Decode(bytes.NewReader(plain))
	b, err2 := png.Decode(bytes.NewReader(annotated))
	if err1 != nil || err2 != nil || a.Bounds() != b.Bounds() {
		t.Fatalf("screenshots: %v %v", err1, err2)
	}
	differs := 0 // boxes and id tags change pixels across the window
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y += 2 {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x += 2 {
			r1, g1, b1, _ := a.At(x, y).RGBA()
			r2, g2, b2, _ := b.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 {
				differs++
			}
		}
	}
	if differs < 200 {
		t.Errorf("annotate changed only %d sampled pixels", differs)
	}
	add := parseState(plainOut).find(t, "button", "Add")

	out := call(t, "get_app_state", map[string]any{"app": app, "zoom": []int{add.X - 40, add.Y - 20, 80, 40}})
	z, err := png.Decode(bytes.NewReader(mustRead(t, screenshotPath(t, out))))
	if err != nil || !strings.Contains(out, "Zoomed into") || z.Bounds().Dx() < 80 {
		t.Fatalf("zoom: %v\n%s", err, out)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// MCP clients learn which tools only look.
func TestToolHints(t *testing.T) {
	out, err := exec.Command(ucuBin, "tools", "--json").Output()
	if err != nil {
		t.Fatal(err)
	}
	var tools []struct {
		Name        string         `json:"name"`
		Annotations map[string]any `json:"annotations"`
	}
	if err := json.Unmarshal(out, &tools); err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		ro := tool.Annotations["readOnlyHint"] == true
		want := map[string]bool{"get_app_state": true, "find": true, "wait_for": true, "get_desktop_state": true,
			"list_apps": true, "list_windows": true, "list_menus": true, "browser_tabs": true, "browser_read": true}[tool.Name]
		if ro != want {
			t.Errorf("%s readOnlyHint=%v, want %v", tool.Name, ro, want)
		}
	}
}
