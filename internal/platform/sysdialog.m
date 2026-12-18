// The dialogs macOS itself shows: authorization, Touch ID and privacy prompts. They belong
// to system processes, not to any app, so agents' tools never reach them. This is only for
// telling another program about them and carrying out what the user answers there.
#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import <Security/Security.h>
#import "bridge.h"
#import "ax_internal.h"
#import "overlay_internal.h"
#import "util.h"

// An attribute of a dialog's element. unread is set when the dialog did not answer in time:
// on a busy Mac that says nothing about what it has. One element that fails at once does so
// for good, and is read as having nothing.
static id ucu_sd_attr(AXUIElementRef e, CFStringRef name, BOOL *unread) {
    if (*unread) return nil; // each further question could wait 6 s more
    CFTypeRef v = NULL;
    CFTimeInterval asked = CACurrentMediaTime();
    AXError err = AXUIElementCopyAttributeValue(e, name, &v);
    if (err == kAXErrorCannotComplete && CACurrentMediaTime() - asked > 1) *unread = YES;
    return err == kAXErrorSuccess && v ? CFBridgingRelease(v) : nil;
}

// A button's words: its title, or since macOS 27 its description. A help button is not
// a choice anyone needs to make from afar.
static NSString *ucu_sd_button_label(AXUIElementRef e, BOOL *unread) {
    NSString *t = ucu_sd_attr(e, kAXTitleAttribute, unread);
    if (!t.length) t = ucu_sd_attr(e, kAXDescriptionAttribute, unread);
    return [t isEqual:@"帮助"] || [t isEqual:@"Help"] ? nil : t;
}

static void ucu_sd_walk(AXUIElementRef e, NSMutableArray *texts, NSMutableArray *buttons, BOOL *secure, BOOL *secureEmpty, BOOL *unread, int depth) {
    if (depth > 8) return;
    NSString *role = ucu_sd_attr(e, kAXRoleAttribute, unread);
    if ([role isEqual:@"AXStaticText"]) {
        id v = ucu_sd_attr(e, kAXValueAttribute, unread);
        if ([v isKindOfClass:NSString.class] && [v length]) [texts addObject:v];
    } else if ([role isEqual:@"AXButton"]) {
        NSString *t = ucu_sd_button_label(e, unread);
        if (t.length) [buttons addObject:@{@"title": t, @"enabled": ucu_sd_attr(e, kAXEnabledAttribute, unread) ?: @YES}];
    } else if ([ucu_sd_attr(e, kAXSubroleAttribute, unread) isEqual:@"AXSecureTextField"]) {
        *secure = YES;
        // NSSecureTextField masks AXValue with bullet placeholders (U+F79A) and does not expose
        // AXNumberOfCharacters (verified on macOS 27.2, 2026-12-18). Check only whether it is empty.
        id v = ucu_sd_attr(e, kAXValueAttribute, unread);
        if ([v isKindOfClass:NSString.class]) {
            *secureEmpty = [(NSString *)v length] == 0;
        } else {
            id count = ucu_sd_attr(e, kAXNumberOfCharactersAttribute, unread);
            if ([count isKindOfClass:NSNumber.class]) *secureEmpty = [count intValue] == 0;
        }
    }
    for (id c in ucu_sd_attr(e, kAXChildrenAttribute, unread) ?: @[]) ucu_sd_walk((__bridge AXUIElementRef)c, texts, buttons, secure, secureEmpty, unread, depth + 1);
}

// Owners whose password dialogs show no elements. UCU_HOSTED_DIALOG_OWNERS adds a stand-in in tests.
static NSSet *ucu_sd_hosted_owners(void) {
    NSMutableSet *owners = [NSMutableSet setWithArray:@[@"系统设置", @"System Settings"]];
    const char *more = getenv("UCU_HOSTED_DIALOG_OWNERS");
    if (more) [owners addObjectsFromArray:[@(more) componentsSeparatedByString:@","]];
    return owners;
}

// Windows that may show a dialog, closest first. A privacy or firewall prompt on macOS 27
// answers for a hidden window, while a larger one of the same process, around it and on
// the same centre, is what shows. The same process shows other notices ("X quit
// unexpectedly") too, so only windows that fit that way count; whoever uses one checks its
// picture. Only the window list is read: no accessibility calls, which can be slow.
static NSArray *ucu_sd_shots(NSArray *list, NSDictionary *w) {
    NSDictionary *b = w[(id)kCGWindowBounds];
    if ([w[(id)kCGWindowIsOnscreen] boolValue])
        return @[@{@"window": w[(id)kCGWindowNumber], @"w": b[@"Width"] ?: @0, @"h": b[@"Height"] ?: @0}];
    int pid = [w[(id)kCGWindowOwnerPID] intValue];
    CGRect hidden = CGRectMake([b[@"X"] doubleValue], [b[@"Y"] doubleValue], [b[@"Width"] doubleValue], [b[@"Height"] doubleValue]);
    NSMutableArray *fits = [NSMutableArray array];
    for (NSDictionary *other in list) {
        NSDictionary *ob = other[(id)kCGWindowBounds];
        CGRect r = CGRectMake([ob[@"X"] doubleValue], [ob[@"Y"] doubleValue], [ob[@"Width"] doubleValue], [ob[@"Height"] doubleValue]);
        if ([other[(id)kCGWindowOwnerPID] intValue] != pid || ![other[(id)kCGWindowIsOnscreen] boolValue] ||
            !CGRectContainsRect(CGRectInset(r, -2, -2), hidden) ||
            fabs(CGRectGetMidX(r) - CGRectGetMidX(hidden)) > 4 || fabs(CGRectGetMidY(r) - CGRectGetMidY(hidden)) > 4) continue;
        [fits addObject:@{@"window": other[(id)kCGWindowNumber], @"w": ob[@"Width"] ?: @0, @"h": ob[@"Height"] ?: @0,
                          @"area": @(r.size.width * r.size.height)}];
    }
    [fits sortUsingDescriptors:@[[NSSortDescriptor sortDescriptorWithKey:@"area" ascending:YES]]];
    // Last, the window itself: one left on another desktop draws its own picture (a hidden
    // one draws a blank, which is not taken).
    [fits addObject:@{@"window": w[(id)kCGWindowNumber], @"w": b[@"Width"] ?: @0, @"h": b[@"Height"] ?: @0}];
    return fits;
}

// The windows that may show one dialog now, as JSON.
char *ucu_system_dialog_shots(uint32_t window) {
    UCU_POOL;
    NSArray *list = CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionAll | kCGWindowListExcludeDesktopElements, kCGNullWindowID));
    for (NSDictionary *w in list)
        if ([w[(id)kCGWindowNumber] unsignedIntValue] == window) return ucu_json(ucu_sd_shots(list, w));
    return ucu_json(@[]);
}

// Windows whose elements cannot be found: finding them searches the process element by
// element, too slow to try every second for ever. A new window is tried every time (its
// elements may come a moment after it shows), one that has had none for 5 s every 5 s.
// found: 1 or 0 records a lookup's result; -1 asks whether to skip one.
static BOOL ucu_sd_lookup(int pid, uint32_t wid, int found) {
    static NSMutableDictionary<NSString *, NSArray<NSDate *> *> *missed; // first miss, last try
    static dispatch_once_t once;
    dispatch_once(&once, ^{ missed = [NSMutableDictionary dictionary]; });
    NSString *key = [NSString stringWithFormat:@"%d:%u", pid, wid];
    @synchronized (missed) {
        NSArray<NSDate *> *m = missed[key];
        if (found == 1) [missed removeObjectForKey:key];
        else if (found == 0) missed[key] = @[m ? m[0] : [NSDate date], [NSDate date]];
        else return m && -m[0].timeIntervalSinceNow > 5 && -m[1].timeIntervalSinceNow < 5;
        return NO;
    }
}

// Dialogs owned by the named processes, on any Space (one can wait unnoticed on another
// desktop), as JSON. A password's characters are never returned or logged.
char *ucu_system_dialogs(const char *owners_json) {
    UCU_POOL;
    NSArray *owners = ucu_json_parse(owners_json);
    NSMutableArray *out = [NSMutableArray array];
    NSArray *list = CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionAll | kCGWindowListExcludeDesktopElements, kCGNullWindowID));
    NSSet *hostedOwners = ucu_sd_hosted_owners();
    for (NSDictionary *w in list) {
        NSString *owner = w[(id)kCGWindowOwnerName];
        if (![owners containsObject:owner]) continue;
        int pid = [w[(id)kCGWindowOwnerPID] intValue];
        uint32_t wid = [w[(id)kCGWindowNumber] unsignedIntValue];
        NSDictionary *b = w[(id)kCGWindowBounds];
        // These stay on screen whichever desktop the user moves to (measured on macOS 27);
        // what they keep hidden are helper windows, not worth a search for their elements.
        if (![w[(id)kCGWindowIsOnscreen] boolValue] && ([owner isEqual:@"SecurityAgent"] || [owner isEqual:@"coreautha"])) continue;
        // System Settings shows some password dialogs in a window of its own whose content
        // lives in an extension and shows no elements. Only such a window of dialog size
        // counts there: its other windows are ordinary ones. It may be on a desktop the user
        // is not looking at, and has no element to search other desktops for.
        if ([hostedOwners containsObject:owner]) {
            CGFloat bw = [b[@"Width"] doubleValue], bh = [b[@"Height"] doubleValue];
            if (bw < 200 || bw > 500 || bh < 150 || bh > 500) continue;
            AXUIElementRef app = AXUIElementCreateApplication(pid);
            AXUIElementRef win = ucu_window_element_own(app, wid);
            CFRelease(app);
            BOOL elementless = !win;
            if (win) {
                id kids = ucu_attr(win, kAXChildrenAttribute);
                elementless = [kids count] == 0;
                CFRelease(win);
            }
            if (elementless)
                [out addObject:@{@"pid": @(pid), @"owner": owner, @"window": @(wid), @"texts": @[], @"buttons": @[], @"secure": @NO, @"hosted": @YES,
                                 @"shots": @[@{@"window": @(wid), @"w": @(bw), @"h": @(bh)}], @"x": b[@"X"] ?: @0, @"y": b[@"Y"] ?: @0, @"w": @(bw), @"h": @(bh)}];
            continue;
        }
        // macOS 27 shows a privacy prompt's hidden window in a frame around it: the hidden one
        // is the dialog, the frame only its picture (ucu_sd_shots), not a second dialog.
        if (ucu_hosted_window_in(list, pid, wid, NULL) || ucu_sd_lookup(pid, wid, -1)) continue;
        NSMutableArray *texts = [NSMutableArray array], *buttons = [NSMutableArray array];
        NSArray *shots = ucu_sd_shots(list, w);
        BOOL secure = NO, secureEmpty = NO, unread = NO;
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        ucu_sd_attr(app, kAXWindowsAttribute, &unread);
        if (!unread) { // else the search below would wait for it thousands of times
            AXUIElementRef win = ucu_window_element(app, wid);
            ucu_sd_lookup(pid, wid, win != NULL);
            if (win) {
                ucu_sd_walk(win, texts, buttons, &secure, &secureEmpty, &unread, 0);
                CFRelease(win);
            }
        }
        CFRelease(app);
        if (unread) {
            // It may stay in the window list once closed: it is there while it shows, in a
            // frame around it or on another desktop too.
            if ([w[(id)kCGWindowIsOnscreen] boolValue] || shots.count > 1 || ucu_window_spaces(wid).count)
                [out addObject:@{@"pid": @(pid), @"owner": owner, @"window": @(wid), @"unread": @YES}];
            continue;
        }
        if (!buttons.count) continue; // not a dialog (a shadow, a helper window)
        NSDictionary *size = shots.count ? shots[0] : @{@"w": b[@"Width"] ?: @0, @"h": b[@"Height"] ?: @0};
        [out addObject:@{@"pid": @(pid), @"owner": owner, @"window": @(wid), @"shots": shots, @"texts": texts, @"buttons": buttons,
                         @"secure": @(secure), @"secure_empty": @(secureEmpty),
                         @"x": b[@"X"] ?: @0, @"y": b[@"Y"] ?: @0, @"w": size[@"w"], @"h": size[@"h"]}];
    }
    return ucu_json(out);
}

static AXUIElementRef ucu_sd_find(AXUIElementRef e, NSString *button, int depth) { // +1 retained
    if (depth > 8) return NULL;
    NSString *role = ucu_attr(e, kAXRoleAttribute);
    BOOL unread = NO;
    if (button ? ([role isEqual:@"AXButton"] && [ucu_sd_button_label(e, &unread) isEqual:button])
               : [ucu_attr(e, kAXSubroleAttribute) isEqual:@"AXSecureTextField"]) return (AXUIElementRef)CFRetain(e);
    for (id c in ucu_attr(e, kAXChildrenAttribute) ?: @[]) {
        AXUIElementRef f = ucu_sd_find((__bridge AXUIElementRef)c, button, depth + 1);
        if (f) return f;
    }
    return NULL;
}

// The element of a dialog's window that matches, +1 retained; NULL when there is none.
static AXUIElementRef ucu_sd_element(int pid, uint32_t wid, NSString *button) {
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    AXUIElementRef win = ucu_window_element(app, wid);
    CFRelease(app);
    if (!win) return NULL;
    AXUIElementRef el = ucu_sd_find(win, button, 0);
    CFRelease(win);
    return el;
}

// Presses a dialog's button by its title: 1 when it took the press, 0 when it has no such
// button or refused. One too busy to answer has the press all the same.
int ucu_system_dialog_press(int pid, uint32_t window, const char *title) {
    UCU_POOL;
    AXUIElementRef el = ucu_sd_element(pid, window, @(title));
    if (!el) return 0;
    AXError err = AXUIElementPerformAction(el, kAXPressAction);
    CFRelease(el);
    return err == kAXErrorSuccess || err == kAXErrorCannotComplete;
}

// Writes a password into a dialog's password field: 1 when it took it, 0 when it has no
// such field or refused.
int ucu_system_dialog_fill(int pid, uint32_t window, const char *secret) {
    UCU_POOL;
    AXUIElementRef el = ucu_sd_element(pid, window, nil);
    if (!el) return 0;
    AXError err = AXUIElementSetAttributeValue(el, kAXValueAttribute, (__bridge CFStringRef)@(secret));
    CFRelease(el);
    return err == kAXErrorSuccess;
}

// Watches passively (listen-only tap) for user input targeting this specific system dialog
// while UCU waits for a password outcome. Used to tell user cancellation apart from macOS
// accepting a password before saving an Always Allow rule.
@interface UcuDialogWatch : NSObject {
@public
    int pid;
    uint32_t wid;
    _Atomic int touched;
    _Atomic int stopping;
    CFMachPortRef tap;
    CFRunLoopRef loop;
    dispatch_semaphore_t ended;
}
@end
@implementation UcuDialogWatch
- (void)dealloc {
    if (tap) CFRelease(tap);
    if (loop) CFRelease(loop);
}
@end

static BOOL ucu_covers_any_display(CGRect r) {
    CGDirectDisplayID displays[16];
    uint32_t count = 0;
    if (CGGetActiveDisplayList(16, displays, &count) != kCGErrorSuccess) return NO;
    for (uint32_t i = 0; i < count; i++) {
        CGRect d = CGDisplayBounds(displays[i]);
        if (r.origin.x <= d.origin.x && r.origin.y <= d.origin.y &&
            CGRectGetMaxX(r) >= CGRectGetMaxX(d) && CGRectGetMaxY(r) >= CGRectGetMaxY(d)) {
            return YES;
        }
    }
    return NO;
}

// Whether a click at global point pt hits this dialog window (frontmost visible window at pt,
// skipping UCU itself, transparent windows, the pointer, and display-wide system overlays).
static BOOL ucu_point_hits_dialog(uint32_t wid, CGPoint pt) {
    NSArray *list = CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID));
    int selfPID = getpid();
    for (NSDictionary *w in list) {
        if ([w[(id)kCGWindowOwnerPID] intValue] == selfPID) continue;
        if ([w[(id)kCGWindowAlpha] doubleValue] <= 0) continue;
        int layer = [w[(id)kCGWindowLayer] intValue];
        if (layer == 2147483630) continue; // kCGCursorWindowLevel
        CGRect r;
        if (!CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)w[(id)kCGWindowBounds], &r)) continue;
        if (layer >= 20 && ucu_covers_any_display(r)) continue; // Dock / Notification Center overlays
        if (CGRectContainsPoint(r, pt)) {
            return [w[(id)kCGWindowNumber] unsignedIntValue] == wid;
        }
    }
    return NO;
}

// Whether wid is the frontmost visible window of pid (so keys sent to another window of
// System Settings are not mistaken for cancelling its password dialog).
static BOOL ucu_dialog_is_front_for_pid(int pid, uint32_t wid) {
    NSArray *list = CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID));
    for (NSDictionary *w in list) {
        if ([w[(id)kCGWindowOwnerPID] intValue] != pid) continue;
        if ([w[(id)kCGWindowAlpha] doubleValue] <= 0) continue;
        CGRect r;
        if (!CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)w[(id)kCGWindowBounds], &r)) continue;
        if (r.size.width <= 10 || r.size.height <= 10) continue;
        return [w[(id)kCGWindowNumber] unsignedIntValue] == wid;
    }
    return NO;
}

static CGEventRef ucu_dialog_watch_tap(CGEventTapProxy proxy, CGEventType type, CGEventRef e, void *info) {
    UCU_POOL;
    UcuDialogWatch *w = (__bridge UcuDialogWatch *)info;
    if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
        if (!w->stopping && w->tap) CGEventTapEnable(w->tap, true);
        return e;
    }
    if (CGEventGetIntegerValueField(e, kCGEventSourceUserData) == kUCUForegroundEventTag ||
        CGEventGetIntegerValueField(e, kCGEventSourceUnixProcessID) == getpid()) {
        return e;
    }
    if (type == kCGEventLeftMouseDown || type == kCGEventRightMouseDown) {
        if (ucu_point_hits_dialog(w->wid, CGEventGetLocation(e))) {
            w->touched = 1;
        }
        return e;
    }
    if (type == kCGEventKeyDown) {
        int to = (int)CGEventGetIntegerValueField(e, kCGEventTargetUnixProcessID);
        if (to <= 0) to = ucu_keyboard_pid();
        if (to > 0 && ucu_same_app(w->pid, to)) {
            if (to != w->pid || ucu_dialog_is_front_for_pid(w->pid, w->wid)) {
                w->touched = 1;
            }
        }
    }
    return e;
}

uintptr_t ucu_watch_dialog_input_start(int pid, uint32_t wid) {
    UCU_POOL;
    UcuDialogWatch *w = [UcuDialogWatch new];
    w->pid = pid;
    w->wid = wid;
    w->ended = dispatch_semaphore_create(0);
    CFMachPortRef tap = CGEventTapCreate(kCGAnnotatedSessionEventTap, kCGHeadInsertEventTap, kCGEventTapOptionListenOnly,
                                         CGEventMaskBit(kCGEventKeyDown) |
                                         CGEventMaskBit(kCGEventLeftMouseDown) | CGEventMaskBit(kCGEventRightMouseDown),
                                         ucu_dialog_watch_tap, (__bridge void *)w);
    if (!tap) return 0;
    w->tap = tap;
    dispatch_semaphore_t ready = dispatch_semaphore_create(0);
    [NSThread detachNewThreadWithBlock:^{
        CFRunLoopSourceRef source = CFMachPortCreateRunLoopSource(NULL, tap, 0);
        w->loop = (CFRunLoopRef)CFRetain(CFRunLoopGetCurrent());
        CFRunLoopAddSource(w->loop, source, kCFRunLoopDefaultMode);
        CFRelease(source);
        dispatch_semaphore_signal(ready);
        CFRunLoopRun();
        dispatch_semaphore_signal(w->ended);
    }];
    dispatch_semaphore_wait(ready, DISPATCH_TIME_FOREVER);
    return (uintptr_t)CFBridgingRetain(w);
}

int ucu_watch_dialog_input_touched(uintptr_t handle) {
    if (!handle) return 0;
    UcuDialogWatch *w = (__bridge UcuDialogWatch *)(void *)handle;
    return w->touched != 0;
}

void ucu_watch_dialog_input_stop(uintptr_t handle) {
    if (!handle) return;
    UCU_POOL;
    UcuDialogWatch *w = CFBridgingRelease((CFTypeRef)(void *)handle);
    w->stopping = 1;
    if (w->tap) CFMachPortInvalidate(w->tap);
    if (w->loop) CFRunLoopStop(w->loop);
    dispatch_semaphore_wait(w->ended, dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC));
}
