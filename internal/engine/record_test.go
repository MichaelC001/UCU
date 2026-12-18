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

func TestStartRecordingRefusesOverlap(t *testing.T) {
	e := New(nil)
	dir := t.TempDir()
	first, err := e.StartRecording(dir, "first")
	if err != nil {
		t.Fatalf("first start: %v", err)
	}
	if !e.Recording() {
		t.Fatal("Recording() = false while active")
	}
	if _, err := e.StartRecording(dir, "second"); err == nil || !strings.Contains(err.Error(), filepath.Base(first)) {
		t.Fatalf("second start = %v, want error naming active recording %q", err, filepath.Base(first))
	}
	if _, err := e.StopRecording(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if e.Recording() {
		t.Fatal("Recording() = true after stop")
	}
}

func TestConcurrentStartRecordingSameNameKeepsActiveDir(t *testing.T) {
	for range 10 {
		e := New(nil)
		dir := t.TempDir()
		const workers = 8
		start := make(chan struct{})
		type outcome struct {
			path string
			err  error
		}
		res := make(chan outcome, workers)
		for range workers {
			go func() {
				<-start
				p, err := e.StartRecording(dir, "same")
				res <- outcome{p, err}
			}()
		}
		close(start)
		var winner string
		wins := 0
		for range workers {
			o := <-res
			if o.err == nil {
				wins++
				winner = o.path
			}
		}
		if wins != 1 {
			t.Fatalf("expected exactly 1 winner, got %d", wins)
		}
		if _, err := os.Stat(winner); err != nil {
			t.Fatalf("winner recording directory %q was deleted or missing: %v", winner, err)
		}
		if _, err := e.StopRecording(); err != nil {
			t.Fatalf("stop: %v", err)
		}
	}
}
