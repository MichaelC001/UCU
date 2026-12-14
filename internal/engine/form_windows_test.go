package engine

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"ucu/internal/platform"
)

//go:embed testdata/form.ps1
var formScript []byte

type form struct {
	pid    int
	window uint32
	state  string
}

type formState struct {
	Rows                 []string
	Saves, Idle, Answers int
	Name, Amount, Reason string
}

func (f form) read() (s formState) {
	b, _ := os.ReadFile(f.state)
	_ = json.Unmarshal(b, &s)
	return s
}

// startForm shows the .NET window of testdata/form.ps1.
func startForm(t *testing.T) form {
	t.Helper()
	return showForm(t, formScript, "ucu form")
}

func showForm(t *testing.T, source []byte, title string, args ...string) form {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "form.ps1")
	f := form{state: filepath.Join(dir, "state.json")}
	if err := os.WriteFile(script, source, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("powershell.exe", append([]string{"-NoProfile", "-STA", "-ExecutionPolicy", "Bypass", "-File", script, "-State", f.state}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW; HideWindow would hide the form too
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	f.pid = cmd.Process.Pid
	if !within(30*time.Second, func() bool {
		wins, _ := platform.Windows(f.pid)
		for _, w := range wins {
			if w.Title == title {
				f.window = w.ID
			}
		}
		return f.window != 0
	}) {
		t.Fatal("the .NET window did not open")
	}
	time.Sleep(time.Second)
	return f
}

// A real agent pressed "Save" in an old .NET program three times; nothing was saved and the
// result said "confirmed" each time, and one "Delete" went the same way: the program looked
// whether its window was enabled, which it was not while UCU worked in it, and its list,
// filled anew every second, passed for the effect (2026-12-12).
func TestDotNetFormInBackground(t *testing.T) {
	_, call := testEngine(t)
	user := startForm(t) // a second one, in front of the first
	f := startForm(t)
	_ = platform.Activate(user.pid, user.window)
	if !within(3*time.Second, func() bool { return platform.KeyboardWindow() == user.window }) {
		t.Log("the window that stands for the user's is not in front")
	}
	fronts, stop := watchFront()
	defer stop()
	do := func(tool string, args map[string]any) string {
		t.Helper()
		return call(tool, onWindow(f.pid, f.window, args))
	}
	for i, row := range []struct{ name, amount string }{{"apples", "12"}, {"pears", "7"}, {"plums", "30"}} {
		do("set_value", map[string]any{"target": "Item name", "value": row.name})
		do("set_value", map[string]any{"target": "Amount", "value": row.amount})
		do("click", map[string]any{"target": "Save row"})
		if !within(3*time.Second, func() bool { return f.read().Saves == i+1 }) {
			t.Fatalf("“Save row” did nothing: %+v", f.read())
		}
	}
	if got, want := f.read().Rows, []string{"apples|12", "pears|7", "plums|30"}; !slices.Equal(got, want) {
		t.Errorf("saved %q, want %q", got, want)
	}
	do("click", map[string]any{"target": "pears"})
	do("click", map[string]any{"target": "Delete picked"})
	if !within(3*time.Second, func() bool { return slices.Equal(f.read().Rows, []string{"apples|12", "plums|30"}) }) {
		t.Errorf("after “Delete picked”: %q", f.read().Rows)
	}

	// A press without any effect but the focus: the second time not even that changes.
	do("click", map[string]any{"target": "Nothing"})
	if line := do("click", map[string]any{"target": "Nothing"}); strings.Contains(line, "confirmed, ") {
		t.Errorf("a press that changed nothing: %s", line)
	}
	if !within(3*time.Second, func() bool { return f.read().Idle == 2 }) {
		t.Errorf("“Nothing” was pressed %d times, want 2", f.read().Idle)
	}
	stop()
	neverInFront(t, *fronts, f.window)
	t.Log(fmt.Sprint("windows in front meanwhile: ", *fronts))
}

// While a program asks something, the user's keys do not reach the window under the question,
// but posted ones did: Sublime Text took Ctrl+W there and asked once more. And a Return for
// the question itself went into the window under it (2026-12-12).
func TestWindowUnderAQuestion(t *testing.T) {
	e, call := testEngine(t)
	user := startForm(t)
	f := startForm(t)
	_ = platform.Activate(user.pid, user.window)
	if !within(3*time.Second, func() bool { return platform.KeyboardWindow() == user.window }) {
		t.Log("the window that stands for the user's is not in front")
	}
	fronts, stop := watchFront()
	defer stop()
	// The focus is left in a field of the window the question comes over.
	call("click", onWindow(f.pid, f.window, map[string]any{"target": "Item name"}))
	call("click", onWindow(f.pid, f.window, map[string]any{"target": "Ask"}))
	var question uint32
	if !within(10*time.Second, func() bool {
		wins, _ := platform.Windows(f.pid)
		for _, w := range wins {
			if w.Title == "ucu question" {
				question = w.ID
			}
		}
		return question != 0
	}) {
		t.Fatal("the question is not among the app's windows")
	}
	before := f.read()
	for _, step := range []struct {
		tool string
		args map[string]any
	}{
		{"type_text", map[string]any{"target": "Item name", "text": "wrong"}},
		{"press_key", map[string]any{"key": "Return"}},
		{"click", map[string]any{"target": "Save row"}},
		{"click", map[string]any{"target": "Save row", "foreground": true}},
	} {
		raw, _ := json.Marshal(onWindow(f.pid, f.window, step.args))
		r := e.Call("test", "test", step.tool, raw)
		t.Logf("%s: %s", step.tool, r.Text)
		if !r.IsError || !strings.Contains(r.Text, "ucu question") {
			t.Errorf("%s %v for the window under the question was not refused, naming the question", step.tool, step.args)
		}
	}
	if now := f.read(); now.Saves != before.Saves || now.Name != before.Name {
		t.Errorf("the window under the question took something: %+v, before: %+v", now, before)
	}
	raw, _ := json.Marshal(onWindow(f.pid, f.window, map[string]any{}))
	if r := e.Call("test", "test", "get_app_state", raw); !strings.Contains(r.Text, "ucu question") {
		t.Error("looking at the window under the question does not tell of it")
	}
	call("type_text", onWindow(f.pid, question, map[string]any{"target": "Reason", "text": "because"}))
	call("press_key", onWindow(f.pid, question, map[string]any{"key": "Return"}))
	if !within(3*time.Second, func() bool { s := f.read(); return s.Answers == 1 && s.Reason == "because" }) {
		t.Errorf("the question was not answered: %+v", f.read())
	}
	call("set_value", onWindow(f.pid, f.window, map[string]any{"target": "Item name", "value": "figs"}))
	call("click", onWindow(f.pid, f.window, map[string]any{"target": "Save row"}))
	if !within(3*time.Second, func() bool { return f.read().Name == "figs" && f.read().Saves == before.Saves+1 }) {
		t.Errorf("after the answer the window takes no input: %+v", f.read())
	}
	stop()
	neverInFront(t, *fronts, f.window)
}
