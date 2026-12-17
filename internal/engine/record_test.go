package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What goes into a password field, typed or set, never reaches the recording, while other
// steps keep their text; a step that finishes after the stop is not saved.
func TestRecordingKeepsNoPassword(t *testing.T) {
	e := &Engine{core: &core{}}
	dir, err := e.StartRecording(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	rec := e.rec.Load()
	password := &Mark{App: "com.example", Role: "AXTextField", Label: "Password", Secure: true}
	rec.save("type_text", json.RawMessage(`{"app":"Example","target":"Password","text":"hunter2"}`), password, Result{})
	rec.save("set_value", json.RawMessage(`{"app":"Example","element":5,"value":"hunter2"}`), password, Result{})
	rec.save("type_text", json.RawMessage(`{"app":"Example","text":"hello"}`), &Mark{App: "com.example", Role: "AXTextField"}, Result{})
	info, err := e.StopRecording()
	if err != nil || !strings.HasSuffix(info, "(3 steps)") {
		t.Fatalf("stop: %q, %v", info, err)
	}
	rec.save("type_text", json.RawMessage(`{"app":"Example","text":"late"}`), nil, Result{})

	b, err := os.ReadFile(filepath.Join(dir, "steps.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	saved := string(b)
	if strings.Contains(saved, "hunter2") {
		t.Errorf("the password was saved:\n%s", saved)
	}
	if !strings.Contains(saved, `"text":"hello"`) || strings.Count(saved, `"secure":true`) != 2 {
		t.Errorf("other text and the password marks must be kept:\n%s", saved)
	}
	if strings.Contains(saved, "late") || strings.Count(saved, "\n") != 3 {
		t.Errorf("only the steps before the stop are saved:\n%s", saved)
	}
}

// Replay aims a step at the element found anew, keeps where manage_window puts a window on
// the screen, and hands what went into a password field to the user.
func TestReplanned(t *testing.T) {
	found := map[string]any{"app": "42", "window": "7", "element": 12}
	tool, a := Replanned("click", Mark{}, map[string]any{"app": "Notes", "window": "3", "x": 10, "y": 20}, found)
	if tool != "click" || a["element"] != 12 || a["x"] != nil || a["y"] != nil || a["app"] != "42" || a["window"] != "7" {
		t.Errorf("click: %s %v", tool, a)
	}
	_, a = Replanned("manage_window", Mark{}, map[string]any{"app": "Notes", "action": "move", "x": 10, "y": 20}, found)
	if a["x"] != 10 || a["y"] != 20 || a["element"] != nil {
		t.Errorf("manage_window: %v", a)
	}
	for _, tool := range []string{"type_text", "set_value"} {
		if got, a := Replanned(tool, Mark{Secure: true}, map[string]any{"app": "Notes", "element": 5}, found); got != "ask_user" || a["window"] != "7" {
			t.Errorf("%s into a password field: %s %v", tool, got, a)
		}
	}
}

func TestUnidentifiedFieldRecording(t *testing.T) {
	r := &recorder{dir: t.TempDir()}
	r.save("type_text", json.RawMessage(`{"app":"Example","text":"secret123"}`), &Mark{App: "Example"}, Result{Text: "Result: secret123"})
	b, err := os.ReadFile(filepath.Join(r.dir, "steps.jsonl"))
	if err != nil || strings.Contains(string(b), "secret123") {
		t.Fatalf("unknown input leaked: %s %v", b, err)
	}
	var s Step
	if err = json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	var a map[string]any
	if err = json.Unmarshal(s.Args, &a); err != nil {
		t.Fatal(err)
	}
	if tool, _ := Replanned(s.Tool, *s.Mark, a, map[string]any{"app": "1", "window": "2"}); tool != "ask_user" {
		t.Error("missing handoff")
	}
}

func TestReplayOutcomesSurviveTransport(t *testing.T) {
	r := &recorder{dir: t.TempDir()}
	for _, res := range []Result{{IsError: true, unsent: true}, {IsError: true}, {Partial: "only one key"}, {}} {
		r.save("click", json.RawMessage("{}"), nil, res)
	}
	b, err := os.ReadFile(filepath.Join(r.dir, "steps.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i, want := range []string{"unsent", "uncertain", "uncertain", "done"} {
		var s Step
		if len(lines) <= i || json.Unmarshal([]byte(lines[i]), &s) != nil || s.Outcome != want {
			t.Fatalf("step %d: %s", i, b)
		}
	}
	var got Result
	b, err = json.Marshal(Result{Partial: "only one key"})
	if err != nil || json.Unmarshal(b, &got) != nil || got.Partial != "only one key" {
		t.Fatal("replay would continue after partial input")
	}
}
