package platform

import (
	"math"
	"sync"
)

// The agent cursor's drawing: cursor_art.m's shapes and colors, rasterized in Go into the
// premultiplied BGRA a layered window shows. Lengths are in points, the art's own space
// with the tip at (0,0) and y down; scale is pixels per point.
//
// macOS darkens bright backdrops under the fog (a backdrop filter) so the light rim shows
// on white pages. A layered window cannot see what is under it, so here the fog lays down
// a fixed light shade instead.

const (
	wing       = 14.8
	halfAngle  = 27.5 * math.Pi / 180
	notch      = 10.45
	rim        = 1.42
	fogRadius  = 35.0
	fogBlue    = 0.28
	fogShade   = 0.16 // black at the fog's center; macOS shades bright backdrops up to 0.27
	rippleFrom = 0.25 // the ripple's scale over its 0.45 s
	rippleTo   = 1.15
	rippleSecs = 0.45
)

var (
	pivot     = vec{5.5, 5.5} // the body turns and presses about its center of area
	fogCenter = vec{4.1, 4.1} // the fog sits a touch off the body's center
	bodyColor = [4]float64{0.047, 0.086, 0.11, 0.35}
	rimColor  = [4]float64{0.933, 0.945, 0.969, 0.84}
	plainBlue = [3]float64{0.227, 0.380, 0.612}

	fogRadii   = []float64{0, 4, 8, 10, 12, 14, 16, 18, 20, 22, 24, 26, 28, 30, 32, 35}
	fogDensity = []float64{1, 0.95, 0.817, 0.735, 0.643, 0.543, 0.443, 0.35, 0.265, 0.187, 0.137, 0.085, 0.059, 0.041, 0.026, 0}
)

// arrowOutline is the arrow's rounded outline as a closed polyline: the corners of the
// path cursor_art.m builds with arcs to each point.
var arrowOutline = sync.OnceValue(func() []vec {
	along, side := wing*math.Cos(halfAngle)*math.Sqrt2/2, wing*math.Sin(halfAngle)*math.Sqrt2/2
	pts := []vec{{0, 0}, {along + side, along - side}, {notch * math.Sqrt2 / 2, notch * math.Sqrt2 / 2}, {along - side, along + side}}
	radius := []float64{1.0, 1.25, 3.0, 1.25}
	var out []vec
	n := len(pts)
	for i := range pts {
		prev, cur, next := pts[(i+n-1)%n], pts[i], pts[(i+1)%n]
		a, b := unit(prev.x-cur.x, prev.y-cur.y), unit(next.x-cur.x, next.y-cur.y)
		theta := math.Acos(clamp(a.x*b.x+a.y*b.y, -1, 1))
		t := radius[i] / math.Tan(theta/2)
		bis := unit(a.x+b.x, a.y+b.y)
		d := radius[i] / math.Sin(theta/2)
		c := vec{cur.x + bis.x*d, cur.y + bis.y*d}
		t1, t2 := vec{cur.x + a.x*t, cur.y + a.y*t}, vec{cur.x + b.x*t, cur.y + b.y*t}
		s, e := math.Atan2(t1.y-c.y, t1.x-c.x), math.Atan2(t2.y-c.y, t2.x-c.x)
		sweep := wrapAngle(e - s) // the short way round: the arc spans less than half a turn
		for k := 0; k <= 8; k++ {
			ang := s + sweep*float64(k)/8
			out = append(out, vec{c.x + radius[i]*math.Cos(ang), c.y + radius[i]*math.Sin(ang)})
		}
	}
	return out
})

func unit(x, y float64) vec {
	l := math.Hypot(x, y)
	return vec{x / l, y / l}
}

// arrowDistance is the signed distance from p to the arrow's outline, negative inside.
func arrowDistance(p vec) float64 {
	pts := arrowOutline()
	best, inside := math.Inf(1), false
	for i, a := range pts {
		b := pts[(i+1)%len(pts)]
		ex, ey := b.x-a.x, b.y-a.y
		t := clamp(((p.x-a.x)*ex+(p.y-a.y)*ey)/(ex*ex+ey*ey), 0, 1)
		best = math.Min(best, math.Hypot(p.x-a.x-ex*t, p.y-a.y-ey*t))
		if (a.y > p.y) != (b.y > p.y) && p.x < a.x+(p.y-a.y)/(b.y-a.y)*ex {
			inside = !inside
		}
	}
	if inside {
		return -best
	}
	return best
}

// fogColor is the fog's blue; another session's cursor takes on half of its color.
func fogColor(tint *[3]float64) [3]float64 {
	if tint == nil {
		return plainBlue
	}
	return [3]float64{(plainBlue[0] + tint[0]) / 2, (plainBlue[1] + tint[1]) / 2, (plainBlue[2] + tint[2]) / 2}
}

func fogDensityAt(r float64) float64 {
	if r >= fogRadius {
		return 0
	}
	for i := 1; i < len(fogRadii); i++ {
		if r <= fogRadii[i] {
			u := (r - fogRadii[i-1]) / (fogRadii[i] - fogRadii[i-1])
			return fogDensity[i-1] + (fogDensity[i]-fogDensity[i-1])*u
		}
	}
	return 0
}

// Each frame looks the fog's density and the arrow's distance up in tables made once: a
// frame computed in full took 5 ms at 200% (2026-12-12), and the cursor draws every frame
// while it shows, its look about at rest included.
const (
	fogStep  = 0.05 // points per entry of fogTable
	distStep = 0.1  // points between samples of distTable
	distLo   = -4.0 // distTable covers the art's space from distLo to distHi on both axes
	distHi   = 20.0
	distN    = int((distHi-distLo)/distStep) + 1
)

var fogTable = sync.OnceValue(func() []float64 {
	t := make([]float64, int(fogRadius/fogStep)+2)
	for i := range t {
		t[i] = fogDensityAt(float64(i) * fogStep)
	}
	return t
})

var distTable = sync.OnceValue(func() []float32 {
	t := make([]float32, distN*distN)
	for j := range distN {
		for i := range distN {
			t[j*distN+i] = float32(arrowDistance(vec{distLo + float64(i)*distStep, distLo + float64(j)*distStep}))
		}
	}
	return t
})

// fogLookup is fogDensityAt from the table.
func fogLookup(r float64) float64 {
	t := fogTable()
	u := r / fogStep
	i := int(u)
	if i+1 >= len(t) {
		return 0
	}
	f := u - float64(i)
	return t[i] + (t[i+1]-t[i])*f
}

// distanceAt is arrowDistance from the table, bilinear; far outside it, far from the arrow.
func distanceAt(p vec) float64 {
	u, v := (p.x-distLo)/distStep, (p.y-distLo)/distStep
	if u < 0 || v < 0 || u >= float64(distN-1) || v >= float64(distN-1) {
		return 10
	}
	t := distTable()
	i, j := int(u), int(v)
	fu, fv := float32(u-float64(i)), float32(v-float64(j))
	a, b := t[j*distN+i], t[j*distN+i+1]
	c, d := t[(j+1)*distN+i], t[(j+1)*distN+i+1]
	top, bottom := a+(b-a)*fu, c+(d-c)*fu
	return float64(top + (bottom-top)*fv)
}

// canvas is premultiplied BGRA, side x side pixels.
type canvas struct {
	pix   []byte
	side  int
	scale float64
}

// over lays a color of the given coverage over pixel i (straight color, alpha).
func (c *canvas) over(i int, col [3]float64, a float64) {
	if a <= 0 {
		return
	}
	a = math.Min(a, 1)
	p := c.pix[i : i+4]
	k := 1 - a
	p[0] = byte(math.Min(255, col[2]*a*255+float64(p[0])*k))
	p[1] = byte(math.Min(255, col[1]*a*255+float64(p[1])*k))
	p[2] = byte(math.Min(255, col[0]*a*255+float64(p[2])*k))
	p[3] = byte(math.Min(255, a*255+float64(p[3])*k))
}

// ripple is a click's ring, where it was clicked (in points from the canvas's corner), and
// how far into its 0.45 s it is.
type ripple struct {
	at  vec
	age float64
}

// draw renders the cursor at alpha with its tip at `tip` (points from the canvas's corner).
func (c *canvas) draw(tip vec, ps pose, alpha float64, tint *[3]float64, rp *ripple) {
	clear(c.pix)
	if alpha <= 0.001 {
		return
	}
	fc := fogColor(tint)
	px := 1 / c.scale // a pixel, in points: the width of the anti-aliased edge
	fogAt := vec{tip.x + fogCenter.x + ps.fog.x, tip.y + fogCenter.y + ps.fog.y}
	cos, sin := math.Cos(-ps.angle), math.Sin(-ps.angle)
	var ringR, ringA float64
	if rp != nil {
		u := clamp(rp.age/rippleSecs, 0, 1)
		e := 1 - (1-u)*(1-u)*(1-u) // ease out
		ringR = 15 * (rippleFrom + (rippleTo-rippleFrom)*e)
		ringA = 0.75 * (1 - e) * alpha
	}
	// Only the pixels the fog, the body and the ripple can reach.
	center := vec{tip.x + pivot.x, tip.y + pivot.y}
	lo, hi := vec{center.x - 16, center.y - 16}, vec{center.x + 16, center.y + 16}
	grow := func(at vec, r float64) {
		lo = vec{math.Min(lo.x, at.x-r), math.Min(lo.y, at.y-r)}
		hi = vec{math.Max(hi.x, at.x+r), math.Max(hi.y, at.y+r)}
	}
	grow(fogAt, fogRadius*ps.fogScale)
	if rp != nil && ringA > 0 {
		grow(rp.at, ringR+2)
	}
	x0, y0 := max(0, int(lo.x*c.scale)), max(0, int(lo.y*c.scale))
	x1, y1 := min(c.side, int(math.Ceil(hi.x*c.scale))+1), min(c.side, int(math.Ceil(hi.y*c.scale))+1)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := (y*c.side + x) * 4
			p := vec{(float64(x) + 0.5) * px, (float64(y) + 0.5) * px}
			if rp != nil && ringA > 0 {
				d := math.Hypot(p.x-rp.at.x, p.y-rp.at.y)
				c.over(i, fc, ringA*0.26*coverage(d-ringR, px))
				c.over(i, fc, ringA*0.6*coverage(math.Abs(d-ringR)-0.6, px))
			}
			if r := math.Hypot(p.x-fogAt.x, p.y-fogAt.y) / ps.fogScale; r < fogRadius {
				dens := fogLookup(r) * ps.fogAlpha * alpha
				c.over(i, [3]float64{}, dens*fogShade)
				c.over(i, fc, dens*fogBlue/fogRest)
			}
			// The body: the point in the art's own space, undoing the turn and press about
			// the pivot.
			q := vec{p.x - tip.x - pivot.x, p.y - tip.y - pivot.y}
			if q.x*q.x+q.y*q.y > 16*16 {
				continue
			}
			q = vec{(q.x*cos - q.y*sin) / ps.press, (q.x*sin + q.y*cos) / ps.press}
			d := distanceAt(vec{q.x + pivot.x, q.y + pivot.y}) * ps.press
			body := coverage(d, px)
			c.over(i, [3]float64{bodyColor[0], bodyColor[1], bodyColor[2]}, bodyColor[3]*body*alpha)
			band := coverage(d-rim, px) - body
			c.over(i, [3]float64{rimColor[0], rimColor[1], rimColor[2]}, rimColor[3]*band*alpha)
		}
	}
}

// coverage is how much of a pixel `w` points wide lies inside a shape at signed distance d.
func coverage(d, w float64) float64 { return clamp(0.5-d/w, 0, 1) }
