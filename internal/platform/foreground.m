// Foreground fallback, used only when the agent explicitly asks for it: some apps accept
// nothing but input to the active app (games, Metal canvases, secure fields). The target
// is brought forward, real HID events are posted, and the caller restores the user's
// front app and pointer right after. Events carry a tag so ucu's own monitors skip them.
#import <AppKit/AppKit.h>
#import <Carbon/Carbon.h>
#import <libproc.h>
#import "ax_internal.h"
#import "bridge.h"
#import "skylight.h"
#import "util.h"

// Posts a real event, tagged, and releases it. An event that could not be made (NULL) is
// left out.
static void ucu_hid_post(CGEventRef e) {
    if (!e) return;
    CGEventSetIntegerValueField(e, kCGEventSourceUserData, kUCUForegroundEventTag);
    CGEventPost(kCGHIDEventTap, e);
    CFRelease(e);
}

// The app that receives the keyboard right now, read from accessibility, which, unlike
// NSWorkspace.frontmostApplication, is never stale. It names none while Chrome is in front
// with its accessibility off (macOS 27.2, 2026-12-04): the front process by the window
// server answers then, or foreground input would have no app to give the front back to
// (the user's Chrome stayed behind, 2026-12-12).
int ucu_keyboard_pid(void) {
    // Asking accessibility may reach the app itself: one never reached that way is
    // named by the window server, which knows the front process as well.
    int front = ucu_frontmost_pid();
    if (ucu_ax_quiet(front)) return front;
    AXUIElementRef sys = AXUIElementCreateSystemWide();
    CFTypeRef app = NULL;
    pid_t pid = 0;
    if (AXUIElementCopyAttributeValue(sys, kAXFocusedApplicationAttribute, &app) == kAXErrorSuccess && app) {
        AXUIElementGetPid((AXUIElementRef)app, &pid);
        CFRelease(app);
    }
    CFRelease(sys);
    return pid ?: front;
}

// The app whose keys these are, as the window server has it: a panel that takes the keyboard
// without coming forward (Spotlight) counts too, as with accessibility. Asked before each
// character typed in front: it took 1 to 16 ms where accessibility, which may wait for the
// app that is busy with the last key, took up to 98 (macOS 27.2, 2026-12-13).
static int ucu_key_focus_pid(void) { // 0 when it does not tell
    typedef int32_t (*GetFocusFn)(void *psn, uint32_t *more);
    typedef int32_t (*GetPIDFn)(const void *psn, pid_t *pid);
    static GetFocusFn getFocus;
    static GetPIDFn getPID;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        getFocus = (GetFocusFn)ucu_resolve(kUCUSkyLight, "SLPSGetKeyFocusProcess");
        getPID = (GetPIDFn)ucu_resolve(kUCUAppServices, "GetProcessPID");
    });
    uint8_t psn[8] = {0};
    uint32_t more[4] = {0};
    pid_t pid = 0;
    if (getFocus && getPID && getFocus(psn, more) == 0 && getPID(psn, &pid) == 0 && pid > 0) return pid;
    return 0;
}

// Whether keys go to the app. While an app comes forward the window server names for a
// moment the service that draws its window's buttons (ThemeWidgetControlViewService, macOS
// 27.2, 2026-12-13), so accessibility has the last word when it names another app.
int ucu_keys_go_to(int pid) {
    int by = ucu_key_focus_pid();
    return (by && ucu_same_app(pid, by)) || ucu_has_keyboard(pid);
}

// Fallback when an app ignores a normal activation request (Chromium sometimes does):
// make the process front and its window key the way yabai focuses windows (MIT).
static BOOL ucu_force_front(pid_t pid, uint32_t wid) {
    typedef int32_t (*SetFrontFn)(void *psn, uint32_t wid, uint32_t mode);
    static SetFrontFn setFront;
    static UCUPostRecordFn postRecord;
    static UCUPSNForPIDFn getPSN;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        setFront = (SetFrontFn)ucu_resolve(kUCUSkyLight, "_SLPSSetFrontProcessWithOptions");
        postRecord = (UCUPostRecordFn)ucu_resolve(kUCUSkyLight, "SLPSPostEventRecordTo");
        getPSN = (UCUPSNForPIDFn)ucu_resolve(kUCUAppServices, "GetProcessForPID");
    });
    if (!setFront || !postRecord || !getPSN) return NO;
    uint8_t psn[8] = {0};
    if (getPSN(pid, psn) != 0) return NO;
    if (setFront(psn, wid, 0x200 /* kCPSUserGenerated */) != 0) return NO;
    ucu_post_make_key(postRecord, psn, wid);
    return YES;
}

// An open or save panel is the work of a service, one process for each app that shows any.
// The app has a window in the panel's place; the panel's own, as large and in the same spot,
// is the service's and listed off screen. Its keys are given to the service (macOS 27.2,
// 2026-12-13).
static BOOL ucu_is_panel_service(const char *path) {
    return strstr(path, "/com.apple.appkit.xpc.openAndSavePanelService.xpc/") != NULL;
}

// Whether the service shows its panel in a window of the app: in `wid`, or in any for 0.
static BOOL ucu_serves_panel(NSArray *windows, int service, int pid, uint32_t wid) {
    NSMutableSet *panels = [NSMutableSet set], *places = [NSMutableSet set];
    for (NSDictionary *w in windows) {
        int owner = [w[(id)kCGWindowOwnerPID] intValue];
        if (owner == service) [panels addObject:w[(id)kCGWindowBounds]];
        else if (owner == pid && [w[(id)kCGWindowIsOnscreen] boolValue] && (!wid || [w[(id)kCGWindowNumber] unsignedIntValue] == wid))
            [places addObject:w[(id)kCGWindowBounds]];
    }
    return [panels intersectsSet:places];
}

// The process to send the app's keys to: the service while the app's focus is in a panel of
// it, else the app itself. Sent to the app from the background, Command-Shift-G did nothing
// in a save panel; sent to the service, it opened "Go to the folder".
int ucu_keys_pid(int pid, uint32_t *panel) {
    UCU_POOL;
    if (ucu_ax_quiet(pid)) return pid;
    NSArray *windows = CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID));
    NSMutableSet *looked = [NSMutableSet set];
    uint32_t focused = 0;
    for (NSDictionary *w in windows) {
        NSNumber *owner = w[(id)kCGWindowOwnerPID];
        if ([looked containsObject:owner]) continue;
        [looked addObject:owner];
        char path[PROC_PIDPATHINFO_MAXSIZE] = {0};
        if (proc_pidpath(owner.intValue, path, sizeof(path)) <= 0 || !ucu_is_panel_service(path) ||
            !ucu_serves_panel(windows, owner.intValue, pid, 0)) continue;
        if (!focused && !(focused = ucu_ax_focused_window(pid))) return pid;
        if (!ucu_serves_panel(windows, owner.intValue, pid, focused)) continue;
        *panel = focused;
        return owner.intValue;
    }
    return pid;
}

// Whether the keyboard's holder acts for this app: the app itself, a process inside its
// bundle, the service showing its open or save panel, or, with the app in front, one of the
// system's extensions (System Settings shows the Software Update extension's password
// dialog, and that extension has the keyboard).
int ucu_same_app(int pid, int other) {
    UCU_POOL;
    if (pid == other) return 1;
    char a[PROC_PIDPATHINFO_MAXSIZE] = {0}, b[PROC_PIDPATHINFO_MAXSIZE] = {0};
    if (proc_pidpath(pid, a, sizeof(a)) <= 0 || proc_pidpath(other, b, sizeof(b)) <= 0) return 0;
    if (!strcmp(a, b)) return 0; // the app opened a second time: text went on into the user's one
    if (ucu_is_panel_service(b))
        return ucu_serves_panel(CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID)), other, pid, 0);
    NSString *path = @(a), *holder = @(b);
    NSRange app = [path rangeOfString:@".app/"];
    if (app.location != NSNotFound && [holder hasPrefix:[path substringToIndex:NSMaxRange(app)]]) return 1;
    return [holder hasPrefix:@"/System/Library/ExtensionKit/Extensions/"] && ucu_frontmost_pid() == pid;
}

int ucu_has_keyboard(int pid) { return ucu_same_app(pid, ucu_keyboard_pid()); }

// The app's frontmost window on screen, or 0: the one it comes back with when no window
// is named (the user's app, given back after foreground input).
static uint32_t ucu_front_window_of(pid_t pid) {
    NSArray *list = CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID));
    for (NSDictionary *w in list)
        if ([w[(id)kCGWindowOwnerPID] intValue] == pid && [w[(id)kCGWindowLayer] intValue] == 0) return [w[(id)kCGWindowNumber] unsignedIntValue];
    return 0;
}

int ucu_activate(int pid, uint32_t wid, char **err) {
    UCU_POOL;
    NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
    if (!app) { ucu_set_err(err, @"app is not running"); return 0; }
    ucu_key_forget(pid);
    if (wid && !ucu_ax_quiet(pid)) {
        AXUIElementRef ax = AXUIElementCreateApplication(pid);
        AXUIElementRef win = ucu_window_element(ax, wid);
        CFRelease(ax);
        if (win) {
            AXUIElementSetAttributeValue(win, kAXMainAttribute, kCFBooleanTrue);
            AXUIElementPerformAction(win, kAXRaiseAction);
            CFRelease(win);
        }
    }
    // Activation right after another app took the front can be ignored; ask again, and
    // after half a second use the window-server route. When a specific window is named,
    // leave the app's other windows where they are so they do not cover a cross-window
    // drop target (Finder's other window covered EvalDrop, 2026-12-18).
    NSApplicationActivationOptions opts = wid ? 0 : NSApplicationActivateAllWindows;
    for (int i = 0; i < 60; i++) {
        if (i % 10 == 0) [app activateWithOptions:opts];
        if (i == 20) {
            uint32_t front = wid ? wid : ucu_front_window_of(pid);
            if (front) ucu_force_front(pid, front);
        }
        if (ucu_has_keyboard(pid)) return 1;
        usleep(25000);
    }
    char holder[PROC_PIDPATHINFO_MAXSIZE] = {0};
    int kb = ucu_keyboard_pid();
    proc_pidpath(kb, holder, sizeof(holder));
    NSRunningApplication *front = NSWorkspace.sharedWorkspace.frontmostApplication;
    ucu_set_err(err, [NSString stringWithFormat:@"the app did not come to the front (the keyboard is with %d %s; in front is %d %@)", kb, holder, front.processIdentifier, front.localizedName]);
    return 0;
}

void ucu_mouse_location(double *x, double *y) {
    CGEventRef e = CGEventCreate(NULL);
    CGPoint p;
    if (e) {
        p = CGEventGetLocation(e);
        CFRelease(e);
    } else { // AppKit's, measured from the bottom
        NSPoint m = NSEvent.mouseLocation;
        p = CGPointMake(m.x, ucu_primary_height() - m.y);
    }
    *x = p.x;
    *y = p.y;
}

void ucu_mouse_warp(double x, double y) {
    CGWarpMouseCursorPosition(CGPointMake(x, y));
    CGAssociateMouseAndMouseCursorPosition(true);
}

// Moves the real pointer to a point and leaves it there, arriving in a few steps like a
// hand does: apps and web pages start hover effects on pointer movement, not on a jump.
void ucu_hid_move(double x, double y) {
    CGPoint from;
    ucu_mouse_location(&from.x, &from.y);
    for (int i = 1; i <= 8; i++) {
        CGPoint p = CGPointMake(from.x + (x - from.x) * i / 8.0, from.y + (y - from.y) * i / 8.0);
        ucu_hid_post(CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, p, kCGMouseButtonLeft));
        usleep(12000);
    }
}

int ucu_window_of(int pid, uint32_t wid) {
    UCU_POOL;
    return [ucu_window_info(wid)[(__bridge NSString *)kCGWindowOwnerPID] intValue] == pid;
}

int ucu_window_frame(int pid, uint32_t wid, double *x, double *y, double *w, double *h) {
    UCU_POOL;
    NSDictionary *info = ucu_window_info(wid);
    if (!info || [info[(__bridge NSString *)kCGWindowOwnerPID] intValue] != pid) return 0;
    CGRect r;
    if (!CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)info[(id)kCGWindowBounds], &r)) return 0;
    *x = r.origin.x;
    *y = r.origin.y;
    *w = r.size.width;
    *h = r.size.height;
    return 1;
}

int ucu_secure_entry(void) { return IsSecureEventInputEnabled(); }

void ucu_place_pointer(double x, double y) {
    ucu_hid_post(CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, CGPointMake(x, y), kCGMouseButtonLeft));
    usleep(30000);
}

void ucu_hid_click(double x, double y, int button, int nth) {
    CGPoint p = CGPointMake(x, y);
    BOOL right = button == 1;
    CGMouseButton mb = right ? kCGMouseButtonRight : kCGMouseButtonLeft;
    CGEventRef d = CGEventCreateMouseEvent(NULL, right ? kCGEventRightMouseDown : kCGEventLeftMouseDown, p, mb);
    CGEventRef u = CGEventCreateMouseEvent(NULL, right ? kCGEventRightMouseUp : kCGEventLeftMouseUp, p, mb);
    if (d) CGEventSetIntegerValueField(d, kCGMouseEventClickState, MAX(1, nth));
    if (u) CGEventSetIntegerValueField(u, kCGMouseEventClickState, MAX(1, nth));
    ucu_hid_post(d);
    usleep(30000);
    ucu_hid_post(u);
    usleep(60000);
}

void ucu_hid_scroll(int dx, int dy, uintptr_t guard) {
    int steps = ucu_scroll_steps(dx, dy);
    for (int i = 0; i < steps; i++) {
        if (!ucu_before_send(guard, i)) return;
        ucu_hid_post(CGEventCreateScrollWheelEvent2(NULL, kCGScrollEventUnitPixel, 2,
                                                    ucu_scroll_part(dy, steps, i), ucu_scroll_part(dx, steps, i), 0));
        usleep(16000);
    }
}

static const CGEventFlags kUcuModifierMask = kCGEventFlagMaskCommand | kCGEventFlagMaskShift |
    kCGEventFlagMaskAlternate | kCGEventFlagMaskControl | kCGEventFlagMaskSecondaryFn;

// The modifier keys a shortcut presses (the left ones), in the order it presses them.
static const struct { CGEventFlags flag; CGKeyCode key; } kUcuMods[] = {
    {kCGEventFlagMaskCommand, 55}, {kCGEventFlagMaskShift, 56}, {kCGEventFlagMaskAlternate, 58},
    {kCGEventFlagMaskControl, 59}, {kCGEventFlagMaskSecondaryFn, 63},
};
static const int kUcuModCount = sizeof(kUcuMods) / sizeof(kUcuMods[0]);

static void ucu_hid_flags(CGKeyCode key, CGEventFlags flags) {
    CGEventRef e = CGEventCreateKeyboardEvent(NULL, key, true);
    if (e) {
        CGEventSetType(e, kCGEventFlagsChanged);
        CGEventSetFlags(e, flags);
    }
    ucu_hid_post(e);
    usleep(8000);
}

// Lets go of each modifier in `held`, the last pressed first.
static void ucu_hid_release(CGEventFlags held) {
    for (int i = kUcuModCount - 1; i >= 0; i--)
        if (held & kUcuMods[i].flag) { held &= ~kUcuMods[i].flag; ucu_hid_flags(kUcuMods[i].key, held); }
}

// A press with the real pointer: down at the first point, through the others at their
// times (seconds after the press), up at `up`. Modifiers are pressed before the button and
// let go after it, each by its own key, as a hand does.
void ucu_hid_path(const double *xs, const double *ys, const double *ts, int n, double up, int button, uint64_t flags, uintptr_t guard) {
    if (n < 1) return;
    BOOL right = button == 1;
    CGMouseButton mb = right ? kCGMouseButtonRight : kCGMouseButtonLeft;
    __block CGEventFlags held = 0;
    void (^post)(CGEventType, double, double) = ^(CGEventType type, double px, double py) {
        CGEventRef e = CGEventCreateMouseEvent(NULL, type, CGPointMake(px, py), mb);
        if (e) {
            CGEventSetFlags(e, held);
            CGEventSetIntegerValueField(e, kCGMouseEventClickState, 1);
        }
        ucu_hid_post(e);
    };
    for (int i = 0; i < kUcuModCount; i++)
        if (flags & kUcuMods[i].flag) { held |= kUcuMods[i].flag; ucu_hid_flags(kUcuMods[i].key, held); }
    if (ucu_before_send(guard, 0) <= 0) { ucu_hid_release(held); return; }
    uint64_t t0 = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
    post(right ? kCGEventRightMouseDown : kCGEventLeftMouseDown, xs[0], ys[0]);
    int status = 1;
    int last = n - 1;
    for (int i = 1; i < n; i++) {
        ucu_sleep_until(t0, ts[i]);
        int ok = ucu_before_send(guard, i);
        if (ok <= 0) { status = ok; last = i - 1; up = 0; break; }
        post(right ? kCGEventRightMouseDragged : kCGEventLeftMouseDragged, xs[i], ys[i]);
    }
    if (status > 0) {
        ucu_sleep_until(t0, up);
        int ok = ucu_before_send(guard, n);
        if (ok <= 0) status = ok;
    }
    if (status < 0 && n > 1) {
        // Retreat to the start point before releasing so a cancelled drag never drops on the target.
        post(right ? kCGEventRightMouseDragged : kCGEventLeftMouseDragged, xs[0], ys[0]);
        post(right ? kCGEventRightMouseUp : kCGEventLeftMouseUp, xs[0], ys[0]);
    } else if (status == 0) {
        // The user took over focus or the pointer: release at the pointer's current real position.
        CGEventRef cur = CGEventCreate(NULL);
        CGPoint at = cur ? CGEventGetLocation(cur) : CGPointMake(xs[last], ys[last]);
        if (cur) CFRelease(cur);
        post(right ? kCGEventRightMouseUp : kCGEventLeftMouseUp, at.x, at.y);
    } else {
        post(right ? kCGEventRightMouseUp : kCGEventLeftMouseUp, xs[last], ys[last]);
    }
    ucu_hid_release(held);
}

// A shortcut as a keyboard types it: each modifier pressed, the key, the modifiers
// released. A key event that merely carries modifier flags leaves the system believing
// those modifiers are still held (every later key, the user's too, then arrives with
// them: Esc became ⌘Esc).
// types is the character the key types, or 0 (see ucu_key_event).
void ucu_hid_combo(int keycode, uint64_t flags, uint16_t types) {
    CGEventFlags held = 0;
    for (int i = 0; i < kUcuModCount; i++)
        if (flags & kUcuMods[i].flag) { held |= kUcuMods[i].flag; ucu_hid_flags(kUcuMods[i].key, held); }
    for (int down = 1; down >= 0; down--) {
        CGEventRef e = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)keycode, down);
        if (e) CGEventSetFlags(e, held);
        if (e && types) CGEventKeyboardSetUnicodeString(e, 1, &types);
        ucu_hid_post(e);
        usleep(12000);
    }
    ucu_hid_release(held);
}

// Our real keys go to one app only, for as long as this lasts. Asking who has the keyboard
// before each key leaves a moment between the answer and the key: when the user switched in
// it, one or two characters reached their window (3 of 20 times, 2026-12-13). The system
// marks each event with the process it is about to be given to, and a key of ours marked for
// another app is kept back there.
static _Atomic int gKeysFor, gKeysKept, gInterrupted;
int ucu_interrupted(void) { return gInterrupted; }
static CFMachPortRef gKeyTap;

static CGEventRef ucu_key_tap(CGEventTapProxy proxy, CGEventType type, CGEventRef e, void *info) {
    if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
        if (gKeyTap) CGEventTapEnable(gKeyTap, true);
        return e;
    }
    if (CGEventGetIntegerValueField(e, kCGEventSourceUserData) != kUCUForegroundEventTag) {
        // The user's, not what UCU sends another app in the background meanwhile.
        if (CGEventGetIntegerValueField(e, kCGEventSourceUnixProcessID) != getpid()) gInterrupted = 1;
        return e;
    }
    if (type != kCGEventKeyDown && type != kCGEventKeyUp) return e;
    int to = (int)CGEventGetIntegerValueField(e, kCGEventTargetUnixProcessID);
    if (ucu_same_app(gKeysFor, to)) return e;
    if (type == kCGEventKeyDown) gKeysKept++;
    return NULL;
}

void ucu_keys_only_to(int pid) {
    gKeysFor = pid;
    gKeysKept = gInterrupted = 0;
    CFMachPortRef tap = CGEventTapCreate(kCGAnnotatedSessionEventTap, kCGHeadInsertEventTap, kCGEventTapOptionDefault,
                                         CGEventMaskBit(kCGEventKeyDown) | CGEventMaskBit(kCGEventKeyUp) |
                                         CGEventMaskBit(kCGEventLeftMouseDown) | CGEventMaskBit(kCGEventRightMouseDown) |
                                         CGEventMaskBit(kCGEventScrollWheel), ucu_key_tap, NULL);
    if (!tap) return; // the check before each key remains
    gKeyTap = tap;
    dispatch_semaphore_t ready = dispatch_semaphore_create(0);
    [NSThread detachNewThreadWithBlock:^{
        CFRunLoopSourceRef source = CFMachPortCreateRunLoopSource(NULL, tap, 0);
        CFRunLoopAddSource(CFRunLoopGetCurrent(), source, kCFRunLoopDefaultMode);
        dispatch_semaphore_signal(ready);
        CFRunLoopRun(); // until the tap is invalidated, its only source
        CFRelease(source);
        CFRelease(tap);
    }];
    dispatch_semaphore_wait(ready, DISPATCH_TIME_FOREVER);
}

void ucu_keys_to_any(void) {
    if (!gKeyTap) return;
    CFMachPortRef tap = gKeyTap;
    gKeyTap = NULL;
    CFMachPortInvalidate(tap);
}

int ucu_keys_kept(void) { return gKeysKept; }

// Modifiers the system believes are held.
uint64_t ucu_modifiers_held(void) {
    return CGEventSourceFlagsState(kCGEventSourceStateHIDSystemState) & kUcuModifierMask;
}

// Releases any modifier left held (a safety net after foreground input), each by its own key.
void ucu_release_modifiers(void) { ucu_hid_release(ucu_modifiers_held()); }
