// Draws the UCU app icon: a macOS-style rounded square in deep slate, and on it the agent
// cursor as it looks on screen: the arrowhead with its light rim, in its blue fog.
// Usage: make_icon <AppIcon.iconset dir> [extension dir]   (then: iconutil -c icns)
// With an extension dir, it also writes the Chrome extension's icon16/32/48/128.png there.
#import "overlay_internal.h"

static CGImageRef ucu_icon_master(void) {
    const size_t S = 1024;
    CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    CGContextRef ctx = CGBitmapContextCreate(NULL, S, S, 8, 0, cs, (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
    // Body on Apple's icon grid: 824 pt square, continuous corners, a soft drop shadow.
    CGRect body = CGRectMake(100, 100, 824, 824);
    CGPathRef shape = CGPathCreateWithRoundedRect(body, 185, 185, NULL);
    CGContextSaveGState(ctx);
    CGContextSetShadowWithColor(ctx, CGSizeMake(0, -12), 28, [NSColor colorWithWhite:0 alpha:0.35].CGColor);
    CGContextAddPath(ctx, shape);
    CGContextSetFillColorWithColor(ctx, NSColor.blackColor.CGColor);
    CGContextFillPath(ctx);
    CGContextRestoreGState(ctx);

    CGContextSaveGState(ctx);
    CGContextAddPath(ctx, shape);
    CGContextClip(ctx);
    CGFloat slate[] = {0.20, 0.22, 0.31, 1, 0.06, 0.07, 0.10, 1};
    CGGradientRef g = CGGradientCreateWithColorComponents(cs, slate, NULL, 2);
    CGContextDrawLinearGradient(ctx, g, CGPointMake(0, 924), CGPointMake(0, 100), 0);
    CGGradientRelease(g);
    CGFloat glow[] = {0.30, 0.52, 1.0, 0.55, 0.30, 0.52, 1.0, 0};
    g = CGGradientCreateWithColorComponents(cs, glow, NULL, 2);
    CGContextDrawRadialGradient(ctx, g, CGPointMake(470, 560), 0, CGPointMake(470, 560), 430, 0);
    CGGradientRelease(g);
    // A hairline of light along the top edge, as on glass.
    CGContextAddPath(ctx, shape);
    CGContextSetStrokeColorWithColor(ctx, [NSColor colorWithWhite:1 alpha:0.16].CGColor);
    CGContextSetLineWidth(ctx, 4);
    CGContextStrokePath(ctx);
    CGContextRestoreGState(ctx);

    // The cursor, its center of area on the icon's center. The canvas has y up.
    const CGFloat k = 34, mid = 5.5;
    CGAffineTransform t = CGAffineTransformMake(k, 0, 0, -k, 512 - mid * k, 512 + mid * k);
    CGPathRef arrow = CGPathCreateCopyByTransformingPath(ucu_cursor_arrow_path(), &t);
    CGPathRef rim = CGPathCreateCopyByStrokingPath(arrow, NULL, 2 * 1.42 * k, kCGLineCapRound, kCGLineJoinRound, 10);

    CGContextSaveGState(ctx); // fog: a round blue light behind the arrow
    CGContextAddPath(ctx, shape);
    CGContextClip(ctx);
    CGFloat fog[] = {0.42, 0.62, 1.0, 0.62, 0.36, 0.56, 1.0, 0.34, 0.30, 0.50, 1.0, 0};
    CGFloat fogAt[] = {0, 0.45, 1};
    g = CGGradientCreateWithColorComponents(cs, fog, fogAt, 3);
    CGContextDrawRadialGradient(ctx, g, CGPointMake(500, 524), 0, CGPointMake(500, 524), 400, 0);
    CGGradientRelease(g);
    CGContextRestoreGState(ctx);

    CGContextSaveGState(ctx); // light rim with a slight shade under it
    CGContextSetShadowWithColor(ctx, CGSizeMake(0, -8), 18, [NSColor colorWithWhite:0 alpha:0.35].CGColor);
    CGContextAddPath(ctx, rim);
    CGContextAddPath(ctx, arrow);
    CGContextSetFillColorWithColor(ctx, [NSColor colorWithSRGBRed:0.94 green:0.95 blue:0.97 alpha:1].CGColor);
    CGContextFillPath(ctx);
    CGContextRestoreGState(ctx);

    CGContextSaveGState(ctx); // body: smoked glass over the blue
    CGContextAddPath(ctx, arrow);
    CGContextClip(ctx);
    CGRect box = CGPathGetBoundingBox(arrow);
    CGFloat ink[] = {0.24, 0.31, 0.45, 1, 0.08, 0.10, 0.16, 1};
    g = CGGradientCreateWithColorComponents(cs, ink, NULL, 2);
    CGContextDrawLinearGradient(ctx, g, CGPointMake(box.origin.x, CGRectGetMaxY(box)), CGPointMake(CGRectGetMaxX(box), box.origin.y), 0);
    CGGradientRelease(g);
    CGContextRestoreGState(ctx);
    CGPathRelease(rim);
    CGPathRelease(arrow);

    CGPathRelease(shape);
    CGColorSpaceRelease(cs);
    CGImageRef img = CGBitmapContextCreateImage(ctx);
    CGContextRelease(ctx);
    return img;
}

static void ucu_write_png(CGImageRef master, size_t px, NSString *path) {
    CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    CGContextRef ctx = CGBitmapContextCreate(NULL, px, px, 8, 0, cs, (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
    CGContextSetInterpolationQuality(ctx, kCGInterpolationHigh);
    CGContextDrawImage(ctx, CGRectMake(0, 0, px, px), master);
    CGImageRef img = CGBitmapContextCreateImage(ctx);
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:img];
    [[rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:path atomically:YES];
    CGImageRelease(img);
    CGContextRelease(ctx);
    CGColorSpaceRelease(cs);
}

int main(int argc, char **argv) {
    @autoreleasepool {
        if (argc < 2) return 2;
        [NSApplication sharedApplication];
        NSString *dir = [NSString stringWithUTF8String:argv[1]];
        [NSFileManager.defaultManager createDirectoryAtPath:dir withIntermediateDirectories:YES attributes:nil error:nil];
        CGImageRef master = ucu_icon_master();
        for (NSNumber *n in @[@16, @32, @128, @256, @512]) {
            size_t s = n.unsignedIntegerValue;
            ucu_write_png(master, s, [dir stringByAppendingFormat:@"/icon_%zux%zu.png", s, s]);
            ucu_write_png(master, s * 2, [dir stringByAppendingFormat:@"/icon_%zux%zu@2x.png", s, s]);
        }
        if (argc > 2) {
            NSString *ext = [NSString stringWithUTF8String:argv[2]];
            for (NSNumber *n in @[@16, @32, @48, @128]) {
                size_t s = n.unsignedIntegerValue;
                ucu_write_png(master, s, [ext stringByAppendingFormat:@"/icon%zu.png", s]);
            }
        }
        CGImageRelease(master);
    }
    return 0;
}
