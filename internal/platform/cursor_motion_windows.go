package platform

import "math"

// The agent cursor's movement, with no drawing: cursor_motion.m in Go, the same constants
// and springs, so the cursor moves on Windows as it does on macOS. Lengths there are in
// points; here the tip is in physical pixels and every length is scaled by the display's
// scale at the flight's target (unit).

const (
	restHeading = -3 * math.Pi / 4 // the arrow points up-left
	lean        = 60 * math.Pi / 180
	lookPeriod  = 1.4
	lookUpright = 0.79
	stepRate    = 240.0

	appearLeft, appearBelow          = 110.0, 80.0
	hopMin                           = 2.0
	arcRise, arcRiseMin, arcRiseMax  = 0.16, 10.0, 120.0
	flightPeriodMin, flightPeriodMax = 0.18, 0.60
	flightPointsPerSecond            = 1800.0
	flightDamping                    = 0.78
	landedAt                         = 0.94
	turnFrom, turnSpan               = 30.0, 220.0
	leanSpeed                        = 40.0
	uprightFrom, uprightBy           = 0.55, 0.95
	settledProgress, settledSpeed    = 0.002, 0.03
	overshootSpan                    = 400.0

	turnPeriod, turnDamping   = 0.26, 0.85
	pressPeriod, pressDamping = 0.16, 0.62
	shakePeriod, shakeDamping = 0.11, 0.18
	clickPress                = 0.86
	holdPress                 = 0.78
	holdPulse                 = 1.0
	shakeKick                 = 260.0

	fogLag, fogLagMax                       = 0.0045, 9.0
	fogFollow                               = 0.08
	pulseDecay                              = 0.14
	idleFade                                = 0.25
	fogSwell, fogSwellMax, fogPulseSwell    = 0.00004, 0.06, 0.04
	fogDeepen, fogDeepenMax, fogPulseDeepen = 0.00003, 0.06, 0.08
	fogRest                                 = 0.8 // fog alpha at rest; motion and a click deepen it
)

type vec struct{ x, y float64 }

type motion struct {
	unit                          float64 // pixels per point
	pos, p0, p1, p2, p3           vec
	length, prog, progV, response float64
	vx, vy, chord, turn           float64
	angle, angleV, press, pressV  float64
	shake, shakeV                 float64
	fogX, fogY, fogSpeed, pulse   float64
	idle, idleAt                  float64
	flying, landed, held          bool
	goal                          vec
}

// pose is how the art is drawn for one frame.
type pose struct {
	tip                vec     // physical pixels
	angle, press       float64 // body rotation from pointing up-left; body scale
	fog                vec     // the fog's offset from the body's center, in points
	fogScale, fogAlpha float64
}

func look(phase float64) float64 {
	a := 2 * math.Pi * phase
	return (9.93*math.Cos(a) + 4.25*math.Cos(2*a) - 2.72*math.Cos(3*a) + 1.41*math.Cos(4*a)) * math.Pi / 180
}

func spring(x, v *float64, target, response, damping, dt float64) {
	w := 2 * math.Pi / response
	a := -w*w*(*x-target) - 2*damping*w*(*v)
	*v += a * dt
	*x += *v * dt
}

func wrapAngle(a float64) float64 { return math.Atan2(math.Sin(a), math.Cos(a)) }

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func smooth(lo, hi, x float64) float64 {
	t := clamp((x-lo)/(hi-lo), 0, 1)
	return t * t * (3 - 2*t)
}

func newMotion() motion { return motion{press: 1, unit: 1} }

// fly starts an arc to target; a cursor that is appearing glides in from just beside it.
func (m *motion) fly(target vec, unit float64, appearing bool) {
	m.unit = unit
	if appearing {
		m.pos = vec{target.x - appearLeft*unit, target.y + appearBelow*unit}
		m.vx, m.vy, m.angle, m.angleV, m.fogX, m.fogY, m.fogSpeed = 0, 0, 0, 0, 0, 0, 0
		m.press, m.pressV, m.shake, m.shakeV = 1, 0, 0, 0
	}
	dx, dy := target.x-m.pos.x, target.y-m.pos.y
	m.length = math.Hypot(dx, dy) / unit
	m.landed = false
	if m.length < hopMin {
		m.pos, m.flying, m.landed = target, false, true
		return
	}
	ux, uy := dx/(m.length*unit), dy/(m.length*unit)
	nx, ny := -uy, ux
	if (math.Abs(ny) > 0.2 && ny > 0) || (math.Abs(ny) <= 0.2 && nx < 0) {
		nx, ny = -nx, -ny // bulge upward, or right when vertical
	}
	h := clamp(m.length*arcRise, arcRiseMin, arcRiseMax) * unit
	l := m.length * unit
	m.p0, m.p3 = m.pos, target
	m.p1 = vec{m.pos.x + ux*l*0.30 + nx*h, m.pos.y + uy*l*0.30 + ny*h}
	m.p2 = vec{m.pos.x + ux*l*0.72 + nx*h*0.55, m.pos.y + uy*l*0.72 + ny*h*0.55}
	m.prog, m.progV = 0, 0
	m.response = clamp(flightPeriodMin+m.length/flightPointsPerSecond, flightPeriodMin, flightPeriodMax)
	m.chord = math.Atan2(dy, dx)
	m.turn = clamp((m.length-turnFrom)/turnSpan, 0, 1)
	m.flying = true
}

func (m *motion) pathPoint(t float64) vec {
	if t <= 1 {
		u := 1 - t
		a, b, c, d := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
		return vec{a*m.p0.x + b*m.p1.x + c*m.p2.x + d*m.p3.x, a*m.p0.y + b*m.p1.y + c*m.p2.y + d*m.p3.y}
	}
	tx, ty := m.p3.x-m.p2.x, m.p3.y-m.p2.y
	tl := math.Hypot(tx, ty)
	if tl < 1e-6 {
		return m.p3
	}
	over := (t - 1) * math.Min(m.length, overshootSpan) * 0.5 * m.unit
	return vec{m.p3.x + tx/tl*over, m.p3.y + ty/tl*over}
}

func (m *motion) click() { m.press, m.pressV, m.pulse = clickPress, 0, 1 }

func (m *motion) fail() { m.shakeV = shakeKick }

func (m *motion) hold() {
	m.flying, m.landed, m.held = false, true, true
	m.goal, m.pulse = m.pos, 1
}

func (m *motion) follow(p vec) { m.goal = p }

func (m *motion) letGo(now float64) { m.held, m.idleAt = false, now }

// step advances by dt seconds.
func (m *motion) step(dt, now float64) {
	before := m.pos
	n := max(1, int(math.Ceil(dt*stepRate)))
	if m.flying {
		for range n {
			spring(&m.prog, &m.progV, 1, m.response, flightDamping, dt/float64(n))
		}
		m.pos = m.pathPoint(m.prog)
		if m.prog >= landedAt {
			m.landed = true
		}
		if math.Abs(m.prog-1) < settledProgress && math.Abs(m.progV) < settledSpeed {
			m.flying, m.landed, m.pos, m.idleAt = false, true, m.p3, now
		}
	}
	if m.held {
		m.pos = m.goal
	}
	m.vx = m.vx*0.6 + (m.pos.x-before.x)/m.unit/dt*0.4 // points per second, smoothed over frames
	m.vy = m.vy*0.6 + (m.pos.y-before.y)/m.unit/dt*0.4
	speed := math.Hypot(m.vx, m.vy)

	turn := 0.0
	if m.flying && speed > leanSpeed {
		turn = wrapAngle(m.chord-restHeading) + wrapAngle(math.Atan2(m.vy, m.vx)-m.chord)
		turn = clamp(turn, -lean, lean) * m.turn * (1 - smooth(uprightFrom, uprightBy, m.prog))
	}
	target := 1.0
	if m.held {
		target = holdPress
	}
	for range n {
		spring(&m.angle, &m.angleV, turn, turnPeriod, turnDamping, dt/float64(n))
		spring(&m.press, &m.pressV, target, pressPeriod, pressDamping, dt/float64(n))
		spring(&m.shake, &m.shakeV, 0, shakePeriod, shakeDamping, dt/float64(n))
	}
	lag, k := math.Min(speed*fogLag, fogLagMax), clamp(dt/fogFollow, 0, 1)
	gx, gy := 0.0, 0.0
	if speed > 1 {
		gx, gy = -m.vx/speed*lag, -m.vy/speed*lag
	}
	m.fogX += (gx - m.fogX) * k
	m.fogY += (gy - m.fogY) * k
	m.fogSpeed += (speed - m.fogSpeed) * k
	m.pulse *= math.Exp(-dt / pulseDecay)
	if m.held {
		m.pulse = math.Max(m.pulse, holdPulse)
	}
	still := 1.0
	if m.flying || m.held {
		still = 0
	}
	m.idle += (still - m.idle) * clamp(dt/idleFade, 0, 1)
}

func (m *motion) pose(now float64) pose {
	return pose{
		tip:      vec{m.pos.x + m.shake*m.unit, m.pos.y},
		angle:    m.angle + look(lookUpright+(now-m.idleAt)/lookPeriod)*m.idle,
		press:    m.press,
		fog:      vec{m.fogX, m.fogY},
		fogScale: 1 + math.Min(m.fogSpeed*fogSwell, fogSwellMax) + fogPulseSwell*m.pulse,
		fogAlpha: math.Min(1, fogRest+math.Min(m.fogSpeed*fogDeepen, fogDeepenMax)+fogPulseDeepen*m.pulse),
	}
}

// settled reports whether nothing moves any more but the look about at rest.
func (m *motion) settled() bool {
	return !m.flying && !m.held && math.Abs(m.pressV) < 1e-3 && math.Abs(m.press-1) < 1e-3 &&
		math.Abs(m.shake) < 0.05 && math.Abs(m.shakeV) < 0.5 && m.pulse < 0.01
}
