// Agent cursor overlay: the window each cursor is drawn in; a frame loop on the display's
// own refresh, which only runs while a cursor is visible; the color sessions are told
// apart by; and the C entry points used by Go.
#import "overlay_internal.h"
#import "bridge.h"
#import "skylight.h"
#import "uikit.h" // UCUFlippedView
#import "util.h"

@implementation UCUPanel
@end

static NSMutableDictionary<NSString *, UCUCursor *> *gCursors;
static CADisplayLink *gLink;
static NSScreen *gLinkScreen;
static NSTimer *gTimer;
static CFTimeInterval gLastTick;
static NSColor *gBaseColor;

// A hue from the wallpaper made vivid; nil for grey wallpapers.
static NSColor *ucu_vivid(double r, double g, double b) {
    NSColor *avg = [NSColor colorWithSRGBRed:r green:g blue:b alpha:1];
    if (avg.saturationComponent < 0.12) return nil;
    return [NSColor colorWithHue:avg.hueComponent saturation:MAX(0.55, MIN(0.85, avg.saturationComponent * 1.6))
                      brightness:0.92 alpha:1];
}

// The wallpaper scaled down and drawn the way the desktop fills it.
static NSBitmapImageRep *ucu_wallpaper_rep(NSURL *url, int w, int h) {
    NSImage *img = url ? [[NSImage alloc] initWithContentsOfURL:url] : nil;
    if (!img || img.size.width <= 0 || img.size.height <= 0) return nil;
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL pixelsWide:w pixelsHigh:h
        bitsPerSample:8 samplesPerPixel:4 hasAlpha:YES isPlanar:NO colorSpaceName:NSDeviceRGBColorSpace
        bytesPerRow:0 bitsPerPixel:0];
    CGFloat k = MAX(w / img.size.width, h / img.size.height); // fill, cropping the overflow
    NSRect r = NSMakeRect((w - img.size.width * k) / 2, (h - img.size.height * k) / 2, img.size.width * k, img.size.height * k);
    [NSGraphicsContext saveGraphicsState];
    NSGraphicsContext.currentContext = [NSGraphicsContext graphicsContextWithBitmapImageRep:rep];
    [img drawInRect:r];
    [NSGraphicsContext restoreGraphicsState];
    return rep;
}

// The color a session is told apart by, drawn from the desktop wallpaper;
// the system accent color is the fallback for wallpapers that cannot be read.
static NSColor *ucu_wallpaper_color_of(NSURL *url, NSColor *fallback) {
    NSBitmapImageRep *rep = ucu_wallpaper_rep(url, 12, 12);
    if (!rep) return fallback;
    double r = 0, g = 0, b = 0, total = 0;
    for (int y = 0; y < 12; y++) {
        for (int x = 0; x < 12; x++) {
            NSColor *c = [[rep colorAtX:x y:y] colorUsingColorSpace:NSColorSpace.sRGBColorSpace];
            double weight = c.saturationComponent + 0.05; // vivid pixels decide the hue
            r += c.redComponent * weight; g += c.greenComponent * weight; b += c.blueComponent * weight;
            total += weight;
        }
    }
    return (total > 0 ? ucu_vivid(r / total, g / total, b / total) : nil) ?: fallback;
}

static NSColor *ucu_wallpaper_color(void) {
    return ucu_wallpaper_color_of([NSWorkspace.sharedWorkspace desktopImageURLForScreen:NSScreen.mainScreen],
                                  [NSColor.controlAccentColor colorUsingColorSpace:NSColorSpace.sRGBColorSpace]);
}

// The tint of the session numbered `index`: none for the first, whose fog is the plain
// blue; the wallpaper's hue turned by the golden angle `index` times for the others.
static NSColor *ucu_session_tint(NSUInteger index) {
    if (index == 0) return nil;
    if (!gBaseColor) gBaseColor = ucu_wallpaper_color();
    double hue = fmod(gBaseColor.hueComponent + 0.618034 * index, 1.0);
    return [NSColor colorWithHue:hue saturation:gBaseColor.saturationComponent brightness:0.92 alpha:1];
}

// Sessions are numbered in the order they first need their color: for a cursor, or for
// the tab group of the pages they open. A session that has ended is forgotten.
static NSMutableDictionary<NSString *, NSNumber *> *gIndexes;
static NSUInteger gNextIndex;
static NSUInteger ucu_session_index(NSString *session) {
    if (!gIndexes) gIndexes = [NSMutableDictionary dictionary];
    NSNumber *n = gIndexes[session];
    if (!n) gIndexes[session] = n = @(gNextIndex++);
    return n.unsignedIntegerValue;
}

// Space membership through SkyLight's private calls, resolved at run time.
static struct {
    int (*connection)(void);
    CFArrayRef (*spacesForWindows)(int cid, int mask, CFArrayRef wids);
    void (*moveToSpace)(int cid, CFArrayRef wids, uint64_t space);
} SpaceSL;

static BOOL ucu_spaces_load(void) {
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        SpaceSL.connection = ucu_resolve(kUCUSkyLight, "SLSMainConnectionID");
        SpaceSL.spacesForWindows = ucu_resolve(kUCUSkyLight, "SLSCopySpacesForWindows");
        SpaceSL.moveToSpace = ucu_resolve(kUCUSkyLight, "SLSMoveWindowsToManagedSpace");
    });
    return SpaceSL.connection && SpaceSL.spacesForWindows && SpaceSL.moveToSpace;
}

NSArray<NSNumber *> *ucu_window_spaces(uint32_t wid) {
    if (!ucu_spaces_load()) return nil;
    CFArrayRef spaces = SpaceSL.spacesForWindows(SpaceSL.connection(), 7, (__bridge CFArrayRef)@[@(wid)]); // 7: all Spaces
    return spaces ? CFBridgingRelease(spaces) : @[];
}

NSInteger ucu_window_level(uint32_t wid) {
    NSNumber *layer = ucu_window_info(wid)[(id)kCGWindowLayer];
    return layer ? layer.integerValue : NSNormalWindowLevel;
}

BOOL ucu_window_join_space(NSWindow *w, uint64_t space) {
    NSArray<NSNumber *> *now = ucu_window_spaces((uint32_t)w.windowNumber);
    if (!now || (now.count == 1 && now[0].unsignedLongLongValue == space)) return NO;
    SpaceSL.moveToSpace(SpaceSL.connection(), (__bridge CFArrayRef)@[@(w.windowNumber)], space);
    return YES;
}

// A click-through, non-activating window for one cursor. It takes the target window's
// level so it can be ordered right above it: a target covered by the user's windows keeps
// its cursor under them too. Which Spaces it is on follows the
// target window (see -[UCUCursor showIn:]).
UCUPanel *ucu_make_panel(CGFloat side) {
    NSRect f = NSMakeRect(0, 0, side, side);
    NSPanel *w = [[NSPanel alloc] initWithContentRect:f
                                            styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                              backing:NSBackingStoreBuffered defer:NO];
    w.releasedWhenClosed = NO;
    w.opaque = NO;
    w.backgroundColor = NSColor.clearColor;
    w.hasShadow = NO;
    w.ignoresMouseEvents = YES;
    w.hidesOnDeactivate = NO;
    w.sharingType = NSWindowSharingReadOnly; // visible in the user's own screen recordings
    w.collectionBehavior = kUCUPanelBehavior | NSWindowCollectionBehaviorCanJoinAllSpaces;
    NSView *view = [[UCUFlippedView alloc] initWithFrame:f];
    view.wantsLayer = YES;
    w.contentView = view;

    UCUPanel *p = [UCUPanel new];
    p.window = w;
    p.root = view.layer;
    p.scale = w.backingScaleFactor;
    p.frame = CGRectMake(0, 0, side, side);
    return p;
}

void ucu_panel_move(UCUPanel *panel, CGPoint origin) {
    CGFloat side = panel.frame.size.width;
    panel.frame = CGRectMake(origin.x, origin.y, side, side);
    [panel.window setFrameOrigin:NSMakePoint(origin.x, ucu_primary_height() - origin.y - side)];
    panel.scale = panel.window.backingScaleFactor; // it follows the display the window is on
}

static void ucu_ensure_started(void) {
    if (gCursors) return;
    gCursors = [NSMutableDictionary dictionary];
    // The wallpaper is a large image: it is decoded off the main thread.
    NSURL *url = [NSWorkspace.sharedWorkspace desktopImageURLForScreen:NSScreen.mainScreen];
    NSColor *fallback = [NSColor.controlAccentColor colorUsingColorSpace:NSColorSpace.sRGBColorSpace];
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
        NSColor *base = ucu_wallpaper_color_of(url, fallback);
        dispatch_async(dispatch_get_main_queue(), ^{ if (!gBaseColor) gBaseColor = base; });
    });
}

// The frame loop runs on the refresh of the display the cursor is on, so motion is paced
// with what is shown. A display that is asleep sends no refresh, and actions wait for the
// cursor to land: a slow timer steps the cursors whenever the refresh has gone quiet.
@interface UCUTicker : NSObject
- (void)refresh:(CADisplayLink *)link;
@end

static void ucu_tick(void) {
    CFTimeInterval now = CACurrentMediaTime();
    CFTimeInterval dt = now - gLastTick;
    gLastTick = now;
    BOOL busy = NO;
    [CATransaction begin];
    [CATransaction setDisableActions:YES];
    for (NSString *session in gCursors.allKeys) {
        UCUCursor *c = gCursors[session];
        BOOL live = [c step:dt now:now];
        [c renderAt:now];
        if (!live) [c hide];
        if (!live && c.ending) { // its session is over: the window goes with it
            [c close];
            [gCursors removeObjectForKey:session];
        }
        busy |= live;
    }
    [CATransaction commit];
    if (!busy) {
        [gLink invalidate];
        [gTimer invalidate];
        gLink = nil;
        gTimer = nil;
        gLinkScreen = nil;
    }
}

@implementation UCUTicker
- (void)refresh:(CADisplayLink *)link { ucu_tick(); }
@end

// Starts the loop, or moves it to the display the cursor that just moved is on.
static void ucu_ensure_loop(CGPoint at) {
    NSScreen *screen = NSScreen.mainScreen;
    for (NSScreen *s in NSScreen.screens) {
        NSRect f = s.frame;
        if (CGRectContainsPoint(CGRectMake(f.origin.x, ucu_primary_height() - f.origin.y - f.size.height, f.size.width, f.size.height), at)) screen = s;
    }
    if (!gLink || screen != gLinkScreen) {
        static UCUTicker *ticker;
        if (!ticker) ticker = [UCUTicker new];
        [gLink invalidate];
        if (!gLink) gLastTick = CACurrentMediaTime();
        gLink = [screen displayLinkWithTarget:ticker selector:@selector(refresh:)];
        [gLink addToRunLoop:NSRunLoop.mainRunLoop forMode:NSRunLoopCommonModes];
        gLinkScreen = screen;
    }
    if (!gTimer) {
        gTimer = [NSTimer timerWithTimeInterval:1.0 / 30 repeats:YES block:^(NSTimer *t) {
            if (CACurrentMediaTime() - gLastTick > 0.05) ucu_tick();
        }];
        [NSRunLoop.mainRunLoop addTimer:gTimer forMode:NSRunLoopCommonModes];
    }
}

static UCUCursor *ucu_cursor_for(NSString *session) {
    UCUCursor *c = gCursors[session];
    if (!c) {
        c = [[UCUCursor alloc] initWithTint:ucu_session_tint(ucu_session_index(session))];
        gCursors[session] = c;
    }
    return c;
}

static NSString *ucu_ns(const char *s) { return s ? [NSString stringWithUTF8String:s] : @""; }

// Runs block on the main thread, then makes sure the loop is running where `session`'s
// cursor is, if it has one.
static void ucu_on_main(NSString *session, void (^block)(void)) {
    dispatch_async(dispatch_get_main_queue(), ^{
        ucu_ensure_started();
        block();
        UCUCursor *c = session ? gCursors[session] : nil;
        if (c) ucu_ensure_loop(c.tip);
    });
}

void ucu_overlay_start(void) { ucu_on_main(nil, ^{}); }

int ucu_overlay_move(const char *session, double x, double y, int timeout_ms, uint32_t wid) {
    UCU_POOL;
    NSString *s = ucu_ns(session);
    if (timeout_ms <= 0) {
        ucu_on_main(s, ^{ [ucu_cursor_for(s) flyTo:CGPointMake(x, y) window:wid arrival:nil now:CACurrentMediaTime()]; });
        return 1;
    }
    dispatch_semaphore_t arrived = dispatch_semaphore_create(0);
    ucu_on_main(s, ^{ [ucu_cursor_for(s) flyTo:CGPointMake(x, y) window:wid arrival:arrived now:CACurrentMediaTime()]; });
    return dispatch_semaphore_wait(arrived, dispatch_time(DISPATCH_TIME_NOW, (int64_t)timeout_ms * NSEC_PER_MSEC)) == 0;
}

void ucu_overlay_click(const char *session) {
    UCU_POOL;
    NSString *s = ucu_ns(session);
    ucu_on_main(s, ^{ [ucu_cursor_for(s) clickAt:CACurrentMediaTime()]; });
}

void ucu_overlay_press(const char *session, const double *xs, const double *ys, const double *ts, int n, double up) {
    UCU_POOL;
    NSString *s = ucu_ns(session);
    NSMutableData *path = [NSMutableData dataWithLength:(NSUInteger)MAX(n, 0) * 3 * sizeof(double)];
    double *p = path.mutableBytes;
    for (int i = 0; i < n; i++) {
        p[3 * i] = xs[i];
        p[3 * i + 1] = ys[i];
        p[3 * i + 2] = ts[i];
    }
    if (n < 1) return;
    ucu_on_main(s, ^{ [ucu_cursor_for(s) pressAlong:path up:up now:CACurrentMediaTime()]; });
}

void ucu_overlay_fail(const char *session) {
    UCU_POOL;
    NSString *s = ucu_ns(session);
    ucu_on_main(s, ^{ [ucu_cursor_for(s) failAt:CACurrentMediaTime()]; });
}

void ucu_overlay_color(const char *session, double *hue, double *saturation) {
    UCU_POOL;
    NSString *s = ucu_ns(session);
    __block NSColor *fog;
    ucu_main_sync(^{ fog = ucu_fog_color(ucu_session_tint(ucu_session_index(s))); });
    *hue = fog.hueComponent;
    *saturation = fog.saturationComponent;
}

// The session has ended: its cursor fades out, then its window is closed and it is
// forgotten, with the session's number.
void ucu_overlay_end(const char *session) {
    UCU_POOL;
    NSString *s = ucu_ns(session);
    ucu_on_main(s, ^{
        [gIndexes removeObjectForKey:s];
        [gCursors[s] end];
    });
}
