package engine

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"ucu/internal/platform"
)

// A program reads, matches and is told values as the listing shows them: it read 1 where the
// listing said "on", and its own check stopped it half way (2026-12-13).
func TestProgramReadsValuesAsListed(t *testing.T) {
	for _, c := range []struct {
		role, sub string
		value     any
		want      string
	}{
		{"AXCheckBox", "", 1.0, "on"}, {"AXCheckBox", "", 0.0, "off"}, {"AXCheckBox", "", 2, "mixed"}, {"AXCheckBox", "", "1", "on"},
		{"AXCheckBox", "AXSwitch", 0, "off"}, {"AXCheckBox", "AXToggle", true, "on"}, {"AXButton", "AXSwitch", 1, "on"}, {"AXButton", "AXToggle", 1, "on"},
		{"AXRadioButton", "", 1.0, "on"}, {"AXRadioButton", "", 0.0, "off"},
		{"AXSlider", "", 0.5, "0.5"}, {"AXSlider", "", 7, "7"}, {"AXDisclosureTriangle", "", 1.0, "1"},
		{"AXPopUpButton", "", "Daily", "Daily"}, {"AXTextField", "", "1", "1"},
	} {
		for _, pc := range []bool{false, true} {
			node := platform.Node{ID: 1, Role: c.role, Sub: c.sub, Label: "Sync", Value: c.value}
			if listed := formatNode(node, View{Scale: 1}); !strings.Contains(listed, fmt.Sprintf(" = %q", c.want)) {
				t.Errorf("listed as %s, want %q", listed, c.want)
			}
			if pc {
				inFakePC(t, node)
			} else {
				inFakeWindow(t, node)
			}
			r := runProgram(New(nil), fmt.Sprintf(`const a = app("Fake"), want = %q, e = a.find("Sync");
assert(e.value === want, "elements give " + JSON.stringify(e.value));
assert(a.exists({name: "Sync", value: want}), "it is not matched by its value");
if (e.checked !== undefined) assert(e.checked === (want === "on"), "checked is " + e.checked);
try { a.find("Nothing", {timeout: 0}); } catch (x) { assert(x.message.includes("Sync") === x.message.includes('= "' + want + '"'), x.message); }`, c.want))
			if r.IsError {
				t.Errorf("%s %s %v: %s", c.role, c.sub, c.value, r.Text)
			}
		}
	}
	// A cell that is nothing but a check box.
	for _, pc := range []bool{false, true} {
		nodes := []platform.Node{n(0, "AXTable", "", nil), n(1, "AXRow", "", nil), n(2, "AXStaticText", "", "Sync"), n(2, "AXCheckBox", "", 0)}
		for i := range nodes {
			nodes[i].ID = i + 1
		}
		if pc {
			inFakePC(t, nodes...)
		} else {
			inFakeWindow(t, nodes...)
		}
		tells(t, runProgram(New(nil), `return app("Fake").rows()[0].cells.join("|")`), false, "Sync|off")
	}
}

// One that is on in part is neither on nor off: "off" was taken for done (review of
// 2026-12-14). A click has it one or the other, and a second the other way.
func TestCheckOfOneOnInPart(t *testing.T) {
	for _, c := range []struct {
		next []any // what the clicks make of it
		call string
		did  int
	}{{[]any{0, 1}, "check", 2}, {[]any{1, 0}, "check", 1}, {[]any{0, 1}, "uncheck", 1}, {[]any{1, 0}, "uncheck", 2}} {
		w := inFakeWindow(t, platform.Node{ID: 1, Role: "AXCheckBox", Label: "All", Value: 2})
		w.after = func(string, int) { w.set(1, c.next[len(w.did)-1]) }
		if r := runProgram(New(nil), `app("Fake").check("All", `+strconv.FormatBool(c.call == "check")+`)`); r.IsError || len(w.did) != c.did {
			t.Errorf("%s, then %v: %d clicks; %s", c.call, c.next, len(w.did), r.Text)
		}
	}
}

// Keys pressed after a field was filled are for that field, also when it held the text already:
// they went to the one filled before (review of 2026-12-14).
func TestKeysGoToTheLastFieldFilled(t *testing.T) {
	w := inFakePC(t, platform.Node{Role: "AXTextField", Label: "A", TextInput: true}, platform.Node{Role: "AXTextField", Label: "B", Value: "b", TextInput: true})
	w.after = func(tool string, id int) {
		if tool == "set_value" {
			w.set(id, "a")
		}
	}
	tells(t, runProgram(New(nil), `const a = app("Fake"); a.fill("A", "a"); a.fill("B", "b"); a.press("End")`), false)
	if got := strings.Join(w.did, ","); !strings.Contains(got, "click 2") || strings.Contains(got, "click 1") {
		t.Errorf("did %q", got)
	}
}

// What a field holds is cleared only once that field has the focus: with a click that did not
// take, another field was emptied (review of 2026-12-14).
func TestFillClearsNoOtherField(t *testing.T) {
	w := inFakeWindow(t, platform.Node{ID: 1, Role: "AXTextField", Label: "A", Value: "keep", TextInput: true, Web: true},
		platform.Node{ID: 2, Role: "AXTextField", Label: "B", Value: "old", TextInput: true, Web: true})
	w.focus, w.keepsFocus = 1, true
	tells(t, runProgram(New(nil), `app("Fake").fill("B", "new")`), true, "left as it is")
	if got := strings.Join(w.did, ","); got != "click 2" {
		t.Errorf("did %q", got)
	}
}

func TestCheckNeedsKnownState(t *testing.T) {
	w := inFakeWindow(t, platform.Node{ID: 1, Role: "AXCheckBox", Label: "All", Value: 2})
	w.after = func(string, int) { w.set(1, nil) }
	r := runProgram(New(nil), `app("Fake").check("All",false)`)
	if !r.IsError || len(w.did) != 1 {
		t.Fatalf("an unknown state was accepted or clicked again: %s", r.Text)
	}
}
func TestRestoringLostFieldStopsKeys(t *testing.T) {
	w := inFakePC(t, platform.Node{Role: "AXTextField", Label: "A", TextInput: true}, platform.Node{Role: "AXTextField", Label: "B", Value: "bb", TextInput: true})
	w.focus = 1
	probing(t, func(*Engine, int) Result { w.nodes = w.nodes[:1]; return Result{} })
	r := runProgram(New(nil), `const a=app("Fake");a.fill("B","bb");tool("probe");a.type("!")`)
	if !r.IsError || len(w.did) != 0 {
		t.Fatalf("%v: %s", w.did, r.Text)
	}
}

func TestUnknownSelectionIsNotSuccess(t *testing.T) {
	old := chosenItem
	defer func() { chosenItem = old }()
	for _, later := range []bool{false, true} {
		attempts := 0
		chosenItem = func(int, uint32, int) (string, bool) {
			attempts++
			if later && attempts >= 3 {
				return "A", true
			}
			return "", false
		}
		_, err := waitChosen(target{}, &platform.Node{}, "A")
		if later != (err == nil) || attempts < 3 {
			t.Errorf("known later %t, %d reads, %v", later, attempts, err)
		}
	}
}
