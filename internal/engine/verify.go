package engine

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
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
	windows map[uint32]platform.Window
	field   int // the text field the action was to write in, 0 for none
}

// appWindows lists the windows of an app one can work in, by id.
func appWindows(pid int) map[uint32]platform.Window {
	out := map[uint32]platform.Window{}
	wins, _ := platform.Windows(pid)
	for _, w := range wins {
		if usableWindow(w) {
			out[w.ID] = w
		}
	}
	return out
}

func (e *Engine) takeProbe(t target, gx, gy float64, point, pixels bool) *probe {
	p := &probe{px: -1, py: -1, pid: t.app.PID, windows: appWindows(t.app.PID)}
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

func (p *probe) treeChanged(after *platform.Snapshot) bool { return p.changedElements(after) > 0 }

// verdict states whether the action visibly did something, including windows it opened
// or closed (a new document, a dialog), which the target window's own tree cannot show.
// ignored is the advice for when nothing did, "" for the usual.
func (p *probe) verdict(after *platform.Snapshot, afterPNG []byte, ignored string) string {
	changed := p.changedElements(after)
	var windows strings.Builder
	now := appWindows(p.pid)
	for id, w := range now {
		if _, ok := p.windows[id]; !ok {
			fmt.Fprintf(&windows, "\nOpened window %d %q; pass window=%d to work in it.", id, w.Title, id)
		}
	}
	for id, w := range p.windows {
		if _, ok := now[id]; !ok {
			fmt.Fprintf(&windows, "\nClosed window %d %q.", id, w.Title)
		}
	}
	switch {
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
	switch near, far := picturesChanged(p.png, afterPNG, p.px, p.py); {
	case near:
		return "Result: confirmed, the window's picture changed."
	case far:
		return "Result: the window's picture changed, though not near the point; the screenshot shows whether this action did it."
	}
	if ignored == "" {
		ignored = "The app may have ignored the input; check the screenshot, try another way, or retry with foreground=true."
	}
	return "Result: no visible change. " + ignored
}

// picturesChanged compares two screenshots: near is a change around (x,y), or anywhere
// when x < 0; far is a change elsewhere in the window, looked for when there is none near.
func picturesChanged(before, after []byte, x, y int) (near, far bool) {
	a, err1 := png.Decode(bytes.NewReader(before))
	b, err2 := png.Decode(bytes.NewReader(after))
	if err1 != nil || err2 != nil || a.Bounds() != b.Bounds() {
		return err1 == nil && err2 == nil, false // a resized window changed
	}
	if x < 0 {
		return differs(a, b, a.Bounds()), false
	}
	if differs(a, b, image.Rect(x-90, y-90, x+90, y+90).Intersect(a.Bounds())) {
		return true, false
	}
	return false, differs(a, b, a.Bounds())
}

// differs reports whether more than 0.3% of area r differs between two same-size pictures.
func differs(a, b image.Image, r image.Rectangle) bool {
	step := 1
	if r.Dx()*r.Dy() > 200_000 {
		step = 3
	}
	diff, total := 0, 0
	for py := r.Min.Y; py < r.Max.Y; py += step {
		for px := r.Min.X; px < r.Max.X; px += step {
			total++
			if colorDistance(a.At(px, py), b.At(px, py)) > 40 {
				diff++
			}
		}
	}
	return total > 0 && diff*1000 > total*3 // more than 0.3% of the area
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
