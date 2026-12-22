// Menu commands through the accessibility tree. Pressing a menu item this way works
// while the app stays in the background, unlike key equivalents.
#import <Carbon/Carbon.h>
#import "ax_internal.h"
#import "bridge.h"
#import "util.h"

static NSString *ucu_menu_title(AXUIElementRef el) {
    NSString *t = ucu_attr(el, kAXTitleAttribute);
    return [t isKindOfClass:NSString.class] ? t : @"";
}

static BOOL ucu_menu_matches(NSString *title, NSString *want) {
    NSCharacterSet *trim = [NSCharacterSet characterSetWithCharactersInString:@" .…"];
    NSString *a = [title stringByTrimmingCharactersInSet:trim].lowercaseString;
    NSString *b = [want stringByTrimmingCharactersInSet:trim].lowercaseString;
    return a.length && [a isEqualToString:b];
}

// An element's children, or none when the app answers with something other than a list.
static NSArray *ucu_menu_kids(AXUIElementRef el) {
    id kids = ucu_attr(el, kAXChildrenAttribute);
    return [kids isKindOfClass:NSArray.class] ? kids : @[];
}

// Items of a menu bar item or menu item: their single AXMenu child holds the entries.
static NSArray *ucu_menu_items(AXUIElementRef el) {
    NSArray *kids = ucu_menu_kids(el);
    if (kids.count == 1 && [ucu_attr((__bridge AXUIElementRef)kids[0], kAXRoleAttribute) isEqual:@"AXMenu"])
        kids = ucu_menu_kids((__bridge AXUIElementRef)kids[0]);
    return kids;
}

// The item a title path leads to from the menu bar down, or nil, with *missing the title
// that matched nothing and *seen the titles there were.
static id ucu_menu_find(id bar, NSArray *path, NSString **missing, NSArray **seen) {
    NSArray *level = ucu_menu_kids((__bridge AXUIElementRef)bar);
    id current = nil;
    for (NSUInteger i = 0; i < path.count; i++) {
        if (i > 0) level = ucu_menu_items((__bridge AXUIElementRef)current);
        current = nil;
        NSMutableArray *titles = [NSMutableArray array];
        for (id item in level) {
            NSString *title = ucu_menu_title((__bridge AXUIElementRef)item);
            if (title.length) [titles addObject:title];
            if (ucu_menu_matches(title, path[i])) { current = item; break; }
        }
        if (!current) {
            *missing = path[i];
            *seen = titles;
            return nil;
        }
    }
    return current;
}

int ucu_ax_menu(int pid, const char *path_json, char **err) {
    UCU_POOL;
    NSArray *path = ucu_json_parse(path_json);
    if (![path isKindOfClass:NSArray.class] || path.count < 2) {
        ucu_set_err(err, @"menu path needs at least a menu and an item, e.g. [\"File\", \"Save\"]");
        return 0;
    }
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    id bar = ucu_attr(app, kAXMenuBarAttribute);
    CFRelease(app);
    if (!bar) { ucu_set_err(err, @"app has no accessible menu bar"); return 0; }
    NSString *missing = nil;
    NSArray *seen = nil;
    id found = ucu_menu_find(bar, path, &missing, &seen);
    if (!found) {
        ucu_set_err(err, [NSString stringWithFormat:@"menu item \"%@\" not found; available: %@",
                             missing, [seen componentsJoinedByString:@", "]]);
        return 0;
    }
    AXUIElementRef item = (__bridge AXUIElementRef)found;
    if ([ucu_attr(item, kAXEnabledAttribute) isEqual:@NO]) {
        ucu_set_err(err, @"menu item is disabled");
        return -1;
    }
    AXError e = AXUIElementPerformAction(item, kAXPressAction);
    if (e != kAXErrorSuccess) {
        ucu_set_err(err, [NSString stringWithFormat:@"pressing the menu item failed (AX error %d)", e]);
        return 0;
    }
    return 1;
}

static BOOL ucu_shows_item(AXUIElementRef popup, NSString *title) {
    id value = ucu_attr(popup, kAXValueAttribute);
    return [value isKindOfClass:NSString.class] && ucu_menu_matches(value, title);
}

int ucu_ascii_keycode(uint16_t ch) {
    switch (ch) {
        case 'a': return kVK_ANSI_A; case 'b': return kVK_ANSI_B; case 'c': return kVK_ANSI_C;
        case 'd': return kVK_ANSI_D; case 'e': return kVK_ANSI_E; case 'f': return kVK_ANSI_F;
        case 'g': return kVK_ANSI_G; case 'h': return kVK_ANSI_H; case 'i': return kVK_ANSI_I;
        case 'j': return kVK_ANSI_J; case 'k': return kVK_ANSI_K; case 'l': return kVK_ANSI_L;
        case 'm': return kVK_ANSI_M; case 'n': return kVK_ANSI_N; case 'o': return kVK_ANSI_O;
        case 'p': return kVK_ANSI_P; case 'q': return kVK_ANSI_Q; case 'r': return kVK_ANSI_R;
        case 's': return kVK_ANSI_S; case 't': return kVK_ANSI_T; case 'u': return kVK_ANSI_U;
        case 'v': return kVK_ANSI_V; case 'w': return kVK_ANSI_W; case 'x': return kVK_ANSI_X;
        case 'y': return kVK_ANSI_Y; case 'z': return kVK_ANSI_Z;
        case '0': return kVK_ANSI_0; case '1': return kVK_ANSI_1; case '2': return kVK_ANSI_2;
        case '3': return kVK_ANSI_3; case '4': return kVK_ANSI_4; case '5': return kVK_ANSI_5;
        case '6': return kVK_ANSI_6; case '7': return kVK_ANSI_7; case '8': return kVK_ANSI_8;
        case '9': return kVK_ANSI_9;
        case '-': return kVK_ANSI_Minus; case '=': return kVK_ANSI_Equal;
        case '.': return kVK_ANSI_Period; case '/': return kVK_ANSI_Slash;
        default: return -1;
    }
}

char *ucu_app_onscreen_windows_json(int pid) {
    UCU_POOL;
    NSArray *list = CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly, kCGNullWindowID));
    NSMutableArray<NSNumber *> *ids = [NSMutableArray array];
    for (NSDictionary *w in list) {
        if ([w[(id)kCGWindowOwnerPID] intValue] == pid) {
            [ids addObject:w[(id)kCGWindowNumber]];
        }
    }
    return ucu_json(ids);
}

static BOOL ucu_popup_opened_menu_app(AXUIElementRef app, AXUIElementRef popup) {
    for (id kid in ucu_menu_kids(popup)) {
        if ([ucu_attr((__bridge AXUIElementRef)kid, kAXRoleAttribute) isEqual:@"AXMenu"]) return YES;
    }
    for (id kid in ucu_menu_kids(app)) {
        if ([ucu_attr((__bridge AXUIElementRef)kid, kAXRoleAttribute) isEqual:@"AXMenu"]) return YES;
    }
    return NO;
}

int ucu_popup_shows_item(AXUIElementRef popup, NSString *title) {
    return ucu_shows_item(popup, title) ? 1 : 0;
}

int ucu_popup_menu_open(int pid, AXUIElementRef popup) {
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    if (!app) return 0;
    AXUIElementSetMessagingTimeout(app, 0.3f);
    BOOL open = ucu_popup_opened_menu_app(app, popup);
    CFRelease(app);
    return open ? 1 : 0;
}

// Positively verifies that keyboard focus belongs to popup inside wid: popup reports
// AXFocused == YES, app keys do not go to another window, AXFocusedWindow matches wid,
// AXFocusedUIElement equals popup inside wid, and no menu is open. Fails closed (0) when
// any attribute is missing or unreadable.
int ucu_popup_is_focused(int pid, uint32_t wid, AXUIElementRef popup) {
    id own = ucu_attr(popup, kAXFocusedAttribute);
    if (![own isKindOfClass:NSNumber.class] || ![own boolValue]) return 0;
    if (ucu_ax_keys_to(pid, wid, 0) != 0) return 0;

    AXUIElementRef app = AXUIElementCreateApplication(pid);
    if (!app) return 0;
    AXUIElementSetMessagingTimeout(app, 0.3f);
    BOOL ok = NO;
    id focusedWin = ucu_attr(app, kAXFocusedWindowAttribute);
    uint32_t fwid = focusedWin ? ucu_window_id_of((__bridge AXUIElementRef)focusedWin) : 0;
    if (fwid == wid) {
        id focusedEl = ucu_attr(app, kAXFocusedUIElementAttribute);
        if (focusedEl && CFEqual((__bridge CFTypeRef)focusedEl, popup)) {
            uint32_t elWid = ucu_window_id_of((__bridge AXUIElementRef)focusedEl);
            if (elWid == wid && !ucu_popup_opened_menu_app(app, popup)) {
                ok = YES;
            }
        }
    }
    CFRelease(app);
    return ok ? 1 : 0;
}

// The menu must open for it: its button takes no value, and has no items before. It has the
// keyboard for about 0.3 s (macOS 27.2, 2026-12-13).
int ucu_choose_item(AXUIElementRef popup, NSString *title, char **err) {
    if (ucu_shows_item(popup, title)) return 1;
    AXUIElementPerformAction(popup, kAXPressAction);
    AXUIElementRef menu = NULL;
    for (int i = 0; i < 100 && !menu; i++) {
        for (id kid in ucu_menu_kids(popup))
            if ([ucu_attr((__bridge AXUIElementRef)kid, kAXRoleAttribute) isEqual:@"AXMenu"] && ucu_menu_kids((__bridge AXUIElementRef)kid).count)
                menu = (AXUIElementRef)CFRetain((__bridge CFTypeRef)kid);
        if (!menu) usleep(10000);
    }
    if (!menu) { ucu_set_err(err, @"this button opened no menu to choose from: look at the window, and click what it shows"); return 0; }
    NSMutableArray *titles = [NSMutableArray array];
    id item = nil;
    for (id kid in ucu_menu_kids(menu)) {
        NSString *t = ucu_menu_title((__bridge AXUIElementRef)kid);
        if (t.length) [titles addObject:t];
        if (!item && ucu_menu_matches(t, title)) item = kid;
    }
    NSString *problem = nil;
    if (!item) problem = [NSString stringWithFormat:@"this list has no option \"%@\"; it has: %@", title, [titles componentsJoinedByString:@", "]];
    else if ([ucu_attr((__bridge AXUIElementRef)item, kAXEnabledAttribute) isEqual:@NO]) problem = [NSString stringWithFormat:@"the option \"%@\" is disabled", title];
    else if (AXUIElementPerformAction((__bridge AXUIElementRef)item, kAXPressAction) != kAXErrorSuccess) problem = @"choosing the option failed";
    if (problem) AXUIElementPerformAction(menu, kAXCancelAction);
    CFRelease(menu);
    if (problem) { ucu_set_err(err, problem); return 0; }
    // 0.2 s until the button shows it, and as long again for the menu to fade; a button that
    // only acts never shows a choice.
    for (int i = 0; i < 50 && !(ucu_shows_item(popup, title) && !ucu_menu_kids(popup).count); i++) usleep(20000);
    return 1;
}

// Closes any menu the app has open (context, pop-up or menu bar), handing keyboard
// focus back. Returns how many menus were closed.
int ucu_ax_close_menus(int pid) {
    UCU_POOL;
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    NSMutableArray *menus = [NSMutableArray array];
    for (id child in ucu_menu_kids(app))
        if ([ucu_attr((__bridge AXUIElementRef)child, kAXRoleAttribute) isEqualToString:@"AXMenu"]) [menus addObject:child];
    // Menus attached elsewhere (a text view's context menu, a pop-up button's list):
    // walk up from the focused element.
    id cur = ucu_attr(app, kAXFocusedUIElementAttribute);
    for (int i = 0; cur && i < 12; i++) {
        if ([ucu_attr((__bridge AXUIElementRef)cur, kAXRoleAttribute) isEqualToString:@"AXMenu"]) [menus addObject:cur];
        cur = ucu_attr((__bridge AXUIElementRef)cur, kAXParentAttribute);
    }
    CFRelease(app);
    int closed = 0;
    for (id m in menus)
        if (AXUIElementPerformAction((__bridge AXUIElementRef)m, kAXCancelAction) == kAXErrorSuccess) closed++;
    return closed;
}

// The shortcut of a menu item as macOS shows it (⌃⌥⇧⌘ + key), or "".
static NSString *ucu_menu_shortcut(AXUIElementRef item) {
    id ch = ucu_attr(item, kAXMenuItemCmdCharAttribute);
    if (![ch isKindOfClass:NSString.class] || ![ch length]) return @"";
    int mods = [ucu_attr(item, kAXMenuItemCmdModifiersAttribute) intValue]; // 1 shift, 2 option, 4 control, 8 no command
    NSMutableString *s = [NSMutableString string];
    if (mods & 4) [s appendString:@"⌃"];
    if (mods & 2) [s appendString:@"⌥"];
    if (mods & 1) [s appendString:@"⇧"];
    if (!(mods & 8)) [s appendString:@"⌘"];
    [s appendString:[ch uppercaseString]];
    return s;
}

static NSArray *ucu_menu_tree(AXUIElementRef el, int depth) {
    NSMutableArray *out = [NSMutableArray array];
    for (id child in ucu_menu_items(el)) {
        AXUIElementRef item = (__bridge AXUIElementRef)child;
        NSString *title = ucu_menu_title(item);
        NSMutableDictionary *d = [@{@"title": title} mutableCopy];
        if (!title.length) { d[@"separator"] = @YES; [out addObject:d]; continue; }
        if ([ucu_attr(item, kAXEnabledAttribute) isEqual:@NO]) d[@"disabled"] = @YES;
        NSString *key = ucu_menu_shortcut(item);
        if (key.length) d[@"shortcut"] = key;
        NSArray *sub = ucu_menu_items(item);
        if (sub.count) {
            d[@"count"] = @(sub.count);
            if (depth > 1) d[@"items"] = ucu_menu_tree(item, depth - 1);
        }
        [out addObject:d];
    }
    return out;
}

// Lists an app's menu bar without opening any menu: the top-level menus, or the items
// under a path ("File", "Format > Font") with their shortcuts, two levels deep.
char *ucu_ax_menus(int pid, const char *path_json, char **err) {
    UCU_POOL;
    NSArray *path = ucu_json_parse(path_json);
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    id bar = ucu_attr(app, kAXMenuBarAttribute);
    CFRelease(app);
    if (!bar) { ucu_set_err(err, @"app has no accessible menu bar"); return NULL; }
    if (![path isKindOfClass:NSArray.class] || path.count == 0) {
        NSMutableArray *top = [NSMutableArray array];
        for (id item in ucu_menu_kids((__bridge AXUIElementRef)bar)) {
            NSString *t = ucu_menu_title((__bridge AXUIElementRef)item);
            if (t.length) [top addObject:@{@"title": t, @"count": @([ucu_menu_items((__bridge AXUIElementRef)item) count])}];
        }
        return ucu_json(top);
    }
    NSString *missing = nil;
    NSArray *seen = nil;
    id found = ucu_menu_find(bar, path, &missing, &seen);
    if (!found) { ucu_set_err(err, [NSString stringWithFormat:@"menu \"%@\" not found", missing]); return NULL; }
    return ucu_json(ucu_menu_tree((__bridge AXUIElementRef)found, 2));
}
