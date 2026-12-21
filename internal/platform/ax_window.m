// The accessibility element of a window: on the current Space, on another one, or shown
// inside a larger window (an alert on macOS 27); and window management through it.
#import "ax_internal.h"
#import "bridge.h"
#import "util.h"

extern AXUIElementRef _AXUIElementCreateWithRemoteToken(CFDataRef token);

uint32_t ucu_window_id_of(AXUIElementRef el) {
    CGWindowID wid = 0;
    if (_AXUIElementGetWindow(el, &wid) == kAXErrorSuccess) return wid;
    id win = ucu_attr(el, kAXWindowAttribute);
    if (win && _AXUIElementGetWindow((__bridge AXUIElementRef)win, &wid) == kAXErrorSuccess) return wid;
    return 0;
}

static BOOL ucu_is_window(AXUIElementRef el, uint32_t wid) {
    CGWindowID got = 0;
    return _AXUIElementGetWindow(el, &got) == kAXErrorSuccess && got == wid &&
           [ucu_attr(el, kAXRoleAttribute) isEqual:(__bridge NSString *)kAXWindowRole];
}

// AXWindows lists only windows on the current Space. A window on another Space (one
// opened behind a full-screen app, say) is reached by building elements from remote
// tokens (pid, "coco", element id) and keeping the one that is this window; the layout
// follows yabai (MIT). Found elements are cached, since the search makes many calls.
static AXUIElementRef ucu_window_by_token(pid_t pid, uint32_t wid) {
    static NSMutableDictionary<NSString *, id> *cache;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ cache = [NSMutableDictionary dictionary]; });
    NSString *key = [NSString stringWithFormat:@"%d:%u", pid, wid];
    @synchronized (cache) {
        id hit = cache[key];
        if (hit && ucu_is_window((__bridge AXUIElementRef)hit, wid)) return (AXUIElementRef)CFRetain((__bridge CFTypeRef)hit);
        [cache removeObjectForKey:key];
    }
    uint8_t token[20] = {0};
    memcpy(token, &pid, sizeof(pid));
    uint32_t magic = 0x636f636f;
    memcpy(token + 8, &magic, sizeof(magic));
    // Measured on macOS 27 (2026-12-18): a frozen app takes ~1.5 s per token and returns
    // kAXErrorCannotComplete (-25204), whereas a responsive app returns -25201 in <1 ms.
    // Bound each probe and the total scan so an unresponsive app never stalls for hours.
    CFAbsoluteTime deadline = CFAbsoluteTimeGetCurrent() + 1.5;
    for (uint64_t elementID = 0; elementID < 0x2000; elementID++) {
        if (CFAbsoluteTimeGetCurrent() >= deadline) break;
        memcpy(token + 12, &elementID, sizeof(elementID));
        CFDataRef data = CFDataCreate(NULL, token, sizeof(token));
        AXUIElementRef el = _AXUIElementCreateWithRemoteToken(data);
        CFRelease(data);
        if (!el) continue;
        AXUIElementSetMessagingTimeout(el, 0.25f);
        CGWindowID got = 0;
        AXError err = _AXUIElementGetWindow(el, &got);
        if (err == kAXErrorCannotComplete) {
            CFRelease(el);
            break;
        }
        if (err == kAXErrorSuccess && got == wid &&
            [ucu_attr(el, kAXRoleAttribute) isEqual:(__bridge NSString *)kAXWindowRole]) {
            @synchronized (cache) { cache[key] = (__bridge id)el; }
            return el;
        }
        CFRelease(el);
    }
    return NULL;
}

AXUIElementRef ucu_window_element_own(AXUIElementRef app, uint32_t wid) {
    NSArray *windows = ucu_attr(app, kAXWindowsAttribute);
    for (id w in windows) {
        CGWindowID got = 0;
        if (_AXUIElementGetWindow((__bridge AXUIElementRef)w, &got) == kAXErrorSuccess && got == wid)
            return (AXUIElementRef)CFRetain((__bridge CFTypeRef)w);
    }
    // Off the current Space: the focused or main window is answered directly (and asking
    // makes the app create the element).
    for (NSString *name in @[(__bridge NSString *)kAXFocusedWindowAttribute, (__bridge NSString *)kAXMainWindowAttribute]) {
        id w = ucu_attr(app, (__bridge CFStringRef)name);
        if (w && ucu_is_window((__bridge AXUIElementRef)w, wid)) return (AXUIElementRef)CFRetain((__bridge CFTypeRef)w);
    }
    return NULL;
}

// An app's alert on macOS 27 (Electron's "open this file?" in Cursor, measured) shows in
// a larger window around it, on the same centre, with no elements, while the alert's own
// window is listed off screen: that one has the elements and takes clicks. Returns it for
// the window that shows, with its offset inside, or 0.
uint32_t ucu_hosted_window(int pid, uint32_t host, CGPoint *offset) {
    NSArray *list = CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID));
    return ucu_hosted_window_in(list, pid, host, offset);
}

uint32_t ucu_hosted_window_in(NSArray *list, int pid, uint32_t host, CGPoint *offset) {
    CGRect outer = CGRectNull;
    for (NSDictionary *w in list) {
        if ([w[(id)kCGWindowNumber] unsignedIntValue] != host) continue;
        if (![w[(id)kCGWindowIsOnscreen] boolValue] ||
            !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)w[(id)kCGWindowBounds], &outer)) return 0;
    }
    if (CGRectIsNull(outer)) return 0;
    for (NSDictionary *w in list) {
        if ([w[(id)kCGWindowOwnerPID] intValue] != pid || [w[(id)kCGWindowIsOnscreen] boolValue]) continue;
        CGRect inner = CGRectNull;
        if (!CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)w[(id)kCGWindowBounds], &inner) ||
            inner.size.width < 40 || inner.size.height < 40 || CGRectEqualToRect(inner, outer) ||
            !CGRectContainsRect(outer, inner) ||
            fabs(CGRectGetMidX(outer) - CGRectGetMidX(inner)) > 2 || fabs(CGRectGetMidY(outer) - CGRectGetMidY(inner)) > 2) continue;
        if (offset) *offset = CGPointMake(inner.origin.x - outer.origin.x, inner.origin.y - outer.origin.y);
        return [w[(id)kCGWindowNumber] unsignedIntValue];
    }
    return 0;
}

// The element of a window: its own, or, for a sheet (a save panel) or a popover, the one
// inside its document's window, as the app does not list it among its windows.
static AXUIElementRef ucu_listed_element(AXUIElementRef app, uint32_t inner) {
    AXUIElementRef win = ucu_window_element_own(app, inner);
    if (win) return win;
    for (id w in ucu_attr(app, kAXWindowsAttribute)) {
        for (id kid in ucu_attr((__bridge AXUIElementRef)w, kAXChildrenAttribute)) {
            CGWindowID got = 0;
            NSString *role = ucu_attr((__bridge AXUIElementRef)kid, kAXRoleAttribute);
            if (([role isEqual:(__bridge NSString *)kAXSheetRole] || [role isEqual:(__bridge NSString *)kAXPopoverRole]) &&
                _AXUIElementGetWindow((__bridge AXUIElementRef)kid, &got) == kAXErrorSuccess && got == inner)
                return (AXUIElementRef)CFRetain((__bridge CFTypeRef)kid);
        }
    }
    return NULL;
}

AXUIElementRef ucu_window_element(AXUIElementRef app, uint32_t wid) {
    AXUIElementRef win = ucu_listed_element(app, wid);
    if (win) return win;
    pid_t pid = 0;
    AXUIElementGetPid(app, &pid);
    if (!pid) return NULL;
    uint32_t inner = ucu_hosted_window(pid, wid, NULL);
    if (inner && (win = ucu_listed_element(app, inner))) return win;
    return ucu_window_by_token(pid, wid); // other windows off the current Space
}

// The window that takes input for the one an agent sees: the hosted alert if it shows in
// another, with the point moved into it.
uint32_t ucu_input_window(int pid, uint32_t wid, CGPoint *local) {
    if (ucu_ax_quiet(pid)) return wid;
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    AXUIElementSetMessagingTimeout(app, 1.0);
    AXUIElementRef own = ucu_window_element_own(app, wid);
    CGPoint offset;
    uint32_t inner = own ? 0 : ucu_hosted_window(pid, wid, &offset);
    AXUIElementRef hosted = inner ? ucu_listed_element(app, inner) : NULL;
    CFRelease(app);
    if (own) CFRelease(own);
    if (!hosted) return wid;
    CFRelease(hosted);
    local->x -= offset.x;
    local->y -= offset.y;
    return inner;
}

char *ucu_ax_window_document(int pid, uint32_t wid) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        AXUIElementRef win = ucu_window_element(app, wid);
        CFRelease(app);
        if (!win) return NULL;
        id document = ucu_attr(win, kAXDocumentAttribute);
        CFRelease(win);
        if (![document isKindOfClass:NSString.class]) return NULL;
        if ([document isAbsolutePath]) return ucu_cstr(document);
        NSURL *url = [NSURL URLWithString:document];
        return url.isFileURL ? ucu_cstr(url.path) : NULL;
    }
}

// Loads all macOS localizations of an AppKit loctable entry (lowercased) once so exact
// matching works regardless of per-app language differences without matching unrelated labels.
static NSSet<NSString *> *ucu_appkit_loctable_set(NSString *table, NSString *key) {
    NSMutableSet<NSString *> *out = [NSMutableSet setWithObject:key.lowercaseString];
    NSBundle *appKit = [NSBundle bundleWithIdentifier:@"com.apple.AppKit"];
    if (!appKit) return out;
    NSString *cur = [appKit localizedStringForKey:key value:key table:table];
    if ([cur isKindOfClass:NSString.class] && cur.length > 0) {
        [out addObject:cur.lowercaseString];
    }
    NSURL *url = [appKit URLForResource:table withExtension:@"loctable"];
    NSDictionary *dict = url ? [NSDictionary dictionaryWithContentsOfURL:url] : nil;
    if ([dict isKindOfClass:NSDictionary.class]) {
        for (id localeVal in dict.allValues) {
            if (![localeVal isKindOfClass:NSDictionary.class]) continue;
            id str = ((NSDictionary *)localeVal)[key];
            if ([str isKindOfClass:NSString.class] && ((NSString *)str).length > 0) {
                [out addObject:((NSString *)str).lowercaseString];
            }
        }
    }
    return out;
}

static BOOL ucu_is_doc_actions_desc_ns(NSString *desc) {
    if (![desc isKindOfClass:NSString.class]) return NO;
    NSString *trimmed = [desc stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet].lowercaseString;
    if (trimmed.length == 0) return NO;
    static NSSet<NSString *> *known;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        known = ucu_appkit_loctable_set(@"Accessibility", @"document actions");
    });
    return [known containsObject:trimmed];
}

// Only exact localized "Edited" status strings from AppKit's AutosaveButton table count as
// modified; non-edited states such as "Locked", "Shared", or "Shared (View Only)" never match.
static BOOL ucu_is_edited_status_title_ns(NSString *title) {
    if (![title isKindOfClass:NSString.class]) return NO;
    NSString *trimmed = [title stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet].lowercaseString;
    if (trimmed.length == 0) return NO;
    static NSSet<NSString *> *known;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        known = ucu_appkit_loctable_set(@"AutosaveButton", @"Edited");
    });
    return [known containsObject:trimmed];
}

int ucu_ax_is_doc_actions_desc(const char *desc) {
    UCU_POOL;
    if (!desc) return 0;
    return ucu_is_doc_actions_desc_ns([NSString stringWithUTF8String:desc]) ? 1 : 0;
}

int ucu_ax_is_edited_status_title(const char *title) {
    UCU_POOL;
    if (!title) return 0;
    return ucu_is_edited_status_title_ns([NSString stringWithUTF8String:title]) ? 1 : 0;
}

// Checks whether a direct child of an AXWindow is the AppKit titlebar document-actions
// menu button (macOS autosavesInPlace documents expose "Edited" / localized status here
// while leaving AXCloseButton.AXEdited at 0; measured on macOS 27.2, 2026-12-21).
static BOOL ucu_is_doc_actions_button(AXUIElementRef child) {
    NSString *role = ucu_attr(child, kAXRoleAttribute) ?: @"";
    if (![role isEqualToString:@"AXMenuButton"]) return NO;
    NSString *desc = ucu_attr(child, kAXDescriptionAttribute);
    return ucu_is_doc_actions_desc_ns(desc);
}

int ucu_ax_window_has_document_ui(int pid, uint32_t wid) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        AXUIElementRef win = ucu_window_element(app, wid);
        CFRelease(app);
        if (!win) return 0;
        BOOL hasDoc = ucu_attr(win, kAXDocumentAttribute) != nil || ucu_attr(win, kAXProxyAttribute) != nil;
        if (!hasDoc) {
            for (id kid in (NSArray *)ucu_attr(win, kAXChildrenAttribute) ?: @[]) {
                if (ucu_is_doc_actions_button((__bridge AXUIElementRef)kid)) {
                    hasDoc = YES;
                    break;
                }
            }
        }
        CFRelease(win);
        return hasDoc ? 1 : 0;
    }
}

// Reports whether a document window shows as modified: 1 edited, 0 clean, -1 unknown.
// Checks AXWindow.AXEdited, AXCloseButton.AXEdited (classic NSDocument), and the
// titlebar document-actions AXMenuButton exact "Edited" status (autosavesInPlace on macOS 27).
int ucu_ax_window_edited(int pid, uint32_t wid) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        AXUIElementRef win = ucu_window_element(app, wid);
        CFRelease(app);
        if (!win) return -1;
        BOOL sawKnownClean = NO;
        id edited = ucu_attr(win, CFSTR("AXEdited"));
        if ([edited isKindOfClass:NSNumber.class]) {
            if ([edited boolValue]) { CFRelease(win); return 1; }
            sawKnownClean = YES;
        }
        id closeBtn = ucu_attr(win, kAXCloseButtonAttribute);
        if (closeBtn) {
            id cbEdited = ucu_attr((__bridge AXUIElementRef)closeBtn, CFSTR("AXEdited"));
            if ([cbEdited isKindOfClass:NSNumber.class]) {
                if ([cbEdited boolValue]) { CFRelease(win); return 1; }
                sawKnownClean = YES;
            }
        }
        for (id kid in (NSArray *)ucu_attr(win, kAXChildrenAttribute) ?: @[]) {
            AXUIElementRef c = (__bridge AXUIElementRef)kid;
            if (!ucu_is_doc_actions_button(c)) continue;
            NSString *title = ucu_attr(c, kAXTitleAttribute);
            if (ucu_is_edited_status_title_ns(title)) {
                CFRelease(win);
                return 1;
            }
            sawKnownClean = YES;
        }
        CFRelease(win);
        return sawKnownClean ? 0 : -1;
    }
}

// Whether the app has an accessibility element for a window. A window the user closed
// that the app keeps for later is still in the window list, off screen, without one.
int ucu_ax_window_present(int pid, uint32_t wid) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        AXUIElementRef win = ucu_window_element(app, wid);
        CFRelease(app);
        if (!win) return 0;
        CFRelease(win);
        return 1;
    }
}

// The window the app has focus in, on any desktop: the one its keys would go to, a panel
// it opened over its other windows included.
uint32_t ucu_ax_focused_window(int pid) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        id win = ucu_attr(app, kAXFocusedWindowAttribute);
        CFRelease(app);
        CGWindowID wid = 0;
        if (win) _AXUIElementGetWindow((__bridge AXUIElementRef)win, &wid);
        return wid;
    }
}

uint32_t ucu_ax_sheet(int pid, uint32_t wid) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        AXUIElementRef win = ucu_window_element_own(app, wid);
        CFRelease(app);
        CGWindowID sheet = 0;
        for (id kid in win ? ucu_attr(win, kAXChildrenAttribute) : nil)
            if ([ucu_attr((__bridge AXUIElementRef)kid, kAXRoleAttribute) isEqual:(__bridge NSString *)kAXSheetRole])
                _AXUIElementGetWindow((__bridge AXUIElementRef)kid, &sheet);
        if (win) CFRelease(win);
        return sheet;
    }
}

// Whether a window is nothing but a list, as the one Safari shows under its address field:
// the app names it among its windows with the role of what is in it (macOS 27.2,
// 2026-12-13). Taken for the window in front, it was read and typed into instead of the page.
int ucu_ax_is_list(int pid, uint32_t wid) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        NSArray *windows = ucu_attr(app, kAXWindowsAttribute);
        CFRelease(app);
        for (id w in windows) {
            CGWindowID got = 0;
            if (_AXUIElementGetWindow((__bridge AXUIElementRef)w, &got) != kAXErrorSuccess || got != wid) continue;
            NSString *role = ucu_attr((__bridge AXUIElementRef)w, kAXRoleAttribute);
            return [@[@"AXScrollArea", @"AXList", @"AXTable", @"AXOutline"] containsObject:role ?: @""];
        }
        return 0;
    }
}

// Whether a window is one an app works in, as opposed to a palette, a popover or a list
// of suggestions, which show while another window keeps the keys.
static BOOL ucu_takes_keys(AXUIElementRef win) {
    NSString *subrole = ucu_attr(win, kAXSubroleAttribute);
    return [subrole isEqual:(__bridge NSString *)kAXStandardWindowSubrole] || [subrole isEqual:(__bridge NSString *)kAXDialogSubrole];
}

// The window the app's keys go to, when it is neither this one nor one that belongs to it
// (its sheet, the alert it shows); else 0.
static uint32_t ucu_keys_elsewhere(int pid, AXUIElementRef app, uint32_t wid) {
    id focused = ucu_attr(app, kAXFocusedWindowAttribute);
    if (!focused || !ucu_takes_keys((__bridge AXUIElementRef)focused)) return 0;
    uint32_t at = 0;
    for (id cur = focused; cur; cur = ucu_attr((__bridge AXUIElementRef)cur, kAXParentAttribute)) {
        if ([ucu_attr((__bridge AXUIElementRef)cur, kAXRoleAttribute) isEqual:(__bridge NSString *)kAXApplicationRole]) break;
        uint32_t got = ucu_window_id_of((__bridge AXUIElementRef)cur);
        if (got == wid) return 0;
        if (!at) at = got;
    }
    return at && ucu_hosted_window(pid, wid, NULL) != at ? at : 0;
}

int ucu_ax_stands_alone(int pid, uint32_t wid) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        AXUIElementRef win = ucu_window_element_own(app, wid);
        CFRelease(app);
        if (!win) return 0;
        BOOL alone = [ucu_attr(win, kAXSubroleAttribute) isEqual:(__bridge NSString *)kAXStandardWindowSubrole] &&
                     ![ucu_attr(win, kAXModalAttribute) boolValue];
        CFRelease(win);
        return alone;
    }
}

// The window server knows a sheet, popover or panel by the window it was attached to. A menu
// or a tooltip has none, and is no window to the app either.
int ucu_belongs_to(int pid, uint32_t wid, uint32_t other) {
    UCU_POOL;
    for (uint32_t at = other; at; at = ucu_parent_window(at))
        if (at == wid) return 1;
    if (ucu_hosted_window(pid, other, NULL) == wid || ucu_hosted_window(pid, wid, NULL) == other) return 1;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        AXUIElementRef win = ucu_window_element_own(app, other);
        CFRelease(app);
        if (!win) return !ucu_normal_window(other);
        BOOL window = [ucu_attr(win, kAXRoleAttribute) isEqual:(__bridge NSString *)kAXWindowRole];
        CFRelease(win);
        return !window;
    }
}

// Has the app's keys go to a window when they go to another of its windows. Making it the
// main window moves them in an app that is not in front, for AppKit, WebKit and Chromium
// alike, and leaves the order of the windows as it is (measured on macOS 27, 2026-12-12).
// Telling the app that the window is key (ucu_key_hold) does so only while no other window
// of it was told the same. Returns the window that takes the keys in the end, 0 when it is
// this one or the app does not tell.
uint32_t ucu_ax_keys_to(int pid, uint32_t wid, int change) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        uint32_t other = ucu_keys_elsewhere(pid, app, wid);
        AXUIElementRef win = other ? ucu_window_element(app, wid) : NULL;
        if (win && !ucu_takes_keys(win)) other = 0;
        if (win && other && change && ![ucu_attr(win, kAXMinimizedAttribute) boolValue] &&
            AXUIElementSetAttributeValue(win, kAXMainAttribute, kCFBooleanTrue) == kAXErrorSuccess) {
            for (int i = 0; i < 10 && other; i++) {
                usleep(30000);
                other = ucu_keys_elsewhere(pid, app, wid);
            }
        }
        if (win) CFRelease(win);
        CFRelease(app);
        return other;
    }
}

// Window management through accessibility: minimize, restore, move, resize, and raise
// within the app (without activating the app). Minimized windows stay in AXWindows,
// so they can be restored even though they cannot be captured.
int ucu_ax_window(int pid, uint32_t wid, const char *action, double x, double y, double w, double h, char **err) {
    UCU_POOL;
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    AXUIElementRef win = ucu_window_element(app, wid);
    CFRelease(app);
    if (!win) {
        ucu_set_err(err, @"the app exposes no accessibility element for this window (it may be closing)");
        return 0;
    }
    NSString *a = [NSString stringWithUTF8String:action];
    AXError e = kAXErrorSuccess;
    if ([a isEqualToString:@"minimize"] || [a isEqualToString:@"unminimize"]) {
        e = AXUIElementSetAttributeValue(win, kAXMinimizedAttribute, [a isEqualToString:@"minimize"] ? kCFBooleanTrue : kCFBooleanFalse);
    } else if ([a isEqualToString:@"move"]) {
        CGPoint p = CGPointMake(x, y);
        AXValueRef v = AXValueCreate(kAXValueTypeCGPoint, &p);
        e = AXUIElementSetAttributeValue(win, kAXPositionAttribute, v);
        CFRelease(v);
    } else if ([a isEqualToString:@"resize"]) {
        CGSize s = CGSizeMake(w, h);
        AXValueRef v = AXValueCreate(kAXValueTypeCGSize, &s);
        e = AXUIElementSetAttributeValue(win, kAXSizeAttribute, v);
        CFRelease(v);
    } else if ([a isEqualToString:@"raise"]) {
        e = AXUIElementPerformAction(win, kAXRaiseAction);
    } else if ([a isEqualToString:@"close"]) {
        // The window's own close button: works while the app is in the background, when
        // the menu's Close is disabled for lack of a key window.
        id button = ucu_attr(win, kAXCloseButtonAttribute);
        e = button ? AXUIElementPerformAction((__bridge AXUIElementRef)button, kAXPressAction) : kAXErrorAttributeUnsupported;
    } else {
        CFRelease(win);
        ucu_set_err(err, @"action must be minimize, unminimize, move, resize, raise or close");
        return 0;
    }
    CFRelease(win);
    if (e != kAXErrorSuccess) {
        ucu_set_err(err, [NSString stringWithFormat:@"%@ failed (AX error %d)", a, e]);
        return 0;
    }
    return 1;
}

// Whether the window is minimized (it then has no capturable pixels).
int ucu_ax_window_minimized(int pid, uint32_t wid) {
    UCU_POOL;
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    AXUIElementRef win = ucu_window_element(app, wid);
    CFRelease(app);
    if (!win) return 0;
    int minimized = [ucu_attr(win, kAXMinimizedAttribute) boolValue];
    CFRelease(win);
    return minimized;
}

static BOOL ucu_is_popup_role(NSString *role, NSString *subrole) {
    if ([role isEqualToString:@"AXMenu"] || [role isEqualToString:@"AXMenuItem"] ||
        [role isEqualToString:@"AXPopover"] || [role isEqualToString:@"AXSheet"]) return YES;
    if ([subrole isEqualToString:@"AXDialog"] || [subrole isEqualToString:@"AXSystemDialog"] ||
        [subrole isEqualToString:@"AXFloatingWindow"]) return YES;
    return NO;
}

// Resolves an unowned popup window id (such as a context menu or borderless popover that
// has no direct AXWindow entry) by running a bounded 300 ms hit test at its center and
// walking ancestors up to 40 levels to identify its host main window id. If out_popup is
// non-NULL and a popup/menu container element is found, retains and stores it there.
uint32_t ucu_popup_host_window(int pid, uint32_t wid, AXUIElementRef *out_popup) {
    if (out_popup) *out_popup = NULL;
    NSDictionary *info = ucu_window_info(wid);
    if (!info) return 0;
    if ([info[(id)kCGWindowOwnerPID] intValue] != pid) return 0;
    if (![info[(id)kCGWindowIsOnscreen] boolValue]) return 0;
    CGRect bounds = CGRectNull;
    if (!CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)info[(id)kCGWindowBounds], &bounds) ||
        bounds.size.width <= 0 || bounds.size.height <= 0) return 0;

    uint32_t parentWid = ucu_parent_window(wid);
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    if (!app) return parentWid;
    AXUIElementSetMessagingTimeout(app, 0.3f);

    AXUIElementRef hit = NULL;
    AXError err = AXUIElementCopyElementAtPosition(app, (float)CGRectGetMidX(bounds), (float)CGRectGetMidY(bounds), &hit);
    uint32_t hostWid = 0;
    BOOL sawPopup = NO;
    id popupRoot = nil;

    if (err == kAXErrorSuccess && hit) {
        id cur = (__bridge id)hit;
        for (int depth = 0; cur && depth < 40; depth++) {
            AXUIElementRef c = (__bridge AXUIElementRef)cur;
            NSString *role = ucu_attr(c, kAXRoleAttribute) ?: @"";
            NSString *subrole = ucu_attr(c, kAXSubroleAttribute) ?: @"";
            if (ucu_is_popup_role(role, subrole)) {
                sawPopup = YES;
                if ([role isEqualToString:@"AXMenu"] || [role isEqualToString:@"AXPopover"] || [role isEqualToString:@"AXSheet"]) {
                    popupRoot = cur;
                }
            }
            uint32_t curWid = ucu_window_id_of(c);
            if (curWid != 0 && curWid != wid && hostWid == 0) {
                if ([role isEqualToString:@"AXWindow"]) {
                    hostWid = curWid;
                    break;
                }
                id wAttr = ucu_attr(c, kAXWindowAttribute);
                if (wAttr) {
                    uint32_t aw = ucu_window_id_of((__bridge AXUIElementRef)wAttr);
                    if (aw != 0 && aw != wid) hostWid = aw;
                }
            }
            if ([role isEqualToString:@"AXApplication"]) break;
            cur = ucu_attr(c, kAXParentAttribute);
        }
        CFRelease(hit);
    }

    if (!sawPopup && parentWid != 0 && !ucu_normal_window(wid)) {
        sawPopup = YES;
    }
    if (hostWid == 0 && sawPopup && parentWid != 0 && parentWid != wid) {
        hostWid = parentWid;
    }
    if (hostWid == 0 && sawPopup) {
        // Fallback when the menu hangs directly off AXApplication: prefer the app's
        // focused or main window if it differs from wid.
        for (NSString *attrName in @[(__bridge NSString *)kAXFocusedWindowAttribute, (__bridge NSString *)kAXMainWindowAttribute]) {
            id w = ucu_attr(app, (__bridge CFStringRef)attrName);
            if (w) {
                uint32_t wnum = ucu_window_id_of((__bridge AXUIElementRef)w);
                if (wnum != 0 && wnum != wid) { hostWid = wnum; break; }
            }
        }
    }
    CFRelease(app);
    if (out_popup && popupRoot) {
        *out_popup = (AXUIElementRef)CFRetain((__bridge CFTypeRef)popupRoot);
    }
    return sawPopup ? hostWid : 0;
}

uint32_t ucu_ax_popup_host(int pid, uint32_t wid) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        return ucu_popup_host_window(pid, wid, NULL);
    }
}
