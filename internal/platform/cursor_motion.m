// Where one agent cursor is and how it is posed, with no drawing.
//
// The tip follows a cubic Bezier arc whose height grows with distance. Progress along the
// arc is driven by a damped spring whose period also grows with distance, so short hops
// are quick and long moves ease in and out with a slight overshoot. The body leans its
// nose into the flight, further on longer flights, and is upright again as the tip lands.
// The fog trails the motion. At rest the body keeps looking about:
// a slow turn one way, then two quick nods the other, which is what makes it seem alive.
#import "overlay_internal.h"
#import <math.h>

static const double kRestHeading = -3 * M_PI / 4; // radians: the arrow points up-left
static const double kLean = 60 * M_PI / 180;      // radians: the most the nose turns into a flight
static const double kLookPeriod = 1.4;            // seconds for one look about at rest
static const double kLookUpright = 0.79;          // cycles into a look at which it passes upright

static const double kStepRate = 240; // Hz: how often the springs are stepped, whatever the frame rate

// A flight. Its arc rises by a share of its length, within limits; the spring that drives it
// takes longer the further it goes, one second more per kFlightPointsPerSecond.
static const double kAppearLeft = 110, kAppearBelow = 80; // points: where an appearing cursor glides in from
static const double kHopMin = 2;                          // points: a shorter move lands at once
static const double kArcRise = 0.16, kArcRiseMin = 10, kArcRiseMax = 120; // share of the length; points
static const double kFlightPeriodMin = 0.18, kFlightPeriodMax = 0.60;   // seconds
static const double kFlightPointsPerSecond = 1800;
static const double kFlightDamping = 0.78;
static const double kLandedAt = 0.94;           // progress at which the tip has reached the target
static const double kTurnFrom = 30, kTurnSpan = 220; // points: a shorter flight barely turns; this much longer, fully
static const double kLeanSpeed = 40;            // points per second: slower, the nose does not lean
static const double kUprightFrom = 0.55, kUprightBy = 0.95; // progress over which the nose comes upright
static const double kSettledProgress = 0.002, kSettledSpeed = 0.03; // progress, and progress per second
static const double kOvershootSpan = 400;       // points: the most of a flight's length its overshoot scales with

// The body's springs: undamped period in seconds, and damping (below 1 it overshoots).
static const double kTurnPeriod = 0.26, kTurnDamping = 0.85;
static const double kPressPeriod = 0.16, kPressDamping = 0.62;
static const double kShakePeriod = 0.11, kShakeDamping = 0.18;
static const double kClickPress = 0.86; // body scale the moment a click lands
static const double kHoldPress = 0.78;  // body scale while the button is held
static const double kHoldPulse = 1.0;   // how deep the fog stays while the button is held
static const double kShakeKick = 260;   // points per second a failure's shake starts with

// The fog trails the motion by up to kFogLagMax points, kFogLag seconds of travel behind.
static const double kFogLag = 0.0045, kFogLagMax = 9;
static const double kFogFollow = 0.08;  // seconds the fog takes to catch up
static const double kPulseDecay = 0.14; // seconds: how fast a click's pulse fades
static const double kIdleFade = 0.25;   // seconds: how fast the look about comes in at rest
// The fog swells and deepens a little with speed (per point per second, up to a most) and
// with a click's pulse.
static const double kFogSwell = 0.00004, kFogSwellMax = 0.06, kFogPulseSwell = 0.04;
static const double kFogDeepen = 0.00003, kFogDeepenMax = 0.06, kFogPulseDeepen = 0.08;

// The turn of the body at rest, in radians, `phase` cycles into its look about: a sum of
// four cosines, their amplitudes in degrees.
static double ucu_look(double phase) {
    double a = 2 * M_PI * phase;
    return (9.93 * cos(a) + 4.25 * cos(2 * a) - 2.72 * cos(3 * a) + 1.41 * cos(4 * a)) * M_PI / 180;
}

// Damped spring step toward `target`; `response` is the undamped period in seconds.
static void ucu_spring(double *x, double *v, double target, double response, double damping, double dt) {
    double w = 2.0 * M_PI / response;
    double a = -w * w * (*x - target) - 2.0 * damping * w * (*v);
    *v += a * dt;
    *x += *v * dt;
}

static double ucu_wrap(double a) { return atan2(sin(a), cos(a)); }

static double ucu_smooth(double lo, double hi, double x) {
    double t = ucu_clamp((x - lo) / (hi - lo), 0, 1);
    return t * t * (3 - 2 * t);
}

void ucu_motion_init(UCUMotion *m) {
    memset(m, 0, sizeof *m);
    m->press = 1;
}

void ucu_motion_fly(UCUMotion *m, CGPoint target, BOOL appearing) {
    if (appearing) {
        m->pos = CGPointMake(target.x - kAppearLeft, target.y + kAppearBelow);
        m->vx = m->vy = m->angle = m->angleV = m->fogX = m->fogY = m->fogSpeed = 0;
        m->press = 1;
        m->pressV = m->shake = m->shakeV = 0;
    }
    double dx = target.x - m->pos.x, dy = target.y - m->pos.y;
    m->len = hypot(dx, dy);
    m->landed = NO;
    if (m->len < kHopMin) {
        m->pos = target;
        m->flying = NO;
        m->landed = YES;
        return;
    }
    double ux = dx / m->len, uy = dy / m->len;
    double nx = -uy, ny = ux;                                     // perpendicular
    if (fabs(ny) > 0.2 ? ny > 0 : nx < 0) { nx = -nx; ny = -ny; } // bulge upward, or right when vertical
    double h = ucu_clamp(m->len * kArcRise, kArcRiseMin, kArcRiseMax);
    m->p0 = m->pos;
    m->p3 = target;
    m->p1 = CGPointMake(m->pos.x + ux * m->len * 0.30 + nx * h, m->pos.y + uy * m->len * 0.30 + ny * h);
    m->p2 = CGPointMake(m->pos.x + ux * m->len * 0.72 + nx * h * 0.55, m->pos.y + uy * m->len * 0.72 + ny * h * 0.55);
    m->prog = 0;
    m->progV = 0;
    m->response = ucu_clamp(kFlightPeriodMin + m->len / kFlightPointsPerSecond, kFlightPeriodMin, kFlightPeriodMax); // lands in about half of this
    m->chord = atan2(dy, dx);
    m->turn = ucu_clamp((m->len - kTurnFrom) / kTurnSpan, 0, 1); // a hop between neighbors barely turns
    m->flying = YES;
}

static CGPoint ucu_path_point(const UCUMotion *m, double t) {
    if (t <= 1) {
        double u = 1 - t, a = u * u * u, b = 3 * u * u * t, c = 3 * u * t * t, d = t * t * t;
        return CGPointMake(a * m->p0.x + b * m->p1.x + c * m->p2.x + d * m->p3.x,
                           a * m->p0.y + b * m->p1.y + c * m->p2.y + d * m->p3.y);
    }
    double tx = m->p3.x - m->p2.x, ty = m->p3.y - m->p2.y, tl = hypot(tx, ty);
    if (tl < 1e-6) return m->p3;
    double over = (t - 1) * MIN(m->len, kOvershootSpan) * 0.5; // overshoot continues along the arrival tangent
    return CGPointMake(m->p3.x + tx / tl * over, m->p3.y + ty / tl * over);
}

void ucu_motion_click(UCUMotion *m) {
    m->press = kClickPress;
    m->pressV = 0;
    m->pulse = 1;
}

void ucu_motion_fail(UCUMotion *m) { m->shakeV = kShakeKick; }

void ucu_motion_hold(UCUMotion *m) {
    m->flying = NO;
    m->landed = YES;
    m->held = YES;
    m->goal = m->pos;
    m->pulse = 1;
}

void ucu_motion_follow(UCUMotion *m, CGPoint p) { m->goal = p; }

void ucu_motion_let_go(UCUMotion *m, double now) {
    m->held = NO;
    m->idleAt = now;
}

void ucu_motion_step(UCUMotion *m, double dt, double now) {
    CGPoint before = m->pos;
    // One spring step per frame comes apart below about 35 Hz (a 30 Hz display, or the
    // timer while the display sleeps).
    int n = MAX(1, (int)ceil(dt * kStepRate));
    if (m->flying) {
        for (int i = 0; i < n; i++) ucu_spring(&m->prog, &m->progV, 1, m->response, kFlightDamping, dt / n);
        m->pos = ucu_path_point(m, m->prog);
        if (m->prog >= kLandedAt) m->landed = YES;
        if (fabs(m->prog - 1) < kSettledProgress && fabs(m->progV) < kSettledSpeed) {
            m->flying = NO;
            m->landed = YES;
            m->pos = m->p3;
            m->idleAt = now;
        }
    }
    if (m->held) m->pos = m->goal;
    m->vx = m->vx * 0.6 + (m->pos.x - before.x) / dt * 0.4; // smoothed over frames
    m->vy = m->vy * 0.6 + (m->pos.y - before.y) / dt * 0.4;
    double speed = hypot(m->vx, m->vy);

    // The heading is measured from the flight's chord, so it never jumps mid-flight. A
    // flight lasts a fraction of a second: the nose leans toward it rather than spinning
    // all the way round.
    double turn = 0;
    if (m->flying && speed > kLeanSpeed) {
        turn = ucu_wrap(m->chord - kRestHeading) + ucu_wrap(atan2(m->vy, m->vx) - m->chord);
        turn = ucu_clamp(turn, -kLean, kLean) * m->turn * (1 - ucu_smooth(kUprightFrom, kUprightBy, m->prog));
    }
    for (int i = 0; i < n; i++) {
        ucu_spring(&m->angle, &m->angleV, turn, kTurnPeriod, kTurnDamping, dt / n);
        ucu_spring(&m->press, &m->pressV, m->held ? kHoldPress : 1, kPressPeriod, kPressDamping, dt / n);
        ucu_spring(&m->shake, &m->shakeV, 0, kShakePeriod, kShakeDamping, dt / n);
    }

    double lag = MIN(speed * kFogLag, kFogLagMax), k = ucu_clamp(dt / kFogFollow, 0, 1);
    m->fogX += ((speed > 1 ? -m->vx / speed * lag : 0) - m->fogX) * k;
    m->fogY += ((speed > 1 ? -m->vy / speed * lag : 0) - m->fogY) * k;
    m->fogSpeed += (speed - m->fogSpeed) * k;
    m->pulse *= exp(-dt / kPulseDecay);
    if (m->held) m->pulse = MAX(m->pulse, kHoldPulse);
    m->idle += ((m->flying || m->held ? 0 : 1) - m->idle) * ucu_clamp(dt / kIdleFade, 0, 1);
}

UCUPose ucu_motion_pose(const UCUMotion *m, double now) {
    UCUPose p;
    p.tip = CGPointMake(m->pos.x + m->shake, m->pos.y);
    p.angle = m->angle + ucu_look(kLookUpright + (now - m->idleAt) / kLookPeriod) * m->idle;
    p.press = m->press;
    p.fog = CGVectorMake(m->fogX, m->fogY);
    // The fog barely changes: any swelling is read as the shadow growing.
    p.fogScale = 1 + MIN(m->fogSpeed * kFogSwell, kFogSwellMax) + kFogPulseSwell * m->pulse;
    p.fogAlpha = MIN(1, kUCUFogRest + MIN(m->fogSpeed * kFogDeepen, kFogDeepenMax) + kFogPulseDeepen * m->pulse);
    return p;
}
