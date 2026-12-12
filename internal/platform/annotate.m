// Marks elements on a screenshot: a colored box around each one and its id in a small tag,
// so a model can tie what it sees to the ids it acts on.
#import <AppKit/AppKit.h>
#import <CoreText/CoreText.h>
#import "bridge.h"
#import "util.h"

// The boxes' colors, fixed: the system's pink, blue, green, orange, purple and teal as they
// are in light mode. The system colors themselves follow the appearance, which is not to
// be read off the main thread.
static const CGFloat kPalette[][3] = {
    {1.000, 0.176, 0.333}, {0.000, 0.533, 1.000}, {0.204, 0.780, 0.349},
    {1.000, 0.553, 0.157}, {0.796, 0.188, 0.878}, {0.000, 0.765, 0.816},
};
static const size_t kPaletteCount = sizeof kPalette / sizeof kPalette[0];

// boxes_json: [{"id":12,"x":..,"y":..,"w":..,"h":..}] in screenshot pixels (top-left origin).
// Returns a malloc'd PNG and its length, or NULL.
unsigned char *ucu_annotate_png(const unsigned char *png, int len, const char *boxes_json, int *out_len) {
    UCU_POOL;
    NSArray *boxes = ucu_json_parse(boxes_json);
    CGImageRef image = ucu_png_image(png, len);
    if (!image || ![boxes isKindOfClass:NSArray.class]) { if (image) CGImageRelease(image); return NULL; }
    size_t w = CGImageGetWidth(image), h = CGImageGetHeight(image);
    CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    CGContextRef ctx = CGBitmapContextCreate(NULL, w, h, 8, 0, cs, (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
    CGColorSpaceRelease(cs);
    CTFontRef font = CTFontCreateWithName(CFSTR("Menlo-Bold"), 11, NULL);
    if (!ctx || !font) {
        CGImageRelease(image);
        CGContextRelease(ctx);
        if (font) CFRelease(font);
        return NULL;
    }
    CGContextDrawImage(ctx, CGRectMake(0, 0, w, h), image);
    CGImageRelease(image);
    CGContextTranslateCTM(ctx, 0, h); // top-left origin, like the boxes
    CGContextScaleCTM(ctx, 1, -1);

    NSUInteger i = 0;
    for (NSDictionary *b in boxes) {
        CGRect r = CGRectMake([b[@"x"] doubleValue], [b[@"y"] doubleValue], [b[@"w"] doubleValue], [b[@"h"] doubleValue]);
        const CGFloat *rgb = kPalette[i++ % kPaletteCount];
        CGColorRef color = [NSColor colorWithSRGBRed:rgb[0] green:rgb[1] blue:rgb[2] alpha:0.95].CGColor;
        CGContextSetStrokeColorWithColor(ctx, color);
        CGContextSetLineWidth(ctx, 1.5);
        CGPathRef box = CGPathCreateWithRoundedRect(CGRectInset(r, 0.75, 0.75), 3, 3, NULL);
        CGContextAddPath(ctx, box);
        CGContextStrokePath(ctx);
        CGPathRelease(box);

        NSAttributedString *label = [[NSAttributedString alloc] initWithString:[b[@"id"] description] attributes:@{
            (__bridge NSString *)kCTFontAttributeName: (__bridge id)font,
            (__bridge NSString *)kCTForegroundColorAttributeName: (__bridge id)NSColor.whiteColor.CGColor}];
        CTLineRef line = CTLineCreateWithAttributedString((__bridge CFAttributedStringRef)label);
        CGFloat tw = CTLineGetTypographicBounds(line, NULL, NULL, NULL);
        CGRect tag = CGRectMake(r.origin.x, MAX(0, r.origin.y - 14), tw + 6, 14); // above the box when room
        CGPathRef pill = CGPathCreateWithRoundedRect(tag, 3, 3, NULL);
        CGContextSetFillColorWithColor(ctx, color);
        CGContextAddPath(ctx, pill);
        CGContextFillPath(ctx);
        CGPathRelease(pill);
        CGContextSaveGState(ctx);
        CGContextTranslateCTM(ctx, tag.origin.x + 3, tag.origin.y + 11);
        CGContextScaleCTM(ctx, 1, -1); // text draws upright in a flipped context
        CGContextSetTextPosition(ctx, 0, 0);
        CTLineDraw(line, ctx);
        CGContextRestoreGState(ctx);
        CFRelease(line);
    }
    CFRelease(font);
    CGImageRef out = CGBitmapContextCreateImage(ctx);
    CGContextRelease(ctx);
    unsigned char *buf = ucu_png_bytes(out, out_len, NULL);
    CGImageRelease(out);
    return buf;
}
