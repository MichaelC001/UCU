// Foreground fallback, used only when the agent explicitly asks for it: some apps accept
// nothing but input to the active app (games, Metal canvases, secure fields). The target
// is brought forward, real HID events are posted, and the caller restores the user's
// front app and pointer right after. Events carry a tag so ucu's own monitors skip them.
#import <AppKit/AppKit.h>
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

// The app that receives the keyboard right now, read from accessibility. Unlike
// NSWorkspace.frontmostApplication it is never stale.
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
    return pid;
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

// Whether the keyboard's holder acts for this app: the app itself, a process inside its
// bundle, or, with the app in front, one of the system's extensions (System Settings shows
// the Software Update extension's password dialog, and that extension has the keyboard).
int ucu_same_app(int pid, int other) {
    UCU_POOL;
    if (pid == other) return 1;
    char a[PROC_PIDPATHINFO_MAXSIZE] = {0}, b[PROC_PIDPATHINFO_MAXSIZE] = {0};
    if (proc_pidpath(pid, a, sizeof(a)) <= 0 || proc_pidpath(other, b, sizeof(b)) <= 0) return 0;
    NSString *path = @(a), *holder = @(b);
    NSRange app = [path rangeOfString:@".app/"];
    if (app.location != NSNotFound && [holder hasPrefix:[path substringToIndex:NSMaxRange(app)]]) return 1;
    return [holder hasPrefix:@"/System/Library/ExtensionKit/Extensions/"] && ucu_frontmost_pid() == pid;
}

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
    // after half a second use the window-server route.
    for (int i = 0; i < 60; i++) {
        if (i % 10 == 0) [app activateWithOptions:NSApplicationActivateAllWindows];
        if (i == 20) {
            uint32_t front = wid ? wid : ucu_front_window_of(pid);
            if (front) ucu_force_front(pid, front);
        }
        if (ucu_same_app(pid, ucu_keyboard_pid())) return 1;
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

void ucu_hid_click(double x, double y, int button, int count) {
    CGPoint p = CGPointMake(x, y);
    BOOL right = button == 1;
    CGMouseButton mb = right ? kCGMouseButtonRight : kCGMouseButtonLeft;
    ucu_hid_post(CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, p, kCGMouseButtonLeft));
    usleep(30000);
    for (int i = 1; i <= MAX(1, MIN(count, 3)); i++) {
        CGEventRef d = CGEventCreateMouseEvent(NULL, right ? kCGEventRightMouseDown : kCGEventLeftMouseDown, p, mb);
        CGEventRef u = CGEventCreateMouseEvent(NULL, right ? kCGEventRightMouseUp : kCGEventLeftMouseUp, p, mb);
        if (d) CGEventSetIntegerValueField(d, kCGMouseEventClickState, i);
        if (u) CGEventSetIntegerValueField(u, kCGMouseEventClickState, i);
        ucu_hid_post(d);
        usleep(30000);
        ucu_hid_post(u);
        usleep(60000);
    }
}

void ucu_hid_scroll(double x, double y, int dx, int dy) {
    ucu_hid_post(CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, CGPointMake(x, y), kCGMouseButtonLeft));
    usleep(30000);
    int steps = ucu_scroll_steps(dx, dy);
    for (int i = 0; i < steps; i++) {
        ucu_hid_post(CGEventCreateScrollWheelEvent2(NULL, kCGScrollEventUnitPixel, 2,
                                                    ucu_scroll_part(dy, steps, i), ucu_scroll_part(dx, steps, i), 0));
        usleep(16000);
    }
}

void ucu_hid_drag(double x1, double y1, double x2, double y2) {
    ucu_hid_post(CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, CGPointMake(x1, y1), kCGMouseButtonLeft));
    usleep(30000);
    ucu_hid_post(CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDown, CGPointMake(x1, y1), kCGMouseButtonLeft));
    usleep(60000);
    for (int i = 1; i <= 24; i++) {
        double t = i / 24.0;
        ucu_hid_post(CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDragged, CGPointMake(x1 + (x2 - x1) * t, y1 + (y2 - y1) * t), kCGMouseButtonLeft));
        usleep(10000);
    }
    ucu_hid_post(CGEventCreateMouseEvent(NULL, kCGEventLeftMouseUp, CGPointMake(x2, y2), kCGMouseButtonLeft));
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

// A shortcut as a keyboard types it: each modifier pressed, the key, the modifiers
// released. A key event that merely carries modifier flags leaves the system believing
// those modifiers are still held (every later key, the user's too, then arrives with
// them: Esc became ⌘Esc).
void ucu_hid_combo(int keycode, uint64_t flags) {
    CGEventFlags held = 0;
    for (int i = 0; i < kUcuModCount; i++)
        if (flags & kUcuMods[i].flag) { held |= kUcuMods[i].flag; ucu_hid_flags(kUcuMods[i].key, held); }
    for (int down = 1; down >= 0; down--) {
        CGEventRef e = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)keycode, down);
        if (e) CGEventSetFlags(e, held);
        ucu_hid_post(e);
        usleep(12000);
    }
    ucu_hid_release(held);
}

// Modifiers the system believes are held.
uint64_t ucu_modifiers_held(void) {
    return CGEventSourceFlagsState(kCGEventSourceStateHIDSystemState) & kUcuModifierMask;
}

// Releases any modifier left held (a safety net after foreground input), each by its own key.
void ucu_release_modifiers(void) { ucu_hid_release(ucu_modifiers_held()); }
