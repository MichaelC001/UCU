package script

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == WorkerCommand {
		maxThinking = 400 * time.Millisecond
		if Work(os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

func run(t *testing.T, ctx context.Context, source, store string, serve func(Request) Reply) Outcome {
	t.Helper()
	exe, _ := os.Executable()
	if serve == nil {
		serve = func(r Request) Reply { return Reply{Value: r.Op} }
	}
	over := func() string {
		if ctx.Err() != nil {
			return "cancelled"
		}
		return ""
	}
	o, err := Run(ctx, Program{exe, []string{WorkerCommand}}, source, json.RawMessage(store), serve, over)
	if err != nil {
		o.Error = "process: " + err.Error()
	}
	return o
}

// A program reaches nothing of the computer but what api.js hands on to the daemon: no
// files, network, processes, environment, modules, nor the raw channel to the daemon.
func TestProgramIsConfined(t *testing.T) {
	t.Setenv("UCU_TEST_SECRET", "x")
	o := run(t, context.Background(), `
		const names = ["process", "require", "std", "os", "bjson", "Deno", "Bun", "fetch", "XMLHttpRequest", "WebSocket", "Worker", "scriptArgs", "loadScript", "__send", "navigator"];
		const there = names.filter(n => globalThis[n] !== undefined);
		let imported = [];
		for (const m of ["std", "os", "fs", "node:fs", "./x.js", "/etc/hosts", "https://example.com/x.js"]) {
			try { await import(m); imported.push(m); } catch {}
		}
		return {there, imported, send: typeof __api.send};`, "", nil)
	if o.Error != "" || o.Value != `{"there":[],"imported":[],"send":"undefined"}` {
		t.Fatalf("%+v", o)
	}
}

// Codex calls the tools from JavaScript of its own and passes a program as a function's source.
func TestProgramAsAFunction(t *testing.T) {
	for _, source := range []string{"() => {\n  return app('A').exists('b');\n}", "async () => { return await app('A').exists('b'); };", "const f = () => { return 1 };\nreturn app('A').exists('b');"} {
		if o := run(t, context.Background(), source, "", func(Request) Reply { return Reply{Value: true} }); o.Value != "true" {
			t.Errorf("%s: %+v", source, o)
		}
	}
}

// What ends a program that would never end by itself, or eat the Mac's memory, and leaves
// the daemon with a reason.
func TestRunawayProgramsEnd(t *testing.T) {
	for source, want := range map[string]string{
		`print("before"); while (true) {}`:                                         "loop that never ends",
		`while (true) { try { while (true) {} } catch {} }`:                        "loop that never ends",
		`const a = []; while (true) a.push(new Array(1e5).fill(1.5));`:             "memory",
		`let s = "x"; while (true) s += s + s;`:                                    "",
		`const f = () => f(); f();`:                                                "stack",
		`await new Promise(() => {}); print("never");`:                             "never comes",
		`(function again() { Promise.resolve().then(again); })(); await 1; return`: "",
	} {
		start := time.Now()
		o := run(t, context.Background(), source, "", nil)
		if o.Error == "" && !strings.Contains(source, "again") || !strings.Contains(o.Error, want) || time.Since(start) > 8*time.Second {
			t.Errorf("%s\n-> %+v after %v", source, o, time.Since(start))
		}
	}
	if o := run(t, context.Background(), `store.n = 1; print("before"); while (true) {}`, "", nil); o.Printed != "before\n" || string(o.Store) != `{"n":1}` {
		t.Errorf("what it had done is lost: %+v", o)
	}
}

// A failure is told with its line, also when the program awaited nothing.
func TestFailuresAreTold(t *testing.T) {
	serve := func(r Request) Reply {
		if r.Op == "act" {
			return Reply{Error: "no such button"}
		}
		return Reply{}
	}
	for source, line := range map[string]int{
		"\napp('X').click('a')":         2,
		"\n\nawait app('X').click('a')": 3,
		"async function main() {\n sleepMs(1);\n await app('X').click('a')\n}\nmain()":   3,
		"async function main() {\n await sleepMs(1);\n undefined.x\n}\nmain(); return 1": 3,
		"[1].forEach(async n => {\n await sleepMs(1);\n app('X').click('a') });":         3,
		"setTimeout(() => {\n app('X').click('a') }, 10)":                              2,
		"let a = 1;\nlet b = ;": 2,
		"try { app('X').click('a') } catch {}\nthrow new Error('mine')": 2,
	} {
		if o := run(t, context.Background(), source, "", serve); o.Error == "" || o.Line != line {
			t.Errorf("%s\n-> %+v, want line %d", source, o, line)
		}
	}
	if o := run(t, context.Background(), "try { app('X').click('a') } catch (e) { return e.message }", "", serve); o.Error != "" || o.Value != "no such button" {
		t.Errorf("caught: %+v", o)
	}
}

// Stopped by the daemon, a program does nothing more, whatever it catches, and what it left
// in store is kept; ended by its agent, it goes at once.
func TestStopAndCancel(t *testing.T) {
	asked := 0
	o := run(t, context.Background(), `store.done = 0; while (true) { try { app("X").click("a"); store.done++ } catch {} }`, "", func(Request) Reply {
		if asked++; asked == 3 {
			return Reply{Stop: "paused"}
		}
		return Reply{}
	})
	if o.Error != "paused" || asked != 3 || string(o.Store) != `{"done":2}` && string(o.Store) != `{"done":3}` {
		t.Errorf("stopped: %+v after %d requests", o, asked)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	start := time.Now()
	if o := run(t, ctx, `while (true) {}`, "", nil); o.Error != "cancelled" || time.Since(start) > 900*time.Millisecond {
		t.Errorf("cancelled: %+v after %v", o, time.Since(start))
	}
}

func TestStoreGoesOn(t *testing.T) {
	o := run(t, context.Background(), `store.rows.push(2); return store.rows`, `{"rows":[1]}`, nil)
	if o.Value != "[1,2]" || string(o.Store) != `{"rows":[1,2]}` {
		t.Errorf("%+v", o)
	}
}

// A store too large loses its largest entries only: it once failed the whole program, whose
// steps were then done again (Windows, 2026-12-14).
func TestStoreTooLarge(t *testing.T) {
	o := run(t, context.Background(), `store.page = "页".repeat(400000); store.rows = [1, 2]; store.text = "x".repeat(500000); return "done"`, "", nil)
	var kept map[string]any
	if err := json.Unmarshal(o.Store, &kept); err != nil {
		t.Fatal(err)
	}
	if o.Error != "" || o.Value != "done" || !strings.Contains(o.Unkept, "store.page") || strings.Contains(o.Unkept, "store.text") || kept["rows"] == nil || kept["text"] == nil || kept["page"] != nil {
		t.Errorf("%q, %q, %q, kept %d KB", o.Error, o.Value, o.Unkept, len(o.Store)>>10)
	}
}

// Turning what it returns, prints or keeps into JSON runs the program's code too, with the
// same limit: a loop there held the call until its whole time was up.
func TestEndlessConversions(t *testing.T) {
	for _, source := range []string{"return {toJSON() { for (;;) {} }}", "store.it = {toJSON() { for (;;) {} }}; return 1"} {
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		o := run(t, ctx, source, "", nil)
		cancel()
		if o.Error == "" || time.Since(start) > 3*time.Second {
			t.Errorf("%s: %+v after %s", source, o, time.Since(start))
		}
	}
}

// Waiting requires an explicit unit so a model never writes sleep(1) expecting 1 second
// and silently gets 1 millisecond.
func TestSleepRequiresExplicitUnit(t *testing.T) {
	var got []float64
	serve := func(r Request) Reply {
		if r.Op == "sleep" {
			var a struct {
				MS float64 `json:"ms"`
			}
			_ = json.Unmarshal(r.Args, &a)
			got = append(got, a.MS)
		}
		return Reply{}
	}
	o := run(t, context.Background(), `
		sleepMs(250);
		sleep("500ms");
		sleep("1.5s");
		sleep("2 seconds");
		sleep({ms: 300});
		sleep({seconds: 2});
		sleep({s: 0.25});
	`, "", serve)
	if o.Error != "" {
		t.Fatalf("explicit-unit waits failed: %+v", o)
	}
	want := []float64{250, 500, 1500, 2000, 300, 2000, 250}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("sleep[%d] = %v ms, want %v ms", i, got[i], want[i])
		}
	}

	for _, bad := range []string{
		`sleep(1)`,
		`sleep(1000)`,
		`sleep("1")`,
		`sleep(-5)`,
		`sleep({ms: 100, seconds: 1})`,
		`sleepMs("500")`,
		`sleepMs(-1)`,
	} {
		got = nil
		o := run(t, context.Background(), bad, "", serve)
		if o.Error == "" || !strings.Contains(o.Error, "sleepMs") {
			t.Errorf("%s -> %+v, want error naming sleepMs", bad, o)
		}
		if len(got) != 0 {
			t.Errorf("%s sent sleep request %v instead of failing", bad, got)
		}
	}

	// Static bare-number sleep(...) must reject the entire script before any earlier step
	// executes, preventing partial side effects (like a Submit click) that a retry would repeat.
	for _, tc := range []struct {
		src  string
		line int
	}{
		{"app('X').click('Submit');\nsleep(1);", 2},
		{"app('X').click('Submit');\nsleep( 0.5 );", 2},
		{"app('X').click('Submit');\n\nsleep(2 * 1000);", 3},
		{"app('X').click('Submit');\nsleep(-1);", 2},
		{"app('X').click('Submit');\nsleep?.(500);", 2},
		{"app('X').click('Submit');\nconst s = `${sleep(1)}`;", 2},
	} {
		var calls int
		o := run(t, context.Background(), tc.src, "", func(r Request) Reply {
			calls++
			return Reply{}
		})
		if o.Error == "" || !strings.Contains(o.Error, "sleepMs") || o.Line != tc.line {
			t.Errorf("%q -> %+v, want sleepMs error at line %d", tc.src, o, tc.line)
		}
		if calls != 0 {
			t.Errorf("%q executed %d step(s) before rejecting unitless sleep", tc.src, calls)
		}
	}

	// Dynamic arguments (variables) are checked at runtime, not rejected statically.
	var dynCalls int
	o = run(t, context.Background(), "app('X').click('Submit');\nconst wait = 1;\nsleep(wait);", "", func(r Request) Reply {
		dynCalls++
		return Reply{}
	})
	if o.Error == "" || !strings.Contains(o.Error, "sleepMs") || o.Line != 3 {
		t.Errorf("dynamic sleep(wait) -> %+v, want runtime error at line 3", o)
	}
	if dynCalls != 1 {
		t.Errorf("dynamic sleep(wait) ran %d prior steps, want 1", dynCalls)
	}

	// Comments, strings, regexes, method calls, and string concatenation must not trigger
	// false positives in the pre-execution scan.
	got = nil
	o = run(t, context.Background(), `
		// sleep(1)
		/* sleep(2) */
		const a = "sleep(3)";
		const b = `+"`sleep(4)`"+`;
		const r = /sleep(5)/;
		const o = { sleep(n) { return n; } };
		sleep(1 + "s");
		return [a.length, b.length, r.test("sleep(5)"), o.sleep(6)];
	`, "", serve)
	if o.Error != "" || len(got) != 1 || got[0] != 1000 {
		t.Errorf("non-unitless sleep cases failed: %+v, got=%v", o, got)
	}
}
