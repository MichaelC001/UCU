// Background input routed to one process. Nothing here posts to the global HID tap,
// so the user's pointer, keyboard focus and frontmost app stay untouched.
//
// Pointer events follow the SkyLight recipe from mac-computer-use (MIT), derived from
// Cua Driver (MIT): events carry pid/window routing fields and go out through the private
// SkyLight channel only, which reaches AppKit, Chromium, Electron and Catalyst alike
// (adding the public per-pid channel makes AppKit see every event twice). Unlike both
// references, a gesture does not come with a synthetic "focused" record: measured with and
// without it, gestures land the same, and leaving activation state alone keeps the user's
// key window and input method untouched. Web content is the exception: Chromium hands a
// single click to a page only in its key window, so the target process alone is told its
// window is key until the agent has left that window alone for 30 seconds (ucu_key_hold).
// Key presses take the same private channel: WebKit pages drop keys posted to an inactive
// app through the public per-pid one (measured on macOS 27), and AppKit, SwiftUI, Chromium
// and Electron take them alike. Text in key events stays on the public channel, the one
// WebKit takes it from.
#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#import "ax_internal.h"
#import "bridge.h"
#import "skylight.h"
#import "util.h"

typedef void (*SLPostToPidFn)(pid_t, CGEventRef);
typedef void (*SLSetIntFn)(CGEventRef, uint32_t, int64_t);
typedef void (*SLSetWindowLocFn)(CGEventRef, CGPoint);

static struct {
    SLPostToPidFn post;
    SLSetIntFn setInt;
    SLSetWindowLocFn setLoc;
    UCUPostRecordFn postRecord;
    UCUPSNForPIDFn psnForPID;
} SL;

static NSLock *ucu_input_lock;

// A window that was told it is the key window, for an agent working in it (see ucu_key_hold).
@interface UCUKeyHold : NSObject
@property(nonatomic) pid_t pid;
@property(nonatomic) NSData *psn;
@property(nonatomic) CFTimeInterval touched;
@property(nonatomic) BOOL keyed; // also made the key window, for menu key equivalents
@end
@implementation UCUKeyHold
@end

static NSMutableDictionary<NSNumber *, UCUKeyHold *> *gKeyHolds; // by window id
static NSLock *gKeyLock;

static void ucu_sl_load(void) {
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        ucu_input_lock = [NSLock new];
        gKeyLock = [NSLock new];
        gKeyHolds = [NSMutableDictionary dictionary];
        SL.post = (SLPostToPidFn)ucu_resolve(kUCUSkyLight, "SLEventPostToPid");
        SL.setInt = (SLSetIntFn)ucu_resolve(kUCUSkyLight, "SLEventSetIntegerValueField");
        SL.setLoc = (SLSetWindowLocFn)ucu_resolve(kUCUSkyLight, "CGEventSetWindowLocation");
        SL.postRecord = (UCUPostRecordFn)ucu_resolve(kUCUSkyLight, "SLPSPostEventRecordTo");
        SL.psnForPID = (UCUPSNForPIDFn)ucu_resolve(kUCUAppServices, "GetProcessForPID");
    });
}

int ucu_skylight_available(void) {
    ucu_sl_load();
    return SL.post && SL.setInt && SL.setLoc;
}

// Raw CGEvent fields used for routing.
enum { F_PHASE = 0, F_CLICK_STATE = 1, F_BUTTON = 3, F_SUBTYPE = 7, F_TARGET_PID = 40,
       F_WINDOW = 51, F_CLICK_GROUP = 58, F_WINDOW_UNDER = 91, F_WINDOW_HANDLING = 92 };

// One gesture at a time, so concurrent sessions never interleave events.
static BOOL ucu_begin_gesture(char **err) {
    if (!ucu_skylight_available()) { ucu_set_err(err, @"SkyLight event routing is unavailable on this macOS"); return NO; }
    [ucu_input_lock lock];
    return YES;
}

static void ucu_end_gesture(void) {
    usleep(30000);
    [ucu_input_lock unlock];
}

// Stamps a mouse event with its routing and posts it to the process. An event that could
// not be made (NULL) is left out.
static void ucu_post_stamped(CGEventRef e, pid_t pid, uint32_t wid, CGPoint local,
                             int64_t phase, int64_t clickState, int64_t button, int64_t group) {
    if (!e) return;
    SL.setInt(e, F_PHASE, phase);
    SL.setInt(e, F_CLICK_STATE, clickState);
    SL.setInt(e, F_BUTTON, button);
    SL.setInt(e, F_SUBTYPE, 3);
    SL.setInt(e, F_TARGET_PID, pid);
    SL.setInt(e, F_WINDOW, wid);
    SL.setInt(e, F_CLICK_GROUP, group);
    SL.setInt(e, F_WINDOW_UNDER, wid);
    SL.setInt(e, F_WINDOW_HANDLING, wid);
    SL.setLoc(e, local);
    SL.post(pid, e); // one channel only: AppKit accepts both and would see every event twice
}

static CGEventRef ucu_mouse(CGEventSourceRef src, CGEventType type, CGPoint p, CGMouseButton b) {
    CGEventRef e = CGEventCreateMouseEvent(src, type, p, b);
    if (e) CGEventSetFlags(e, 0); // never inherit modifiers the user is holding
    return e;
}

static int64_t ucu_group_id(void) { return (int64_t)(clock_gettime_nsec_np(CLOCK_UPTIME_RAW) % 1000000000); }

// The record that tells a process one of its windows gained or lost focus.
enum { kFocusRecord = 0x0D, kFocusStateAt = 0x8A, kFocusGained = 0x01, kFocusLost = 0x02 };

// Tells a process that its window is, or is no longer, the key window. Nothing is
// raised or activated, and no other process hears of it: the user's own window stays key
// and keeps the keyboard.
static void ucu_tell_key(const uint8_t *psn, uint32_t wid, BOOL key) {
    uint8_t r[kUCURecordSize] = {0};
    r[kUCURecordSizeAt] = kUCURecordSize;
    r[kUCURecordKindAt] = kFocusRecord;
    memcpy(r + kUCURecordWindowAt, &wid, sizeof(wid));
    r[kFocusStateAt] = key ? kFocusGained : kFocusLost;
    SL.postRecord(psn, r);
}

// Chromium hands a click to the page only in a window it takes for the key window: in
// any other the page sees nothing of a single click (a double click gets through). So
// for web content the target is told its window is key. It stays so while the agent
// works in that window: a page that shows a list while a field has focus closes it the
// moment the window stops being key, before the agent can choose from it. The window
// is told otherwise once the agent has left it alone for a while.
static const CFTimeInterval kKeyHold = 30;

// Ends a hold. A window whose app the user has since brought forward is theirs: it is
// left as it is.
static void ucu_key_end(NSNumber *wid) {
    UCUKeyHold *h = gKeyHolds[wid];
    if (!h) return;
    [gKeyHolds removeObjectForKey:wid];
    // Told of any of its windows, an app takes itself for inactive: 30 s after the agent went
    // from one Finder window to another, shortcuts in the second did nothing (4 of 10 runs,
    // macOS 27.2, 2026-12-14). The window that came after has taken the focus from this one.
    for (UCUKeyHold *other in gKeyHolds.allValues)
        if (other.pid == h.pid) return;
    if (ucu_frontmost_pid() != h.pid) ucu_tell_key(h.psn.bytes, wid.unsignedIntValue, NO);
}

static void ucu_key_start_sweeping(void) {
    static dispatch_source_t timer;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        // Once the user had the app in front, it keeps no key window of ours.
        [NSWorkspace.sharedWorkspace.notificationCenter
            addObserverForName:NSWorkspaceDidActivateApplicationNotification object:nil queue:nil usingBlock:^(NSNotification *n) {
                ucu_key_forget([(NSRunningApplication *)n.userInfo[NSWorkspaceApplicationKey] processIdentifier]);
            }];
        timer = dispatch_source_create(DISPATCH_SOURCE_TYPE_TIMER, 0, 0, dispatch_get_global_queue(QOS_CLASS_UTILITY, 0));
        dispatch_source_set_timer(timer, dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC), 2 * NSEC_PER_SEC, NSEC_PER_SEC / 2);
        dispatch_source_set_event_handler(timer, ^{
            [gKeyLock lock];
            CFTimeInterval now = CACurrentMediaTime();
            for (NSNumber *wid in gKeyHolds.allKeys)
                if (now - gKeyHolds[wid].touched > kKeyHold) ucu_key_end(wid);
            [gKeyLock unlock];
        });
        dispatch_resume(timer);
    });
}

// Makes the window key in its app's eyes, or keeps it so. Told only that it has focus, an
// app takes itself for active but keeps no key window; with makeKey it is also made its key
// window, which a command in its menu acts on (Select All, Copy: measured on macOS 27).
// Returns whether it was told so before this.
static BOOL ucu_key_hold(pid_t pid, uint32_t wid, BOOL makeKey) {
    if (!SL.postRecord || !SL.psnForPID || !wid) return NO;
    [gKeyLock lock];
    UCUKeyHold *h = gKeyHolds[@(wid)];
    BOOL held = h != nil, fresh = NO;
    if (!h && ucu_frontmost_pid() != pid) { // in front, its key window is the user's
        uint8_t psn[8] = {0};
        if (SL.psnForPID(pid, psn) == 0) {
            h = [UCUKeyHold new];
            h.pid = pid;
            h.psn = [NSData dataWithBytes:psn length:sizeof(psn)];
            gKeyHolds[@(wid)] = h;
            ucu_tell_key(psn, wid, YES);
            fresh = YES;
        }
    }
    h.touched = CACurrentMediaTime();
    if (makeKey && h && !h.keyed) {
        ucu_post_make_key(SL.postRecord, h.psn.bytes, wid);
        h.keyed = YES;
        fresh = YES;
    }
    [gKeyLock unlock];
    if (fresh) {
        ucu_key_start_sweeping();
        usleep(12000); // the page learns of the focus before the press arrives
    }
    return held;
}

// Makes the window its app's key window until the agent has left it alone for a while: a
// key combination with Command is a command in the app's menu, which a background app
// carries out only in its key window.
void ucu_key_window(int pid, uint32_t wid) {
    UCU_POOL;
    ucu_sl_load();
    ucu_key_hold(pid, wid, YES);
}

// The agent is still working in this window: a hold on it lasts on.
void ucu_key_touch(uint32_t wid) {
    UCU_POOL;
    ucu_sl_load();
    [gKeyLock lock];
    gKeyHolds[@(wid)].touched = CACurrentMediaTime();
    [gKeyLock unlock];
}

// Forgets the holds on the app's windows without telling it: the app is being brought
// forward, and once it is sent back it keeps no key window of ours (measured 2026-12-04:
// after a foreground drag in TextEdit, background drags selected nothing until the window
// was made key again).
void ucu_key_forget(int pid) {
    UCU_POOL;
    ucu_sl_load();
    [gKeyLock lock];
    for (NSNumber *wid in gKeyHolds.allKeys)
        if (gKeyHolds[wid].pid == pid) [gKeyHolds removeObjectForKey:wid];
    [gKeyLock unlock];
}

// Ends every hold: the daemon is leaving.
void ucu_key_release_all(void) {
    UCU_POOL;
    ucu_sl_load();
    [gKeyLock lock];
    for (NSNumber *wid in gKeyHolds.allKeys) ucu_key_end(wid);
    [gKeyLock unlock];
}

// Ends every hold on pid so the app sees itself as inactive again. A Chromium window made
// without focus while its app still takes itself for active, off any shown desktop, is
// never accepted as its main or key window afterwards (Chrome 154, macOS 27.2, 2026-12-19).
void ucu_key_release_pid(int pid) {
    if (pid <= 0) return;
    UCU_POOL;
    ucu_sl_load();
    BOOL released = NO;
    [gKeyLock lock];
    for (NSNumber *wid in gKeyHolds.allKeys) {
        if (gKeyHolds[wid].pid == pid) {
            ucu_key_end(wid);
            released = YES;
        }
    }
    [gKeyLock unlock];
    if (!released || ucu_frontmost_pid() == pid) return;
    if (ucu_ax_quiet(pid)) {
        usleep(60000);
        return;
    }
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    AXUIElementSetMessagingTimeout(app, 0.25);
    for (int i = 0; i < 20; i++) {
        if (![ucu_attr(app, kAXFrontmostAttribute) boolValue]) break;
        usleep(15000);
    }
    CFRelease(app);
}

// The first press in a Chromium page's window without its app's keys is lost, so one goes
// outside the window before it. Once the window had that one, it only needs the keys back when
// another window of the app got them since. WebKit takes the first press as soon as the window
// is its app's key window: there the press outside, which comes late, had the real one taken
// for a press that only brings the window forward (9 of 24 new windows lost their first click,
// macOS 27.2, 2026-12-13). Gives the window the keys; returns whether it needs one.
static BOOL ucu_wants_primer(int pid, uint32_t wid, uint32_t shown) {
    BOOL held = ucu_key_hold(pid, wid, YES);
    BOOL here = ucu_frontmost_pid() != pid && !ucu_ax_keys_to(pid, shown, 1);
    if (!ucu_chromium(pid)) {
        for (int i = 0; here && i < 20 && ucu_ax_focused_window(pid) != shown; i++) usleep(15000);
        return NO;
    }
    return !(held && here && ucu_ax_focused_window(pid) == shown);
}

// Off-window down/up satisfies Chromium's user-activation gate without hitting the page. The
// system holds it back for half a second and the page gets it then: coming later than the
// click, it broke up double clicks (macOS 27.2, 2026-12-12). whole waits for that.
static void ucu_primer(int pid, uint32_t wid, CGEventSourceRef src, int64_t group, BOOL whole) {
    const CGPoint off = CGPointMake(-1, -1);
    CGEventRef down = ucu_mouse(src, kCGEventLeftMouseDown, off, kCGMouseButtonLeft);
    CGEventRef up = ucu_mouse(src, kCGEventLeftMouseUp, off, kCGMouseButtonLeft);
    ucu_post_stamped(down, pid, wid, off, 1, 1, 0, group);
    usleep(1000);
    ucu_post_stamped(up, pid, wid, off, 2, 1, 0, group);
    if (down) CFRelease(down);
    if (up) CFRelease(up);
    usleep(whole ? 600000 : 100000);
}

int ucu_mouse_click(int pid, uint32_t wid, double x, double y, double wx, double wy,
                    int button, int count, int primer, int key, uintptr_t guard, char **err) {
    UCU_POOL;
    if (!ucu_begin_gesture(err)) return 0;
    CGPoint screen = CGPointMake(x, y), local = CGPointMake(wx, wy);
    int n = MAX(1, MIN(count, 3));
    uint32_t shown = wid;
    wid = ucu_input_window(pid, wid, &local);
    if (primer) primer = ucu_wants_primer(pid, wid, shown);
    else if (key) ucu_key_hold(pid, wid, YES); // see ucu_mouse_path: a table selected nothing either
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    int64_t group = ucu_group_id();
    BOOL right = button == 1;
    CGMouseButton mb = right ? kCGMouseButtonRight : kCGMouseButtonLeft;
    CGEventType down = right ? kCGEventRightMouseDown : kCGEventLeftMouseDown;
    CGEventType up = right ? kCGEventRightMouseUp : kCGEventLeftMouseUp;

    // A leading move primes AppKit's cursor tracking so the down hit-tests the right view.
    CGEventRef move = ucu_mouse(src, kCGEventMouseMoved, screen, kCGMouseButtonLeft);
    ucu_post_stamped(move, pid, wid, local, 2, 0, 0, group);
    if (move) CFRelease(move);
    usleep(15000);

    if (primer && !right && ucu_before_send(guard, 0)) ucu_primer(pid, wid, src, group, n > 1);

    for (int i = 1; i <= n; i++) {
        if (!ucu_before_send(guard, i)) break;
        CGEventRef d = ucu_mouse(src, down, screen, mb);
        CGEventRef u = ucu_mouse(src, up, screen, mb);
        ucu_post_stamped(d, pid, wid, local, 3, i, right ? 1 : 0, group);
        usleep(30000); // NSButton's tracking loop must see the down before the up
        ucu_post_stamped(u, pid, wid, local, 3, i, right ? 1 : 0, group);
        if (d) CFRelease(d);
        if (u) CFRelease(u);
        if (i < n) usleep(80000);
    }
    if (src) CFRelease(src);
    ucu_end_gesture();
    return 1;
}

int ucu_scroll(int pid, uint32_t wid, double x, double y, double wx, double wy,
               int dx, int dy, uintptr_t guard, char **err) {
    UCU_POOL;
    if (!ucu_begin_gesture(err)) return 0;
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGPoint screen = CGPointMake(x, y), local = CGPointMake(wx, wy);
    wid = ucu_input_window(pid, wid, &local);
    int steps = ucu_scroll_steps(dx, dy);
    for (int i = 0; i < steps; i++) {
        if (!ucu_before_send(guard, i)) break;
        CGEventRef e = CGEventCreateScrollWheelEvent2(src, kCGScrollEventUnitPixel, 2,
                                                      ucu_scroll_part(dy, steps, i), ucu_scroll_part(dx, steps, i), 0);
        if (!e) continue;
        CGEventSetFlags(e, 0);
        CGEventSetLocation(e, screen);
        SL.setInt(e, F_TARGET_PID, pid);
        SL.setInt(e, F_WINDOW, wid);
        SL.setInt(e, F_WINDOW_UNDER, wid);
        SL.setInt(e, F_WINDOW_HANDLING, wid);
        SL.setLoc(e, local);
        SL.post(pid, e);
        CFRelease(e);
        usleep(16000);
    }
    if (src) CFRelease(src);
    ucu_end_gesture();
    return 1;
}

// Sleeps until `at` seconds after t0 (uptime nanoseconds), so a path keeps its pace however
// long posting takes.
void ucu_sleep_until(uint64_t t0, double at) {
    uint64_t due = t0 + (uint64_t)(at * 1e9), now = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
    if (due > now) usleep((useconds_t)((due - now) / 1000));
}

int ucu_mouse_path(int pid, uint32_t wid, const double *xs, const double *ys, const double *ts, int n,
                   double up, double win_x, double win_y, int button, uint64_t flags, int primer, int key, uintptr_t guard, char **err) {
    UCU_POOL;
    if (n < 1) { ucu_set_err(err, @"no points"); return 0; }
    if (!ucu_begin_gesture(err)) return 0;
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    int64_t group = ucu_group_id();
    CGPoint shift = CGPointZero;
    uint32_t shown = wid;
    wid = ucu_input_window(pid, wid, &shift);
    if (primer) primer = ucu_wants_primer(pid, wid, shown);
    // A view takes a press in a window that is not key only if it accepts the first mouse,
    // which a text view does not: its text was not selected (measured on macOS 27).
    if (key) ucu_key_hold(pid, wid, YES);
    BOOL right = button == 1;
    CGMouseButton mb = right ? kCGMouseButtonRight : kCGMouseButtonLeft;
    void (^post)(CGEventType, double, double, int64_t) = ^(CGEventType type, double px, double py, int64_t clicks) {
        CGEventRef e = ucu_mouse(src, type, CGPointMake(px, py), mb);
        if (e && type != kCGEventMouseMoved) CGEventSetFlags(e, (CGEventFlags)flags);
        ucu_post_stamped(e, pid, wid, CGPointMake(px - win_x + shift.x, py - win_y + shift.y), 3, clicks, right ? 1 : 0, group);
        if (e) CFRelease(e);
    };
    post(kCGEventMouseMoved, xs[0], ys[0], 1);
    usleep(15000);
    if (primer && !right && ucu_before_send(guard, 0) > 0) ucu_primer(pid, wid, src, group, YES);
    if (ucu_before_send(guard, 0) <= 0) {
        if (src) CFRelease(src);
        ucu_end_gesture();
        return 0;
    }
    uint64_t t0 = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
    post(right ? kCGEventRightMouseDown : kCGEventLeftMouseDown, xs[0], ys[0], 1);
    BOOL aborted = NO;
    for (int i = 1; i < n; i++) {
        ucu_sleep_until(t0, ts[i]);
        if (ucu_before_send(guard, i) <= 0) { aborted = YES; up = 0; break; }
        post(right ? kCGEventRightMouseDragged : kCGEventLeftMouseDragged, xs[i], ys[i], 1);
    }
    if (!aborted) {
        ucu_sleep_until(t0, up);
        if (ucu_before_send(guard, n) <= 0) aborted = YES;
    }
    if (aborted && n > 1) {
        // Move back to the start point before releasing so a cancelled drag never drops on the target.
        post(right ? kCGEventRightMouseDragged : kCGEventLeftMouseDragged, xs[0], ys[0], 1);
        post(right ? kCGEventRightMouseUp : kCGEventLeftMouseUp, xs[0], ys[0], 1);
    } else {
        post(right ? kCGEventRightMouseUp : kCGEventLeftMouseUp, xs[n - 1], ys[n - 1], 1);
    }
    if (n > 1) usleep(60000); // what is dropped is taken before anything else comes
    if (src) CFRelease(src);
    ucu_end_gesture();
    return 1;
}

// ucu_post_key sends a key press to one process through the private channel, or the
// public one where SkyLight is missing.
static void ucu_post_key(pid_t pid, CGEventRef e) {
    ucu_sl_load();
    if (SL.post && SL.setInt) {
        SL.setInt(e, F_TARGET_PID, pid);
        SL.post(pid, e);
    } else {
        CGEventPostToPid(pid, e);
    }
}

// Where keys for the app go now (ucu_keys_pid). Looked up for a press, not for its release,
// and again after a while, as a key may open a panel or close it.
int ucu_prepare_key(int pid) {
    UCU_POOL;
    static NSLock *lock;
    static int app, to;
    static CFTimeInterval at;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ lock = [NSLock new]; });
    [lock lock];
    if (app != pid || CACurrentMediaTime() - at > 0.02) {
        app = pid;
        uint32_t panel = 0;
        to = ucu_keys_pid(pid, &panel);
        ucu_sl_load();
        if (panel && !ucu_key_hold(pid, panel, YES)) usleep(150000); // else the first key did nothing
        at = CACurrentMediaTime();
    }
    int found = to;
    [lock unlock];
    return found;
}

// types is the character the key types, 0 for none. Said outright, the input method the user
// has on leaves it alone; a key alone began a word of Pinyin in an app in front (WeChat's
// input method, macOS 27.2, 2026-12-13).
void ucu_key_event(int pid, int keycode, uint64_t flags, int down, uint16_t types) {
    UCU_POOL;
    CGEventRef e = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)keycode, down != 0);
    if (!e) return;
    CGEventSetFlags(e, (CGEventFlags)flags);
    if (types) CGEventKeyboardSetUnicodeString(e, 1, &types);
    ucu_post_key(pid, e);
    CFRelease(e);
}

void ucu_unicode_event(int pid, const uint16_t *chars, int len) {
    UCU_POOL;
    for (int down = 1; down >= 0; down--) {
        CGEventRef e = CGEventCreateKeyboardEvent(NULL, 0, down != 0);
        if (!e) return;
        CGEventSetFlags(e, 0);
        CGEventKeyboardSetUnicodeString(e, (UniCharCount)len, chars);
        CGEventPostToPid(pid, e);
        CFRelease(e);
    }
}
