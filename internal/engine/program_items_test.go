package engine

import (
	"strings"
	"testing"

	"ucu/internal/platform"
)

// inFakePC is a window of nodes as UI Automation gives them.
func inFakePC(t *testing.T, nodes ...platform.Node) *fakeWindow {
	t.Helper()
	for i := range nodes {
		if nodes[i].ID == 0 {
			nodes[i].ID = i + 1
		}
	}
	w := inFakeWindow(t, nodes...)
	itemRole, writesWhole, inViewOnly = "AXCell", true, true
	return w
}

func n(depth int, role, label string, value any) platform.Node {
	return platform.Node{Depth: depth, Role: role, Label: label, Value: value}
}

// What programs read of a list, for each way Windows' apps show one. A wrong reading has a
// program act on the wrong row, or on none, without an error.
func TestProgramReadsWindowsRows(t *testing.T) {
	for _, c := range []struct {
		name  string
		nodes []platform.Node
		want  string
	}{
		{"File Explorer's details", []platform.Node{
			n(0, "AXList", "Items View", nil),
			n(1, "AXButton", "Name", nil),
			n(1, "AXCell", "b.txt", "b.txt"), n(2, "AXImage", "", nil), n(2, "AXTextField", "Name", "b.txt"), n(2, "AXTextField", "Size", ""), n(2, "AXTextField", "Type", "Text"),
			n(1, "AXCell", "c.txt", "c.txt"), n(2, "AXTextField", "Name", "c.txt"), n(2, "AXTextField", "Size", "1 KB"), n(2, "AXTextField", "Type", "Text"),
		}, "cell b.txt||Text; cell c.txt|1 KB|Text"},
		{"its icons", []platform.Node{n(0, "AXList", "", nil), n(1, "AXCell", "b.txt", "b.txt"), n(1, "AXCell", "c.txt", "c.txt")}, "cell b.txt; cell c.txt"},
		{"rows of cells", []platform.Node{
			n(0, "AXTable", "Stock", nil),
			n(1, "AXRow", "Jam", nil), n(2, "AXCell", "Jam", nil), n(2, "AXCell", "box", nil),
			n(1, "AXRow", "Oats", nil), n(2, "AXCell", "Oats", nil), n(2, "AXCell", "bag", nil),
		}, "row Jam|box; row Oats|bag"},
		{"a .NET grid", []platform.Node{
			n(0, "AXTable", "Prices", nil),
			n(1, "AXGroup", "首行", nil), n(2, "AXGroup", "Article", nil),
			n(1, "AXRow", "行 0", nil), n(2, "AXGroup", "行 0", nil), n(2, "AXCell", "Article 行 0", "Salt"), n(2, "AXCell", "Price 行 0", "3"),
		}, "row Salt|3"},
		{"items named by their type", []platform.Node{
			n(0, "AXTable", "", nil),
			n(1, "AXRow", "Shop.Article", nil), n(2, "AXStaticText", "Jam", nil), n(2, "AXStaticText", "3", nil),
		}, "row Jam|3"},
		{"a tree", []platform.Node{
			n(0, "AXOutline", "", nil),
			n(1, "AXRow", "Work", nil), n(2, "AXRow", "2026", nil), n(3, "AXRow", "May", nil),
			n(1, "AXRow", "Home", nil),
		}, "row Work; row 2026; row May; row Home"},
	} {
		t.Run(c.name, func(t *testing.T) {
			inFakePC(t, c.nodes...)
			r := runProgram(New(nil), `return "[" + app("Fake").rows().map(r => r.role + " " + r.cells.join("|")).join("; ") + "]"`)
			if !strings.Contains(r.Text, "["+c.want+"]") {
				t.Errorf("want %s, got %s", c.want, r.Text)
			}
		})
	}
}

// A file is there twice by its name, as an item and as the first of its columns: a program
// means the item. {role: "row"} is that item too.
func TestProgramTakesTheFileNotItsNameColumn(t *testing.T) {
	for _, c := range []struct {
		code, did string
		failed    bool
	}{
		{`a.click("b.txt")`, "click 2", false},
		{`a.click({role: "row", name: "b.txt"})`, "click 2", false},
		{`a.click({name: /txt/})`, "", true},
		{`a.click({role: "row", nth: 1})`, "click 5", false},
		{`a.fill({value: "b.txt"}, "d.txt")`, "set_value 3 d.txt", false}, // being renamed
		{`const r = a.rows()[0]; tool("probe"); a.click(r)`, "", true},    // the list moved on
	} {
		nodes := []platform.Node{n(0, "AXList", "", nil),
			n(1, "AXCell", "b.txt", "b.txt"), n(2, "AXTextField", "Name", "b.txt"), n(2, "AXTextField", "Type", "Text"),
			n(1, "AXCell", "c.txt", "c.txt"), n(2, "AXTextField", "Name", "c.txt"), n(2, "AXTextField", "Type", "Text")}
		nodes[2].TextInput = true
		w := inFakePC(t, nodes...)
		w.after = func(tool string, id int) {
			if tool == "set_value" {
				w.set(id, "d.txt")
			}
		}
		probing(t, func(*Engine, int) Result {
			w.nodes[1].Label, w.nodes[2].Value = "z.txt", "z.txt"
			return Result{Text: "ok"}
		})
		r := runProgram(New(nil), `const a = app("Fake"); `+c.code)
		if got := strings.Join(w.did, ","); got != c.did || r.IsError != c.failed {
			t.Errorf("%s: did %q, want %q; %s", c.code, got, c.did, r.Text)
		}
	}
}

// A field takes a whole text at once; one that does not is typed into, and what it then
// holds decides, never what was sent.
func TestFillOnWindows(t *testing.T) {
	for _, c := range []struct {
		takes  string // the tool that works in this app
		did    string
		failed bool
	}{
		{"set_value", "set_value 1 new", false},
		{"type_text", "set_value 1 new,click 1,press_key 0 " + sk + "+a,type_text 1 new", false},
		{"", "set_value 1 new,click 1,press_key 0 " + sk + "+a,type_text 1 new,set_value 1 new", true},
	} {
		w := inFakePC(t, platform.Node{Role: "AXTextField", Label: "Name", Value: "old", TextInput: true, Focused: false})
		w.after = func(tool string, id int) {
			if tool == c.takes {
				w.set(id, "new")
			}
		}
		r := runProgram(New(nil), `app("Fake").fill("Name", "new", {foreground: true})`)
		if got := strings.Join(w.did, ","); got != c.did || r.IsError != c.failed {
			t.Errorf("an app that takes %q: did %q, want %q; %s", c.takes, got, c.did, r.Text)
		}
	}
}

// What is below the visible part of a list is not among the elements on Windows, so "there
// is none" would be untrue.
func TestMissingElementMayBeOutOfView(t *testing.T) {
	inFakePC(t, n(0, "AXList", "", nil), n(1, "AXCell", "b.txt", "b.txt"))
	tells(t, runProgram(New(nil), `app("Fake").find("y.txt", {timeout: 0})`), true, "Only what is in view is listed")
}

// File Explorer and Finder select a place in their sidebar besides the files: counted with
// them, a program works on one thing too many. A list beside another is none.
func TestRowsLeaveOutASidebar(t *testing.T) {
	at := func(n platform.Node, x, w float64) platform.Node {
		n.X, n.Y, n.W, n.H = x, 50, w, 400
		return n
	}
	place, files := n(1, "AXRow", "主文件夹", nil), n(1, "AXCell", "b.txt", nil)
	place.Selected, files.Selected = true, true
	outline := n(1, "AXRow", "b.txt", nil)
	outline.Selected = true
	for _, c := range []struct {
		name, rows, want string
		nodes            []platform.Node
	}{
		{"File Explorer", "", "b.txt", []platform.Node{at(n(0, "AXOutline", "导航窗格", nil), 0, 200), place, at(n(0, "AXList", "项目视图", nil), 205, 600), files}},
		{"its sidebar, named", `"导航窗格"`, "主文件夹", []platform.Node{at(n(0, "AXOutline", "导航窗格", nil), 0, 200), place, at(n(0, "AXList", "项目视图", nil), 205, 600), files}},
		{"an empty folder", "", "", []platform.Node{at(n(0, "AXOutline", "导航窗格", nil), 0, 200), place, at(n(0, "AXList", "项目视图", nil), 205, 600)}},
		{"Finder", "", "b.txt", []platform.Node{at(n(0, "AXOutline", "边栏", nil), 0, 150), place, at(n(0, "AXOutline", "列表视图", nil), 150, 700), outline}},
		{"a tree alone", "", "主文件夹", []platform.Node{at(n(0, "AXOutline", "", nil), 0, 200), place}},
		{"two tables", "", "Jam,b.txt", []platform.Node{at(n(0, "AXTable", "", nil), 0, 200), n(1, "AXRow", "Jam", nil), at(n(0, "AXTable", "", nil), 205, 600), files}},
	} {
		t.Run(c.name, func(t *testing.T) {
			inFakePC(t, c.nodes...)
			r := runProgram(New(nil), `return "[" + app("Fake").rows(`+c.rows+`).map(r => r.name).join() + "]"`)
			if !strings.Contains(r.Text, "["+c.want+"]") {
				t.Errorf("want %s, got %s", c.want, r.Text)
			}
		})
	}
}

// A field written whole does not get the focus: keys sent next without naming it went into
// the field that had it.
func TestKeysAfterAFillGoToTheFieldFilled(t *testing.T) {
	for _, c := range []struct{ code, did string }{
		{`a.press("Return")`, "set_value 1 new,click 1,press_key 0 " + sk + "+End,press_key 0 Return"},
		{`a.type("!")`, "set_value 1 new,click 1,press_key 0 " + sk + "+End,type_text 0 !"},
		{`a.click("Other"); a.press("Return")`, "set_value 1 new,click 2,press_key 0 Return"},
		{`a.type("x", "Other")`, "set_value 1 new,type_text 2 x"},
	} {
		w := inFakePC(t, platform.Node{Role: "AXTextField", Label: "Name", Value: "old", TextInput: true},
			platform.Node{Role: "AXTextField", Label: "Other", Value: "", TextInput: true, Focused: true})
		w.after = func(tool string, id int) {
			switch {
			case tool == "set_value":
				w.set(id, "new")
			case tool == "click":
				w.nodes[0].Focused, w.nodes[1].Focused = id == 1, id == 2
			}
		}
		r := runProgram(New(nil), `const a = app("Fake"); a.fill("Name", "new"); `+c.code)
		if got := strings.Join(w.did, ","); got != c.did || r.IsError {
			t.Errorf("%s: did %q, want %q; %s", c.code, got, c.did, r.Text)
		}
	}
}
