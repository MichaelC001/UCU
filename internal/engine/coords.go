package engine

import "math"

// Screenshot size limits: long edge and total pixels that vision models read well.
const (
	maxLongEdge = 1568
	maxPixels   = 1_150_000 // below the size Claude scales images down at, so pixels stay pixels
	maxScale    = 2.0
)

// View maps one window between global points and screenshot pixels (ToGlobal, ToPixel)
// and gives the screenshot's size (PixelSize). The scale depends only on the window size,
// so coordinates stay valid across calls while the size holds.
type View struct {
	X, Y, W, H float64 // window frame, global points
	Scale      float64 // screenshot pixels per point
}

// NewView picks the screenshot scale for a window frame.
func NewView(x, y, w, h float64) View {
	s := maxScale
	if long := math.Max(w, h); long > 0 {
		s = math.Min(s, maxLongEdge/long)
	}
	if w > 0 && h > 0 {
		s = math.Min(s, math.Sqrt(maxPixels/(w*h)))
	}
	return View{X: x, Y: y, W: w, H: h, Scale: s}
}

func (v View) PixelSize() (int, int) {
	return int(math.Round(v.W * v.Scale)), int(math.Round(v.H * v.Scale))
}

func (v View) ToGlobal(px, py float64) (float64, float64) {
	return v.X + px/v.Scale, v.Y + py/v.Scale
}

func (v View) ToPixel(gx, gy float64) (int, int) {
	return int(math.Round((gx - v.X) * v.Scale)), int(math.Round((gy - v.Y) * v.Scale))
}

// Contains reports whether screenshot pixel coordinates fall inside the window: a w x h
// screenshot spans 0 <= x < w and 0 <= y < h.
func (v View) Contains(px, py float64) bool {
	w, h := v.PixelSize()
	return px >= 0 && py >= 0 && px < float64(w) && py < float64(h)
}
