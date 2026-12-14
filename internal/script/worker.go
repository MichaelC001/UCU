package script

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"modernc.org/quickjs"
)

//go:embed api.js
var api string

// apiLine is where api.js is evaluated, so the lines of an error's stack tell the program's
// from its own: the engine gives every source the same name. A program has fewer lines.
const apiLine = 100_000

// arrow is a program written as a function: an agent that calls the tools from JavaScript
// itself (Codex) passes String(() => { … }), which spares it quoting the program.
var arrow = regexp.MustCompile(`^\s*(async\s*)?\(\s*\)\s*=>\s*\{[\s\S]*\}[\s;]*$`)

var stackLine = regexp.MustCompile(`:(\d+)(?::\d+)?\)?(?:\n|$)`)

// Work is the worker process: it reads a program from in, runs it, and writes its requests
// and how it ended to out.
func Work(in io.Reader, out io.Writer) error {
	w := &worker{wire: newWire(in, out)}
	var s start
	if err := w.dec.Decode(&s); err != nil {
		return err
	}
	o := w.run(s)
	o.Value, o.Printed, o.Error = Clip(o.Value, MaxOutput), Clip(o.Printed, MaxOutput), Clip(o.Error, 2000)
	return w.enc.Encode(message{Outcome: &o})
}

type worker struct {
	wire
	vm     *quickjs.VM
	halted bool        // the daemon ended the program
	stuck  bool        // it computed for too long
	lost   error       // the daemon is gone
	think  *time.Timer // runs while the program does
}

func (w *worker) run(s start) (o Outcome) {
	if len(s.Source) > maxSource {
		return Outcome{Error: fmt.Sprintf("the program is longer than %d KB", maxSource>>10)}
	}
	vm, err := quickjs.NewVM()
	if err != nil {
		return Outcome{Error: err.Error()}
	}
	w.vm = vm
	vm.SetMemoryLimit(maxHeap)
	vm.SetModuleLoader(func(*quickjs.VM, string) (string, error) { return "", errors.New("there are no modules to import") }, nil)
	dropped := trackRejections(vm)
	if err := vm.RegisterHostFunc("__send", w.send); err != nil {
		return Outcome{Error: err.Error()}
	}
	store, _ := json.Marshal(string(s.Store))
	load := "globalThis.__api = " + strings.Repeat("\n", apiLine) + strings.TrimSpace(api) + "(__send, " + string(store) + "); delete globalThis.__send;" +
		"Object.defineProperty(globalThis, '__api', {enumerable: false});"
	if _, err := vm.Eval(load, quickjs.EvalGlobal); err != nil {
		return Outcome{Error: "the program's functions did not load: " + err.Error()}
	}

	w.think = time.AfterFunc(maxThinking, func() { w.stuck = true; vm.Interrupt() })
	defer w.think.Stop()
	// What it returns, prints and keeps becomes JSON by the program's own code, as it likes.
	asJSON := func(which string) (string, error) {
		w.stuck = false
		w.think.Reset(maxThinking)
		v, err := vm.Eval("__api."+which+"()", quickjs.EvalGlobal)
		w.think.Stop()
		if w.stuck {
			err = errors.New("turning it into JSON does not end")
		}
		return fmt.Sprint(v), err
	}
	defer func() {
		w.think.Stop()
		if w.lost != nil {
			return
		}
		var r struct{ Value, Printed string }
		if text, err := asJSON("result"); err == nil {
			_ = json.Unmarshal([]byte(text), &r)
		} else if o.Error == "" {
			o.Error = "what it returned is no JSON: " + err.Error()
		}
		o.Value, o.Printed = r.Value, r.Printed
		text, err := asJSON("store")
		switch {
		case err != nil:
			err = fmt.Errorf("store is no JSON, so it was not kept: %v", err)
		case len(text) > MaxStore:
			o.Store, o.Unkept = fitStore(text)
		default:
			o.Store = json.RawMessage(text)
		}
		if err != nil && o.Error == "" {
			o.Error = err.Error()
		}
	}()
	fail := func(err error) Outcome {
		if w.halted {
			return Outcome{}
		}
		if w.stuck {
			return Outcome{Error: fmt.Sprintf("it computed for %.0f s without doing anything to an app: a loop that never ends?", maxThinking.Seconds())}
		}
		return failure(err)
	}

	// The program is the body of an async function on line 1, so its lines keep their
	// numbers and it may await and return.
	program := "async () => {" + s.Source + "\n}"
	if arrow.MatchString(s.Source) {
		program = "async " + strings.TrimPrefix(strings.TrimRight(strings.TrimSpace(s.Source), "; \n\t\r"), "async")
	}
	if _, err := vm.Eval("__api.run("+program+")", quickjs.EvalGlobal); err != nil {
		return fail(err)
	}
	for {
		if _, err := vm.ExecutePendingJobs(); err != nil {
			return fail(err)
		}
		if w.halted {
			return Outcome{}
		}
		if failed, _ := vm.Eval("__api.failed()", quickjs.EvalGlobal); failed == true {
			v, err := vm.EvalValue("__api.failure()", quickjs.EvalGlobal)
			if err != nil {
				return fail(err)
			}
			defer v.Free()
			return fail(quickjs.ErrorFromValue(v))
		}
		more, err := vm.Eval("__api.timer()", quickjs.EvalGlobal)
		if err != nil {
			return fail(err)
		}
		if more != true {
			break
		}
	}
	if err := dropped(); err != nil { // an async function nothing awaited failed
		return fail(err)
	}
	if ended, _ := vm.Eval("__api.ended()", quickjs.EvalGlobal); ended != true {
		return Outcome{Error: "it awaits something that never comes"}
	}
	return Outcome{}
}

// fitStore leaves out the largest entries of a store that is too large: what a program did and
// the rest of what it kept are not lost for one page too many.
func fitStore(text string) (json.RawMessage, string) {
	var all map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &all); err != nil {
		return nil, fmt.Sprintf("store is larger than %d KB, so it was not kept", MaxStore>>10)
	}
	var out []string
	for size := len(text); size > MaxStore; {
		largest := ""
		for key, v := range all {
			if largest == "" || len(v) > len(all[largest]) || len(v) == len(all[largest]) && key < largest {
				largest = key
			}
		}
		out = append(out, fmt.Sprintf("store.%s (%d KB)", Clip(largest, 60), len(all[largest])>>10))
		size -= len(all[largest]) + len(largest)
		delete(all, largest)
	}
	left, _ := json.Marshal(all)
	return left, fmt.Sprintf("not kept, as store holds at most %d KB: %s", MaxStore>>10, strings.Join(out, ", "))
}

// send passes a request of the program on and waits for the answer.
func (w *worker) send(args []any) (any, error) {
	w.think.Stop()
	defer func() { w.think.Reset(maxThinking) }()
	if w.halted || w.lost != nil { // an interrupt takes a moment to reach a program
		w.vm.Interrupt()
		return `{"error":"stopped"}`, nil
	}
	var r Request
	text, _ := args[0].(string)
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		return nil, err
	}
	var reply json.RawMessage
	err := w.enc.Encode(message{Request: &r})
	if err == nil {
		err = w.dec.Decode(&reply)
	}
	if err != nil {
		w.lost = err
		w.halted = true
		w.vm.Interrupt()
		return `{"error":"stopped"}`, nil
	}
	var h struct{ Halt bool }
	if _ = json.Unmarshal(reply, &h); h.Halt {
		w.halted = true
		w.vm.Interrupt()
	}
	return string(reply), nil
}

// failure is an error of the program with the line it came from.
func failure(err error) Outcome {
	var e *quickjs.Error
	if !errors.As(err, &e) {
		return Outcome{Error: err.Error()}
	}
	o := Outcome{Error: e.Error(), Line: e.LineNumber}
	if o.Line == 0 {
		for _, m := range stackLine.FindAllStringSubmatch(e.Stack, -1) {
			if n, _ := strconv.Atoi(m[1]); n > 0 && n < apiLine {
				o.Line = n
				break
			}
		}
	}
	o.Error = strings.TrimPrefix(o.Error, "Error: ")
	return o
}
