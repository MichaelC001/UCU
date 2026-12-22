// Element-level entry points: reading an element by its id or at a point, and acting on
// it (actions, values, focus, text). Element ids come from the registries (ax_registry.m);
// attributes are read as ax_attr.m does.
#import "ax_internal.h"
#import "bridge.h"
#import "util.h"

static AXUIElementRef ucu_lookup(int pid, uint32_t wid, int ident, BOOL *web, char **err) {
    UCURegistry *r = ucu_registry(pid, wid);
    AXUIElementRef el = [r elementForId:ident];
    if (!el) {
        uint32_t of = ucu_registry_window(pid, ident);
        ucu_set_err(err, of ? [NSString stringWithFormat:@"element %d is in window %u, not in window %u: pass window=%u", ident, of, wid, of]
                            : [NSString stringWithFormat:@"element %d is not in the latest state of this window; call get_app_state again", ident]);
        return NULL;
    }
    if (web) *web = [r.web[@(ident)] boolValue];
    CFTypeRef probe = NULL;
    if (AXUIElementCopyAttributeValue(el, kAXRoleAttribute, &probe) == kAXErrorInvalidUIElement) {
        ucu_set_err(err, [NSString stringWithFormat:@"element %d no longer exists; call get_app_state again", ident]);
        return NULL;
    }
    if (probe) CFRelease(probe);
    return el;
}

char *ucu_ax_info(int pid, uint32_t wid, int ident, char **err) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        BOOL web = NO;
        AXUIElementRef el = ucu_lookup(pid, wid, ident, &web, err);
        return el ? ucu_json(ucu_element_json(el, ident, web)) : NULL;
    }
}

// The web area an element is in, itself or up to 60 parents up, or nil outside web content.
static id ucu_web_area(AXUIElementRef el) {
    id cur = (__bridge id)el;
    for (int i = 0; cur && i < 60; i++) {
        if ([ucu_attr((__bridge AXUIElementRef)cur, kAXRoleAttribute) isEqualToString:@"AXWebArea"]) return cur;
        cur = ucu_attr((__bridge AXUIElementRef)cur, kAXParentAttribute);
    }
    return nil;
}

// The address of the web page an element belongs to, or NULL outside web content.
char *ucu_ax_web_url(int pid, uint32_t wid, int ident) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, NULL);
        id area = el ? ucu_web_area(el) : nil;
        id url = area ? ucu_attr((__bridge AXUIElementRef)area, kAXURLAttribute) : nil;
        NSString *s = [url isKindOfClass:NSURL.class] ? [url absoluteString] : ([url isKindOfClass:NSString.class] ? url : nil);
        return s.length ? ucu_cstr(s) : NULL;
    }
}

// All web page addresses along an element's ancestor chain (innermost to outermost), as a JSON array.
char *ucu_ax_web_urls(int pid, uint32_t wid, int ident) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, NULL);
        NSMutableArray *urls = [NSMutableArray array];
        id cur = (__bridge id)el;
        for (int i = 0; cur && i < 60; i++) {
            AXUIElementRef ref = (__bridge AXUIElementRef)cur;
            if ([ucu_attr(ref, kAXRoleAttribute) isEqualToString:@"AXWebArea"]) {
                id url = ucu_attr(ref, kAXURLAttribute);
                NSString *s = [url isKindOfClass:NSURL.class] ? [url absoluteString] : ([url isKindOfClass:NSString.class] ? url : nil);
                if (s.length && ![urls containsObject:s]) [urls addObject:s];
            }
            cur = ucu_attr(ref, kAXParentAttribute);
        }
        return urls.count ? ucu_json(urls) : NULL;
    }
}

// The owning process id of a registered desktop item (pid 0 / wid 0), or 0 when unknown.
int ucu_ax_desktop_owner(int ident) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(0)) {
        AXUIElementRef el = ucu_lookup(0, 0, ident, NULL, NULL);
        if (!el) return 0;
        pid_t pid = 0;
        if (AXUIElementGetPid(el, &pid) != kAXErrorSuccess) return 0;
        return (int)pid;
    }
}

// Identifies a concrete desktop item (Dock item, menu bar item, or Finder desktop icon) at a
// screen point, or returns NULL on bare desktop background or inside an ordinary app window.
char *ucu_desktop_hit(double x, double y) {
    UCU_POOL;
    AXUIElementRef sys = AXUIElementCreateSystemWide();
    if (!sys) return NULL;
    AXUIElementSetMessagingTimeout(sys, 0.5);
    AXUIElementRef hit = NULL;
    AXError err = AXUIElementCopyElementAtPosition(sys, (float)x, (float)y, &hit);
    CFRelease(sys);
    if (err != kAXErrorSuccess || !hit) return NULL;
    pid_t pid = 0;
    if (AXUIElementGetPid(hit, &pid) != kAXErrorSuccess || pid <= 0) {
        CFRelease(hit);
        return NULL;
    }
    NSString *bid = [NSRunningApplication runningApplicationWithProcessIdentifier:pid].bundleIdentifier.lowercaseString ?: @"";
    NSString *role = ucu_attr(hit, kAXRoleAttribute) ?: @"";
    BOOL isDock = [bid isEqualToString:@"com.apple.dock"];
    BOOL isFinder = [bid isEqualToString:@"com.apple.finder"];
    BOOL isMenuBar = [role isEqualToString:@"AXMenuBarItem"] || [role isEqualToString:@"AXMenuItem"];
    if (!isDock && !isFinder && !isMenuBar) {
        CFRelease(hit);
        return NULL;
    }
    if (isFinder) {
        // Ignore ordinary Finder windows (which have an AXWindow parent) and bare desktop container.
        if (ucu_attr(hit, kAXWindowAttribute) != nil) {
            CFRelease(hit);
            return NULL;
        }
    }
    id chosen = (__bridge id)hit;
    NSString *label = ucu_label(hit, role);
    if (!label.length) label = ucu_attr(hit, kAXHelpAttribute) ?: @"";
    if (!label.length) {
        id cur = ucu_attr(hit, kAXParentAttribute);
        for (int i = 0; cur && i < 3; i++) {
            AXUIElementRef ref = (__bridge AXUIElementRef)cur;
            NSString *r = ucu_attr(ref, kAXRoleAttribute) ?: @"";
            if ([r isEqualToString:@"AXList"] || [r isEqualToString:@"AXScrollArea"] || [r isEqualToString:@"AXApplication"]) break;
            NSString *l = ucu_label(ref, r);
            if (!l.length) l = ucu_attr(ref, kAXHelpAttribute) ?: @"";
            if (l.length) {
                chosen = cur;
                role = r;
                label = l;
                break;
            }
            cur = ucu_attr(ref, kAXParentAttribute);
        }
    }
    BOOL container = [role isEqualToString:@"AXScrollArea"] || [role isEqualToString:@"AXList"] ||
                     [role isEqualToString:@"AXApplication"] || [role isEqualToString:@"AXWindow"];
    if (!container && isFinder && [role isEqualToString:@"AXGroup"]) {
        // Finder's desktop canvas itself is an AXGroup directly under AXScrollArea or AXApplication;
        // desktop icons live one level below that canvas AXGroup.
        id parent = ucu_attr((__bridge AXUIElementRef)chosen, kAXParentAttribute);
        NSString *pr = parent ? (ucu_attr((__bridge AXUIElementRef)parent, kAXRoleAttribute) ?: @"") : @"";
        if ([pr isEqualToString:@"AXScrollArea"] || [pr isEqualToString:@"AXApplication"] || !pr.length) {
            container = YES;
        }
    }
    if (container || !label.length) {
        CFRelease(hit);
        return NULL;
    }
    char *out = ucu_json(ucu_element_json((__bridge AXUIElementRef)chosen, 0, NO));
    CFRelease(hit);
    return out;
}

// The deepest element under p in el's subtree; later siblings are drawn on top.
static id ucu_deepest_at(AXUIElementRef el, CGPoint p, int depth, int *budget) {
    if (depth > 40) return nil;
    for (id child in [ucu_attr(el, kAXChildrenAttribute) ?: @[] reverseObjectEnumerator]) {
        if ((*budget)-- <= 0) return nil;
        CGRect r = ucu_frame((__bridge AXUIElementRef)child);
        if (CGRectIsNull(r) || !CGRectContainsPoint(r, p)) continue;
        return ucu_deepest_at((__bridge AXUIElementRef)child, p, depth + 1, budget) ?: child;
    }
    return nil;
}

// Element under a screen point, promoted to the nearest pressable ancestor so a
// click on a button's label lands on the button.
char *ucu_ax_hit(int pid, uint32_t wid, double x, double y, char **err) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        AXUIElementRef hit = NULL;
        id chosen = nil;
        if (AXUIElementCopyElementAtPosition(app, (float)x, (float)y, &hit) == kAXErrorSuccess && hit) {
            CGWindowID got = 0;
            if (_AXUIElementGetWindow(hit, &got) == kAXErrorSuccess && got == wid) chosen = (__bridge id)hit;
            CFRelease(hit);
        }
        // The system hit test answers for what is on screen: another window of the app, or
        // nothing when this window is on another Space. Search this window's own elements.
        if (!chosen) {
            AXUIElementRef win = ucu_window_element(app, wid);
            if (win) {
                int budget = 4000;
                chosen = ucu_deepest_at(win, CGPointMake(x, y), 0, &budget);
                CFRelease(win);
            }
        }
        CFRelease(app);
        if (!chosen) { ucu_set_err(err, @"no accessible element at that point"); return NULL; }
        id cur = chosen;
        for (int i = 0; cur && i < 4; i++) {
            AXUIElementRef c = (__bridge AXUIElementRef)cur;
            NSString *role = ucu_attr(c, kAXRoleAttribute) ?: @"";
            if ([ucu_actions(c) containsObject:@"AXPress"] || ucu_is_text_input(role, ucu_attr(c, kAXSubroleAttribute))) {
                chosen = cur;
                break;
            }
            cur = ucu_attr(c, kAXParentAttribute);
        }
        AXUIElementRef el = (__bridge AXUIElementRef)chosen;
        BOOL web = ucu_web_area(el) != nil;
        int ident = [ucu_registry(pid, wid) idForElement:el web:web];
        return ucu_json(ucu_element_json(el, ident, web));
    }
}

// Whether a is b, or within b no more than `levels` parents up.
static BOOL ucu_ax_within(AXUIElementRef a, AXUIElementRef b, int levels) {
    AXUIElementRef cur = CFRetain(a);
    for (int i = 0; i <= levels && cur; i++) {
        if (CFEqual(cur, b)) { CFRelease(cur); return YES; }
        AXUIElementRef parent = NULL;
        if (AXUIElementCopyAttributeValue(cur, kAXParentAttribute, (CFTypeRef *)&parent) != kAXErrorSuccess) parent = NULL;
        CFRelease(cur);
        cur = parent;
    }
    if (cur) CFRelease(cur);
    return NO;
}

// What a hit test at a screen point says about an element: 1 when it gives the element,
// a part of it, or its container (a text in a button gives the button); 0 when something
// else lies there; 2 when another window of the app does, which events for this one pass by;
// -1 when the app gives no answer, as for a window on another Space.
int ucu_ax_hits(int pid, uint32_t wid, int ident, double x, double y, int above) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, NULL);
        if (!el) return -1;
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 0.5);
        AXUIElementRef hit = NULL;
        AXError e = AXUIElementCopyElementAtPosition(app, (float)x, (float)y, &hit);
        CFRelease(app);
        if (e != kAXErrorSuccess || !hit) return -1;
        BOOL related = ucu_ax_within(hit, el, 60) || ucu_ax_within(el, hit, above);
        uint32_t of = related ? 0 : ucu_window_id_of(hit);
        CFRelease(hit);
        return related ? 1 : of && of != wid ? 2 : 0;
    }
}

// Whether the middle of an element of a page lies within all the elements it is a part of. A
// list tells of rows it does not show, and gives them a frame one point thick on its edge, or
// the one they would have outside it (Chrome 154, 2026-12-12).
int ucu_ax_in_view(int pid, uint32_t wid, int ident) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, NULL);
        if (!el) return 0;
        CGRect f = ucu_frame(el);
        if (CGRectIsNull(f) || f.size.width <= 1 || f.size.height <= 1) return 0;
        CGPoint middle = CGPointMake(CGRectGetMidX(f), CGRectGetMidY(f));
        id cur = ucu_attr(el, kAXParentAttribute);
        for (int i = 0; cur && i < 60; i++) {
            AXUIElementRef c = (__bridge AXUIElementRef)cur;
            if ([ucu_attr(c, kAXRoleAttribute) isEqual:(__bridge id)kAXWindowRole]) break;
            CGRect out = ucu_frame(c);
            if (!CGRectIsNull(out) && out.size.width > 1 && out.size.height > 1 && !CGRectContainsPoint(out, middle)) return 0;
            cur = ucu_attr(c, kAXParentAttribute);
        }
        return 1;
    }
}

char *ucu_ax_focused(int pid, uint32_t wid) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        id focused = ucu_attr(app, kAXFocusedUIElementAttribute);
        CFRelease(app);
        if (!focused) return NULL;
        AXUIElementRef el = (__bridge AXUIElementRef)focused;
        BOOL web = ucu_web_area(el) != nil;
        int ident = [ucu_registry(pid, wid) idForElement:el web:web];
        return ucu_json(ucu_element_json(el, ident, web));
    }
}

int ucu_ax_composing(int pid) {
    UCU_POOL;
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    AXUIElementSetMessagingTimeout(app, 1.0);
    id focused = ucu_attr(app, kAXFocusedUIElementAttribute);
    CFRelease(app);
    if (!focused) return 0;
    AXUIElementRef field = (__bridge AXUIElementRef)focused;
    id marked = ucu_attr(field, CFSTR("AXTextInputMarkedRange"));
    CFRange r = {0, 0};
    if (marked && CFGetTypeID((__bridge CFTypeRef)marked) == AXValueGetTypeID())
        return AXValueGetValue((__bridge AXValueRef)marked, kAXValueCFRangeType, &r) && r.length > 0;
    // Chromium has no marked range to tell (Electron, macOS 27.2, 2026-12-13): the window of
    // the input method at the caret does.
    id selected = ucu_attr(field, kAXSelectedTextRangeAttribute);
    CFTypeRef bounds = NULL;
    CGRect caret;
    if (!selected || AXUIElementCopyParameterizedAttributeValue(field, kAXBoundsForRangeParameterizedAttribute, (__bridge CFTypeRef)selected, &bounds) != kAXErrorSuccess) return 0;
    BOOL known = AXValueGetValue(bounds, kAXValueCGRectType, &caret);
    CFRelease(bounds);
    return known && ucu_candidates_near(caret);
}

// Chromium names the option aria-activedescendant points at as the focused element, says it
// has the focus, and that the field, which gets the keys, has none (measured 2026-12-12).
// What tells is that the field links to the list the option is in.
int ucu_ax_suggestion_of(int pid, uint32_t wid, int at, int field) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef option = ucu_lookup(pid, wid, at, NULL, NULL), input = ucu_lookup(pid, wid, field, NULL, NULL);
        if (!option || !input) return 0;
        NSMutableArray *linked = [NSMutableArray array];
        for (NSString *name in @[@"AXOwns", (__bridge NSString *)kAXLinkedUIElementsAttribute]) {
            id some = ucu_attr(input, (__bridge CFStringRef)name);
            if ([some isKindOfClass:NSArray.class]) [linked addObjectsFromArray:some];
        }
        BOOL listed = NO;
        id cur = (__bridge id)option;
        for (int i = 0; cur && i < 10; i++, cur = ucu_attr((__bridge AXUIElementRef)cur, kAXParentAttribute)) {
            if ([linked containsObject:cur]) return 1;
            listed = listed || [ucu_attr((__bridge AXUIElementRef)cur, kAXRoleAttribute) isEqual:(__bridge NSString *)kAXListRole];
        }
        return listed ? -1 : 0;
    }
}

static void ucu_words_in(AXUIElementRef el, NSMutableArray<NSString *> *words, int depth, int *left) {
    if (--*left < 0) return;
    NSString *role = ucu_attr(el, kAXRoleAttribute) ?: @"";
    BOOL text = [role isEqualToString:(__bridge id)kAXStaticTextRole] || ucu_is_text_input(role, ucu_attr(el, kAXSubroleAttribute));
    id value = text ? ucu_value_json(ucu_attr(el, kAXValueAttribute), role, ucu_attr(el, kAXSubroleAttribute)) : nil;
    NSString *s = [value isKindOfClass:NSString.class] && [value length] ? value : ucu_label(el, role);
    if (s.length) [words addObject:s];
    if (text || depth <= 0) return;
    for (id child in (NSArray *)ucu_attr(el, kAXChildrenAttribute) ?: @[]) ucu_words_in((__bridge AXUIElementRef)child, words, depth - 1, left);
}

// What the row an element is in says, text by text, of its first 40 elements.
char *ucu_ax_row_words(int pid, uint32_t wid, int ident) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, NULL);
        id cur = el ? (__bridge id)el : nil;
        for (int i = 0; cur && i < 5; i++) {
            NSString *role = ucu_attr((__bridge AXUIElementRef)cur, kAXRoleAttribute);
            if ([role isEqual:(__bridge id)kAXRowRole]) {
                NSMutableArray *words = [NSMutableArray array];
                int left = 40;
                ucu_words_in((__bridge AXUIElementRef)cur, words, 5, &left);
                return ucu_json(words);
            }
            if ([role isEqual:(__bridge id)kAXWindowRole]) break;
            cur = ucu_attr((__bridge AXUIElementRef)cur, kAXParentAttribute);
        }
        return NULL;
    }
}

int ucu_ax_inside(int pid, uint32_t wid, int inner, int outer) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, inner, NULL, NULL), box = ucu_lookup(pid, wid, outer, NULL, NULL);
        return el && box && ucu_ax_within(el, box, 60);
    }
}

static NSString *ucu_ax_name(const char *action) {
    NSString *a = [NSString stringWithUTF8String:action];
    return [a hasPrefix:@"AX"] ? a : [@"AX" stringByAppendingString:a];
}

static BOOL ucu_owner_differs(AXUIElementRef el, int pid) {
    pid_t owner = 0;
    return AXUIElementGetPid(el, &owner) == kAXErrorSuccess && owner != pid;
}

// System Settings draws some panels in an extension: the open panel behind Privacy's "+"
// comes from SecurityPrivacyExtension (macOS 27). The app's window shows it and lists its
// elements, but it takes no pointer or key events from the background, sent to the app or
// to the extension: only accessibility reaches it.
int ucu_ax_foreign(int pid, uint32_t wid, int ident) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, NULL);
        return el && ucu_owner_differs(el, pid);
    }
}

// Selects the table or outline row an element sits in, as a click on it would.
int ucu_ax_select_row(int pid, uint32_t wid, int ident, char **err) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, err);
        if (!el) return 0;
        id row = (__bridge id)el;
        for (int i = 0; row && i < 4 && ![ucu_attr((__bridge AXUIElementRef)row, kAXRoleAttribute) isEqual:(__bridge NSString *)kAXRowRole]; i++)
            row = ucu_attr((__bridge AXUIElementRef)row, kAXParentAttribute);
        if (!row || ![ucu_attr((__bridge AXUIElementRef)row, kAXRoleAttribute) isEqual:(__bridge NSString *)kAXRowRole]) {
            ucu_set_err(err, @"not in a row");
            return 0;
        }
        AXUIElementSetAttributeValue((__bridge AXUIElementRef)row, kAXSelectedAttribute, kCFBooleanTrue);
        if (![ucu_attr((__bridge AXUIElementRef)row, kAXSelectedAttribute) boolValue]) {
            ucu_set_err(err, @"the row cannot be selected");
            return 0;
        }
        return 1;
    }
}

// The Cancel button of a panel another process draws in the window (see ucu_ax_foreign):
// what Escape would press. Its id, or 0.
int ucu_ax_foreign_cancel(int pid, uint32_t wid) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef app = AXUIElementCreateApplication(pid);
        AXUIElementSetMessagingTimeout(app, 1.0);
        AXUIElementRef win = ucu_window_element(app, wid);
        CFRelease(app);
        if (!win) return 0;
        BOOL panel = NO; // such a panel's content sits right in the window
        for (id kid in ucu_attr(win, kAXChildrenAttribute)) panel = panel || ucu_owner_differs((__bridge AXUIElementRef)kid, pid);
        if (!panel) { CFRelease(win); return 0; }
        NSSet *titles = [NSSet setWithObjects:@"Cancel", @"取消",
            [[NSBundle bundleWithIdentifier:@"com.apple.AppKit"] localizedStringForKey:@"Cancel" value:@"Cancel" table:@"Common"], nil];
        NSMutableArray *queue = [NSMutableArray arrayWithObject:CFBridgingRelease(win)];
        for (NSUInteger i = 0; i < queue.count && i < 2000; i++) {
            AXUIElementRef el = (__bridge AXUIElementRef)queue[i];
            if (i > 0 && ucu_owner_differs(el, pid) && [ucu_attr(el, kAXRoleAttribute) isEqual:(__bridge NSString *)kAXButtonRole] &&
                [titles containsObject:ucu_attr(el, kAXTitleAttribute) ?: @""])
                return [ucu_registry(pid, wid) idForElement:el web:NO];
            [queue addObjectsFromArray:ucu_attr(el, kAXChildrenAttribute) ?: @[]];
        }
        return 0;
    }
}

int ucu_ax_perform(int pid, uint32_t wid, int ident, const char *action, char **err) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, err);
        if (!el) return 0;
        NSString *name = ucu_ax_name(action);
        // An app-defined action is performed under its full reported name.
        NSString *wanted = [NSString stringWithUTF8String:action];
        for (NSString *raw in ucu_actions(el)) {
            if ([raw hasPrefix:@"Name:"] && [ucu_action_label(raw) isEqualToString:wanted]) { name = raw; break; }
        }
        BOOL offered = [ucu_actions(el) containsObject:name];
        AXError e = AXUIElementPerformAction(el, (__bridge CFStringRef)name);
        // Content another process draws in this window (see ucu_ax_foreign) acts and still
        // answers this error (Open in System Settings' open panel, measured on macOS 27).
        if (e == kAXErrorAttributeUnsupported && ucu_owner_differs(el, pid)) return 1;
        // A row of Finder that opens its folder is gone with the list it was in, and the open
        // was answered with -25205 all the same (macOS 27.2, 2026-12-14).
        if (offered && (e == kAXErrorAttributeUnsupported || e == kAXErrorInvalidUIElement) && ucu_actions(el).count == 0) return 1;
        if (e != kAXErrorSuccess) {
            NSMutableArray *available = [NSMutableArray array];
            for (NSString *raw in ucu_actions(el)) [available addObject:ucu_action_label(raw)];
            ucu_set_err(err, [NSString stringWithFormat:@"%@ failed (AX error %d); available: %@", wanted, e,
                                 [available componentsJoinedByString:@", "]]);
            return 0;
        }
        return 1;
    }
}

static AXUIElementRef ucu_lookup_popup_retained(int pid, uint32_t wid, int ident) {
    AXUIElementRef el = NULL;
    BOOL web = NO;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef found = ucu_lookup(pid, wid, ident, &web, NULL);
        if (found && !web && [ucu_attr(found, kAXRoleAttribute) isEqual:(__bridge NSString *)kAXPopUpButtonRole]) {
            el = (AXUIElementRef)CFRetain(found);
        }
    }
    return el;
}

int ucu_ax_popup_shows(int pid, uint32_t wid, int ident, const char *value) {
    UCU_POOL;
    AXUIElementRef el = ucu_lookup_popup_retained(pid, wid, ident);
    if (!el) return 0;
    int ok = ucu_popup_shows_item(el, [NSString stringWithUTF8String:value]);
    CFRelease(el);
    return ok;
}

int ucu_ax_popup_focused(int pid, uint32_t wid, int ident) {
    UCU_POOL;
    AXUIElementRef el = ucu_lookup_popup_retained(pid, wid, ident);
    if (!el) return 0;
    int ok = ucu_popup_is_focused(pid, wid, el);
    CFRelease(el);
    return ok;
}

int ucu_ax_popup_menu_open(int pid, uint32_t wid, int ident) {
    UCU_POOL;
    AXUIElementRef el = ucu_lookup_popup_retained(pid, wid, ident);
    if (!el) return 0;
    int ok = ucu_popup_menu_open(pid, el);
    CFRelease(el);
    return ok;
}

int ucu_ax_set_value(int pid, uint32_t wid, int ident, const char *value, char **err) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        BOOL web = NO;
        AXUIElementRef el = ucu_lookup(pid, wid, ident, &web, err);
        if (!el) return 0;
        NSString *s = [NSString stringWithUTF8String:value];
        if (!web && [ucu_attr(el, kAXRoleAttribute) isEqual:(__bridge NSString *)kAXPopUpButtonRole]) return ucu_choose_item(el, s, err);
        id current = ucu_attr(el, kAXValueAttribute);
        id v = s;
        if ([current isKindOfClass:NSNumber.class]) v = @(s.doubleValue);
        AXError e = AXUIElementSetAttributeValue(el, kAXValueAttribute, (__bridge CFTypeRef)v);
        if (e != kAXErrorSuccess) {
            ucu_set_err(err, [NSString stringWithFormat:@"value is not settable (AX error %d)", e]);
            return 0;
        }
        return 1;
    }
}

static BOOL ucu_is_secure(AXUIElementRef el) {
    return [ucu_attr(el, kAXSubroleAttribute) isEqual:(__bridge NSString *)kAXSecureTextFieldSubrole];
}

// Inserts text at the element's insertion point through accessibility: no key events,
// so input methods cannot compose it.
int ucu_ax_insert_text(int pid, uint32_t wid, int ident, const char *text, char **err) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, err);
        if (!el) return 0;
        if (ucu_is_secure(el)) { // AppKit's says it took the text and stays empty (macOS 27.2, 2026-12-12)
            ucu_set_err(err, @"a password field takes no insertion");
            return 0;
        }
        NSString *s = [NSString stringWithUTF8String:text];
        AXError e = AXUIElementSetAttributeValue(el, kAXSelectedTextAttribute, (__bridge CFTypeRef)s);
        if (e != kAXErrorSuccess) {
            ucu_set_err(err, [NSString stringWithFormat:@"text insertion is not supported here (AX error %d)", e]);
            return 0;
        }
        return 1;
    }
}

// Deletes what an address field added to an address, and selected for the next letter to
// replace: Return after "http://host/" opened "http://host/start", visited a moment before
// (Safari, macOS 27.2, 2026-12-13).
int ucu_ax_drop_completion(int pid, uint32_t wid, int ident, const char *text) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        BOOL web = NO;
        AXUIElementRef el = ucu_lookup(pid, wid, ident, &web, NULL);
        if (!el || web) return 0;
        NSString *added = ucu_nonempty(ucu_attr(el, kAXSelectedTextAttribute)), *value = ucu_nonempty(ucu_attr(el, kAXValueAttribute));
        if (!added || ![value hasSuffix:[@(text) stringByAppendingString:added]]) return 0;
        return AXUIElementSetAttributeValue(el, kAXSelectedTextAttribute, CFSTR("")) == kAXErrorSuccess;
    }
}

// Inserts text at the caret by rewriting the element's whole value. Chromium turns a
// value write into a trusted "input" event, so web pages react as to typing, and no
// input method or clipboard is involved.
int ucu_ax_splice_value(int pid, uint32_t wid, int ident, const char *text, char **err) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, err);
        if (!el) return 0;
        NSString *current = ucu_attr(el, kAXValueAttribute);
        if (![current isKindOfClass:NSString.class]) current = @"";
        // A password reads as dots, which would be written back in its place. In an empty field
        // only Chromium tells the page of it: WebKit shows the dots, and the page sends an empty
        // password (macOS 27.2, 2026-12-12). Keys do it, which no input method composes there.
        if (ucu_is_secure(el) && (current.length || !ucu_chromium(pid))) {
            ucu_set_err(err, @"this password field takes keys only");
            return 0;
        }
        CFRange sel = CFRangeMake((CFIndex)current.length, 0);
        id range = ucu_attr(el, kAXSelectedTextRangeAttribute);
        if (range) AXValueGetValue((__bridge AXValueRef)range, kAXValueTypeCFRange, &sel);
        if (sel.location < 0 || sel.length < 0 || sel.location + sel.length > (CFIndex)current.length) sel =CFRangeMake((CFIndex)current.length, 0);
        NSString *insert = [NSString stringWithUTF8String:text];
        NSString *next = [current stringByReplacingCharactersInRange:NSMakeRange(sel.location, sel.length) withString:insert];
        AXError e = AXUIElementSetAttributeValue(el, kAXValueAttribute, (__bridge CFTypeRef)next);
        if (e != kAXErrorSuccess) {
            ucu_set_err(err, [NSString stringWithFormat:@"the value is not writable (AX error %d)", e]);
            return 0;
        }
        CFRange caret = CFRangeMake(sel.location + (CFIndex)insert.length, 0);
        AXValueRef caretValue = AXValueCreate(kAXValueTypeCFRange, &caret);
        AXUIElementSetAttributeValue(el, kAXSelectedTextRangeAttribute, caretValue);
        CFRelease(caretValue);
        return 1;
    }
}

int ucu_ax_focus(int pid, uint32_t wid, int ident, char **err) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, err);
        if (!el) return 0;
        AXError e = AXUIElementSetAttributeValue(el, kAXFocusedAttribute, kCFBooleanTrue);
        if (e != kAXErrorSuccess) {
            ucu_set_err(err, [NSString stringWithFormat:@"element cannot take focus (AX error %d)", e]);
            return 0;
        }
        return 1;
    }
}

int ucu_ax_unfocus(int pid, uint32_t wid, int ident) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, NULL);
        if (!el) return 0;
        if (AXUIElementSetAttributeValue(el, kAXFocusedAttribute, kCFBooleanFalse) == kAXErrorSuccess) {
            // Require an explicit boolean NO readback; a missing/nil attribute is unknown, not unfocused.
            id got = ucu_attr(el, kAXFocusedAttribute);
            return ([got isKindOfClass:NSNumber.class] && ![got boolValue]) ? 1 : 0;
        }
        return 0;
    }
}

// Three-state focus query: 1 explicit YES, 0 explicit NO, -1 missing/unreadable.
int ucu_ax_element_focused(int pid, uint32_t wid, int ident) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, NULL);
        if (!el) return -1;
        id got = ucu_attr(el, kAXFocusedAttribute);
        if (![got isKindOfClass:NSNumber.class]) return -1;
        return [got boolValue] ? 1 : 0;
    }
}

// Selects the full text of a non-password string field by its UTF-16 length and verifies
// the resulting selection range. Returns 0 if the value is missing or non-string so callers
// never mistake an unreadable/numeric field for empty.
int ucu_ax_select_whole_text(int pid, uint32_t wid, int ident, int *out_len) {
    UCU_POOL;
    if (out_len) *out_len = 0;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, NULL);
        if (!el || ucu_is_secure(el)) return 0;
        id cur = ucu_attr(el, kAXValueAttribute);
        if (![cur isKindOfClass:NSString.class]) return 0;
        NSString *s = (NSString *)cur;
        CFIndex len = (CFIndex)s.length;
        if (out_len) *out_len = (int)len;
        CFRange full = CFRangeMake(0, len);
        AXValueRef val = AXValueCreate(kAXValueTypeCFRange, &full);
        if (!val) return 0;
        AXError e = AXUIElementSetAttributeValue(el, kAXSelectedTextRangeAttribute, val);
        CFRelease(val);
        if (e != kAXErrorSuccess) return 0;
        id got = ucu_attr(el, kAXSelectedTextRangeAttribute);
        CFRange sel = CFRangeMake(-1, -1);
        if (got && AXValueGetValue((__bridge AXValueRef)got, kAXValueTypeCFRange, &sel)) {
            return (sel.location == 0 && sel.length == len) ? 1 : 0;
        }
        return 0;
    }
}

// Reads the current UTF-16 selection range (location and length) of a non-password field.
// Returns 1 on valid readback, 0 when unsupported or unreadable.
int ucu_ax_text_selection(int pid, uint32_t wid, int ident, int *out_loc, int *out_len) {
    UCU_POOL;
    if (out_loc) *out_loc = 0;
    if (out_len) *out_len = 0;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, NULL);
        if (!el || ucu_is_secure(el)) return 0;
        id got = ucu_attr(el, kAXSelectedTextRangeAttribute);
        CFRange sel = CFRangeMake(-1, -1);
        if (!got || !AXValueGetValue((__bridge AXValueRef)got, kAXValueTypeCFRange, &sel) ||
            sel.location < 0 || sel.length < 0) {
            return 0;
        }
        if (out_loc) *out_loc = (int)sel.location;
        if (out_len) *out_len = (int)sel.length;
        return 1;
    }
}

// Collapses any non-empty selection to a zero-length caret and verifies via readback that
// the selection is truly empty. Fails closed (returns 0) when the selection cannot be read
// instead of guessing or jumping the caret to the end.
int ucu_ax_collapse_caret(int pid, uint32_t wid, int ident) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        AXUIElementRef el = ucu_lookup(pid, wid, ident, NULL, NULL);
        if (!el || ucu_is_secure(el)) return 0;
        id got = ucu_attr(el, kAXSelectedTextRangeAttribute);
        CFRange sel = CFRangeMake(-1, -1);
        if (!got || !AXValueGetValue((__bridge AXValueRef)got, kAXValueTypeCFRange, &sel) ||
            sel.location < 0 || sel.length < 0) {
            return 0;
        }
        if (sel.length == 0) return 1;
        CFRange caret = CFRangeMake(sel.location + sel.length, 0);
        AXValueRef val = AXValueCreate(kAXValueTypeCFRange, &caret);
        if (!val) return 0;
        AXError e = AXUIElementSetAttributeValue(el, kAXSelectedTextRangeAttribute, val);
        CFRelease(val);
        if (e != kAXErrorSuccess) return 0;
        id after = ucu_attr(el, kAXSelectedTextRangeAttribute);
        CFRange check = CFRangeMake(-1, -1);
        if (after && AXValueGetValue((__bridge AXValueRef)after, kAXValueTypeCFRange, &check)) {
            return check.length == 0 ? 1 : 0;
        }
        return 0;
    }
}

// Reveals hover-triggered UI in the background via AXShowAlternateUI, walking up to 6
// levels from ident. Collapses any previously expanded element in the same window first.
// Returns 1 when AXShowAlternateUI succeeded, 0 when unsupported, -1 on error.
int ucu_ax_hover(int pid, uint32_t wid, int ident, int *out_acted_id, char **err) {
    UCU_POOL;
    if (out_acted_id) *out_acted_id = 0;
    @synchronized(ucu_ax_lock(pid)) {
        BOOL web = NO;
        AXUIElementRef el = ucu_lookup(pid, wid, ident, &web, err);
        if (!el) return -1;
        id cur = (__bridge id)el;
        AXUIElementRef target = NULL;
        for (int i = 0; cur && i < 6; i++) {
            AXUIElementRef c = (__bridge AXUIElementRef)cur;
            if ([ucu_actions(c) containsObject:@"AXShowAlternateUI"]) {
                target = c;
                break;
            }
            NSString *role = ucu_attr(c, kAXRoleAttribute) ?: @"";
            if ([role isEqualToString:@"AXWindow"] || [role isEqualToString:@"AXApplication"]) break;
            cur = ucu_attr(c, kAXParentAttribute);
        }
        if (!target) return 0;
        UCURegistry *r = ucu_registry(pid, wid);
        if (r.hoveredElement && !CFEqual((__bridge CFTypeRef)r.hoveredElement, target)) {
            AXUIElementPerformAction((__bridge AXUIElementRef)r.hoveredElement, CFSTR("AXShowDefaultUI"));
            r.hoveredElement = nil;
        }
        AXError e = AXUIElementPerformAction(target, CFSTR("AXShowAlternateUI"));
        if (e != kAXErrorSuccess) {
            ucu_set_err(err, [NSString stringWithFormat:@"ShowAlternateUI failed (AX error %d)", e]);
            return -1;
        }
        r.hoveredElement = (__bridge id)target;
        if (out_acted_id) *out_acted_id = [r idForElement:target web:web];
        return 1;
    }
}

// Collapses the element previously expanded by ucu_ax_hover in this window.
int ucu_ax_unhover(int pid, uint32_t wid) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) {
        UCURegistry *r = ucu_registry_existing(pid, wid);
        if (!r || !r.hoveredElement) return 0;
        AXUIElementRef prev = (__bridge AXUIElementRef)r.hoveredElement;
        r.hoveredElement = nil;
        AXUIElementPerformAction(prev, CFSTR("AXShowDefaultUI"));
        return 1;
    }
}

void ucu_ax_forget(int pid, uint32_t wid) {
    UCU_POOL;
    @synchronized(ucu_ax_lock(pid)) { ucu_registry_drop(pid, wid); }
}
