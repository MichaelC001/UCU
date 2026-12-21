// One session's agent cursor: a small click-through window that travels with the cursor
// and is stacked right above the target window, fading in and out, with the click ripple.
// Its movement is cursor_motion.m; its drawing is cursor_art.m.
//
// The window is small on purpose. A transparent window the size of a display, ordered
// between other apps' windows, stops being composited over the window below it once it
// has been ordered elsewhere and back: the cursor was there in the window and missing on
// screen. A window that is the cursor, moving with it, is always shown.
#import "overlay_internal.h"

// Where the window is placed: on every Space, on none, or on the one Space with this id.
static const uint64_t kEverywhere = 0, kNowhere = UINT64_MAX;

static const CGFloat kSide = 132;              // room for the fog at its largest, trailing the tip
static const CGPoint kTip = {61.9, 61.9};      // where the tip sits: the fog's center is the window's

@implementation UCUCursor {
    NSColor *_tint;
    UCUPanel *_panel;
    CALayer *_art;
    CGFloat _artScale;
    CAShapeLayer *_ring;  // the click ripple, kept where the click was while the window moves on
    CGPoint _ringAt;
    uint32_t _wid;        // the window the cursor is stacked above; 0 for above everything
    uint64_t _place;      // the Space the cursor is on, or kEverywhere, kNowhere
    BOOL _shown;
    UCUMotion _m;
    double _alpha, _alphaTarget;
    BOOL _arrived, _ripple, _pendingClick;
    dispatch_semaphore_t _arrival;
    CFTimeInterval _lastActivity;
    NSData *_press;            // the press being followed: x, y, t for each point
    double _pressUp;
    CFTimeInterval _pressStart, _ordered, _orderUntil;
}

- (instancetype)initWithTint:(NSColor *)tint {
    if ((self = [super init])) {
        _tint = tint;
        ucu_motion_init(&_m);
    }
    return self;
}

- (CGPoint)tip { return _m.pos; }

- (void)signalArrival {
    if (_arrived) return;
    _arrived = YES;
    if (_arrival) dispatch_semaphore_signal(_arrival);
    _arrival = nil;
}

- (void)moveWindowTo:(CGPoint)tip {
    ucu_panel_move(_panel, CGPointMake(tip.x - kTip.x, tip.y - kTip.y));
}

// Where the target window is: the cursor goes where the window is, also to a Space that
// is not showing (another desktop, a full-screen app): the user sees it only on switching
// there, and it leaves with that Space when they switch away. A window on every Space,
// and the menu bar and Dock (wid 0), take the cursor everywhere.
- (uint64_t)placeOf:(uint32_t)wid {
    if (!wid) return kEverywhere;
    NSArray<NSNumber *> *spaces = ucu_window_spaces(wid);
    if (!spaces) return kEverywhere;        // no Space calls on this macOS: as before
    if (!spaces.count) return kNowhere;     // minimized, hidden or closed
    return spaces.count == 1 ? spaces[0].unsignedLongLongValue : kEverywhere;
}

// Orders the window right above the target window (or above every window), on `place`.
- (void)showIn:(uint64_t)place {
    _place = place;
    if (place == kNowhere) {
        [self hide];
        return;
    }
    NSWindow *w = _panel.window;
    w.collectionBehavior = kUCUPanelBehavior | (place == kEverywhere ? NSWindowCollectionBehaviorCanJoinAllSpaces : 0);
    w.level = _wid ? ucu_window_level(_wid) : NSStatusWindowLevel; // ordered among the target's peers
    if (!_wid) {
        [w orderFrontRegardless];
    } else {
        // Ordering in puts a window on the Space showing; it is moved to the target's after.
        [w orderWindow:NSWindowAbove relativeTo:(NSInteger)_wid];
        if (place != kEverywhere && ucu_window_join_space(w, place)) [w orderWindow:NSWindowAbove relativeTo:(NSInteger)_wid];
    }
    _shown = YES;
}

- (void)hide {
    if (!_shown) return;
    [_panel.window orderOut:nil];
    _shown = NO;
}

- (void)flyTo:(CGPoint)target window:(uint32_t)wid arrival:(dispatch_semaphore_t)arrival now:(CFTimeInterval)now {
    if (_arrival && !_arrived) dispatch_semaphore_signal(_arrival); // superseded waiter
    _arrival = arrival;
    _arrived = NO;
    _pendingClick = NO;
    _lastActivity = now;
    _wid = wid;
    _alphaTarget = 1;
    _ending = NO; // the session goes on after all
    uint64_t place = [self placeOf:wid];
    // Between two Spaces, or out of hiding, the cursor appears at the target instead of flying
    // across. The art is cleared at once: shown before the next frame, it would flash as it was.
    if (place != _place && (_place == kNowhere || (place != kEverywhere && _place != kEverywhere))) {
        _alpha = 0;
        [CATransaction begin];
        [CATransaction setDisableActions:YES];
        _art.opacity = 0;
        [CATransaction commit];
    }
    ucu_motion_fly(&_m, target, _alpha < 0.05);
    if (!_panel) _panel = ucu_make_panel(kSide);
    [self moveWindowTo:_m.pos]; // in place before it is shown
    [self showIn:place];
    if (_m.landed) [self signalArrival]; // already there
}

- (void)clickAt:(CFTimeInterval)now {
    _lastActivity = now;
    if (_m.flying && !_m.landed) {
        // Non-blocking actions can complete while the cursor is still gliding; play the
        // press and ripple as the tip lands on the target.
        _pendingClick = YES;
        return;
    }
    ucu_motion_click(&_m);
    _ripple = YES;
}

- (void)pressAlong:(NSData *)path up:(double)up now:(CFTimeInterval)now {
    if (_arrival && !_arrived) [self signalArrival];
    _press = path;
    _pressUp = up;
    _pressStart = now;
    _lastActivity = now;
    _alphaTarget = 1;
    ucu_motion_hold(&_m);
    _ripple = YES;
}

// Where the press being followed is `t` seconds in: between the points either side of it.
- (CGPoint)pressPointAt:(double)t {
    const double *p = _press.bytes;
    NSUInteger n = _press.length / (3 * sizeof(double));
    NSUInteger i = 0;
    while (i + 1 < n && p[3 * (i + 1) + 2] <= t) i++;
    if (i + 1 >= n) return CGPointMake(p[3 * i], p[3 * i + 1]);
    double t0 = p[3 * i + 2], t1 = p[3 * (i + 1) + 2], u = t1 > t0 ? ucu_clamp((t - t0) / (t1 - t0), 0, 1) : 1;
    return CGPointMake(p[3 * i] + (p[3 * (i + 1)] - p[3 * i]) * u, p[3 * i + 1] + (p[3 * (i + 1) + 1] - p[3 * i + 1]) * u);
}

- (void)failAt:(CFTimeInterval)now {
    ucu_motion_fail(&_m);
    _lastActivity = now;
}

- (void)end {
    _ending = YES;
    _alphaTarget = 0;
    [self signalArrival];
}

- (void)close {
    [_panel.window close];
    _panel = nil;
    _shown = NO;
}

- (BOOL)step:(CFTimeInterval)dt now:(CFTimeInterval)now {
    dt = ucu_clamp(dt, 1.0 / 480, 1.0 / 30);
    if (_press) {
        double t = now - _pressStart;
        ucu_motion_follow(&_m, [self pressPointAt:t]);
        _lastActivity = now;
        if (t >= _pressUp) {
            ucu_motion_let_go(&_m, now);
            _press = nil;
            _orderUntil = now + 0.5;
        }
    }
    // A press makes the target window key, and its app orders it in front of the cursor,
    // also as the button is let go: the cursor is put back above it.
    if (_wid && _shown && (_press || now < _orderUntil) && now - _ordered > 0.1) {
        [self showIn:_place];
        _ordered = now;
    }
    ucu_motion_step(&_m, dt, now);
    if (_m.landed) {
        [self signalArrival]; // act as the cursor lands, not after it settles
        if (_pendingClick) {
            _pendingClick = NO;
            ucu_motion_click(&_m);
            _ripple = YES;
        }
    }
    if (_m.flying) _lastActivity = now;
    if (!_m.flying && now - _lastActivity > 9) _alphaTarget = 0;
    double rate = dt / (_alphaTarget > _alpha ? 0.18 : 0.5);
    _alpha = _alphaTarget > _alpha ? MIN(_alphaTarget, _alpha + rate) : MAX(_alphaTarget, _alpha - rate);
    return _m.flying || _m.held || _alpha > 0.001 || _alphaTarget > 0;
}

// Another session's cursor is told apart by the color in its fog.
- (NSColor *)tint { return _tint; }

- (void)startRippleAt:(CGPoint)tip {
    [_ring removeFromSuperlayer];
    CAShapeLayer *ring = ucu_cursor_ripple(self.tint, _panel.scale);
    ring.opacity = 0;
    [_panel.root insertSublayer:ring atIndex:0];
    CABasicAnimation *scale = [CABasicAnimation animationWithKeyPath:@"transform.scale"];
    scale.fromValue = @0.25;
    scale.toValue = @1.15;
    CABasicAnimation *fade = [CABasicAnimation animationWithKeyPath:@"opacity"];
    fade.fromValue = @0.75;
    fade.toValue = @0;
    CAAnimationGroup *g = [CAAnimationGroup animation];
    g.animations = @[scale, fade];
    g.duration = 0.45;
    g.timingFunction = [CAMediaTimingFunction functionWithName:kCAMediaTimingFunctionEaseOut];
    [ring addAnimation:g forKey:@"ripple"];
    _ring = ring;
    _ringAt = tip;
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 500 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
        [ring removeFromSuperlayer];
        if (self->_ring == ring) self->_ring = nil;
    });
}

- (void)renderAt:(CFTimeInterval)now {
    if (!_panel) return;
    if (_alpha <= 0.001 && !_m.flying) {
        _art.hidden = YES;
        _ripple = NO; // a click the hidden cursor never showed is not played when it comes back
        return;
    }
    UCUPose pose = ucu_motion_pose(&_m, now);
    [self moveWindowTo:pose.tip];
    if (!_art || _artScale != _panel.scale) { // first frame, or the cursor crossed to another display
        [_art removeFromSuperlayer];
        _artScale = _panel.scale;
        _art = ucu_cursor_art(self.tint, _artScale, _panel.window != nil);
        _art.position = kTip;
        [_panel.root addSublayer:_art];
    }
    _art.hidden = NO;
    _art.opacity = _alpha;
    ucu_cursor_art_pose(_art, pose);
    if (_ripple) [self startRippleAt:pose.tip];
    _ripple = NO;
    _ring.position = CGPointMake(_ringAt.x - _panel.frame.origin.x, _ringAt.y - _panel.frame.origin.y);
}
@end
