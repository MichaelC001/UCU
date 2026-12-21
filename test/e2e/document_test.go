//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
		ftoa(originX), ftoa(originY), "460", "340")
	return statePath, docPath, pid, win
}

// TestSetValueSwiftUIBinding verifies that set_value on a native single-line SwiftUI
// TextField updates the underlying model binding, not only the accessibility view value.
func TestSetValueSwiftUIBinding(t *testing.T) {
	statePath, pid, win := launchCalc(t, originX+480, originY)
	since := time.Now()
	if platform.AXWindowHasDocumentUI(pid, win.ID) {
		t.Fatalf("ordinary non-document window should not be classified as having document UI")
	}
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

// TestSetValueFormattedFieldNoSecondOverwrite verifies that when a single-line field
// reformats typed input (e.g. "1234" -> "1,234"), set_value does NOT fall back to a
// second whole-field AXSetValue overwrite and keeps the app's formatted value intact.
func TestSetValueFormattedFieldNoSecondOverwrite(t *testing.T) {
	statePath, _, pid, _ := launchDoc(t, "hello")
	since := time.Now()
	app := strconv.Itoa(pid)
	st := getState(t, app)

	fmtField := st.find(t, "textfield", "Formatted")
	out, _ := callMaybe(t, "set_value", map[string]any{"app": app, "element": fmtField.ID, "value": "1234"})
	t.Log(out)

	eventually(t, "formatted field keeps app formatting", eq(statePath, "formatted", "1,234"))
	if got := fmt.Sprint(readJSON(statePath)["formattedAXWrites"]); got != "0" {
		t.Fatalf("expected 0 direct AXValue overwrites after edit attempt, got %s\noutput:\n%s", got, out)
	}
	if !strings.Contains(strings.ToLower(out), "not confirmed") && !strings.Contains(out, "1,234") {
		t.Fatalf("expected output to report the formatted/unconfirmed value, got:\n%s", out)
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}

// TestSetValueValidatedFieldRefusingEndEditingReportsUncertain verifies that when a
// single-line field rejects ending editing (remains focused and uncommitted), set_value
// does NOT falsely report committed and does NOT perform a second AXValue overwrite.
func TestSetValueValidatedFieldRefusingEndEditingReportsUncertain(t *testing.T) {
	statePath, _, pid, _ := launchDoc(t, "hello")
	since := time.Now()
	app := strconv.Itoa(pid)
	st := getState(t, app)

	valField := st.find(t, "textfield", "Validated")
	out, _ := callMaybe(t, "set_value", map[string]any{"app": app, "element": valField.ID, "value": "bad"})
	t.Log(out)

	if got := fmt.Sprint(readJSON(statePath)["validatedCommitted"]); got != "valid" {
		t.Fatalf("expected uncommitted model to stay 'valid', got %q", got)
	}
	if got := fmt.Sprint(readJSON(statePath)["validatedEndRefusals"]); got == "0" || got == "" {
		t.Fatalf("expected textShouldEndEditing refusal callback to fire, got refusals=%q\noutput:\n%s", got, out)
	}
	if got := fmt.Sprint(readJSON(statePath)["validatedRefusedValue"]); got != "bad" {
		t.Fatalf("expected textShouldEndEditing to inspect 'bad', got %q", got)
	}
	if got := fmt.Sprint(readJSON(statePath)["validatedAXWrites"]); got != "0" {
		t.Fatalf("expected 0 direct AXValue overwrites when end-editing was refused, got %s", got)
	}
	if !strings.Contains(strings.ToLower(out), "not confirmed") {
		t.Fatalf("expected unconfirmed/partial warning when field refused to end editing, got:\n%s", out)
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}

// TestDocumentWindowMaxLengthFieldNoDeletion verifies that typing into a max-length
// non-body field inside a document window never triggers a blind space+Delete pair that
// deletes the last character.
func TestDocumentWindowMaxLengthFieldNoDeletion(t *testing.T) {
	statePath, _, pid, _ := launchDoc(t, "hello")
	since := time.Now()
	app := strconv.Itoa(pid)
	st := getState(t, app)

	max5 := st.find(t, "textfield", "Max5")
	// Clear Max5 first, then type 5 characters to hit its exact max length of 5.
	call(t, "set_value", map[string]any{"app": app, "element": max5.ID, "value": ""})
	eventually(t, "max5 cleared", eq(statePath, "max5", ""))
	out := call(t, "type_text", map[string]any{"app": app, "element": max5.ID, "text": "12345"})
	t.Log(out)
	if !strings.Contains(out, "via accessibility") {
		if !platform.InputMethodEnabled() {
			t.Skip("host has no input method enabled; accessibility type_text path was not exercised")
		}
		t.Fatalf("expected accessibility type_text path when an input method is enabled, got:\n%s", out)
	}
	eventually(t, "max5 holds 12345 without losing last digit", eq(statePath, "max5", "12345"))
	assertUndisturbed(t, since, []int{pid}, nil)
}

// TestDocumentDirtyUntitledUnsaved verifies that an untitled unsaved NSDocument (no
// local file path yet) is still recognized as a document window and marked edited after
// an accessibility write, while an ordinary non-document window is not misclassified.
func TestDocumentDirtyUntitledUnsaved(t *testing.T) {
	statePath, _, pid, win := launchDoc(t, "", "UCU_TEST_UNTITLED_DOC=1")
	since := time.Now()
	app := strconv.Itoa(pid)
	if path, _ := platform.AXWindowDocument(pid, win.ID); path != "" {
		t.Fatalf("expected untitled document to have empty AXDocument, got %q", path)
	}
	if !platform.AXWindowHasDocumentUI(pid, win.ID) {
		t.Fatalf("expected untitled NSDocument window to expose document UI")
	}
	st := getState(t, app)
	body := st.find(t, "textarea", "DocBody")
	out := call(t, "set_value", map[string]any{"app": app, "element": body.ID, "value": "unsaved draft"})
	t.Log(out)

	eventually(t, "untitled document body updated", eq(statePath, "body", "unsaved draft"))
	eventually(t, "untitled NSDocument marked edited", eq(statePath, "edited", true))
	if strings.Contains(out, "Warning:") {
		t.Fatalf("unexpected warning on untitled document write:\n%s", out)
	}
	assertUndisturbed(t, since, []int{pid}, nil)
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
	if strings.Contains(out, "Warning:") {
		t.Fatalf("unexpected warning when document became edited:\n%s", out)
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}

// TestDocumentDirtyAfterTypeText verifies that type_text into a native NSDocument text view
// marks the document edited and preserves exact insertion order at a known caret position.
func TestDocumentDirtyAfterTypeText(t *testing.T) {
	statePath, _, pid, _ := launchDoc(t, "start-")
	since := time.Now()
	app := strconv.Itoa(pid)
	st := getState(t, app)

	body := st.find(t, "textarea", "DocBody")
	// Position caret explicitly at the end before typing so insertion order is verified strictly.
	call(t, "click", map[string]any{"app": app, "element": body.ID, "screenshot": false})
	call(t, "press_key", map[string]any{"app": app, "key": "cmd+down", "screenshot": false})
	out := call(t, "type_text", map[string]any{"app": app, "element": body.ID, "text": "typed-line"})
	t.Log(out)
	if !strings.Contains(out, "via accessibility") {
		if !platform.InputMethodEnabled() {
			t.Skip("host has no input method enabled; accessibility type_text path was not exercised")
		}
		t.Fatalf("expected accessibility type_text path when an input method is enabled, got:\n%s", out)
	}
	if strings.Contains(out, "Warning:") {
		t.Fatalf("unexpected warning after accessibility type_text into document:\n%s", out)
	}

	eventually(t, "document body appended strictly at end", eq(statePath, "body", "start-typed-line"))
	eventually(t, "NSDocument marked edited after type_text", eq(statePath, "edited", true))
	assertUndisturbed(t, since, []int{pid}, nil)
}

// TestDocumentDirtyMultiWindow verifies that marking a background document window edited
// when the same app has another window holding keyboard focus neither leaks any edit
// events into the other window nor fails to restore keyboard focus back to it afterwards.
func TestDocumentDirtyMultiWindow(t *testing.T) {
	statePath, _, pid, _ := launchDoc(t, "base-", "UCU_TEST_SECOND_DOC=1")
	since := time.Now()
	app := strconv.Itoa(pid)

	var otherWid uint32
	wins, _ := platform.Windows(pid)
	for _, w := range wins {
		if w.Title == "OtherDocWindow" {
			otherWid = w.ID
		}
	}
	if otherWid == 0 {
		t.Fatal("OtherDocWindow not found")
	}

	// Focus OtherField in OtherDocWindow and verify OtherDocWindow holds app keys before editing.
	other := parseState(call(t, "get_app_state", map[string]any{"app": app, "window": "OtherDocWindow", "screenshot": false}))
	otherField := other.find(t, "textfield", "OtherField")
	call(t, "click", map[string]any{"app": app, "window": "OtherDocWindow", "element": otherField.ID, "screenshot": false})
	eventually(t, "OtherDocWindow holds app focus", func() bool {
		return platform.AXFocusedWindow(pid) == otherWid
	})

	// Target the document window explicitly by title while OtherDocWindow holds keys.
	st := parseState(call(t, "get_app_state", map[string]any{"app": app, "window": ".txt", "screenshot": false}))
	body := st.find(t, "textarea", "DocBody")
	out := call(t, "set_value", map[string]any{"app": app, "window": ".txt", "element": body.ID, "value": "base-multi"})
	t.Log(out)

	eventually(t, "document body updated in named window", eq(statePath, "body", "base-multi"))
	eventually(t, "NSDocument marked edited in multi-window app", eq(statePath, "edited", true))
	eventually(t, "keyboard focus returned to OtherDocWindow", func() bool {
		return platform.AXFocusedWindow(pid) == otherWid
	})
	if got := fmt.Sprint(readJSON(statePath)["secondField"]); got != "untouched" {
		t.Fatalf("other window field was altered: %q", got)
	}
	if got := fmt.Sprint(readJSON(statePath)["secondFieldEvents"]); got != "0" {
		t.Fatalf("other window field received %s unexpected edit event(s)", got)
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}
