package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"ucu/internal/control"
	"ucu/internal/journal"
	"ucu/internal/platform"
)

// Found in the second review of 2026-12-14: what reached a wrong place, stayed readable, or was
// taken for done.

// A password passed as one key stays out of the answer, the log and the recording.
func TestMisspelledKeyTellsNothing(t *testing.T) {
	for _, bad := range []string{"hunter2", "hunter+2", "cmd+hunter2", "shift+hunter2"} {
		if _, err := ParseKey(bad, nil); err == nil || strings.Contains(err.Error(), "hunter") {
			t.Errorf("%s: %v", bad, err)
		}
		if got := journal.Keys(bad); strings.Contains(got, "hunter") {
			t.Errorf("logged as %s", got)
		}
		if onlyNamedKeys(bad, "key") {
			t.Errorf("%s is kept in a recording", bad)
		}
	}
	for _, good := range []string{"cmd+a Delete", "shift+Tab", "ctrl+shift+F5", "cmd++"} {
		if got := journal.Keys(good); got != good {
			t.Errorf("%s logged as %s", good, got)
		}
	}
}

// sendsKeys sends keys one after another, with the focus where focus says by how many were sent.
func sendsKeys(t *testing.T, at target, combos []KeyCombo, focus func(sent int) *platform.Node) (sent int, err error) {
	t.Helper()
	press, focused := keyEvent, focusedIn
	defer func() { keyEvent, focusedIn = press, focused }()
	focusedIn = func(int, uint32) *platform.Node { return focus(sent) }
	keyEvent = func(_, _ int, _ uint64, down bool) {
		if down {
			sent++
		}
	}
	_, err = pressCombos(at, combos)
	return sent, err
}

// A code's boxes that go on by themselves: an ordinary one, one for a password, another.
func TestPasswordBoxReachedOnTheWay(t *testing.T) {
	boxes := []*platform.Node{{ID: 1, Role: "AXTextField", TextInput: true}, {ID: 2, Role: "AXTextField", Sub: "AXSecureTextField", TextInput: true}, {ID: 3, Role: "AXTextField", TextInput: true}}
	g := &pressGuard{at: boxes[0], ask: func(string) error { return nil }}
	sent, err := sendsKeys(t, target{presses: g}, []KeyCombo{{Code: -1}, {Code: -1}, {Code: -1}}, func(sent int) *platform.Node { return boxes[min(sent, 2)] })
	if sent != 2 || err == nil || !g.secure {
		t.Errorf("sent %d keys, secure %v, %v", sent, g.secure, err)
	}
}

// Two arrows, the second of which the app tells of only 210 ms later.
func TestSecondMoveToldLate(t *testing.T) {
	nodes := []*platform.Node{{ID: 1, Role: "AXTextField"}, {ID: 2, Role: "AXTextField"}, {ID: 3, Role: "AXButton", Label: "Delete"}}
	asked := false
	g := &pressGuard{at: nodes[0], ask: func(string) error { asked = true; return errors.New("no") }}
	down := KeyCombo{Code: platform.NamedKeys["down"]}
	var second time.Time
	sent, _ := sendsKeys(t, target{presses: g}, []KeyCombo{down, down, {Code: platform.KeySpace}}, func(sent int) *platform.Node {
		switch {
		case sent < 2:
			return nodes[0]
		case second.IsZero():
			second = time.Now()
		}
		if time.Since(second) < 210*time.Millisecond {
			return nodes[1]
		}
		return nodes[2]
	})
	if sent != 2 || !asked {
		t.Errorf("sent %d keys, asked %v", sent, asked)
	}
}

// A message box in the background gives its button the focus as the first key is made ready. The
// user is asked about that button, and the key goes.
func TestButtonThatGetsTheFocusForTheKey(t *testing.T) {
	yes := &platform.Node{ID: 1, Role: "AXButton", Label: "Yes"}
	for _, no := range []bool{false, true} {
		asked, looks := 0, 0
		g := &pressGuard{ask: func(label string) error {
			if asked++; no {
				return errors.New("no")
			}
			return nil
		}}
		sent, err := sendsKeys(t, target{presses: g}, []KeyCombo{{Code: platform.KeyReturn}}, func(int) *platform.Node {
			if looks++; looks == 1 {
				return nil
			}
			return yes
		})
		if asked != 1 || (err != nil) != no || no != (sent == 0) {
			t.Errorf("no %v: asked %d times, sent %d, %v", no, asked, sent, err)
		}
	}
}

// A text stops at once when its field goes on to the next by itself.
func TestTextStopsWhenItsFieldLosesTheFocus(t *testing.T) {
	w := inFakeWindow(t, platform.Node{ID: 1, Role: "AXTextField", TextInput: true}, platform.Node{ID: 2, Role: "AXTextField", Y: 40, TextInput: true})
	w.focus = 1
	write := unicodeEvent
	defer func() { unicodeEvent = write }()
	got := ""
	unicodeEvent = func(_ int, s string) { got += s; w.focus = 2 }
	at := target{field: &w.nodes[0], presses: &pressGuard{}}
	if err := typeRunes(at, "abcdef", nil); err == nil || got != "a" {
		t.Errorf("typed %q, %v", got, err)
	}
}

// Of two fields in one place the other is not the one meant; only Finder makes the same one anew.
func TestAnotherFieldInItsPlace(t *testing.T) {
	a := platform.Node{ID: 1, Role: "AXTextField", TextInput: true, W: 100, H: 20}
	b := a
	b.ID = 2
	w := inFakeWindow(t, b)
	w.focus = 2
	for id, same := range map[string]bool{"com.apple.finder": true, "com.example": false} {
		at := target{app: platform.App{BundleID: id}}
		// The one before may be there to read still.
		if where, _ := (axField{t: at, n: &a}).look(&a); (where == intoField) != same {
			t.Errorf("%s: keys go %v", id, where)
		}
		n, err := fieldNow(at, &a)
		if (err == nil && n != nil) != same {
			t.Errorf("%s: %v, %v", id, n, err)
		}
	}
}

// Another document that opens meanwhile does not get the keys of the one named; a panel does.
func TestKeysStayOutOfANewDocument(t *testing.T) {
	to, own := keysTo, ownWindow
	defer func() { keysTo, ownWindow = to, own }()
	keysTo = func(int, uint32) uint32 { return 9 }
	for _, document := range []bool{true, false} {
		ownWindow = func(int, uint32) bool { return document }
		err := target{others: map[uint32]bool{}}.beforeKey(-1, false)
		if (err != nil) != document {
			t.Errorf("document %v: %v", document, err)
		}
	}
}

// The first click of a call is not made on another window of the app.
func TestFirstClickInFrontKeepsToTheWindow(t *testing.T) {
	click, takes, there, apart, move, mouse := hidClick, frontTakes, windowThere, windowApart, placePointer, pointerNow
	owned, gets := windowOwned, inputGets
	defer func() {
		hidClick, frontTakes, windowThere, windowApart, placePointer, pointerNow = click, takes, there, apart, move, mouse
		windowOwned, inputGets = owned, gets
	}()
	frontTakes = func(target, float64, float64) bool { return true }
	windowThere = func(float64, float64) uint32 { return 8 }
	windowOwned, inputGets = func(int, uint32) bool { return true }, func(uint32) error { return nil } // no such window exists
	placePointer, pointerNow = func(float64, float64) {}, func() (float64, float64) { return 1, 1 }
	for _, other := range []bool{true, false} { // a document, or a menu of the window's
		made := 0
		hidClick = func(float64, float64, int, int) { made++ }
		windowApart = func(target, uint32) bool { return other }
		err := New(nil).frontClick(target{win: platform.Window{ID: 7}}, 1, 1, 0, 2)
		if (err != nil) != other || other && made != 0 {
			t.Errorf("another document %v: %d clicks, %v", other, made, err)
		}
	}
}

func TestPartOfANameIsNotTheName(t *testing.T) {
	for _, code := range []string{`a.click("Save",{timeout:0})`, `if (!a.exists("Save")) throw new Error("none")`, `a.waitFor("Save",{timeout:0})`} {
		w := inFakeWindow(t, platform.Node{ID: 1, Role: "AXButton", Label: "Save · Save a copy"})
		tells(t, runProgram(New(nil), `const a=app("Fake");`+code), true)
		if len(w.did) > 0 {
			t.Fatal(w.did)
		}
	}
	// A row of several cells goes by the first.
	w := inFakeWindow(t, platform.Node{ID: 1, Role: "AXRow"}, platform.Node{ID: 2, Role: "AXStaticText", Value: "a.txt", Depth: 1}, platform.Node{ID: 3, Role: "AXStaticText", Value: "3 KB", Depth: 1})
	tells(t, runProgram(New(nil), `app("Fake").click("a.txt",{timeout:0})`), false)
	if len(w.did) != 1 || w.did[0] != "click 1" {
		t.Fatal(w.did)
	}
}

// The rows sort themselves anew at the first click, and the element stands for another group.
func TestSecondClickOfABoxKeepsToItsRow(t *testing.T) {
	w := inFakeWindow(t, list("A", "B")...)
	w.set(13, "2")
	w.after = func(string, int) { w.set(11, "B"); w.set(13, "1") }
	tells(t, runProgram(New(nil), `const a=app("Fake"); a.check({role:"checkbox",nth:0}, false)`), true, "something else now")
	if len(w.did) != 1 {
		t.Fatal(w.did)
	}
	// All rows begin alike, and only the second cell tells them apart; or nothing does.
	for _, c := range []struct{ was, now, other string }{{"A", "B", "C"}, {"A", "A", "A"}} {
		w := inFakeWindow(t, append(list("Choose"), list("Choose", "Choose")[5+1:]...)...)
		w.set(12, nil)
		second := func(row int, text string) {
			for i := range w.nodes {
				if w.nodes[i].ID == row*10+2 {
					w.nodes[i].Role, w.nodes[i].Label, w.nodes[i].Value = "AXStaticText", "", text
				}
			}
		}
		second(1, c.was)
		second(2, c.other)
		w.set(13, "2")
		w.after = func(string, int) { second(1, c.now); w.set(13, "1") }
		tells(t, runProgram(New(nil), `const a=app("Fake"); a.check({role:"checkbox",nth:0}, false)`), true, "something else now")
		if len(w.did) != 1 {
			t.Fatal(c, w.did)
		}
	}
}

// A small search box that pops up within the frame of a field takes the focus, and not the rest
// of its text; the text of a combo box is the box's own.
func TestKeysStayOutOfABoxOverTheField(t *testing.T) {
	was := isWithin
	defer func() { isWithin = was }()
	field := platform.Node{ID: 1, Role: "AXTextArea", TextInput: true, W: 300, H: 200}
	for _, c := range []struct {
		role   string
		inside bool
		want   destination
	}{{"AXTextArea", false, elsewhere}, {"AXTextArea", true, elsewhere}, {"AXComboBox", false, elsewhere}, {"AXComboBox", true, intoField}} {
		isWithin = func(_ int, _ uint32, inner, outer int) bool { return c.inside && inner == 2 && outer == 1 }
		n := field
		n.Role = c.role
		w := inFakeWindow(t, n, platform.Node{ID: 2, Role: "AXTextField", TextInput: true, X: 20, Y: 20, W: 80, H: 20})
		w.focus = 2
		if where, _ := (axField{n: &n}).look(&n); where != c.want {
			t.Errorf("%s, inside %v: %v", c.role, c.inside, where)
		}
	}
}

// A list that took an option and does not tell which it shows ends a program and a batch, also
// when its value was set directly.
func TestChoiceNotToldStopsWhatFollows(t *testing.T) {
	was := chosenItem
	defer func() { chosenItem = was }()
	chosenItem = func(int, uint32, int) (string, bool) { return "", false }
	set := func(e *Engine, _ int) Result {
		n := &platform.Node{ID: 1, Role: "AXPopUpButton", Label: "Unit"}
		return e.setByKeys("s", target{}, n, setValueArgs{Value: "box"}, func() error { _, err := waitChosen(target{}, n, "box"); return err })
	}
	calls := probing(t, set)
	tells(t, runProgram(New(nil), `tool("probe");tool("probe")`), true, "does not tell what it has chosen")
	r := New(nil).Call("s", "test", "batch", json.RawMessage(`{"steps":[{"tool":"probe","args":{}},{"tool":"probe","args":{}}]}`))
	tells(t, r, true, "Stopped at step 1 of 2", "does not tell what it has chosen")
	if *calls != 2 {
		t.Errorf("%d calls", *calls)
	}
}

// Keys taken out of an old recording are handed to the user, never pressed as they read now.
func TestReplayHandsOverKeysTakenOut(t *testing.T) {
	m := Mark{App: "a", Role: "AXWebArea"}
	found := map[string]any{"app": "7", "window": "8"}
	for _, args := range []map[string]any{{"key": "<8 characters> Return"}, {"KEY": "<1 characters>"}} {
		if tool, a := Replanned("press_key", m, args, found); tool != "ask_user" || a["app"] != "7" || !strings.Contains(a["message"].(string), " characters)") || strings.Contains(a["message"].(string), "<") {
			t.Errorf("%s %v", tool, a)
		}
	}
	if tool, _ := Unplaced("press_key", map[string]any{"app": "X", "key": "<8 characters>"}); tool != "ask_user" {
		t.Error(tool)
	}
	if tool, _ := Replanned("press_key", m, map[string]any{"key": "cmd+s"}, found); tool != "press_key" {
		t.Error(tool)
	}
}

// What cannot be read back stops the program before its next step.
func TestUntoldIsNotDone(t *testing.T) {
	old := chosenItem
	defer func() { chosenItem = old }()
	chosenItem = func(int, uint32, int) (string, bool) { return "", false }
	for _, c := range []struct {
		node platform.Node
		code string
	}{
		{platform.Node{Role: "AXPopUpButton", Label: "X"}, `a.select("X","A4")`},
		{platform.Node{Role: "AXTextField", Label: "X", TextInput: true, Web: true}, `a.fill("X","")`},
		{platform.Node{Role: "AXRadioButton", Label: "X"}, `a.check("X",false)`},
	} {
		w := inFakePC(t, c.node, platform.Node{Role: "AXButton", Label: "Next"})
		tells(t, runProgram(New(nil), `const a=app("Fake");`+c.code+`;a.click("Next")`), true)
		if did := strings.Join(w.did, ","); strings.Contains(did, "click 2") {
			t.Errorf("%s: %s", c.code, did)
		}
	}
}

// Keys of which only a part was sent stop a program and a batch, not a call by itself.
func TestKeysSentInPartStopWhatFollows(t *testing.T) {
	calls := probing(t, func(*Engine, int) Result {
		return Result{Text: "Pressed Return.", Partial: "Only the first 1 of the 2 keys were pressed: it closed"}
	})
	tells(t, runProgram(New(nil), `tool("probe");tool("probe")`), true, "Only the first 1 of the 2 keys", "done in part")
	r := New(nil).Call("s", "test", "batch", json.RawMessage(`{"steps":[{"tool":"probe","args":{}},{"tool":"probe","args":{}}]}`))
	tells(t, r, true, "Stopped at step 1 of 2")
	if *calls != 2 {
		t.Errorf("%d calls", *calls)
	}
}

// A search shows its answer 214 ms after the field was written.
func TestReadWaitsForTheAnswer(t *testing.T) {
	w := inFakeWindow(t, list("Ann")...)
	at, _ := seeTarget("", "", true)
	was, _ := seeNodes(at)
	see, began := seeNodes, time.Now()
	seeNodes = func(t target) (*platform.Snapshot, error) {
		if time.Since(began) > 214*time.Millisecond {
			w.nodes = list("Bob")
		}
		return see(t)
	}
	p := &program{actedAt: began, proven: true, after: listingFrom(was)}
	if _, err := p.read(at, lookArgs{}); err != nil || p.rows[10].texts[0] != "Bob" {
		t.Errorf("read the old rows, %v", err)
	}
}

// A clock does not keep a program from reading; a notice that comes and goes does.
func TestReadOfAWindowThatNeverRests(t *testing.T) {
	for _, flickers := range []bool{false, true} {
		w := inFakeWindow(t, platform.Node{ID: 1, Role: "AXStaticText", Value: "0"})
		at, _ := seeTarget("", "", true)
		see, ticks := seeNodes, 0
		seeNodes = func(t target) (*platform.Snapshot, error) {
			ticks++
			w.nodes = []platform.Node{{ID: 1, Role: "AXStaticText", Value: fmt.Sprint(ticks)}}
			if !flickers || ticks%2 == 0 {
				w.nodes = append(w.nodes, platform.Node{ID: 2, Role: "AXStaticText", Value: "Saving"})
			}
			return see(t)
		}
		p := &program{actedAt: time.Now()}
		if _, err := p.read(at, lookArgs{Aim: &aim{Text: "Saving"}}); (err != nil) != flickers {
			t.Errorf("flickers %v: %v", flickers, err)
		}
	}
}

// A notice at the top pushes the last element out of what is read: it is not gone, and nothing
// was confirmed by that.
func TestPushedOutIsNotGone(t *testing.T) {
	nodes := make([]platform.Node, maxNodes)
	for i := range nodes {
		nodes[i] = platform.Node{ID: i + 1, Role: "AXStaticText", Label: "Row"}
	}
	before := &platform.Snapshot{Nodes: nodes, Truncated: true}
	after := &platform.Snapshot{Nodes: append([]platform.Node{{ID: 999, Role: "AXStaticText", Label: "Saved"}}, nodes[:maxNodes-1]...), Truncated: true}
	inFakeWindow(t)
	w0 := windowsOf
	defer func() { windowsOf = w0 }()
	windowsOf = func(int) ([]platform.Window, error) { return nil, nil }
	if s, did := (&probe{nodes: listingFrom(before)}).verdict(after, nil, ""); did != nil {
		t.Error(s)
	}
	at, _ := seeTarget("", "", true)
	e := New(nil)
	e.diffSince("s", at.key(), before)
	if r := e.present(observation{t: at, snap: after}, "", stateOpts{session: "s", action: true}); strings.Contains(r.Text, "Gone:") || !strings.Contains(r.Text, "Saved") {
		t.Error(r.Text)
	}
}

// Without a yes the answer does not tell which app has a window of that title.
func TestRefusedTitleNamesNoApp(t *testing.T) {
	ctl, rules := ruled(t)
	inFakeWindow(t)
	apps, wins, subjects := titleApps, windowsOf, subjectFor
	defer func() { titleApps, windowsOf, subjectFor = apps, wins, subjects }()
	titleApps = func() ([]platform.App, error) {
		return []platform.App{{PID: 1 << 30, Name: "Fake", BundleID: "test.fake"}}, nil
	}
	windowsOf = func(int) ([]platform.Window, error) {
		return []platform.Window{{ID: 5, Title: "Divorce papers", W: 400, H: 300, Alpha: 1}}, nil
	}
	subjectFor = func(_ admission, _ json.RawMessage) (s control.Subject, pin string, ok bool, err error) {
		rules(denied) // the user's no
		return control.Subject{ID: "test.fake", Name: "Fake"}, "", true, nil
	}
	r := New(ctl).Call("s", "test", "get_app_state", json.RawMessage(`{"app":"Divorce papers"}`))
	if !r.IsError || strings.Contains(r.Text, "Fake") {
		t.Error(r.Text)
	}
}
