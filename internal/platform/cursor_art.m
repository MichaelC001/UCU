// Drawing of the agent cursor, shared by the live overlay and the offscreen preview.
//
// A small arrowhead with no tail, in smoked glass with a light rim, resting in a round
// blue fog. Both are translucent, so the cursor takes on what is under it: on a light
// window the fog reads as a soft blue-grey shade, on a dark one as a faint blue glow, and
// colors under it keep their hue. Every layer renders at the display's scale.
#import "overlay_internal.h"

// The arrow points up-left with its tip at (0,0), y down. Its wings open 27.5 degrees to
// each side of the diagonal; the back is notched.
static const CGFloat kWing = 14.8, kHalfAngle = 27.5 * M_PI / 180, kNotch = 10.45;
static const CGFloat kRim = 1.42;              // light rim outside the body
static const CGPoint kPivot = {5.5, 5.5};      // the body's center of area, which it turns about
static const CGFloat kFogRadius = 35;
static const CGPoint kFogCenter = {4.1, 4.1};  // the body sits a touch off the fog's center
static const CGFloat kFogBlue = 0.28;          // how much blue the fog lays down at its center, at rest
static const CGFloat kShadeWhite = 0.27;       // how dark the shade is over white, at its center

static CGPathRef ucu_arrow_path(void) {
    static CGPathRef path;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        const CGFloat along = kWing * cos(kHalfAngle) * M_SQRT1_2, side = kWing * sin(kHalfAngle) * M_SQRT1_2;
        const CGPoint pts[] = {{0, 0}, {along + side, along - side}, {kNotch * M_SQRT1_2, kNotch * M_SQRT1_2}, {along - side, along + side}};
        const CGFloat radius[] = {1.0, 1.25, 3.0, 1.25};
        const int n = sizeof(pts) / sizeof(pts[0]);
        CGMutablePathRef p = CGPathCreateMutable();
        CGPathMoveToPoint(p, NULL, (pts[n - 1].x + pts[0].x) / 2, (pts[n - 1].y + pts[0].y) / 2);
        for (int i = 0; i < n; i++) {
            CGPoint cur = pts[i], next = pts[(i + 1) % n];
            CGPathAddArcToPoint(p, NULL, cur.x, cur.y, next.x, next.y, radius[i]);
        }
        CGPathCloseSubpath(p);
        path = p;
    });
    return path;
}

CGPathRef ucu_cursor_arrow_path(void) { return ucu_arrow_path(); }

// Everything but the arrow: the rim is a stroke of the arrow's outline with its inner
// half masked away, so the glass body is not lightened by it.
static CAShapeLayer *ucu_outside_arrow(void) {
    CGMutablePathRef p = CGPathCreateMutable();
    CGPathAddRect(p, NULL, CGRectMake(-20, -20, 60, 60));
    CGPathAddPath(p, NULL, ucu_arrow_path());
    CAShapeLayer *mask = [CAShapeLayer layer];
    mask.path = p;
    mask.fillRule = kCAFillRuleEvenOdd;
    CGPathRelease(p);
    return mask;
}

// The fog's blue; another session's cursor takes on some of that session's color.
NSColor *ucu_fog_color(NSColor *tint) {
    NSColor *blue = [NSColor colorWithSRGBRed:0.227 green:0.380 blue:0.612 alpha:1];
    if (!tint) return blue;
    NSColor *mixed = [blue blendedColorWithFraction:0.5 ofColor:[tint colorUsingColorSpace:NSColorSpace.sRGBColorSpace]];
    return [mixed colorUsingColorSpace:NSColorSpace.sRGBColorSpace] ?: blue;
}

// A disc of `color` whose density falls off from `full` at its center to nothing at its
// edge, along the measured profile.
static CALayer *ucu_fog_disc(NSColor *color, CGFloat scale, CGFloat full) {
    static const CGFloat radii[] = {0, 4, 8, 10, 12, 14, 16, 18, 20, 22, 24, 26, 28, 30, 32, 35};
    static const CGFloat density[] = {1, 0.95, 0.817, 0.735, 0.643, 0.543, 0.443, 0.35, 0.265, 0.187, 0.137, 0.085, 0.059, 0.041, 0.026, 0};
    enum { n = sizeof(radii) / sizeof(radii[0]) };
    CGFloat comps[n * 4], stops[n];
    for (int i = 0; i < n; i++) {
        stops[i] = radii[i] / kFogRadius;
        comps[i * 4] = color.redComponent;
        comps[i * 4 + 1] = color.greenComponent;
        comps[i * 4 + 2] = color.blueComponent;
        comps[i * 4 + 3] = density[i] * full;
    }
    size_t px = (size_t)ceil(kFogRadius * 2 * scale);
    CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    CGContextRef ctx = CGBitmapContextCreate(NULL, px, px, 8, 0, cs, (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
    CGGradientRef g = CGGradientCreateWithColorComponents(cs, comps, stops, n);
    CGContextDrawRadialGradient(ctx, g, CGPointMake(px / 2.0, px / 2.0), 0, CGPointMake(px / 2.0, px / 2.0), px / 2.0, 0);
    CGImageRef image = CGBitmapContextCreateImage(ctx);
    CGGradientRelease(g);
    CGContextRelease(ctx);
    CGColorSpaceRelease(cs);

    CALayer *disc = [CALayer layer];
    disc.frame = CGRectMake(0, 0, kFogRadius * 2, kFogRadius * 2);
    disc.contents = (__bridge_transfer id)image;
    disc.contentsScale = scale;
    return disc;
}

// Core Animation's backdrop layer and its filters: what the system's own materials are
// made of. They are not in the public headers.
@interface NSObject (UCUBackdrop)
+ (instancetype)filterWithType:(NSString *)type;
+ (NSArray<NSString *> *)filterTypes;
@end

// Dims what is under the fog where that is bright, and leaves the rest alone: on a white
// page the light rim would be lost without it. The backdrop's brightness becomes the
// opacity of a black shade, so colors keep their hue. nil where the system has no
// backdrop layer.
static CALayer *ucu_fog_shade(CGFloat scale) {
    Class backdrop = NSClassFromString(@"CABackdropLayer"), filter = NSClassFromString(@"CAFilter");
    if (!backdrop || ![filter respondsToSelector:@selector(filterWithType:)] || ![filter respondsToSelector:@selector(filterTypes)]) return nil;
    // A filter is made for any type name, known or not: the known ones are listed.
    NSArray *known = [filter filterTypes];
    if (![known containsObject:@"luminanceCurveMap"] || ![known containsObject:@"luminanceToAlpha"]) return nil;
    id curve = [filter filterWithType:@"luminanceCurveMap"], toAlpha = [filter filterWithType:@"luminanceToAlpha"];
    // The shade's curve from black to white: nothing until the backdrop is quite bright.
    [curve setValue:@[@0, @0, @(-0.18), @(kShadeWhite)] forKey:@"inputValues"];
    [curve setValue:@1 forKey:@"inputAmount"];
    CALayer *shade = [backdrop layer];
    [shade setValue:@YES forKey:@"windowServerAware"];
    shade.filters = @[curve, toAlpha];
    shade.frame = CGRectMake(0, 0, kFogRadius * 2, kFogRadius * 2);
    shade.mask = ucu_fog_disc([NSColor colorWithSRGBRed:0 green:0 blue:0 alpha:1], scale, 1);
    return shade;
}

// The fog: a translucent blue, over a shade of bright backdrops when it is on screen.
static CALayer *ucu_fog(NSColor *tint, CGFloat scale, BOOL onScreen) {
    CALayer *fog = [CALayer layer];
    fog.name = @"fog";
    fog.bounds = CGRectMake(0, 0, kFogRadius * 2, kFogRadius * 2);
    CALayer *shade = onScreen ? ucu_fog_shade(scale) : nil;
    if (shade) [fog addSublayer:shade];
    [fog addSublayer:ucu_fog_disc(ucu_fog_color(tint), scale, kFogBlue / kUCUFogRest)];
    return fog;
}

CALayer *ucu_cursor_art(NSColor *tint, CGFloat scale, BOOL onScreen) {
    CALayer *c = [CALayer layer];
    c.anchorPoint = CGPointZero;
    c.bounds = CGRectMake(0, 0, 14, 14);
    [c addSublayer:ucu_fog(tint, scale, onScreen)];

    CALayer *body = [CALayer layer]; // turns and presses about its center
    body.name = @"body";
    body.bounds = c.bounds;
    body.anchorPoint = CGPointMake(kPivot.x / c.bounds.size.width, kPivot.y / c.bounds.size.height);
    body.position = kPivot;
    [c addSublayer:body];

    CAShapeLayer *fill = [CAShapeLayer layer];
    fill.path = ucu_arrow_path();
    fill.fillColor = [NSColor colorWithSRGBRed:0.047 green:0.086 blue:0.11 alpha:0.35].CGColor;
    fill.contentsScale = scale;
    [body addSublayer:fill];

    CAShapeLayer *rim = [CAShapeLayer layer];
    rim.path = ucu_arrow_path();
    rim.fillColor = nil;
    rim.strokeColor = [NSColor colorWithSRGBRed:0.933 green:0.945 blue:0.969 alpha:0.84].CGColor;
    rim.lineWidth = kRim * 2;
    rim.lineJoin = kCALineJoinRound;
    rim.mask = ucu_outside_arrow();
    rim.contentsScale = scale;
    [body addSublayer:rim];

    ucu_cursor_art_pose(c, (UCUPose){.press = 1, .fogScale = 1, .fogAlpha = kUCUFogRest});
    return c;
}

void ucu_cursor_art_pose(CALayer *art, UCUPose pose) {
    for (CALayer *l in art.sublayers) {
        if ([l.name isEqual:@"body"]) {
            l.transform = CATransform3DScale(CATransform3DMakeRotation(pose.angle, 0, 0, 1), pose.press, pose.press, 1);
        } else if ([l.name isEqual:@"fog"]) {
            l.position = CGPointMake(kFogCenter.x + pose.fog.dx, kFogCenter.y + pose.fog.dy);
            l.transform = CATransform3DMakeScale(pose.fogScale, pose.fogScale, 1);
            l.opacity = (float)pose.fogAlpha;
        }
    }
}

// A ring in the fog's color that expands from the tip on click.
CAShapeLayer *ucu_cursor_ripple(NSColor *tint, CGFloat scale) {
    CAShapeLayer *ring = [CAShapeLayer layer];
    CGPathRef circle = CGPathCreateWithEllipseInRect(CGRectMake(-15, -15, 30, 30), NULL);
    ring.path = circle;
    CGPathRelease(circle);
    ring.fillColor = [ucu_fog_color(tint) colorWithAlphaComponent:0.26].CGColor;
    ring.strokeColor = [ucu_fog_color(tint) colorWithAlphaComponent:0.6].CGColor;
    ring.lineWidth = 1.2;
    ring.contentsScale = scale;
    return ring;
}
