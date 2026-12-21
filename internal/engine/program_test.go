package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ucu/internal/control"
	"ucu/internal/journal"
	"ucu/internal/platform"
	"ucu/internal/script"
)

// roles are what the test program does instead when started with one as its argument.
var roles = map[string]func(){}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && roles[os.Args[1]] != nil {
		roles[os.Args[1]]()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == script.WorkerCommand {
		if script.Work(os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

// probing adds a tool that runs f instead of touching an app, and counts its calls. It
// passes the same gate as a tool that operates the whole screen.
func probing(t *testing.T, f func(e *Engine, call int) Result) *int {
	t.Helper()
	calls := 0
	toolsByName["probe"] = ToolSpec{Name: "probe", admitBy: byScreen, run: func(e *Engine, _ string, _ json.RawMessage) Result {
		calls++
		return f(e, calls)
	}}
	t.Cleanup(func() { delete(toolsByName, "probe") })
	return &calls
}

func runProgram(e *Engine, code string) Result {
	args, _ := json.Marshal(scriptArgs{Code: code})
	return e.Call("s", "test", scriptTool, args)
}

func tells(t *testing.T, r Result, failed bool, parts ...string) {
	t.Helper()
	if r.IsError != failed {
		t.Errorf("failed: %v, want %v", r.IsError, failed)
	}
	for _, p := range parts {
		if !strings.Contains(r.Text, p) {
			t.Errorf("%q is missing", p)
		}
	}
	if t.Failed() {
		t.Fatal(r.Text)
	}
}

// keepsTrying is a program that ignores every error and goes on.
const keepsTrying = `for (let i = 0; i < 6; i++) {
  try { tool("probe"); } catch (e) { print("caught"); }
}`

// The user's rules are asked at every step, not once for the program: a refusal in the
// middle holds from the next step on, and the program cannot catch it and try again.
func TestProgramStepsAreEachAdmitted(t *testing.T) {
	t.Setenv("UCU_HOME", t.TempDir())
	rules := func(s string) {
		if err := os.WriteFile(filepath.Join(control.Home(), "config.json"), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rules(`{"allow": ["desktop"]}`)
	ctl := control.New()
	if err := ctl.Ready(); err != nil {
		t.Skip(err)
	}
	calls := probing(t, func(_ *Engine, call int) Result {
		if call == 2 {
			rules(`{"deny": ["desktop"]}`)
		}
		return Result{Text: "ok"}
	})
	r := runProgram(New(ctl), keepsTrying)
	if *calls != 2 || strings.Contains(r.Text, "caught") {
		t.Errorf("%d steps ran", *calls)
	}
	tells(t, r, true, "line 2", "no longer lets agents use", "probe ×2", "running these again may")
}

// A countdown the user cancels, or a payment they block, ends the program as well; how
// long they took to answer does not count as its running time.
func TestProgramEndsWhenTheUserSaysNo(t *testing.T) {
	limit := programRun
	programRun = 2 * time.Second
	t.Cleanup(func() { programRun = limit })
	calls := probing(t, func(e *Engine, call int) Result {
		var answer error
		if call == 3 {
			answer = errors.New("the user cancelled it")
		}
		if err := e.heard(time.Now().Add(-time.Minute), answer); err != nil {
			return errorResult("%v", err)
		}
		// As if the program had run for that minute.
		e.prog.started = e.prog.started.Add(-time.Minute)
		return Result{Text: "ok"}
	})
	r := runProgram(New(nil), keepsTrying)
	if *calls != 3 || strings.Contains(r.Text, "caught") {
		t.Errorf("%d steps ran", *calls)
	}
	tells(t, r, true, "the user cancelled it", "probe ×2")
}

// Pausing, or giving the call up, lets the step under way finish and starts no other.
func TestProgramStopsAfterTheStepUnderWay(t *testing.T) {
	t.Setenv("UCU_HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(control.Home(), "config.json"), []byte(`{"allow": ["desktop"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctl := control.New()
	if err := ctl.Ready(); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, c := range []struct {
		name string
		stop func()
	}{{"paused", func() { ctl.SetPaused(true) }}, {"cancelled", cancel}} {
		t.Run(c.name, func(t *testing.T) {
			calls := probing(t, func(_ *Engine, call int) Result {
				if call == 2 {
					c.stop()
				}
				return Result{Text: "ok"}
			})
			r := runProgram(New(ctl).For(ctx, true), keepsTrying)
			ctl.SetPaused(false)
			if *calls != 2 || strings.Contains(r.Text, "caught") {
				t.Errorf("%d steps ran", *calls)
			}
			tells(t, r, true, c.name, "probe ×2")
		})
	}
}

// Shutting agents out of an app stops a call that waits in it, as pausing does: a wait went on
// for 6 s (2026-12-13).
func TestAWaitEndsWhenTheAppIsShutOff(t *testing.T) {
	t.Setenv("UCU_HOME", t.TempDir())
	rules := func(s string) {
		if err := os.WriteFile(filepath.Join(control.Home(), "config.json"), []byte(s), 0o600); err != nil {
			t.Error(err)
		}
	}
	for name, wait := range map[string]func(*Engine) Result{
		"a program's sleep": func(e *Engine) Result { return runProgram(e, `tool("probe"); sleepMs(8000)`) },
		"wait_for": func(e *Engine) Result {
			e.using.Store(&appUse{"s", "desktop", "the screen"})
			return e.waitFor("s", waitArgs{appArgs: appArgs{App: "no such app"}, Text: "x", Timeout: 8})
		},
	} {
		t.Run(name, func(t *testing.T) {
			rules(`{"allow": ["desktop"]}`)
			ctl := control.New()
			if err := ctl.Ready(); err != nil {
				t.Skip(err)
			}
			probing(t, func(*Engine, int) Result { return Result{Text: "ok"} })
			time.AfterFunc(500*time.Millisecond, func() { rules(`{"deny": ["desktop"]}`) })
			began := time.Now()
			r := wait(New(ctl))
			if took := time.Since(began); took > 4*time.Second {
				t.Errorf("it went on for %v", took)
			}
			tells(t, r, true, "no longer lets agents use")
		})
	}
}

// A program that goes wrong says where, and lists what it did, so that the agent does not
// send the same message again; one that never ends is cut off by its steps.
func TestProgramReportsWhatItHadDone(t *testing.T) {
	calls := probing(t, func(_ *Engine, call int) Result {
		if call == 3 {
			return errorResult("the window is gone")
		}
		return Result{Text: "ok"}
	})
	e := New(nil)
	r := runProgram(e, "store.next = 7;\ntool('probe');\ntool('probe');\ntool('probe');")
	tells(t, r, true, "stopped at line 4 (step 3): the window is gone", "line 2: probe", "line 3: probe", "running these again may")
	tells(t, runProgram(e, "return store.next"), false, "Returned: 7") // what it kept is not lost

	most := programSteps
	programSteps = 5
	t.Cleanup(func() { programSteps = most })
	*calls = 10
	tells(t, runProgram(e, "for (;;) tool('probe');"), true, "may take 5 steps", "probe ×5")
}

// Some tools would let a program leave its limits: run others under them, or wait for the
// user's hands. A batch cannot hold a program either.
func TestProgramCannotUseEveryTool(t *testing.T) {
	e := New(nil)
	for _, name := range []string{"run_script", "batch", "ask_user"} {
		tells(t, runProgram(e, `tool("`+name+`", {steps: [], code: "1"})`), true, name+" ", "in a program")
	}
	r := e.Call("s", "test", "batch", json.RawMessage(`{"steps":[{"tool":"run_script","args":{"code":"return 1"}}]}`))
	tells(t, r, true, "cannot run inside a batch")
}

// The log keeps of a program how long it was and how it went, not its source nor what it
// threw, which may quote what it read.
func TestProgramLog(t *testing.T) {
	e := New(nil)
	path := filepath.Join(t.TempDir(), "log.jsonl")
	e.Journal = journal.Open(path)
	for _, key := range []string{"code", "Code", "CODE"} {
		args, _ := json.Marshal(map[string]string{key: "throw new Error('hunter' + 2) // hunter2"})
		tells(t, e.Call("s", "test", scriptTool, args), true, "hunter2")
	}
	b, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(b), "hunter") || !strings.Contains(string(b), "stopped at line 1") {
		t.Errorf("%v %s", err, b)
	}
}

// The command line gives all its calls one session, so what a program keeps there would reach
// whoever runs the next one, in another terminal.
func TestStoreStaysWithItsConnection(t *testing.T) {
	e := New(nil)
	ctx := context.Background()
	for _, c := range []struct {
		holds bool
		want  string
	}{{false, "Done"}, {true, "Returned: 7"}} {
		runProgram(e.For(ctx, c.holds), "store.it = 7")
		tells(t, runProgram(e.For(ctx, c.holds), "return store.it"), false, c.want)
		if !c.holds {
			if r := runProgram(e, "return store.it"); strings.Contains(r.Text, "7\n") {
				t.Errorf("kept: %s", r.Text)
			}
		}
	}
}

func TestConcurrentProgramStore(t *testing.T) {
	e := New(nil)
	started := make(chan struct{})
	probing(t, func(*Engine, int) Result { close(started); return Result{Text: "ok"} })
	finished := make(chan Result, 1)
	go func() {
		finished <- runProgram(e.For(context.Background(), true), "store.first=1; tool('probe'); sleepMs(350)")
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("first program did not start")
	}
	tells(t, runProgram(e.For(context.Background(), true), "store.second=2"), false, "Done")
	tells(t, <-finished, false, "Done")
	tells(t, runProgram(e, "return store.first+store.second"), false, "Returned: 3")
}

// Inside run_script, error hints must name run_script methods and JS option objects rather
// than standalone MCP tool names (like set_value or browser_tabs), while standalone calls
// and explicit tool(...) pass-throughs keep standalone tool wording.
func TestProgramErrorHintsUseScriptAPI(t *testing.T) {
	popup := platform.Node{ID: 7, Role: "AXPopUpButton", Label: "Start after", Value: "5 minutes", X: 100, Y: 100, W: 80, H: 24}
	at := target{app: platform.App{PID: 1 << 30, Name: "Fake", BundleID: "test.fake"}, win: platform.Window{ID: 42, W: 400, H: 300}, view: View{Scale: 1}}
	target0, seeTarget0, seeNodes0, seeNode0, subject0 := targetFor, seeTarget, seeNodes, seeNode, subjectFor
	t.Cleanup(func() { targetFor, seeTarget, seeNodes, seeNode, subjectFor = target0, seeTarget0, seeNodes0, seeNode0, subject0 })
	targetFor = func(string, string) (target, error) { return at, nil }
	seeTarget = func(string, string, bool) (target, error) { return at, nil }
	seeNodes = func(target) (*platform.Snapshot, error) {
		return &platform.Snapshot{Nodes: []platform.Node{popup}, W: 400, H: 300}, nil
	}
	seeNode = func(_ target, id int) (*platform.Node, error) {
		if id == popup.ID {
			n := popup
			return &n, nil
		}
		return nil, errors.New("element gone")
	}
	subjectFor = func(how admission, args json.RawMessage) (control.Subject, string, bool, error) {
		var a struct{ App string }
		if _ = json.Unmarshal(args, &a); a.App == "Fake" {
			return control.Subject{ID: "test.fake", Name: "Fake"}, "", true, nil
		}
		return subject0(how, args)
	}
	e := New(nil)

	// Standalone click on a popup menu suggests set_value and allow_focus_change=true.
	standalone := e.click("s", clickArgs{appArgs: appArgs{App: "Fake"}, pointArgs: pointArgs{Element: 7}})
	tells(t, standalone, true, "allow_focus_change=true", "set_value")

	// Inside run_script, a.click on a popup menu suggests select(target, option) and {allow_focus_change: true}.
	inProg := runProgram(e, `app("Fake").click({role: "popup"})`)
	tells(t, inProg, true, "{allow_focus_change: true}", "select(target, option)")
	if strings.Contains(inProg.Text, "set_value") {
		t.Errorf("run_script popup error still mentioned set_value: %s", inProg.Text)
	}

	// Explicit tool("click", ...) inside run_script keeps standalone tool hints.
	viaTool := runProgram(e, `tool("click", {app: "Fake", element: 7})`)
	tells(t, viaTool, true, "allow_focus_change=true", "set_value")

	// Lower-level helper error adaptation for run_script.
	cases := []struct {
		in, want, forbid string
	}{
		{
			`TextEdit is not running. open_app("TextEdit") starts it in the background and reads its window as get_app_state does; for a task that is clear go on with run_script right away, beginning with const a = open("TextEdit")`,
			`open("TextEdit") starts it in the background`, "open_app",
		},
		{
			`Notes has no window matching "Foo"; use list_windows`,
			`windows() lists them`, "list_windows",
		},
		{
			`date failed; fill in its parts one by one with set_value on each`,
			`with fill on each`, "set_value",
		},
		{
			`there is no tab 9 known; browser_tabs lists the tabs`,
			`tabs() lists the tabs`, "browser_tabs",
		},
		{
			`keys need it in front; pass foreground=true once they pause`,
			`pass {foreground: true}`, "foreground=true",
		},
	}
	for _, tc := range cases {
		got := adaptProgramError(tc.in)
		if !strings.Contains(got, tc.want) || strings.Contains(got, tc.forbid) {
			t.Errorf("adaptProgramError(%q) = %q, want %q without %q", tc.in, got, tc.want, tc.forbid)
		}
	}

	// help("sleep") resolves to the sleepMs documentation.
	if h := programHelp("sleep"); !strings.Contains(h, "sleepMs(ms)") {
		t.Errorf("help(\"sleep\") = %q, want sleepMs(ms)", h)
	}

	// Unitless sleep(1) is rejected before any earlier step runs.
	calls := probing(t, func(*Engine, int) Result { return Result{Text: "ok"} })
	r := runProgram(e, "tool('probe');\nsleep(1);")
	tells(t, r, true, "stopped at line 2 (step 0)", "sleepMs", "changed nothing yet")
	if *calls != 0 {
		t.Errorf("probe ran %d times before unitless sleep was rejected", *calls)
	}
}
