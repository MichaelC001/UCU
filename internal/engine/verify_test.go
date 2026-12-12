package engine

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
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
	if v := p.verdict(nodes("me typed", ""), nil, ""); strings.Contains(v, "confirmed") {
		t.Errorf("text in another field: %s", v)
	}
	if v := p.verdict(nodes("me", "typed"), nil, ""); !strings.Contains(v, "confirmed") {
		t.Errorf("text in the field: %s", v)
	}
}
