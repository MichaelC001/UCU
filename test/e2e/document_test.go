//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"ucu/internal/platform"
)

func launchDoc(t *testing.T, initial string, env ...string) (statePath, docPath string, pid int, win platform.Window) {
	t.Helper()
	app := fixtureApp("EvalDoc", "doc.swift")
	stamp := time.Now().UnixNano()
	statePath = filepath.Join(work, fmt.Sprintf("doc-state-%d.json", stamp))
	docPath = filepath.Join(work, fmt.Sprintf("doc-%d.txt", stamp))
	if err := os.WriteFile(docPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	pid, win = launchEnv(t, env, app, app+"/Contents/MacOS/EvalDoc "+statePath, statePath, docPath,
		ftoa(originX), ftoa(originY), "460", "320")
	return statePath, docPath, pid, win
}

// TestSetValueSwiftUIBinding verifies that set_value on a native single-line SwiftUI
// TextField updates the underlying model binding, not only the accessibility view value.
func TestSetValueSwiftUIBinding(t *testing.T) {
	statePath, pid, win := launchCalc(t, originX+480, originY)
	since := time.Now()
	spec := strconv.Itoa(pid)
	st := getState(t, spec)

	note := st.find(t, "textfield", "Note")
	out := call(t, "set_value", map[string]any{"app": spec, "element": note.ID, "value": "bound-text"})
	t.Log(out)
	eventually(t, "SwiftUI binding received set_value", eq(statePath, "note", "bound-text"))

	// Replacing existing text including non-ASCII / surrogate pairs must select by UTF-16 length cleanly.
	out = call(t, "set_value", map[string]any{"app": spec, "element": note.ID, "value": "中文😀ok"})
	t.Log(out)
	eventually(t, "SwiftUI binding received UTF-16 text", eq(statePath, "note", "中文😀ok"))

	out = call(t, "set_value", map[string]any{"app": spec, "element": note.ID, "value": "replaced-value"})
	t.Log(out)
	eventually(t, "SwiftUI binding replaced UTF-16 text", eq(statePath, "note", "replaced-value"))

	// Clearing a single-line bound field must empty the model too.
	out = call(t, "set_value", map[string]any{"app": spec, "element": note.ID, "value": ""})
	t.Log(out)
	eventually(t, "SwiftUI binding cleared", eq(statePath, "note", ""))

	assertUndisturbed(t, since, []int{pid}, [][2]float64{toGlobal(win, st, note.X, note.Y)})
}

// TestSetValueSingleLineCommitsWithoutSubmit verifies that set_value on a native AppKit
// single-line NSTextField goes through the edit pipeline (triggering controlTextDidChange
// and controlTextDidEndEditing) without pressing the window's default Return button.
func TestSetValueSingleLineCommitsWithoutSubmit(t *testing.T) {
	statePath, _, pid, win := launchDoc(t, "hello")
	since := time.Now()
	app := strconv.Itoa(pid)
	st := getState(t, app)

	field := st.find(t, "textfield", "BoundField")
	out := call(t, "set_value", map[string]any{"app": app, "element": field.ID, "value": "updated-field"})
	t.Log(out)

	eventually(t, "field change callback received updated value", eq(statePath, "fieldChanged", "updated-field"))
	eventually(t, "field end-editing callback committed updated value", eq(statePath, "fieldCommitted", "updated-field"))
	if got := readJSON(statePath)["submitClicks"]; fmt.Sprint(got) != "0" {
		t.Fatalf("default button was triggered during set_value: submitClicks=%v", got)
	}
	assertUndisturbed(t, since, []int{pid}, [][2]float64{toGlobal(win, st, field.X, field.Y)})
}

// TestDocumentDirtyAfterAXWrite verifies that writing to a native NSDocument text view
// through accessibility marks the document edited so autosave does not silently drop edits.
func TestDocumentDirtyAfterAXWrite(t *testing.T) {
	statePath, _, pid, _ := launchDoc(t, "original ")
	since := time.Now()
	app := strconv.Itoa(pid)
	st := getState(t, app)

	body := st.find(t, "textarea", "DocBody")
	out := call(t, "set_value", map[string]any{"app": app, "element": body.ID, "value": "original edited via ax"})
	t.Log(out)

	eventually(t, "document body updated", eq(statePath, "body", "original edited via ax"))
	eventually(t, "NSDocument marked edited after accessibility write", eq(statePath, "edited", true))
	assertUndisturbed(t, since, []int{pid}, nil)
}

// TestDocumentDirtyAfterTypeText verifies that type_text into a native NSDocument text view
// (which uses accessibility insertion when an input method is enabled) marks the document
// edited and preserves the exact text.
func TestDocumentDirtyAfterTypeText(t *testing.T) {
	statePath, _, pid, _ := launchDoc(t, "start-")
	since := time.Now()
	app := strconv.Itoa(pid)
	st := getState(t, app)

	body := st.find(t, "textarea", "DocBody")
	out := call(t, "type_text", map[string]any{"app": app, "element": body.ID, "text": "typed-line"})
	t.Log(out)

	eventually(t, "document body contains typed text", func() bool {
		return fmt.Sprint(readJSON(statePath)["body"]) == "start-typed-line" || fmt.Sprint(readJSON(statePath)["body"]) == "typed-linestart-"
	})
	eventually(t, "NSDocument marked edited after type_text", eq(statePath, "edited", true))
	assertUndisturbed(t, since, []int{pid}, nil)
}

// TestDocumentDirtyMultiWindow verifies that marking a background document window edited
// when the same app has another window open does not leak keystrokes into the other window.
func TestDocumentDirtyMultiWindow(t *testing.T) {
	statePath, _, pid, _ := launchDoc(t, "base-", "UCU_TEST_SECOND_DOC=1")
	since := time.Now()
	app := strconv.Itoa(pid)

	// First focus OtherField in OtherDocWindow so the other window holds the app's keys.
	other := parseState(call(t, "get_app_state", map[string]any{"app": app, "window": "OtherDocWindow", "screenshot": false}))
	otherField := other.find(t, "textfield", "OtherField")
	call(t, "click", map[string]any{"app": app, "window": "OtherDocWindow", "element": otherField.ID, "screenshot": false})

	// Target the document window explicitly by title while OtherDocWindow holds keys.
	st := parseState(call(t, "get_app_state", map[string]any{"app": app, "window": ".txt", "screenshot": false}))
	body := st.find(t, "textarea", "DocBody")
	out := call(t, "set_value", map[string]any{"app": app, "window": ".txt", "element": body.ID, "value": "base-multi"})
	t.Log(out)

	eventually(t, "document body updated in named window", eq(statePath, "body", "base-multi"))
	eventually(t, "NSDocument marked edited in multi-window app", eq(statePath, "edited", true))
	if got := fmt.Sprint(readJSON(statePath)["secondField"]); got != "untouched" {
		t.Fatalf("other window field was altered: %q", got)
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}
