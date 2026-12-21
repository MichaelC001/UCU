// Window capture. WindowServer reads the window's own backing store (SkyLight's
// SLSHWCaptureWindowList): 10-40 ms, the same for covered windows and for windows on a
// full-screen Space that is not showing, where ScreenCaptureKit fails with -3811. The
// call is private, so it is resolved at run time and ScreenCaptureKit stays as the
// fallback: a desktop-independent window filter that also sees covered windows. Neither
// includes the agent cursor overlay.
#import <AppKit/AppKit.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import "bridge.h"
#import "skylight.h"
#import "util.h"

static const double kCaptureSeconds = 8;

static SCWindow *ucu_find_sc_window(uint32_t wid, NSString **failure) {
    __block SCWindow *found = nil;
    __block NSString *why = nil;
    BOOL inTime = ucu_await(kCaptureSeconds, ^(UCUFinish finish) {
        [SCShareableContent getShareableContentExcludingDesktopWindows:NO onScreenWindowsOnly:NO
            completionHandler:^(SCShareableContent *content, NSError *error) {
                finish(^{
                    if (error) why = error.localizedDescription;
                    for (SCWindow *w in content.windows) {
                        if (w.windowID == wid) { found = w; break; }
                    }
                });
            }];
    });
    if (!inTime) why = @"listing shareable windows timed out";
    if (!found && !why) why = [NSString stringWithFormat:@"window %u is not capturable", wid];
    if (failure) *failure = why;
    return found;
}

// The window's backing store at full resolution, or NULL when WindowServer returns
// nothing (the symbol is gone, or the window has no picture).
static CGImageRef ucu_hw_capture(uint32_t wid) {
    typedef CFArrayRef (*CaptureFn)(uint32_t cid, const CGWindowID *wids, int count, uint32_t options);
    typedef uint32_t (*ConnectionFn)(void);
    static CaptureFn capture;
    static ConnectionFn connection;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        capture = (CaptureFn)ucu_resolve(kUCUSkyLight, "SLSHWCaptureWindowList");
        connection = (ConnectionFn)ucu_resolve(kUCUSkyLight, "SLSMainConnectionID");
    });
    if (!capture || !connection) return NULL;
    CGWindowID ident = wid;
    CFArrayRef images = capture(connection(), &ident, 1, 0x800); // 0x800: ignore the global clip shape
    if (!images) return NULL;
    CGImageRef image = NULL;
    if (CFArrayGetCount(images) > 0) {
        CGImageRef first = (CGImageRef)CFArrayGetValueAtIndex(images, 0);
        if (CGImageGetWidth(first) > 0 && CGImageGetHeight(first) > 0) image = CGImageRetain(first);
    }
    CFRelease(images);
    return image;
}

// Scales to the screenshot size the agent's coordinates use. A picture whose shape is
// not the window's (a shadow margin, a stale buffer) is refused.
static CGImageRef ucu_scaled(CGImageRef image, int width, int height) {
    double shape = (double)CGImageGetWidth(image) / (double)CGImageGetHeight(image);
    double wanted = (double)width / (double)height;
    if (fabs(shape - wanted) > 0.02 * wanted) return NULL;
    CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    CGContextRef ctx = CGBitmapContextCreate(NULL, (size_t)width, (size_t)height, 8, 0, space,
                                             (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
    CGColorSpaceRelease(space);
    if (!ctx) return NULL;
    CGContextSetInterpolationQuality(ctx, kCGInterpolationHigh);
    CGContextDrawImage(ctx, CGRectMake(0, 0, width, height), image);
    CGImageRef scaled = CGBitmapContextCreateImage(ctx);
    CGContextRelease(ctx);
    return scaled;
}

unsigned char *ucu_capture_window(uint32_t wid, int width, int height, int *out_len, char **err) {
    UCU_POOL;
    *out_len = 0;
    width = MAX(1, width);
    height = MAX(1, height);
    CGImageRef direct = ucu_hw_capture(wid);
    if (direct) {
        CGImageRef scaled = ucu_scaled(direct, width, height);
        CGImageRelease(direct);
        if (scaled) {
            unsigned char *buf = ucu_png_bytes(scaled, out_len, err);
            CGImageRelease(scaled);
            return buf;
        }
    }

    NSString *why = nil;
    SCWindow *window = ucu_find_sc_window(wid, &why);
    if (!window) { ucu_set_err(err, why); return NULL; }

    SCContentFilter *filter = [[SCContentFilter alloc] initWithDesktopIndependentWindow:window];
    SCStreamConfiguration *cfg = [[SCStreamConfiguration alloc] init];
    cfg.width = (size_t)width;
    cfg.height = (size_t)height;
    cfg.scalesToFit = YES;
    cfg.showsCursor = NO;
    cfg.ignoreShadowsSingleWindow = YES;

    __block CGImageRef image = NULL;
    __block NSString *failure = nil;
    BOOL inTime = ucu_await(kCaptureSeconds, ^(UCUFinish finish) {
        [SCScreenshotManager captureImageWithFilter:filter configuration:cfg
            completionHandler:^(CGImageRef img, NSError *error) {
                finish(^{
                    if (img) image = CGImageRetain(img);
                    else failure = error.localizedDescription ?: @"capture failed";
                });
            }];
    });
    if (!inTime) {
        ucu_set_err(err, @"window capture timed out");
        return NULL;
    }
    if (!image) { ucu_set_err(err, failure); return NULL; }

    unsigned char *buf = ucu_png_bytes(image, out_len, err);
    CGImageRelease(image);
    return buf;
}

unsigned char *ucu_encode_jpeg(const unsigned char *png, int len, int quality, int *out_len, char **err) {
    UCU_POOL;
    *out_len = 0;
    CGImageRef image = ucu_png_image(png, len);
    if (!image) { ucu_set_err(err, @"PNG decoding failed"); return NULL; }
    if (quality < 1 || quality > 100) quality = 85;
    unsigned char *buf = ucu_jpeg_bytes(image, (double)quality / 100.0, out_len, err);
    CGImageRelease(image);
    return buf;
}
