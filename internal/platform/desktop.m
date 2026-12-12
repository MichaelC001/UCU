// The desktop around the apps: status items in the menu bar (every app's AXExtrasMenuBar,
// Control Center included), Dock items, and the front app's menu titles. Elements are
// registered under pid 0 / window 0 so tools can address them by id.
#import "ax_internal.h"
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import "bridge.h"
#import "util.h"

static void ucu_desktop_add(NSMutableArray *out, UCURegistry *reg, AXUIElementRef el, NSString *kind, NSString *app) {
    NSString *role = ucu_attr(el, kAXRoleAttribute) ?: @"";
    CGRect f = ucu_frame(el);
    if (CGRectIsNull(f) || f.size.width <= 0) return;
    NSString *label = ucu_label(el, role);
    if (!label.length) label = ucu_attr(el, kAXHelpAttribute) ?: @"";
    int ident = [reg idForElement:el web:NO];
    [out addObject:@{@"id": @(ident), @"kind": kind, @"app": app ?: @"", @"role": role, @"label": label,
                     @"x": @(f.origin.x), @"y": @(f.origin.y), @"w": @(f.size.width), @"h": @(f.size.height)}];
}

char *ucu_desktop_snapshot(char **err) {
    UCU_POOL;
    NSMutableArray *out = [NSMutableArray array];
    @synchronized(ucu_ax_lock(0)) {
        UCURegistry *reg = ucu_registry(0, 0);
        [reg beginSnapshot];
        NSRunningApplication *front = NSWorkspace.sharedWorkspace.frontmostApplication;
        for (NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications) {
            if (ucu_ax_quiet(app.processIdentifier)) continue;
            AXUIElementRef ax = AXUIElementCreateApplication(app.processIdentifier);
            AXUIElementSetMessagingTimeout(ax, 0.3);
            id extras = ucu_attr(ax, CFSTR("AXExtrasMenuBar"));
            for (id item in extras ? ucu_attr((__bridge AXUIElementRef)extras, kAXChildrenAttribute) : @[])
                ucu_desktop_add(out, reg, (__bridge AXUIElementRef)item, @"status", app.localizedName);
            if ([app.bundleIdentifier isEqualToString:@"com.apple.dock"]) {
                for (id list in ucu_attr(ax, kAXChildrenAttribute) ?: @[])
                    for (id item in ucu_attr((__bridge AXUIElementRef)list, kAXChildrenAttribute) ?: @[])
                        ucu_desktop_add(out, reg, (__bridge AXUIElementRef)item, @"dock", @"Dock");
            }
            if (app.processIdentifier == front.processIdentifier) {
                id bar = ucu_attr(ax, kAXMenuBarAttribute);
                for (id item in bar ? ucu_attr((__bridge AXUIElementRef)bar, kAXChildrenAttribute) : @[])
                    ucu_desktop_add(out, reg, (__bridge AXUIElementRef)item, @"menu", app.localizedName);
            }
            CFRelease(ax);
        }
        [reg endSnapshot];
    }
    return ucu_json(out);
}

// Captures one display without our own overlay windows.
unsigned char *ucu_capture_display(int index, int width, int height, int *out_len, char **err) {
    UCU_POOL;
    *out_len = 0;
    __block SCShareableContent *content = nil;
    ucu_await(8, ^(UCUFinish finish) {
        [SCShareableContent getShareableContentExcludingDesktopWindows:NO onScreenWindowsOnly:YES
            completionHandler:^(SCShareableContent *c, NSError *e) { finish(^{ content = c; }); }];
    });
    __block CGDirectDisplayID did = kCGNullDirectDisplay;
    ucu_main_sync(^{ // the screen list is AppKit's, read on its thread
        NSArray<NSScreen *> *screens = NSScreen.screens;
        if (index >= 0 && index < (int)screens.count) did = [screens[index].deviceDescription[@"NSScreenNumber"] unsignedIntValue];
    });
    if (!content || did == kCGNullDirectDisplay) { ucu_set_err(err, @"display not available"); return NULL; }
    SCDisplay *display = nil;
    for (SCDisplay *d in content.displays) if (d.displayID == did) display = d;
    NSMutableArray *mine = [NSMutableArray array];
    for (SCRunningApplication *a in content.applications)
        if (a.processID == NSProcessInfo.processInfo.processIdentifier) [mine addObject:a];
    if (!display) { ucu_set_err(err, @"display not capturable"); return NULL; }
    SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:display excludingApplications:mine exceptingWindows:@[]];
    SCStreamConfiguration *cfg = [SCStreamConfiguration new];
    cfg.width = (size_t)width;
    cfg.height = (size_t)height;
    cfg.showsCursor = NO;
    __block CGImageRef image = NULL;
    BOOL inTime = ucu_await(8, ^(UCUFinish finish) {
        [SCScreenshotManager captureImageWithFilter:filter configuration:cfg completionHandler:^(CGImageRef img, NSError *e) {
            finish(^{ if (img) image = CGImageRetain(img); });
        }];
    });
    if (!image) { ucu_set_err(err, inTime ? @"display capture failed" : @"display capture timed out"); return NULL; }
    unsigned char *buf = ucu_png_bytes(image, out_len, err);
    CGImageRelease(image);
    return buf;
}
