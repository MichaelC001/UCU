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
		"async function main() {\n sleep(1);\n await app('X').click('a')\n}\nmain()":   3,
		"async function main() {\n await sleep(1);\n undefined.x\n}\nmain(); return 1": 3,
		"[1].forEach(async n => {\n await sleep(1);\n app('X').click('a') });":         3,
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
