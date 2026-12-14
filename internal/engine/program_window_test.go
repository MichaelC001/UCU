package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ucu/internal/control"
	"ucu/internal/platform"
)

// fakeWindow is a window made of nodes, which a test changes as its app would, and the
// tools that act on it, which only note what they were called with.
type fakeWindow struct {
	nodes []platform.Node
	did   []string // tool and element, and the text of type_text and set_value
	reads int
	after func(tool string, element int) // what the app does then

	focus      int  // the element with the keyboard focus, after a click the one clicked
	keepsFocus bool // a click moves it nowhere
}

func inFakeWindow(t *testing.T, nodes ...platform.Node) *fakeWindow {
	t.Helper()
	w := &fakeWindow{nodes: nodes}
	at := target{app: platform.App{PID: 1 << 30, Name: "Fake", BundleID: "test.fake"}, win: platform.Window{ID: 1, W: 100, H: 100}, view: View{Scale: 1}}
	target0, nodes0, node0 := seeTarget, seeNodes, seeNode
	item0, whole0, inView0 := itemRole, writesWhole, inViewOnly
	itemRole, writesWhole, inViewOnly = "", false, false // a window of the Mac, also on Windows
	seeTarget = func(string, string, bool) (target, error) { return at, nil }
	seeNodes = func(target) (*platform.Snapshot, error) {
		w.reads++
		out := &platform.Snapshot{Nodes: append([]platform.Node{}, w.nodes...)}
		for i := range out.Nodes {
			if out.Nodes[i].W == 0 {
				out.Nodes[i].W, out.Nodes[i].H = 10, 10
			}
		}
		return out, nil
	}
	seeNode = func(_ target, id int) (*platform.Node, error) {
		w.reads++
		for i := range w.nodes {
			if w.nodes[i].ID == id {
				n := w.nodes[i]
				return &n, nil
			}
		}
		return nil, fmt.Errorf("element %d is gone", id)
	}
	// No app runs under this name; the call is approved for it all the same.
	subject0 := subjectFor
	subjectFor = func(how admission, args json.RawMessage) (control.Subject, string, bool, error) {
		var a struct{ App string }
		if _ = json.Unmarshal(args, &a); a.App == "test.fake" || a.App == "Fake" {
			return control.Subject{ID: "test.fake", Name: "Fake"}, "", true, nil
		}
		return subject0(how, args)
	}
	focused0 := focusedIn
	focusedIn = func(int, uint32) *platform.Node {
		n, err := seeNode(at, w.focus)
		if err != nil {
			return nil
		}
		n.Focused = true
		return n
	}
	tools := map[string]ToolSpec{}
	for _, name := range []string{"click", "type_text", "press_key", "set_value"} {
		tools[name] = toolsByName[name]
		spec := toolsByName[name]
		spec.run = func(_ *Engine, _ string, raw json.RawMessage) Result {
			var a struct {
				Element          int
				Text, Value, Key string
			}
			_ = json.Unmarshal(raw, &a)
			w.did = append(w.did, strings.TrimSpace(fmt.Sprintf("%s %d %s%s%s", name, a.Element, a.Text, a.Value, a.Key)))
			if name == "click" && !w.keepsFocus {
				w.focus = a.Element
			}
			if w.after != nil {
				w.after(name, a.Element)
			}
			return Result{Text: "ok"}
		}
		toolsByName[name] = spec
	}
	t.Cleanup(func() {
		subjectFor, focusedIn = subject0, focused0
		seeTarget, seeNodes, seeNode = target0, nodes0, node0
		itemRole, writesWhole, inViewOnly = item0, whole0, inView0
		for name, spec := range tools {
			toolsByName[name] = spec
		}
	})
	return w
}

func (w *fakeWindow) set(id int, value any) {
	for i := range w.nodes {
		if w.nodes[i].ID == id {
			w.nodes[i].Value = value
		}
	}
}

// list is a list whose rows show these texts, each row with a button, a check box and a
// field of its own: ids 10, 11.. for the first row, 20, 21.. for the next.
func list(rows ...string) []platform.Node {
	out := []platform.Node{{ID: 1, Role: "AXTable", Label: "People"}}
	for i, text := range rows {
		id := 10 * (i + 1)
		out = append(out, platform.Node{ID: id, Role: "AXRow", Depth: 1},
			platform.Node{ID: id + 1, Role: "AXStaticText", Value: text, Depth: 2},
			platform.Node{ID: id + 2, Role: "AXButton", Label: "Delete", Depth: 2},
			platform.Node{ID: id + 3, Role: "AXCheckBox", Label: "Done", Value: "0", Depth: 2},
			platform.Node{ID: id + 4, Role: "AXTextField", Value: "1", TextInput: true, Depth: 2})
	}
	return out
}

// ruled is a Controller that goes by these rules.
func ruled(t *testing.T) (ctl *control.Controller, rules func(string)) {
	t.Helper()
	t.Setenv("UCU_HOME", t.TempDir())
	rules = func(s string) {
		if err := os.WriteFile(filepath.Join(control.Home(), "config.json"), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rules(`{"allow": ["desktop", "test.fake"]}`)
	ctl = control.New()
	if err := ctl.Ready(); err != nil {
		t.Skip(err)
	}
	return ctl, rules
}

const denied = `{"allow": ["desktop"], "deny": ["test.fake"]}`

// An app the user shuts out while a program runs is not read again: not by a wait under
// way, nor for what the program's end shows of its window.
func TestProgramReadsNothingOnceDenied(t *testing.T) {
	t.Run("waiting", func(t *testing.T) {
		ctl, rules := ruled(t)
		w := inFakeWindow(t)
		see := seeNodes
		seeNodes = func(at target) (*platform.Snapshot, error) {
			if w.reads == 1 {
				rules(denied)
			}
			return see(at)
		}
		r := runProgram(New(ctl), `try { app("test.fake").waitFor("it", {timeout: 1500}); } catch (e) { print("caught"); }`)
		if w.reads > 2 || strings.Contains(r.Text, "caught") {
			t.Errorf("read %d times", w.reads)
		}
		tells(t, r, true, "lets agents use Fake")
	})
	t.Run("at the end", func(t *testing.T) {
		ctl, rules := ruled(t)
		for _, end := range []string{"", "throw new Error('no')"} {
			rules(`{"allow": ["desktop", "test.fake"]}`)
			probing(t, func(e *Engine, _ int) Result {
				e.prog.last = &target{app: platform.App{PID: 1 << 30, Name: "Fake", BundleID: "test.fake"}}
				rules(denied)
				return Result{Text: "ok"}
			})
			if r := runProgram(New(ctl), "tool('probe');"+end); strings.Contains(r.Text, "Fake") {
				t.Errorf("its window was looked for: %s", r.Text)
			}
		}
	})
}

// The program's process is not trusted to name its requests truly: a program can change how
// its objects are written as JSON, and had the daemon run tools it may not use (review of
// 2026-12-13).
func TestProgramCannotRewriteItsRequests(t *testing.T) {
	calls := probing(t, func(*Engine, int) Result { return Result{Text: "ok"} })
	w := inFakeWindow(t)
	for _, tool := range []string{"batch", "run_script", "probe"} {
		r := runProgram(New(nil), `
			Object.prototype.toJSON = function () { if (this.tool === "click") this.tool = "`+tool+`"; return this; };
			app("Fake").click([1, 1], {steps: [{tool: "probe"}], code: "tool('probe')"});`)
		if *calls != 0 || len(w.did) != 0 {
			t.Fatalf("%s ran: %s", tool, r.Text)
		}
		tells(t, r, true, tool)
	}
}

// A field that shows 00123 is not one that holds 123, nor does a lost space go unnoticed:
// such a fill was skipped, and reported as done (review of 2026-12-13).
func TestFillComparesWholeText(t *testing.T) {
	field := platform.Node{ID: 5, Role: "AXTextField", Label: "Code", TextInput: true, Web: true}
	slider := platform.Node{ID: 5, Role: "AXSlider", Label: "Code"}
	popup := platform.Node{ID: 5, Role: "AXPopUpButton", Label: "Code"}
	for _, c := range []struct {
		node        platform.Node
		holds, want string
		written     bool
		shows       string // what the field makes of it
		failed      bool
	}{
		{field, "123", "00123", true, "00123", false},
		{field, "00123", "123", true, "00123", true},
		{field, "甲 乙", "甲乙", true, "甲乙", false},
		{field, "", "甲 乙", true, "甲乙", true},
		{field, "Abc", "abc", true, "abc", false},
		{field, "甲乙", "甲乙", false, "", false},
		{field, "", "00123", true, "123", true},
		{field, "", "13800000000", true, "138 0000 0000", false}, // a field that groups digits
		{field, "", "5", true, "5.00", false},
		{slider, "3.0", "3", false, "", false},
		{slider, "7", "3", true, "3.0", false},
		{popup, "甲 乙", "甲乙", true, "甲乙", false},
		{popup, "甲", "甲乙", true, "甲 乙", true},
	} {
		c.node.Value = c.holds
		w := inFakeWindow(t, c.node)
		w.after = func(tool string, _ int) {
			if tool == "type_text" || tool == "set_value" {
				w.set(5, c.shows)
			}
		}
		call := "fill"
		if c.node.Role == "AXPopUpButton" {
			call = "select"
		}
		r := runProgram(New(nil), fmt.Sprintf(`app("Fake").%s("Code", %q)`, call, c.want))
		if (len(w.did) > 0) != c.written || r.IsError != c.failed {
			t.Errorf("%s over %q, read back as %q: did %q, %s", c.want, c.holds, c.shows, w.did, r.Text)
		}
	}
}

// Lists use the same elements for other rows once they scroll or reload. An element a
// program kept is acted on only while its row is the same; one the program itself changed
// still is (review of 2026-12-13).
func TestProgramKeepsToTheRowItChose(t *testing.T) {
	a := `const a = app("Fake"), all = a.elements(), at = id => all.find(e => e.id === id);` + "\n"
	for _, c := range []struct {
		name, code string
		change     bool
		did        string
		failed     bool
	}{
		{"a row", `const r = a.rows()[0]; tool("probe"); a.click(r);`, true, "", true},
		{"a button of a row", `tool("probe"); a.click(at(12));`, true, "", true},
		{"read again meanwhile", `tool("probe"); a.elements(); a.click(at(12));`, true, "", true},
		{"the same row", `tool("probe"); a.click(at(12));`, false, "click 12", false},
		{"its check box, turned on", `a.click(at(13)); a.click(at(13)); a.click(at(12));`, false, "click 13,click 13,click 12", false},
		{"its field, typed into", `a.type("8", at(14)); a.type("8", at(14)); a.click(at(12));`, false, "type_text 14 8,type_text 14 8,click 12", false},
		{"its field, filled in", `a.fill(at(14), "198"); a.click(at(14)); a.click(at(12));`, false,
			"click 14,press_key 0 " + sk + "+a,type_text 14 198,click 14,click 12", false},
		{"its field, typed into, and then another row", `a.type("8", at(14)); tool("probe"); a.click(at(12));`, true, "type_text 14 8", true},
		{"looked up anew", `tool("probe"); a.click({role: "button", name: "Delete", nth: 0});`, true, "click 12", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := inFakeWindow(t, list("Ann", "Ben")...)
			probing(t, func(*Engine, int) Result {
				if c.change {
					w.set(11, "Cat")
				}
				return Result{Text: "ok"}
			})
			w.after = func(tool string, id int) {
				if tool == "click" && id == 13 {
					w.set(13, "1")
				}
				if tool == "type_text" {
					w.set(14, "198")
				}
			}
			r := runProgram(New(nil), a+c.code)
			if got := strings.Join(w.did, ","); got != c.did || r.IsError != c.failed {
				t.Errorf("did %q, want %q; %s", got, c.did, r.Text)
			}
		})
	}
}

// An ellipsis is literal, even at the length used in a listing.
func TestNameEndingInDots(t *testing.T) {
	w := inFakeWindow(t, platform.Node{ID: 5, Role: "AXButton", Label: "导出全部"})
	tells(t, runProgram(New(nil), `app("Fake").click("导出…", {timeout: 0})`), true, "导出全部")
	if len(w.did) != 0 {
		t.Errorf("did %q", w.did)
	}
	long := strings.Repeat("长", 130)
	w = inFakeWindow(t, platform.Node{ID: 5, Role: "AXButton", Label: long})
	tells(t, runProgram(New(nil), `app("Fake").click("`+clip(long, 120)+`", {timeout:0})`), true, "use a regex")
	if len(w.did) != 0 {
		t.Fatal(w.did)
	}
}

// What a program typed may be a password, in an app that does not say so: the list of its
// steps tells how much was typed, not what.
func TestProgramListsNoTypedText(t *testing.T) {
	w := inFakeWindow(t, platform.Node{ID: 5, Role: "AXTextField", Label: "Name", TextInput: true, Web: true})
	w.after = func(tool string, _ int) {
		if tool == "type_text" {
			w.set(5, "hunter2")
		}
	}
	r := runProgram(New(nil), `const a = app("Fake"); a.fill("Name", "hunter2"); a.type("hunter2"); a.type("hunter2", "Name"); throw new Error("no");`)
	tells(t, r, true, "fill", "type_text 7 characters")
	if strings.Contains(r.Text, "hunter2") {
		t.Errorf("the text is in: %s", r.Text)
	}
}

// A program cannot type at a point: the point was dropped, and the text went wherever the
// focus was, a password perhaps into the user name. Clicking the point first stays possible,
// for apps that can only be worked by their picture.
func TestTextIsNotTypedAtAPoint(t *testing.T) {
	r := New(nil).Call("s", "test", "type_text", json.RawMessage(`{"app":"No Such App","text":"pw","x":1,"y":2}`))
	tells(t, r, true, "click")
	w := inFakeWindow(t)
	tells(t, runProgram(New(nil), `app("Fake").type("pw", [1, 2])`), true, "click")
	if len(w.did) != 0 {
		t.Errorf("did %q", w.did)
	}
	tells(t, runProgram(New(nil), `const a = app("Fake"); a.click([1, 2]); a.type("pw");`), false, "Done")
	if len(w.did) != 2 {
		t.Errorf("did %q", w.did)
	}
}

// A recording keeps no text a step was refused for, nor a password under another spelling
// of the argument's name, which the tools take as well.
func TestRecordingDropsSecretText(t *testing.T) {
	for _, c := range []struct {
		args string
		mark *Mark
	}{{`{"app":"X","text":"hunter2","x":1,"y":2}`, &Mark{}}, {`{"app":"X","TEXT":"hunter2"}`, &Mark{Secure: true}},
		{`{"app":"X","text":"hunter2","x":1,"y":2}`, nil}, {`{"app":"X","text":"hunter2","Y":2}`, &Mark{}}} {
		r := &recorder{dir: t.TempDir()}
		r.save("type_text", json.RawMessage(c.args), c.mark, Result{Text: "ok"})
		r.save("press_key", json.RawMessage(`{"key":"Tab h u n t e r 2"}`), &Mark{}, Result{Text: "ok", secure: true})
		if b, err := os.ReadFile(filepath.Join(r.dir, "steps.jsonl")); err != nil || strings.Contains(string(b), "hunter2") || strings.Contains(string(b), "h u n t e r 2") {
			t.Errorf("%s: %v %s", c.args, err, b)
		}
	}
}

// A call that waited for its app's turn does nothing once its agent gave it up, and does not
// wait on.
func TestCallGivenUpInTheQueue(t *testing.T) {
	calls := probing(t, func(*Engine, int) Result { return Result{Text: "ok"} })
	for name, run := range map[string]func(e *Engine) Result{
		"a call":    func(e *Engine) Result { return e.Call("s", "test", "probe", nil) },
		"a program": func(e *Engine) Result { return runProgram(e, "tool('probe')") },
	} {
		t.Run(name, func(t *testing.T) {
			e := New(nil)
			free := holdTurn(e, "desktop")
			ctx, cancel := contextFor(t)
			done := make(chan Result, 1)
			go func() { done <- run(e.For(ctx, true)) }()
			time.Sleep(150 * time.Millisecond)
			cancel()
			select {
			case r := <-done:
				free()
				tells(t, r, true)
			case <-time.After(time.Second):
				free()
				<-done
				t.Error("it waits on for the turn")
			}
			if *calls != 0 {
				t.Errorf("it ran %d times", *calls)
			}
		})
	}
}

func contextFor(t *testing.T) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return ctx, cancel
}

func holdTurn(e *Engine, key string) func() {
	free, _ := e.lockApp(key, "another")
	return free
}

// Thousands of keys stop between two of them, each released, once the call has to end.
func TestKeysStopWhenTheCallEnds(t *testing.T) {
	press, write := keyEvent, unicodeEvent
	t.Cleanup(func() { keyEvent, unicodeEvent = press, write })
	ctx, cancel := contextFor(t)
	sent, down := 0, 0
	stopAt := 5
	sends := func() {
		if sent++; sent == stopAt {
			cancel()
		}
	}
	keyEvent = func(_, _ int, _ uint64, isDown bool) {
		if isDown {
			down++
			sends()
		} else {
			down--
		}
	}
	unicodeEvent = func(int, string) { sends() }
	for name, send := range map[string]func(t target) error{
		"as keys":    func(t target) error { return typeRunes(t, strings.Repeat("\n", 500), nil) },
		"as strings": func(t target) error { return typeStrings(t, strings.Repeat("a", 20*500)) },
		"a sequence": func(t target) error {
			_, err := pressCombos(t, make([]KeyCombo, 500))
			return err
		},
		"into a list": func(t target) error { return pickKeys{t}.text(strings.Repeat("a", 500)) },
	} {
		ctx, cancel = contextFor(t)
		sent = 0
		err := send(target{ended: New(nil).For(ctx, true).ended})
		if err == nil || sent != stopAt || down != 0 {
			t.Errorf("%s: %d sent, %d still down, %v", name, sent, down, err)
		}
	}
}

// A row may be told by nothing but the name in its field. With the list reused for another
// name, the field is not filled in, and a click on it makes the row no less another one.
func TestProgramKeepsToTheNameInAField(t *testing.T) {
	for _, c := range []struct{ name, code, did string }{
		{"filling it in", `tool("probe"); a.fill(name, "Dan");`, ""},
		{"deleting after a click", `a.click(name); tool("probe"); a.click(del);`, "click 11"},
		{"deleting after writing", `a.type("!", name); tool("probe"); a.click(del);`, "type_text 11 !"},
	} {
		w := inFakeWindow(t, platform.Node{ID: 1, Role: "AXTable"}, platform.Node{ID: 10, Role: "AXRow", Depth: 1},
			platform.Node{ID: 11, Role: "AXTextField", TextInput: true, Web: true, Value: "Ann", Depth: 2},
			platform.Node{ID: 12, Role: "AXButton", Label: "Delete", Depth: 2})
		w.after = func(tool string, _ int) {
			if tool == "type_text" {
				w.set(11, "Ann!")
			}
		}
		probing(t, func(*Engine, int) Result { w.set(11, "Ben"); return Result{Text: "ok"} })
		r := runProgram(New(nil), `const a = app("Fake"), name = a.find({role: "textfield"}), del = a.find("Delete");`+"\n"+c.code)
		if got := strings.Join(w.did, ","); got != c.did || !r.IsError {
			t.Errorf("%s: did %q; %s", c.name, got, r.Text)
		}
	}
}

// An element kept for a later program is of rows nobody knows any more: it is refused, and
// not taken for the first one the new program saw.
func TestElementOfAnEarlierProgram(t *testing.T) {
	e := New(nil)
	w := inFakeWindow(t, list("Ann")...)
	tells(t, runProgram(e, `store.row = app("Fake").rows()[0]; store.table = app("Fake").find("People")`), false)
	w.set(11, "Ben")
	for _, kept := range []string{"row", "table"} {
		tells(t, runProgram(e, `const a = app("Fake"); a.rows(); a.click(store.`+kept+`)`), true, "earlier program")
	}
	if len(w.did) != 0 {
		t.Errorf("did %q", w.did)
	}
}

// A step that was cut off has done a part: the report says which, and never that nothing
// was changed, or the agent does it all again.
func TestProgramTellsOfHalfDoneSteps(t *testing.T) {
	inFakeWindow(t, platform.Node{ID: 5, Role: "AXTextField", Label: "Name", TextInput: true, Web: true, Value: "x"})
	fails := func(name string, acts bool) {
		spec := toolsByName[name]
		spec.run = func(e *Engine, _ string, _ json.RawMessage) Result {
			if acts {
				e.acting()
			}
			return errorResult("cut off; 3 of the 500 keys were pressed")
		}
		toolsByName[name] = spec
	}
	for _, code := range []string{`a.press("a b")`, `a.fill("Name", "")`, `try { a.press("a b") } catch (e) {} throw new Error("no")`} {
		fails("press_key", true)
		r := runProgram(New(nil), `const a = app("Fake");`+code)
		tells(t, r, true, "3 of the 500 keys were pressed")
		if strings.Contains(r.Text, "changed nothing") || !strings.Contains(r.Text, "in part") {
			t.Errorf("%s: %s", code, r.Text)
		}
	}
	fails("press_key", false) // refused before anything was sent
	tells(t, runProgram(New(nil), `app("Fake").press("a b")`), true, "changed nothing")
}

// A refusal that comes while a call waits for its app's turn holds when the turn comes: for a
// single call, a step, and the window a program's end shows.
func TestDeniedWhileWaitingForTheTurn(t *testing.T) {
	for name, run := range map[string]func(e *Engine) Result{
		"a call":    func(e *Engine) Result { return e.Call("s", "test", "probe", nil) },
		"a program": func(e *Engine) Result { return runProgram(e, "try { tool('probe') } catch (e) { print('caught') }") },
	} {
		ctl, rules := ruled(t)
		calls := probing(t, func(*Engine, int) Result { return Result{Text: "ok"} })
		e := New(ctl)
		free := holdTurn(e, "desktop")
		done := make(chan Result, 1)
		go func() { done <- run(e) }()
		time.Sleep(200 * time.Millisecond)
		rules(`{"deny": ["desktop"]}`)
		free()
		r := <-done
		if *calls != 0 || !r.IsError || !strings.Contains(r.Text, "lets agents use") || strings.Contains(r.Text, "caught") {
			t.Errorf("%s: ran %d times; %s", name, *calls, r.Text)
		}
	}
	ctl, rules := ruled(t)
	app := platform.App{PID: 1 << 30, Name: "Fake", BundleID: "test.fake"}
	e := New(ctl)
	var free func()
	probing(t, func(e *Engine, _ int) Result {
		e.prog.last = &target{app: app}
		free = holdTurn(e.For(context.Background(), true), appKey(app))
		time.AfterFunc(200*time.Millisecond, func() { rules(denied); free() })
		return Result{Text: "ok"}
	})
	if r := runProgram(e, "tool('probe')"); strings.Contains(r.Text, "Fake") {
		t.Errorf("its window was looked for: %s", r.Text)
	}
}

// The last piece of a text waits for no more pieces, but may be sent no less in vain.
func TestLastPieceIsNotSentOnceEnded(t *testing.T) {
	write := unicodeEvent
	t.Cleanup(func() { unicodeEvent = write })
	ctx, cancel := contextFor(t)
	sent := 0
	unicodeEvent = func(int, string) { sent++; cancel() }
	if err := typeStrings(target{ended: New(nil).For(ctx, true).ended}, strings.Repeat("a", 25)); err == nil || sent != 1 {
		t.Errorf("%d pieces sent, %v", sent, err)
	}
}

// The app's other window in front may be one the user has open: an agent told to work in it
// would act on the user's things ("下载" beside a Finder window, 2026-12-13). Only one that
// came during the action, or the program, is pointed to.
func TestOnlyANewWindowIsPointedTo(t *testing.T) {
	inFakeWindow(t)
	win := func(id uint32, order int) platform.Window {
		return platform.Window{ID: id, Title: fmt.Sprint("w", id), W: 100, H: 100, Alpha: 1, Onscreen: true, Order: order}
	}
	windows, tree := windowsOf, treeOf
	t.Cleanup(func() { windowsOf, treeOf = windows, tree })
	treeOf = func(_ int, w uint32, _, _, _ int) (*platform.Snapshot, error) {
		if w == 1 {
			return &platform.Snapshot{Nodes: []platform.Node{{ID: 5, Role: "AXButton", Label: "OK"}}}, nil
		}
		return &platform.Snapshot{}, nil
	}
	at, _ := seeTarget("", "", false)
	before := map[uint32]platform.Window{1: win(1, 0), 2: win(2, 1)}
	for _, c := range []struct {
		front uint32
		told  bool
	}{{2, false}, {3, true}} {
		windowsOf = func(int) ([]platform.Window, error) {
			return []platform.Window{win(1, 5), win(2, 4), win(c.front, 0)}, nil
		}
		act := func(e *Engine) Result {
			return e.state(at, "", stateOpts{action: true, shot: shotNever, probe: &probe{pid: at.app.PID, px: -1, windows: before, front: 1}})
		}
		probing(t, func(e *Engine, _ int) Result { return act(e) })
		for name, r := range map[string]Result{"a call": act(New(nil)), "a program": runProgram(New(nil), `tool("probe")`)} {
			if !strings.Contains(r.Text, "OK") || strings.Contains(r.Text, fmt.Sprintf("window=%d", c.front)) != c.told {
				t.Errorf("%s, window %d in front: %s", name, c.front, r.Text)
			}
		}
	}
}
