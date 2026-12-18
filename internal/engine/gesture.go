package engine

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strings"

	"ucu/internal/platform"
)

// The path a press takes: pressed at its first point at time 0, moved through the others
// at their times, released at up. Native apps and web pages are given the same paths.

// pathOpts are what a call asks of a press.
type pathOpts struct {
	hold      float64 // seconds the button stays down before moving; <0: the path's own
	dropPause float64 // seconds to rest at the end before releasing (cross-window drop targets)
	human     bool    // a curve at a hand's speed, instead of a straight line
	jitter    bool    // a hand's slight tremor along the way and while holding
}

const (
	// A straight drag is what drag has always sent: down, 0.06 s, then 24 moves 0.01 s apart.
	straightHold  = 0.06
	straightSteps = 24
	straightStep  = 0.01
	maxHold       = 10.0  // seconds
	humanSample   = 0.008 // seconds between moves: a mouse reports at about 125 Hz
	tremorSample  = 0.06  // seconds between moves while a trembling hand holds still
)

// press is a gesture as the event senders take it.
type press struct {
	pts []platform.PathPoint
	up  float64 // seconds after the press that the button is let go
}

func (p press) start() (float64, float64) { return p.pts[0].X, p.pts[0].Y }
func (p press) end() (float64, float64)   { l := p.pts[len(p.pts)-1]; return l.X, l.Y }

// parsePath reads the path argument: "" and "straight", or "human".
func parsePath(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "straight":
		return false, nil
	case "human":
		return true, nil
	}
	return false, fmt.Errorf("path must be straight or human")
}

// parseModifiers reads "shift", "cmd+option" and the like into event flags.
func parseModifiers(s string) (uint64, error) {
	var flags uint64
	for _, m := range strings.FieldsFunc(s, func(r rune) bool { return r == '+' || r == ',' || r == ' ' }) {
		f, ok := modifierNames[strings.ToLower(m)]
		if !ok {
			return 0, fmt.Errorf("unknown modifier %q (use cmd, shift, ctrl, option, fn)", m)
		}
		flags |= f
	}
	return flags, nil
}

// bounds keeps a path's points inside a rectangle (a window, a page's viewport): events
// outside it would reach something else.
type bounds struct{ x0, y0, x1, y1 float64 }

func (b bounds) clamp(x, y float64) (float64, float64) {
	return math.Min(math.Max(x, b.x0), b.x1-1), math.Min(math.Max(y, b.y0), b.y1-1)
}

// holdFor is the time the button stays down before moving: what was asked, else the path's
// own (a hand pauses a little longer than the straight path does).
func holdFor(o pathOpts, r *rand.Rand) float64 {
	switch {
	case o.hold >= 0:
		return math.Min(o.hold, maxHold)
	case o.human:
		return 0.09 + 0.07*r.Float64()
	}
	return straightHold
}

// makePress builds the path from (x1,y1) to (x2,y2). A press that does not move (a hold) is
// one point, or a tremor around it.
func makePress(x1, y1, x2, y2 float64, o pathOpts, b bounds, r *rand.Rand) press {
	hold := holdFor(o, r)
	pts := []platform.PathPoint{{X: x1, Y: y1}}
	tremor := newTremor(o.jitter, r)
	// While holding, a trembling hand moves by a fraction of a point.
	if o.jitter && hold > 2*tremorSample {
		for at := tremorSample; at < hold-tremorSample/2; at += tremorSample * (0.7 + 0.6*r.Float64()) {
			dx, dy := tremor.hold(at)
			pts = append(pts, platform.PathPoint{X: x1 + dx, Y: y1 + dy, At: at})
		}
	}
	moving := math.Hypot(x2-x1, y2-y1) >= 0.5
	switch {
	case !moving:
		return finish(pts, hold, b)
	case !o.human:
		for i := 0; i < straightSteps; i++ {
			s := float64(i+1) / straightSteps
			x, y := x1+(x2-x1)*s, y1+(y2-y1)*s
			if i < straightSteps-1 {
				dx, dy := tremor.move(float64(i)*straightStep, s)
				x, y = x+dx, y+dy
			}
			pts = append(pts, platform.PathPoint{X: x, Y: y, At: hold + float64(i)*straightStep})
		}
		end := hold + float64(straightSteps-1)*straightStep
		up := hold + straightSteps*straightStep
		if o.dropPause > 0 {
			pts = append(pts, platform.PathPoint{X: x2, Y: y2, At: end + o.dropPause/2})
			up = end + o.dropPause
		}
		return finish(pts, up, b)
	}
	end := humanPath(&pts, x1, y1, x2, y2, hold, tremor, r)
	up := end + 0.02 + 0.04*r.Float64()
	if o.dropPause > 0 {
		pts = append(pts, platform.PathPoint{X: x2, Y: y2, At: end + o.dropPause/2})
		up = end + o.dropPause
	}
	return finish(pts, up, b)
}

func finish(pts []platform.PathPoint, up float64, b bounds) press {
	for i := range pts {
		pts[i].X, pts[i].Y = b.clamp(pts[i].X, pts[i].Y)
	}
	return press{pts: pts, up: up}
}

// humanPath appends a hand's move: a gentle arc to one side, fast in the middle and slow at
// both ends (minimum jerk), often a little past the target and back. It returns the time of
// the last point.
func humanPath(pts *[]platform.PathPoint, x1, y1, x2, y2, start float64, tremor tremor, r *rand.Rand) float64 {
	dist := math.Hypot(x2-x1, y2-y1)
	ux, uy := (x2-x1)/dist, (y2-y1)/dist
	// Past the target by a few points, along the way, about two times in three.
	ox, oy := x2, y2
	if r.Float64() < 0.65 && dist > 30 {
		over := math.Min(dist*(0.02+0.03*r.Float64()), 6)
		ox, oy = x2+ux*over, y2+uy*over
	}
	// The arc bows to a random side by up to an eighth of the length.
	bow := math.Min(dist*(0.04+0.08*r.Float64()), 60)
	if r.IntN(2) == 0 {
		bow = -bow
	}
	cx, cy := x1+(ox-x1)*0.5-uy*bow, y1+(oy-y1)*0.5+ux*bow
	dur := 0.25 + 0.15*math.Log2(1+dist/12)
	dur *= 0.85 + 0.3*r.Float64()
	t := start
	for at := humanSample; at < dur; at += humanSample {
		s := minJerk(at / dur)
		x := (1-s)*(1-s)*x1 + 2*(1-s)*s*cx + s*s*ox
		y := (1-s)*(1-s)*y1 + 2*(1-s)*s*cy + s*s*oy
		dx, dy := tremor.move(at, at/dur)
		t = start + at
		*pts = append(*pts, platform.PathPoint{X: x + dx, Y: y + dy, At: t})
	}
	t = start + dur
	*pts = append(*pts, platform.PathPoint{X: ox, Y: oy, At: t})
	if ox == x2 && oy == y2 {
		return t
	}
	// Back onto the target, slowly.
	back := 0.1 + 0.08*r.Float64()
	for at := humanSample; at < back; at += humanSample {
		s := minJerk(at / back)
		*pts = append(*pts, platform.PathPoint{X: ox + (x2-ox)*s, Y: oy + (y2-oy)*s, At: t + at})
	}
	t += back
	*pts = append(*pts, platform.PathPoint{X: x2, Y: y2, At: t})
	return t
}

// minJerk is the share of a reach covered at time share u: how a hand speeds up and
// slows down (Flash and Hogan's minimum-jerk profile).
func minJerk(u float64) float64 { return u * u * u * (10 - 15*u + 6*u*u) }

// tremor is a hand's slight shake: two waves on each axis, around 9 Hz and 4 Hz. It is zero
// when jitter is off, and fades out at both ends of a move so that the press and the
// release land where they should.
type tremor struct {
	on      bool
	fx, fy  [2]float64 // Hz
	px, py  [2]float64 // phases
	amp     [2]float64 // points while moving
	holdAmp float64    // points while holding: far below the few points that start a drag
}

func newTremor(on bool, r *rand.Rand) tremor {
	t := tremor{on: on}
	if !on {
		return t
	}
	for i, base := range []float64{9, 4} {
		t.fx[i] = base * (0.85 + 0.3*r.Float64())
		t.fy[i] = base * (0.85 + 0.3*r.Float64())
		t.px[i] = 2 * math.Pi * r.Float64()
		t.py[i] = 2 * math.Pi * r.Float64()
	}
	t.amp = [2]float64{0.5, 0.8}
	t.holdAmp = 0.35
	return t
}

func (t tremor) wave(at float64, amp [2]float64) (float64, float64) {
	var x, y float64
	for i := range 2 {
		x += amp[i] * math.Sin(2*math.Pi*t.fx[i]*at+t.px[i])
		y += amp[i] * math.Sin(2*math.Pi*t.fy[i]*at+t.py[i])
	}
	return x, y
}

// move is the shake at time at of a move that is share s done.
func (t tremor) move(at, s float64) (float64, float64) {
	if !t.on {
		return 0, 0
	}
	fade := math.Sin(math.Pi * math.Min(math.Max(s, 0), 1))
	x, y := t.wave(at, t.amp)
	return x * fade, y * fade
}

// hold is the shake at time at while the hand holds still: under a point either way.
func (t tremor) hold(at float64) (float64, float64) {
	if !t.on {
		return 0, 0
	}
	x, y := t.wave(at, [2]float64{t.holdAmp, t.holdAmp})
	return x * 0.5, y * 0.5
}

func newRand() *rand.Rand { return rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())) }
