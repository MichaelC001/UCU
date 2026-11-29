// Renders the agent cursor offscreen (no windows, no input) to review its look and its
// movement, on dark, light and wallpaper-like backgrounds:
//   1. at rest, mid-flight, clicking, and another session's cursor;
//   2. flights as a trail of frames 25 ms apart, from the same code that moves it;
//   3. one look about at rest, and the frames of a click;
//   4. the cursor class itself in a stand-in for its window: appearing, landing, clicking, at rest.
// It fails when a click or a shake does not settle at 30, 60 or 120 Hz.
// On screen the fog also dims bright content under it, which needs a window; here it is
// the blue alone.
// Usage: cursor_preview <out.png>
#import "overlay_internal.h"

static const double kStep = 1.0 / 120;

// The cursor class draws in the window it is given and moves it; here that is a layer
// with no window, whose place is only remembered.
@implementation UCUPanel
@end
static UCUPanel *gPanel;
UCUPanel *ucu_make_panel(CGFloat side) {
    gPanel = [UCUPanel new];
    gPanel.root = [CALayer layer];
    gPanel.root.frame = CGRectMake(0, 0, side, side);
    gPanel.root.geometryFlipped = YES;
    gPanel.frame = gPanel.root.frame;
    gPanel.scale = 2;
    return gPanel;
}
void ucu_panel_move(UCUPanel *panel, CGPoint origin) {
    panel.frame = CGRectMake(origin.x, origin.y, panel.frame.size.width, panel.frame.size.height);
}
// No windows here, so no Spaces to follow.
NSArray<NSNumber *> *ucu_window_spaces(uint32_t wid) { return nil; }
NSInteger ucu_window_level(uint32_t wid) { return NSNormalWindowLevel; }
BOOL ucu_window_join_space(NSWindow *w, uint64_t space) { return NO; }

static CALayer *background(NSArray *colors, CGRect frame) {
    CAGradientLayer *g = [CAGradientLayer layer];
    g.frame = frame;
    g.colors = colors;
    g.startPoint = CGPointMake(0, 0);
    g.endPoint = CGPointMake(1, 1);
    return g;
}

static void draw(CALayer *root, CGPoint origin, UCUPose pose, NSColor *tint, CGFloat scale, float alpha) {
    CALayer *art = ucu_cursor_art(tint, scale, NO);
    art.position = CGPointMake(origin.x + pose.tip.x, origin.y + pose.tip.y);
    art.opacity = alpha;
    ucu_cursor_art_pose(art, pose);
    [root addSublayer:art];
}

static void ring(CALayer *root, CGPoint at, double age, CGFloat scale) {
    double t = age / 0.45; // the ripple's course in cursor.m
    if (t >= 1) return;
    CAShapeLayer *r = ucu_cursor_ripple(nil, scale);
    r.position = at;
    double eased = 1 - (1 - t) * (1 - t);
    r.transform = CATransform3DMakeScale(0.25 + 0.9 * eased, 0.25 + 0.9 * eased, 1);
    r.opacity = (float)(0.75 * (1 - eased));
    [root addSublayer:r];
}

// Flies from a to b and leaves a frame every 25 ms, then the cursor where it comes to rest.
static void trail(CALayer *root, CGPoint origin, CGPoint a, CGPoint b, CGFloat scale) {
    UCUMotion m;
    ucu_motion_init(&m);
    m.pos = a;
    ucu_motion_fly(&m, b, NO);
    double now = 0;
    for (int i = 0; m.flying && now < 2; i++) {
        if (i % 3 == 0 && !m.landed) draw(root, origin, ucu_motion_pose(&m, now), nil, scale, 0.55);
        ucu_motion_step(&m, kStep, now);
        now += kStep;
    }
    for (int i = 0; i < 60; i++, now += kStep) ucu_motion_step(&m, kStep, now); // let the body settle
    UCUPose rest = ucu_motion_pose(&m, m.idleAt);
    draw(root, origin, rest, nil, scale, 1);
}

// A click and a shake must settle at any frame rate the overlay runs at: 30 Hz is a slow
// display, or the timer that steps the cursor while the display sleeps.
static BOOL settles(void) {
    BOOL ok = YES;
    for (int hz = 30; hz <= 120; hz *= 2) {
        UCUMotion m;
        ucu_motion_init(&m);
        ucu_motion_click(&m);
        ucu_motion_fail(&m);
        double worst = 0;
        for (int i = 0; i < hz * 2; i++) {
            ucu_motion_step(&m, 1.0 / hz, i / (double)hz);
            worst = MAX(worst, fabs(m.shake));
        }
        if (!(fabs(m.press - 1) < 0.005 && fabs(m.shake) < 0.05 && worst < 10)) {
            fprintf(stderr, "at %d Hz the springs do not settle: press %.3f, shake %.3f (at most %.1f)\n", hz, m.press, m.shake, worst);
            ok = NO;
        }
    }
    return ok;
}

// The pose partway through a long flight down and to the right.
static UCUPose flying(void) {
    UCUMotion m;
    ucu_motion_init(&m);
    ucu_motion_fly(&m, CGPointMake(420, 160), NO);
    for (double now = 0; m.prog < 0.4; now += kStep) ucu_motion_step(&m, kStep, now);
    UCUPose p = ucu_motion_pose(&m, 0);
    p.tip = CGPointZero;
    return p;
}

int main(int argc, char **argv) {
    if (argc < 2) {
        fprintf(stderr, "usage: cursor-preview <out.png>\n");
        return 2;
    }
    @autoreleasepool {
        [NSApplication sharedApplication];
        const CGFloat scale = 2, w = 720, lookH = 110, trailH = 250, stillH = 110, liveH = 110, liveW = 180;
        const CGFloat liveTop = lookH * 3 + trailH * 2 + stillH * 2, h = liveTop + liveH * 2;
        NSColor *other = [NSColor colorWithHue:0.08 saturation:0.75 brightness:0.92 alpha:1];
        CALayer *root = [CALayer layer];
        root.frame = CGRectMake(0, 0, w, h);
        root.geometryFlipped = YES;
        NSArray *dark = @[(id)[NSColor colorWithSRGBRed:0.11 green:0.11 blue:0.12 alpha:1].CGColor, (id)[NSColor colorWithSRGBRed:0.16 green:0.16 blue:0.17 alpha:1].CGColor];
        NSArray *light = @[(id)[NSColor colorWithSRGBRed:0.96 green:0.96 blue:0.97 alpha:1].CGColor, (id)[NSColor colorWithSRGBRed:0.90 green:0.91 blue:0.93 alpha:1].CGColor];
        NSArray *paper = @[(id)[NSColor colorWithSRGBRed:0.36 green:0.55 blue:0.80 alpha:1].CGColor, (id)[NSColor colorWithSRGBRed:0.84 green:0.90 blue:0.95 alpha:1].CGColor];
        const UCUPose rest = {.press = 1, .fogScale = 1, .fogAlpha = kUCUFogRest};

        NSArray *looks = @[dark, light, paper];
        for (int r = 0; r < 3; r++) {
            CGFloat top = r * lookH, y = top + 45;
            [root addSublayer:background(looks[r], CGRectMake(0, top, w, lookH))];
            draw(root, CGPointMake(70, y), rest, nil, scale, 1);
            draw(root, CGPointMake(290, y), flying(), nil, scale, 1);
            UCUPose click = rest;
            click.press = 0.88;
            click.fogScale = 1.08;
            click.fogAlpha = 0.95;
            ring(root, CGPointMake(470, y), 0.09, scale);
            draw(root, CGPointMake(470, y), click, nil, scale, 1);
            draw(root, CGPointMake(630, y), rest, other, scale, 1);
        }

        NSArray *grounds = @[dark, light];
        for (int r = 0; r < 2; r++) {
            CGFloat top = lookH * 3 + r * trailH;
            [root addSublayer:background(grounds[r], CGRectMake(0, top, w, trailH))];
            CGPoint o = CGPointMake(0, top);
            trail(root, o, CGPointMake(50, 50), CGPointMake(140, 50), scale);    // a hop to the next button
            trail(root, o, CGPointMake(220, 40), CGPointMake(560, 200), scale);  // far, against the arrow
            trail(root, o, CGPointMake(690, 210), CGPointMake(600, 50), scale);  // up and to the left
            trail(root, o, CGPointMake(50, 210), CGPointMake(190, 120), scale);  // up and to the right
        }

        for (int r = 0; r < 2; r++) {
            CGFloat top = lookH * 3 + trailH * 2 + r * stillH, y = top + 45;
            [root addSublayer:background(grounds[r], CGRectMake(0, top, w, stillH))];
            UCUMotion m;
            ucu_motion_init(&m);
            for (int i = 0; i < 240; i++) ucu_motion_step(&m, kStep, 0); // settled, looking about
            for (int i = 0; i < 8; i++) {
                UCUPose p = ucu_motion_pose(&m, 1.4 * i / 8);
                p.tip = CGPointZero;
                draw(root, CGPointMake(30 + i * 44, y), p, nil, scale, 1);
            }
            static const double ages[] = {0, 0.03, 0.08, 0.16, 0.30};
            for (int i = 0; i < 5; i++) {
                ucu_motion_init(&m);
                for (int k = 0; k < 240; k++) ucu_motion_step(&m, kStep, 0);
                ucu_motion_click(&m);
                for (double t = 0; t < ages[i]; t += kStep) ucu_motion_step(&m, kStep, 0);
                UCUPose p = ucu_motion_pose(&m, 0);
                p.tip = CGPointZero;
                CGPoint at = CGPointMake(400 + i * 65, y);
                ring(root, at, ages[i], scale);
                draw(root, at, p, nil, scale, 1);
            }
        }

        for (int r = 0; r < 2; r++) [root addSublayer:background(grounds[r], CGRectMake(0, liveTop + r * liveH, w, liveH))];

        size_t pw = w * scale, ph = h * scale;
        CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
        CGContextRef ctx = CGBitmapContextCreate(NULL, pw, ph, 8, 0, cs, (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
        CGContextTranslateCTM(ctx, 0, ph);
        CGContextScaleCTM(ctx, scale, -scale);
        [root renderInContext:ctx];

        // One cursor through an action, drawn at four moments: gliding in, landed, pressed,
        // and at rest.
        static const double moments[] = {0.08, 0.45, 0.52, 4.0};
        for (int r = 0; r < 2; r++) {
            UCUCursor *cursor = [[UCUCursor alloc] initWithTint:nil];
            [cursor flyTo:CGPointMake(100, 40) window:0 arrival:nil now:0];
            double now = 0;
            BOOL clicked = NO;
            for (int i = 0; i < 4; i++) {
                for (; now < moments[i]; now += kStep) {
                    if (!clicked && now >= 0.5) {
                        [cursor clickAt:now];
                        clicked = YES;
                    }
                    [cursor step:kStep now:now];
                }
                [cursor renderAt:now];
                CGContextSaveGState(ctx);
                CGContextTranslateCTM(ctx, i * liveW, liveTop + r * liveH);
                CGContextClipToRect(ctx, CGRectMake(0, 0, liveW, liveH));
                CGContextTranslateCTM(ctx, gPanel.frame.origin.x, gPanel.frame.origin.y);
                [gPanel.root renderInContext:ctx];
                CGContextRestoreGState(ctx);
            }
        }
        CGImageRef img = CGBitmapContextCreateImage(ctx);
        NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:img];
        [[rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:@(argv[1]) atomically:YES];
        CGImageRelease(img);
        CGContextRelease(ctx);
        CGColorSpaceRelease(cs);
    }
    return settles() ? 0 : 1;
}
