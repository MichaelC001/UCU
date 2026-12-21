package engine

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"

	"ucu/internal/platform"
)

// zoom returns a region of the window at full display resolution, to read small text.
// region is [x, y, width, height] in the normal screenshot's pixels; actions keep using
// those coordinates.
func (e *Engine) zoom(t target, region []float64, imgFormat string, imgQuality int) Result {
	if len(region) != 4 || region[2] <= 0 || region[3] <= 0 {
		return errorResult("zoom needs [x, y, width, height] in screenshot pixels")
	}
	backing := 2.0
	if screens, err := platform.Screens(); err == nil {
		cx, cy := t.win.X+t.win.W/2, t.win.Y+t.win.H/2
		for _, s := range screens {
			if cx >= s.X && cx < s.X+s.W && cy >= s.Y && cy < s.Y+s.H {
				backing = s.Scale
			}
		}
	}
	fullW, fullH := int(t.win.W*backing), int(t.win.H*backing)
	raw, err := platform.CaptureWindow(t.win.ID, fullW, fullH)
	if err != nil {
		return errorResult("capture failed: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return errorResult("capture failed: %v", err)
	}
	k := backing / t.view.Scale // normal screenshot pixel -> full-resolution pixel
	crop := image.Rect(int(region[0]*k), int(region[1]*k), int((region[0]+region[2])*k), int((region[1]+region[3])*k)).Intersect(img.Bounds())
	if crop.Empty() {
		return errorResult("the region is outside the %dx%d screenshot", int(t.win.W*t.view.Scale), int(t.win.H*t.view.Scale))
	}
	w, h := crop.Dx(), crop.Dy()
	ow, oh := zoomedSize(w, h)
	var out *image.RGBA
	if ow > w || oh > h {
		out = enlarge(img, crop, ow, oh)
	} else {
		out = shrink(img, crop, ow, oh)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return errorResult("%v", err)
	}
	shown := float64(out.Bounds().Dx()) / region[2]
	return Result{
		Text: fmt.Sprintf("Zoomed into %s window %d: region (%.0f,%.0f) %.0fx%.0f of the screenshot, shown %.1fx larger. "+
			"Actions still take the normal screenshot's coordinates.", t.app.Name, t.win.ID, region[0], region[1], region[2], region[3], shown),
		Images: [][]byte{e.encodeOutputImage(buf.Bytes(), imgFormat, imgQuality)},
	}
}

const minZoomEdge = 400.0

// zoomedSize is the size a w x h crop is shown at: within the image size models take
// without scaling, a tiny crop enlarged (pixel-sharp: it reads poorly otherwise), and at
// least a pixel on each side, however flat the crop.
func zoomedSize(w, h int) (int, int) {
	f := math.Min(1, math.Min(float64(maxLongEdge)/float64(max(w, h)), math.Sqrt(maxPixels/float64(w*h))))
	if long := float64(max(w, h)); long < minZoomEdge {
		f = math.Min(4, minZoomEdge/long)
	}
	return max(1, int(float64(w)*f)), max(1, int(float64(h)*f))
}

// enlarge copies a region of src into a larger w x h image, repeating pixels so text stays sharp.
func enlarge(src image.Image, r image.Rectangle, w, h int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := r.Min.Y + y*r.Dy()/h
		for x := 0; x < w; x++ {
			out.Set(x, y, src.At(r.Min.X+x*r.Dx()/w, sy))
		}
	}
	return out
}

// shrink copies a region of src into a w x h image, averaging the source pixels each
// output pixel covers (only ever downscales).
func shrink(src image.Image, r image.Rectangle, w, h int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if w == r.Dx() && h == r.Dy() {
		draw.Draw(out, out.Bounds(), src, r.Min, draw.Src)
		return out
	}
	sx, sy := float64(r.Dx())/float64(w), float64(r.Dy())/float64(h)
	for y := 0; y < h; y++ {
		y0, y1 := r.Min.Y+int(float64(y)*sy), r.Min.Y+int(float64(y+1)*sy)
		for x := 0; x < w; x++ {
			x0, x1 := r.Min.X+int(float64(x)*sx), r.Min.X+int(float64(x+1)*sx)
			var rs, gs, bs, as, n uint32
			for yy := y0; yy < max(y1, y0+1); yy++ {
				for xx := x0; xx < max(x1, x0+1); xx++ {
					cr, cg, cb, ca := src.At(xx, yy).RGBA()
					rs, gs, bs, as, n = rs+cr, gs+cg, bs+cb, as+ca, n+1
				}
			}
			i := out.PixOffset(x, y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = uint8(rs/n>>8), uint8(gs/n>>8), uint8(bs/n>>8), uint8(as/n>>8)
		}
	}
	return out
}

// annotationBoxes are the actionable elements of a snapshot, in screenshot pixels.
func annotationBoxes(nodes []platform.Node, v View) []platform.Box {
	var out []platform.Box
	for _, n := range nodes {
		if n.W <= 0 || n.H <= 0 || (len(n.Actions) == 0 && !n.TextInput) {
			continue
		}
		x, y := v.ToPixel(n.X, n.Y)
		out = append(out, platform.Box{ID: n.ID, X: x, Y: y, W: int(n.W * v.Scale), H: int(n.H * v.Scale)})
		if len(out) == 150 {
			break
		}
	}
	return out
}
