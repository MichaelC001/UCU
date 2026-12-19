package engine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ucu/internal/platform"
)

// A label of only spaces names no element; typing must not then focus nothing (it crashed
// the daemon).
func TestBlankTargetNamesNoElement(t *testing.T) {
	n, err := elementFor(target{}, 0, "  ", "")
	if n != nil || err != nil {
		t.Fatalf("a blank label gave %v, %v", n, err)
	}
	if err := focusElement(target{}, nil); err == nil {
		t.Fatal("focusing no element must fail")
	}
}

// fakeField records the writes a password field gets; refuse lists the ways it refuses.
type fakeField struct {
	refuse map[string]bool
	silent bool // it takes the text and does not answer
	writes []string
}

func (f *fakeField) write(way, line string) error {
	if f.refuse[way] {
		return errors.New("refused")
	}
	f.writes = append(f.writes, way+":"+line)
	if f.silent {
		return fmt.Errorf("writing: %w", platform.ErrNoAnswer)
	}
	return nil
}
func (f *fakeField) insert(line string) error { return f.write("insert", line) }
func (f *fakeField) splice(line string) error { return f.write("splice", line) }
func (f *fakeField) keys(line string) error   { return f.write("keys", line) }
func (f *fakeField) ready() error             { return nil }
func (f *fakeField) enter() error             { f.writes = append(f.writes, "enter"); return nil }

// A password field shows no value, so a write cannot be read back; retrying typed the
// password two or three times. It is written once, by the first way it accepts.
func TestPasswordWrittenOnce(t *testing.T) {
	cases := []struct {
		web    bool
		refuse []string
		want   []string
	}{
		{false, nil, []string{"insert:pw"}},
		{false, []string{"insert"}, []string{"splice:pw"}},
		{false, []string{"insert", "splice"}, []string{"keys:pw"}},
		{true, nil, []string{"splice:pw"}}, // web fields take no insertion
		{true, []string{"splice"}, []string{"keys:pw"}},
	}
	for _, c := range cases {
		f := &fakeField{refuse: map[string]bool{}}
		for _, r := range c.refuse {
			f.refuse[r] = true
		}
		writeSecret(f, c.web, "pw")
		if !slices.Equal(f.writes, c.want) {
			t.Errorf("web=%v refusing %v: writes %v, want %v", c.web, c.refuse, f.writes, c.want)
		}
	}
	f := &fakeField{}
	writeSecret(f, false, "pw\n")
	if !slices.Equal(f.writes, []string{"insert:pw", "enter"}) {
		t.Errorf("password then Return: %v", f.writes)
	}
}

// An app that does not answer in time may have done what it was asked. UCU then clicked a
// button that had opened a message box once more (2026-12-13); a second way to write would
// have the text in a field twice.
func TestNothingIsDoneTwiceWithoutAnAnswer(t *testing.T) {
	f := &fakeField{silent: true}
	if _, err := writeSecret(f, false, "pw"); err == nil || !slices.Equal(f.writes, []string{"insert:pw"}) {
		t.Errorf("a password: writes %v, %v", f.writes, err)
	}
	perform, click := axPerform, clickAt
	defer func() { axPerform, clickAt = perform, click }()
	clicks := 0
	clickAt = func(platform.Target, float64, float64, int, int, bool, bool) error { clicks++; return nil }
	button := &platform.Node{ID: 1, Role: "AXButton", Actions: []string{"AXPress"}}
	for _, c := range []struct {
		answer error
		clicks int
	}{{fmt.Errorf("invoke: %w", platform.ErrNoAnswer), 0}, {errors.New("refused"), 1}, {nil, 0}} {
		clicks = 0
		axPerform = func(platform.Target, int, string) error { return c.answer }
		if how, err := deliverClick(target{}, 0, 0, button, false, 1, false); err != nil || clicks != c.clicks {
			t.Errorf("a press answered with %v: clicked %d times more (%s, %v)", c.answer, clicks, how, err)
		}
	}
}

// fakeForm is a page with a user name and a password field whose focus a click on the
// password field does not move. Keys go where the focus is.
type fakeForm struct {
	fakeField
	focus, user, password string
}

func (f *fakeForm) ready() error {
	if f.focus != "password" {
		return errors.New("the focus is elsewhere")
	}
	return nil
}
func (f *fakeForm) keys(line string) error {
	if f.focus == "user" {
		f.user += line
	} else {
		f.password += line
	}
	return nil
}
func (f *fakeForm) enter() error { return f.keys("\n") }

// A page ignored the click on a password field, and the password went into the user name, in
// the clear, and was reported as typed (2026-12-12). Keys, Return among them, are sent only
// once the field has the focus, whether it takes a write or only keys.
func TestPasswordNotTypedElsewhere(t *testing.T) {
	for name, byKeys := range map[string]bool{"a field that takes keys alone": true, "a field written into": false} {
		f := &fakeForm{fakeField: fakeField{refuse: map[string]bool{"insert": byKeys, "splice": byKeys}}, focus: "user"}
		writeSecret(f, true, "pw\n")
		if f.user != "" {
			t.Errorf("%s: without the focus, the user name holds %q", name, f.user)
		}
		f.focus = "password"
		writeSecret(f, true, "pw\n")
		if f.user != "" || !strings.HasSuffix(f.password, "\n") {
			t.Errorf("%s: with the focus, user name %q, password %q", name, f.user, f.password)
		}
	}
}

// Keys follow the focus, so they are sent for a field only when the focus is in it.
func TestKeysGo(t *testing.T) {
	field := platform.Node{ID: 7, Role: "AXTextField", TextInput: true, Web: true, Window: 1, X: 100, Y: 100, W: 200, H: 30}
	with := func(change func(*platform.Node)) *platform.Node { n := field; change(&n); return &n }
	password := with(func(n *platform.Node) { n.ID, n.Sub, n.Y = 8, "AXSecureTextField", 140 })
	native := with(func(n *platform.Node) { n.Web = false })
	focused := with(func(n *platform.Node) { n.Focused = true })
	page := &platform.Node{ID: 1, Role: "AXWebArea", Web: true, Window: 1, W: 800, H: 600}
	window := &platform.Node{ID: 2, Role: "AXWindow", Window: 1}
	inside := with(func(n *platform.Node) { n.ID, n.X, n.W = 9, 110, 150 })
	for _, c := range []struct {
		name  string
		n, at *platform.Node
		want  destination
	}{
		{"the field", &field, &field, intoField},
		{"the text of a combo box", &field, inside, intoField},
		{"the editor around it", inside, &field, intoField},
		{"a suggestion below it", focused, &platform.Node{ID: 3, Role: "AXStaticText", Web: true, Window: 1}, intoField},
		{"the same place in another window", native, with(func(n *platform.Node) { n.ID, n.Window = 5, 2 }), elsewhere},
		{"the user name, for the password", password, &field, elsewhere},
		{"the page", &field, page, elsewhere},
		{"a text next to a password, over it", with(func(n *platform.Node) { n.Sub = "AXSecureTextField" }), inside, elsewhere},
		{"another field of a native app", native, with(func(n *platform.Node) { n.ID, n.Y = 5, 300 }), elsewhere},
		{"a window", native, window, untold},
		{"a window, for a password", password, window, untold},
		{"nothing", password, nil, untold},
	} {
		if got := keysGo(c.n, c.at); got != c.want {
			t.Errorf("focus in %s: %v, want %v", c.name, got, c.want)
		}
	}
}

// Appending to a field with >300 characters must confirm once without rewriting, and an
// accepted write whose field cannot be read back must stop rather than retry and duplicate.
func TestLongFieldAppendWrittenOnce(t *testing.T) {
	origSee := seeNode
	t.Cleanup(func() { seeNode = origSee })

	longPrefix := strings.Repeat("a", 340)
	value := longPrefix
	unreadable := false
	seeNode = func(target, int) (*platform.Node, error) {
		if unreadable {
			return nil, errors.New("cannot read")
		}
		return &platform.Node{ID: 1, Role: "AXTextArea", TextInput: true, Value: value}, nil
	}

	field := &fakeField{}
	// Record insert by appending to value directly.
	appending := &appendField{fakeField: field, val: &value}
	node := &platform.Node{ID: 1, Role: "AXTextArea", TextInput: true, Value: value}
	if _, _, err := writePlainLines(appending, target{}, node, "tail"); err != nil {
		t.Fatalf("long append failed: %v", err)
	}
	if !slices.Equal(field.writes, []string{"insert:tail"}) || !strings.HasSuffix(value, "tail") {
		t.Fatalf("long append writes=%v suffix=%q", field.writes, value[len(value)-10:])
	}

	// If the write succeeds but reading back fails, stop with an uncertain error instead of rewriting.
	field2 := &fakeField{}
	unreadable = true
	if _, _, err := writePlainLines(field2, target{}, node, "more"); err == nil {
		t.Fatal("expected uncertain error when field cannot be read back")
	}
	if !slices.Equal(field2.writes, []string{"insert:more"}) {
		t.Fatalf("unreadable field retried writes: %v", field2.writes)
	}
}

type appendField struct {
	*fakeField
	val *string
}

func (a *appendField) insert(line string) error {
	if err := a.fakeField.insert(line); err != nil {
		return err
	}
	*a.val += line
	return nil
}

// Pressing a character key into a web text field whose value stays unchanged must not be
// reported as confirmed merely because an unrelated element (e.g. a Chrome tab's memory
// tooltip) changed (2026-12-18).
func TestTypedIntoChecksWebField(t *testing.T) {
	origSee, origMap := seeNode, keymapNow
	defer func() { seeNode, keymapNow = origSee, origMap }()
	keymapNow = func() map[string]platform.KeyStroke {
		return map[string]platform.KeyStroke{"a": {Code: 0}}
	}
	val := "你"
	field := &platform.Node{ID: 27, Role: "AXTextField", TextInput: true, Web: true, Value: val}
	seeNode = func(_ target, id int) (*platform.Node, error) {
		if id != field.ID {
			return nil, errors.New("not found")
		}
		n := *field
		n.Value = val
		return &n, nil
	}
	check := typedInto(target{}, field, []KeyCombo{{Code: 0}})
	if check == nil {
		t.Fatal("typedInto returned nil for a readable web text field")
	}
	if check() {
		t.Error("typedInto reported change when the web field still held the same value")
	}
	val = "你a"
	if !check() {
		t.Error("typedInto missed a value change in the web field")
	}
}

// A web field in a window covered by others took the write, but its accessibility still
// read the old value; the text was then sent again as keys and the field held it twice
// (cursor.com in Chrome, 2026-12-19). An accepted write is not sent again.
func TestWebWriteNotRepeatedWhileUnread(t *testing.T) {
	origSee := seeNode
	t.Cleanup(func() { seeNode = origSee })
	node := &platform.Node{ID: 1, Role: "AXTextField", TextInput: true, Web: true, Value: ""}
	seeNode = func(target, int) (*platform.Node, error) { n := *node; return &n, nil }
	field := &fakeField{}
	_, shown, err := writePlainLines(field, target{}, node, "orzen-cloud-host")
	if err != nil || shown {
		t.Fatalf("shown=%v err=%v", shown, err)
	}
	if !slices.Equal(field.writes, []string{"splice:orzen-cloud-host"}) {
		t.Fatalf("writes %v", field.writes)
	}
	// set_value on the same field: not "did not take the value", which made the agent write again.
	other, err := wroteValue(target{}, node, "orzen-cloud-host")
	if err != nil || other == "" {
		t.Fatalf("set_value readback: other=%q err=%v", other, err)
	}
}

// A terminal's tab button and its input had the same name, and type_text named by it typed
// onto the tab (Grok Build in Chrome, 2026-12-19): the field comes first.
func TestTypingTargetPrefersField(t *testing.T) {
	nodes := []platform.Node{
		{ID: 1, Role: "AXButton", Label: "终端 1，终端", Actions: []string{"AXPress"}, W: 80, H: 20},
		{ID: 2, Role: "AXTextField", Label: "终端 1，终端", TextInput: true, W: 600, H: 20},
	}
	found := findMatches(nodes, "终端 1，终端", "")
	fieldsFirst(found)
	if found[0].node.ID != 2 {
		t.Fatalf("picked %d", found[0].node.ID)
	}
}
