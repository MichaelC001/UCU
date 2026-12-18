package engine

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"slices"
	"strings"
	"testing"

	"ucu/internal/platform"
)

func picture(t *testing.T, changed image.Rectangle) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 400, 400))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(img, changed, &image.Uniform{color.Black}, image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A click whose effect shows away from the point (a chat opening beside the list) is not
// "no visible change".
func TestPictureChangedAwayFromThePoint(t *testing.T) {
	before := picture(t, image.Rectangle{})
	after := picture(t, image.Rect(250, 250, 350, 350))
	if c := comparePictures(before, after, 50, 50); c.near || !c.far {
		t.Errorf("a change away from the point: %+v", c)
	}
	if !comparePictures(before, after, 300, 300).near {
		t.Error("a change at the point is near")
	}
	if c := comparePictures(before, before, 50, 50); c.near || c.far {
		t.Error("the same picture is no change")
	}
}

// In WeChat, which shows no elements, 18 of 39 texts typed were "no visible change", and so
// was a click that only put the caret into the box: its agent would do each again.
func TestFewLettersChangeThePicture(t *testing.T) {
	before := picture(t, image.Rectangle{})
	letter, caret := picture(t, image.Rect(70, 70, 82, 72)), picture(t, image.Rect(70, 70, 72, 96))
	if !comparePictures(before, letter, -1, -1).near {
		t.Error("a typed letter was not noticed")
	}
	if c := comparePictures(before, caret, -1, -1); c.near || c.far || !c.caret {
		t.Errorf("a caret is neither text nor nothing: %+v", c)
	}
	if c := comparePictures(before, caret, 300, 80); !c.caret || c.at != image.Pt(71, 83) {
		t.Errorf("a click that put the caret at the start of the line: %+v", c)
	}
	if comparePictures(caret, before, 80, 80).caret {
		t.Error("a caret that went is not one that came")
	}
}

// The password typed into the user name changed the window, and was "confirmed"
// (2026-12-12): what counts for text is the field it was meant for.
func TestTextInAnotherFieldIsNotConfirmed(t *testing.T) {
	nodes := func(user, search string) *platform.Snapshot {
		return &platform.Snapshot{Nodes: []platform.Node{{ID: 1, Role: "AXTextField", Value: user}, {ID: 2, Role: "AXTextField", Value: search}}}
	}
	p := &probe{px: -1, py: -1, nodes: listingOf(nodes("me", "").Nodes), field: 2}
	if v, _ := p.verdict(nodes("me typed", ""), nil, ""); strings.Contains(v, "confirmed") {
		t.Errorf("text in another field: %s", v)
	}
	if v, _ := p.verdict(nodes("me", "typed"), nil, ""); !strings.Contains(v, "confirmed") {
		t.Errorf("text in the field: %s", v)
	}
}

// Of an app that Windows scales up itself, a double click for row 8 opened row 4, the thumb of
// a slider stayed where it was, and both were "confirmed" (2026-12-14): by another row becoming
// selected, and by the focus. So were a double click a .NET list did not take for one, and a
// slider that stopped under the user's pointer.
func TestWrongRowAndLostDragAreNotConfirmed(t *testing.T) {
	const none, row4, row8 = 0, 4, 8
	nodes := func(selected, focused int) *platform.Snapshot {
		s := &platform.Snapshot{Nodes: []platform.Node{{ID: 1, Role: "AXList"}}}
		for id := 2; id <= 9; id++ {
			s.Nodes = append(s.Nodes, platform.Node{ID: id, Role: "AXCell", Label: fmt.Sprint("Row ", id), Depth: 1, Selected: id == selected},
				platform.Node{ID: id + 100, Role: "AXStaticText", Label: fmt.Sprint("Text ", id), Depth: 2})
		}
		s.Nodes = append(s.Nodes, platform.Node{ID: 200, Role: "AXSlider", Value: "0", Focused: focused == 200},
			platform.Node{ID: 201, Role: "AXButton", Focused: focused == 201})
		return s
	}
	w0 := windowsOf
	defer func() { windowsOf = w0 }()
	windowsOf = func(int) ([]platform.Window, error) { return nil, nil }
	before := nodes(none, 201)
	for _, c := range []struct {
		clicked, selected int
		confirmed         bool
	}{{row8, row4, false}, {row8 + 100, row4, false}, {row8, row8, true}, {row8 + 100, row8, true}, {201, row4, true}} {
		p := &probe{px: -1, py: -1, nodes: listingFrom(before), clicked: c.clicked}
		if v, did := p.verdict(nodes(c.selected, 201), nil, ""); did == nil || *did != c.confirmed {
			t.Errorf("a click for %d selected %d: %s", c.clicked, c.selected, v)
		}
	}
	twice := &probe{px: -1, py: -1, nodes: listingFrom(before), clicked: row8, twice: true}
	if v, did := twice.verdict(nodes(row8, 201), nil, ""); did != nil {
		t.Errorf("a double click that only selected its row: %s", v)
	}
	// A file dragged from the background is selected and stays, and the status bar counts it.
	bar := func(s *platform.Snapshot, text string) *platform.Snapshot {
		s.Nodes = append(s.Nodes, platform.Node{ID: 300, Role: "AXStaticText", Value: text})
		return s
	}
	file := &probe{px: -1, py: -1, nodes: listingFrom(bar(nodes(none, 201), "8 items")), drag: true, dragged: row4, pointer: true}
	if v, did := file.verdict(bar(nodes(row4, 201), "1 of 8"), nil, ""); did != nil || !strings.Contains(v, "cut and paste") {
		t.Errorf("a file that was only selected: %s", v)
	}
	left := bar(nodes(none, 201), "7 items")
	left.Nodes = slices.DeleteFunc(left.Nodes, func(n platform.Node) bool { return n.ID == row4 })
	if v, did := file.verdict(left, nil, ""); did == nil || !*did {
		t.Errorf("a file that was moved: %s", v)
	}
	p := &probe{px: -1, py: -1, nodes: listingFrom(before), drag: true}
	if v, did := p.verdict(nodes(none, 200), nil, ""); did != nil {
		t.Errorf("a drag that moved only the focus: %s", v)
	}
	moved := nodes(none, 200)
	moved.Nodes[len(moved.Nodes)-2].Value = "50"
	if v, did := p.verdict(moved, nil, ""); did == nil || !*did {
		t.Errorf("a drag that moved the slider: %s", v)
	}
	p.pointer = true
	if v, did := p.verdict(moved, nil, ""); did != nil {
		t.Errorf("a slider moved under the user's pointer: %s", v)
	}
}

// A Godot button ignores background presses unless the real pointer is over the window:
// its ignored advice must still be shown even when pixels were not compared (2026-12-18).
func TestIgnoredReasonKeptWithoutPixels(t *testing.T) {
	w0 := windowsOf
	defer func() { windowsOf = w0 }()
	windowsOf = func(int) ([]platform.Window, error) { return nil, nil }
	empty := &platform.Snapshot{}
	p := &probe{px: 100, py: 100, nodes: listingFrom(empty)}
	const why = "A button of this app takes a press only while the real pointer is over its window: pass foreground=true."
	if v, did := p.verdict(empty, nil, why); did == nil || *did || !strings.Contains(v, "only while the real pointer") {
		t.Errorf("without pixels: got %q (did=%v)", v, did)
	}
	same := picture(t, image.Rectangle{})
	p.png = same
	if v, did := p.verdict(empty, same, why); did == nil || *did || !strings.Contains(v, "no visible change") || !strings.Contains(v, "only while the real pointer") {
		t.Errorf("with unchanged pixels: got %q (did=%v)", v, did)
	}
}
