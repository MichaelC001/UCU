// Agent cursor internals shared by overlay.m (windows, API, frame loop), cursor.m (one
// session's cursor in its window), cursor_motion.m (where it is and how it is posed) and
// cursor_art.m (its drawing). All of it runs on the main thread.
#ifndef UCU_OVERLAY_INTERNAL_H
#define UCU_OVERLAY_INTERNAL_H

#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>

// The click-through window a cursor is drawn in. `frame` is in global Quartz points
// (top-left origin); its root layer is flipped so layer coordinates are top-left too.
@interface UCUPanel : NSObject
@property(nonatomic, strong) NSPanel *window;
@property(nonatomic) CGRect frame;
@property(nonatomic) CGFloat scale;
@property(nonatomic, strong) CALayer *root;
@end

@interface UCUCursor : NSObject
// tint: the session's color, nil for the first session (the plain blue fog).
- (instancetype)initWithTint:(NSColor *)tint;
// Glides to a global point along an arc, stacked right above window `wid` (0: above all
// windows). `arrival` is signalled as the cursor lands.
- (void)flyTo:(CGPoint)target window:(uint32_t)wid arrival:(dispatch_semaphore_t)arrival now:(CFTimeInterval)now;
- (void)clickAt:(CFTimeInterval)now;
- (void)failAt:(CFTimeInterval)now;
// Follows a press from where the cursor is: its points (global) at their times in seconds,
// the button let go at `up`. `path` holds x, y, t for each point.
- (void)pressAlong:(NSData *)path up:(double)up now:(CFTimeInterval)now;
// Fades out for good, as its session has ended; once it is hidden, -close takes its window down.
- (void)end;
@property(nonatomic, readonly) BOOL ending;
- (void)close;
// Advances physics by dt. Returns NO once the cursor is fully hidden and settled.
- (BOOL)step:(CFTimeInterval)dt now:(CFTimeInterval)now;
- (void)renderAt:(CFTimeInterval)now;
- (void)hide;
@property(nonatomic, readonly) CGPoint tip; // global points
@end

static inline double ucu_clamp(double v, double lo, double hi) { return v < lo ? lo : (v > hi ? hi : v); }

// overlay.m: the cursor's window, and the color sessions are told apart by.
// A full-screen app's Space admits the cursor window; Mission Control and ⌘` leave it out.
// Not "transient": a transient window floats to whichever Space is showing, and the
// cursor of a window on another Space came back to the user's.
static const NSWindowCollectionBehavior kUCUPanelBehavior = NSWindowCollectionBehaviorStationary |
    NSWindowCollectionBehaviorFullScreenAuxiliary | NSWindowCollectionBehaviorIgnoresCycle;
UCUPanel *ucu_make_panel(CGFloat side);               // side x side points, not yet on screen
void ucu_panel_move(UCUPanel *panel, CGPoint origin); // its top-left corner, global points
NSColor *ucu_wallpaper_color(void);
// The Spaces a window is on: empty for a window on none (minimized, hidden, closed), nil
// when the system calls for Spaces are unavailable.
NSArray<NSNumber *> *ucu_window_spaces(uint32_t wid);
// The level a window is at (a floating or modal panel's is above the normal level).
NSInteger ucu_window_level(uint32_t wid);
// Puts one of our windows on exactly this Space, also one that is not showing. Returns
// whether it had to be moved.
BOOL ucu_window_join_space(NSWindow *w, uint64_t space);

// cursor_motion.m: the cursor's movement, with no drawing.
typedef struct {
    CGPoint pos, p0, p1, p2, p3;  // tip in global points, and the arc being flown
    double len, prog, progV, response;
    double vx, vy, chord, turn;   // chord: heading of the flight; turn: how far the body follows it
    double angle, angleV, press, pressV, shake, shakeV;
    double fogX, fogY, fogSpeed, pulse, idle, idleAt;
    BOOL flying, landed;
    BOOL held;                    // following a press: the tip is put at `goal`, the body kept pressed
    CGPoint goal;
} UCUMotion;

// How the art is drawn for one frame.
typedef struct {
    CGPoint tip;          // global points
    double angle;         // the body's rotation about its center, from pointing up-left
    double press;         // body scale, below 1 during a click
    CGVector fog;         // the fog's offset from the body's center
    double fogScale, fogAlpha;
} UCUPose;

static const double kUCUFogRest = 0.8; // fogAlpha at rest; motion and a click deepen the fog

void ucu_motion_init(UCUMotion *m);
// Starts an arc to target; a cursor that is appearing glides in from just beside it.
void ucu_motion_fly(UCUMotion *m, CGPoint target, BOOL appearing);
void ucu_motion_click(UCUMotion *m);
void ucu_motion_fail(UCUMotion *m);
// A press the cursor follows: the body stays pressed and the tip goes where it is put, until
// the button is let go.
void ucu_motion_hold(UCUMotion *m);
void ucu_motion_follow(UCUMotion *m, CGPoint p);
void ucu_motion_let_go(UCUMotion *m, double now);
// Advances by dt. `landed` turns YES as the tip reaches the target, before it has settled.
void ucu_motion_step(UCUMotion *m, double dt, double now);
UCUPose ucu_motion_pose(const UCUMotion *m, double now);

// cursor_art.m: drawing shared by the overlay and the offscreen preview.
// tint: another session's color, nil for the first session. onScreen: the art is shown in
// a window, where the fog can remap what is under it; offscreen it is a plain dark blue.
CALayer *ucu_cursor_art(NSColor *tint, CGFloat scale, BOOL onScreen);
void ucu_cursor_art_pose(CALayer *art, UCUPose pose);   // all of the pose but the tip's place
CGPathRef ucu_cursor_arrow_path(void);                   // the arrow's body: tip at (0,0), y down, about 14 pt
CAShapeLayer *ucu_cursor_ripple(NSColor *tint, CGFloat scale);
NSColor *ucu_fog_color(NSColor *tint);                   // the fog's color as it shows, in sRGB

#endif
