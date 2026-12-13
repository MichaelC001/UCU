package engine

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"maps"
	"math"
	"slices"
	"strings"

	"ucu/internal/platform"
)

// probe is the window as it was just before an action, to tell afterwards whether the
// action did anything.
type probe struct {
	nodes   listing // nil when the elements could not be read
	png     []byte
	px, py  int // the action's point in screenshot pixels, -1 when it has none
	pid     int
	shown   bool // the window is on the screen, not on another desktop or minimized
	windows map[uint32]platform.Window
	front   uint32 // the window in front among the app's
	user    front  // whose keyboard it was
	listed  uint32 // the window the action opened whose elements the state lists too
	field   int    // the text field the action was to write in, 0 for none
	unread  bool   // text went to a field that shows none of it, or to one the app does not tell of
	drop    bool   // something of a page was dragged from the background
}

// windowsNow lists the windows that count as opened or closed by an action. Beside a window on
// the screen, one with neither a title nor a place on it is none the user knows: the picture
// of a card dragged in a page closed, and the drag, which did nothing, was "confirmed"
// (Chrome 154, macOS 27.2, 2026-12-13).
func (p *probe) windowsNow() map[uint32]platform.Window {
	out := appWindows(p.pid)
	maps.DeleteFunc(out, func(_ uint32, w platform.Window) bool { return p.shown && w.Title == "" && !w.Onscreen })
	return out
}

// withoutSheet leaves the elements of a sheet or popover out of those of the window it hangs
// on: it is a window to the system too, and listed as one.
func withoutSheet(s *platform.Snapshot, w platform.Window) {
	if s == nil {
		return
	}
	const slack = 20 // of a popover: its arrow and shadow
	for i, n := range s.Nodes {
		if n.Role != "AXSheet" && n.Role != "AXPopover" || math.Abs(n.X-w.X) > slack || math.Abs(n.Y-w.Y) > slack ||
			math.Abs(n.W-w.W) > 2*slack || math.Abs(n.H-w.H) > 2*slack {
			continue
		}
		end := i + 1
		for end < len(s.Nodes) && s.Nodes[end].Depth > n.Depth {
			end++
		}
		s.Nodes = slices.Delete(s.Nodes, i, end)
		return
	}
}

// appWindows lists the windows of an app one can work in, by id.
func appWindows(pid int) map[uint32]platform.Window {
	out := map[uint32]platform.Window{}
	wins, _ := platform.Windows(pid)
	for _, w := range wins {
		if usableWindow(w) && !w.Popup {
			out[w.ID] = w
		}
	}
	return out
}

func (e *Engine) takeProbe(t target, gx, gy float64, point, pixels bool) *probe {
	p := &probe{px: -1, py: -1, pid: t.app.PID, shown: t.win.Onscreen}
	p.windows = p.windowsNow()
	if w, err := resolveWindow(t.app, ""); err == nil {
		p.front = w.ID
	}
	if snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0); err == nil {
		p.nodes = listingOf(snap.Nodes)
	}
	if pixels {
		pw, ph := t.view.PixelSize()
		p.png, _ = platform.CaptureWindow(t.win.ID, pw, ph)
	}
	if point {
		p.px, p.py = t.view.ToPixel(gx, gy)
	}
	return p
}

// changedElements counts the elements that differ from the ones before the action.
func (p *probe) changedElements(after *platform.Snapshot) int {
	if p.nodes == nil || after == nil {
		return 0
	}
	d := p.nodes.diff(listingOf(after.Nodes))
	return len(d.touched) + len(d.gone)
}

// missedField reports whether the field the action was to write in holds what it held
// before, as far as the elements tell.
func (p *probe) missedField(after *platform.Snapshot) bool {
	was, ok := p.nodes[p.field]
	if !ok || after == nil {
		return false
	}
	now, ok := listingOf(after.Nodes)[p.field]
	return ok && now.value == was.value
}

// lists reports whether the window's elements had this one among them: the field Finder edits
// a file's name in is none of them.
func (p *probe) lists(n *platform.Node) bool {
	_, ok := p.nodes[n.ID]
	return ok
}

func (p *probe) treeChanged(after *platform.Snapshot) bool { return p.changedElements(after) > 0 }

// verdict states whether the action visibly did something, including windows it opened
// or closed (a new document, a dialog), which the target window's own tree cannot show.
// ignored is the advice for when nothing did, "" for the usual.
func (p *probe) verdict(after *platform.Snapshot, afterPNG []byte, ignored string) string {
	changed := p.changedElements(after)
	var windows strings.Builder
	now := p.windowsNow()
	for id, w := range now {
		if _, ok := p.windows[id]; ok {
			continue
		}
		switch {
		case p.listed == id:
			fmt.Fprintf(&windows, "\nOpened window %d %q, listed below; pass window=%d to work in it.", id, w.Title, id)
		default:
			fmt.Fprintf(&windows, "\nOpened window %d %q; pass window=%d to work in it.", id, w.Title, id)
		}
	}
	for id, w := range p.windows {
		if _, ok := now[id]; !ok {
			fmt.Fprintf(&windows, "\nClosed window %d %q.", id, w.Title)
		}
	}
	if p.unread {
		seen := "nothing in the window changed"
		if c := comparePictures(p.png, afterPNG, -1, -1); changed > 0 || c.near || windows.Len() > 0 {
			seen = "the window changed"
		}
		return "Result: not certain: " + seen + ", but what the field holds cannot be read. Look for all of the text in the screenshot (ocr:true reads it), and do not type it again before: it could be there twice." + windows.String()
	}
	switch {
	case changed > 0 && p.drop:
		return fmt.Sprintf("Result: not certain: %d element(s) changed, as they do when a thing is only picked up. See below whether it arrived. If it did not, the page uses the system's drag and drop, which takes nothing from the background: pass foreground=true.", changed) + windows.String()
	case changed > 0 && p.missedField(after):
		return fmt.Sprintf("Result: the field's value is as before, though %d element(s) changed: see below where the text went.", changed) + windows.String()
	case changed > 0:
		return fmt.Sprintf("Result: confirmed, %d element(s) changed.", changed) + windows.String()
	case windows.Len() > 0:
		return "Result: confirmed." + windows.String()
	case p.png == nil && afterPNG != nil:
		return "Result: no change in the element tree; the screenshot shows the window now."
	case p.png == nil || afterPNG == nil:
		return "Result: no change in the element tree (pixels were not compared)."
	}
	switch c := comparePictures(p.png, afterPNG, p.px, p.py); {
	case c.near && c.small:
		return fmt.Sprintf("Result: confirmed, the window's picture changed around (%d,%d).", c.at.X, c.at.Y)
	case c.near:
		return "Result: confirmed, the window's picture changed."
	case c.far:
		return "Result: the window's picture changed, though not near the point; the screenshot shows whether this action did it."
	case c.caret:
		return fmt.Sprintf("Result: only a text caret changed, at (%d,%d): it was put there, or it blinks there. Typing goes there.", c.at.X, c.at.Y)
	}
	if ignored == "" {
		ignored = "The app may have ignored the input; check the screenshot, try another way, or retry with foreground=true."
	}
	return "Result: no visible change. " + ignored
}

// shows reports whether the action is seen to have done something: in the window's picture
// or by a window that opened or closed. A caret counts after a click, where it may be all
// there is, once a slower change had its chance.
func (p *probe) shows(after []byte, looks int) bool {
	c := comparePictures(p.png, after, p.px, p.py)
	return c.near || c.far || c.caret && p.px >= 0 && looks > 1 || !sameWindows(p.windows, p.windowsNow())
}

func sameWindows(a, b map[uint32]platform.Window) bool {
	return maps.EqualFunc(a, b, func(platform.Window, platform.Window) bool { return true })
}

// compared is how two screenshots of a window differ.
type compared struct {
	near  bool        // around the point, or anywhere when there is none
	small bool        // near, and only a few letters' worth
	far   bool        // elsewhere in the window, looked for when there is nothing near
	caret bool        // only in a text caret that came, so in none of the above
	at    image.Point // the middle of a small change, or of the caret
}

// comparePictures compares two screenshots around (x,y), or everywhere when x < 0. A few
// letters count there, though they are far less than 0.3% of a window: in WeChat, which
// shows no elements, 18 of 39 texts were "no visible change" (2026-12-12).
func comparePictures(before, after []byte, x, y int) compared {
	a, b, ok := decodePair(before, after)
	if !ok {
		return compared{near: a != nil && b != nil} // a resized window changed
	}
	all := a.Bounds()
	around := all
	if x >= 0 {
		around = image.Rect(x-90, y-90, x+90, y+90).Intersect(all)
	}
	near := changeIn(a, b, around)
	if near.large(around) {
		return compared{near: true}
	}
	whole := near
	if around != all {
		whole = changeIn(a, b, all)
	}
	switch {
	case caretCame(a, b, whole):
		return compared{caret: true, at: whole.middle()}
	case near.n >= 12 && near.box.Dx() > caretWidth:
		return compared{near: true, small: true, at: near.middle()}
	}
	return compared{far: whole.large(all)}
}

const caretWidth = 4 // pixels, at most

// caretCame reports whether all that c is is a text caret: one that shows now where none
// did. A click into an empty field changes nothing else, and the caret may be far from the
// point, at the start of the line.
func caretCame(a, b image.Image, c change) bool {
	w, h := c.box.Dx(), c.box.Dy()
	if c.n == 0 || w > caretWidth || h < 10 || h > 80 || c.n*3 < w*h*2 || c.box.Min.X < 3 {
		return false
	}
	at, beside := c.middle(), c.box.Min.X-3
	return colorDistance(b.At(at.X, at.Y), b.At(beside, at.Y)) > 40 && colorDistance(a.At(at.X, at.Y), a.At(beside, at.Y)) <= 40
}

// decodePair decodes two screenshots; ok when they can be compared pixel by pixel.
func decodePair(before, after []byte) (a, b image.Image, ok bool) {
	a, err := png.Decode(bytes.NewReader(before))
	if err != nil {
		return nil, nil, false
	}
	if b, err = png.Decode(bytes.NewReader(after)); err != nil {
		return nil, nil, false
	}
	return a, b, a.Bounds() == b.Bounds()
}

// change is the pixels that differ between two pictures, and the box around them.
type change struct {
	n   int
	box image.Rectangle
}

func (c change) middle() image.Point { return c.box.Min.Add(c.box.Size().Div(2)) }

// large reports whether more than 0.3% of area r changed.
func (c change) large(r image.Rectangle) bool { return c.n*1000 > r.Dx()*r.Dy()*3 }

func changeIn(a, b image.Image, r image.Rectangle) change {
	var c change
	for y := r.Min.Y; y < r.Max.Y; y++ {
		if sameRow(a, b, r, y) {
			continue
		}
		for x := r.Min.X; x < r.Max.X; x++ {
			if colorDistance(a.At(x, y), b.At(x, y)) > 40 {
				c.n++
				c.box = c.box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return c
}

// sameRow reports whether a row of both pictures is the same bytes, as most are.
func sameRow(a, b image.Image, r image.Rectangle, y int) bool {
	var pa, pb []byte
	switch a := a.(type) {
	case *image.NRGBA:
		if b, ok := b.(*image.NRGBA); ok {
			pa, pb = a.Pix[a.PixOffset(r.Min.X, y):a.PixOffset(r.Max.X, y)], b.Pix[b.PixOffset(r.Min.X, y):b.PixOffset(r.Max.X, y)]
		}
	case *image.RGBA:
		if b, ok := b.(*image.RGBA); ok {
			pa, pb = a.Pix[a.PixOffset(r.Min.X, y):a.PixOffset(r.Max.X, y)], b.Pix[b.PixOffset(r.Min.X, y):b.PixOffset(r.Max.X, y)]
		}
	}
	return pa != nil && bytes.Equal(pa, pb)
}

func colorDistance(c1, c2 interface {
	RGBA() (uint32, uint32, uint32, uint32)
}) int {
	r1, g1, b1, _ := c1.RGBA()
	r2, g2, b2, _ := c2.RGBA()
	d := func(a, b uint32) int {
		if a > b {
			return int(a-b) >> 8
		}
		return int(b-a) >> 8
	}
	return d(r1, r2) + d(g1, g2) + d(b1, b2)
}
