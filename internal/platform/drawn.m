// A browser window that stays behind the user's yet keeps drawing its page.
#import <AppKit/AppKit.h>
#import "bridge.h"
#import "skylight.h"
#import "util.h"

typedef int32_t (*UCUConnectionFn)(void);
typedef int32_t (*UCUOcclusionFn)(int32_t cid, uint32_t wid, bool enable, uint8_t *previous);

// SLSPackagesEnableWindowOcclusionNotifications stops the window server from telling an app
// that one of its windows is covered. Chrome stops drawing the page of a covered window: its
// screenshot then stays as it was. Told nothing, it draws on. It must be said while the app
// still takes the window for visible: said later, the app waits for the window to show again.
// Signature from open-codex-computer-use's research (MIT); measured with Chrome for Testing 154
// on macOS 27.2, 2026-12-18. Returns 0 when the call is missing or failed.
int ucu_window_told_covered(uint32_t wid, int tell) {
    static UCUConnectionFn connection;
    static UCUOcclusionFn occlusion;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        connection = (UCUConnectionFn)ucu_resolve(kUCUSkyLight, "SLSMainConnectionID");
        occlusion = (UCUOcclusionFn)ucu_resolve(kUCUSkyLight, "SLSPackagesEnableWindowOcclusionNotifications");
    });
    if (!connection || !occlusion) return 0;
    uint8_t previous = 0;
    return occlusion(connection(), wid, tell != 0, &previous) == 0;
}

typedef CFArrayRef (*UCUDisplaySpacesFn)(int32_t cid);

// The screens that show an ordinary desktop now, in global points from the top left, without
// the menu bar and Dock. A window a browser makes there draws; one it makes while every desktop
// it could go on is out of sight, or a full-screen app is shown, is not drawn from the start
// (Chrome for Testing 154, macOS 27.2, 2026-12-19). Spaces of type 0 are ordinary desktops,
// as yabai reads SLSCopyManagedDisplaySpaces (MIT).
char *ucu_desktop_screens_json(void) {
    UCU_POOL;
    static UCUConnectionFn connection;
    static UCUDisplaySpacesFn spaces;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        connection = (UCUConnectionFn)ucu_resolve(kUCUSkyLight, "SLSMainConnectionID");
        spaces = (UCUDisplaySpacesFn)ucu_resolve(kUCUSkyLight, "SLSCopyManagedDisplaySpaces");
    });
    NSMutableArray *out = [NSMutableArray array];
    if (!connection || !spaces) return ucu_json(out);
    NSArray *displays = CFBridgingRelease(spaces(connection()));
    double ph = ucu_primary_height();
    for (NSDictionary *d in displays) {
        if ([d[@"Current Space"][@"type"] intValue] != 0) continue;
        NSString *uuid = d[@"Display Identifier"];
        for (NSScreen *s in NSScreen.screens) {
            CGDirectDisplayID n = [s.deviceDescription[@"NSScreenNumber"] unsignedIntValue];
            CFUUIDRef u = CGDisplayCreateUUIDFromDisplayID(n);
            NSString *id = u ? CFBridgingRelease(CFUUIDCreateString(NULL, u)) : nil;
            if (u) CFRelease(u);
            if (![uuid isEqualToString:@"Main"] ? ![id isEqualToString:uuid] : s != NSScreen.screens[0]) continue;
            NSRect f = s.visibleFrame;
            [out addObject:@{@"x": @(f.origin.x), @"y": @(ph - f.origin.y - f.size.height), @"w": @(f.size.width), @"h": @(f.size.height), @"scale": @(s.backingScaleFactor)}];
        }
    }
    return ucu_json(out);
}
