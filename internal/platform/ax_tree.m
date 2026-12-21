// Accessibility snapshot of one window: a pruned, flattened list of the elements
// an agent can see or act on, each with an id from the window's registry.
#import "ax_internal.h"
#import "bridge.h"
#import "util.h"

static NSArray *ucu_walk_attributes(void) {
    static NSArray *attrs;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        attrs = @[(id)kAXRoleAttribute, (id)kAXSubroleAttribute, (id)kAXTitleAttribute,
                  (id)kAXDescriptionAttribute, (id)kAXValueAttribute, (id)kAXPlaceholderValueAttribute,
                  (id)kAXPositionAttribute, (id)kAXSizeAttribute, (id)kAXEnabledAttribute,
                  (id)kAXSelectedAttribute, (id)kAXChildrenAttribute];
    });
    return attrs;
}

enum { A_ROLE, A_SUBROLE, A_TITLE, A_DESC, A_VALUE, A_PLACEHOLDER, A_POS, A_SIZE, A_ENABLED, A_SELECTED, A_CHILDREN };

static id ucu_clean(id v) {
    if (!v || v == (id)kCFNull) return nil;
    CFTypeRef cf = (__bridge CFTypeRef)v;
    if (CFGetTypeID(cf) == AXValueGetTypeID() && AXValueGetType((AXValueRef)cf) == kAXValueTypeAXError) return nil;
    return v;
}

static BOOL ucu_interactive_role(NSString *role) {
    static NSSet *roles;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        roles = [NSSet setWithArray:@[@"AXButton", @"AXCheckBox", @"AXRadioButton", @"AXPopUpButton",
            @"AXMenuButton", @"AXComboBox", @"AXTextField", @"AXTextArea", @"AXSearchField", @"AXSlider",
            @"AXIncrementor", @"AXLink", @"AXMenuItem", @"AXDisclosureTriangle", @"AXColorWell",
            @"AXDateField", @"AXTimeField", @"AXStepper", @"AXSwitch", @"AXToggle", @"AXTab",
            @"AXScrollArea", @"AXWebArea", @"AXRow", @"AXCell", @"AXOutline", @"AXTable", @"AXList"]];
    });
    return [roles containsObject:role];
}

static BOOL ucu_meaningful_actions(NSArray *actions) {
    for (NSString *a in actions) {
        if (![a isEqualToString:@"AXShowMenu"] && ![a isEqualToString:@"AXScrollToVisible"] &&
            ![a isEqualToString:@"AXRaise"]) return YES;
    }
    return NO;
}

@interface UCUWalk : NSObject
@property(nonatomic, strong) UCURegistry *reg;
@property(nonatomic, strong) NSMutableArray *nodes;
@property(nonatomic) int maxNodes, visited, maxDepth; // maxDepth 0 = unlimited
@property(nonatomic) BOOL inMenu;
@property(nonatomic) BOOL inToolbar; // the element walked next sits right in a toolbar
@property(nonatomic) BOOL truncated, tooDeep, webContent;
@property(nonatomic) BOOL webPending; // a group without children yet, as a waking web view shows
@property(nonatomic, strong) id focused; // the app's focused element; list cells report AXFocused loosely
@end
@implementation UCUWalk
@end

static NSArray *ucu_children(AXUIElementRef el, NSString *role, id children) {
    NSArray *kids = [children isKindOfClass:NSArray.class] ? children : @[];
    // Large virtualized collections: only the rows on screen matter.
    if (kids.count > 150) {
        id visible = ucu_attr(el, CFSTR("AXVisibleChildren")) ?: ucu_attr(el, CFSTR("AXVisibleRows"));
        if ([visible isKindOfClass:NSArray.class]) kids = visible;
    }
    return kids;
}

static void ucu_walk(UCUWalk *w, AXUIElementRef el, int depth, int emitDepth, BOOL web,
                     CGRect clip, NSString *parentLabel, NSMutableDictionary *parentNode) {
    BOOL toolbarItem = w.inToolbar;
    w.inToolbar = NO;
    if (depth > 48) { w.tooDeep = YES; return; }
    if (w.visited++ >= 6000 || w.truncated) { w.truncated = YES; return; }
    CFArrayRef raw = NULL;
    if (AXUIElementCopyMultipleAttributeValues(el, (__bridge CFArrayRef)ucu_walk_attributes(), 0, &raw) != kAXErrorSuccess || !raw) return;
    NSArray *v = CFBridgingRelease(raw);
    NSString *role = ucu_nonempty(ucu_clean(v[A_ROLE])) ?: @"";
    NSString *subrole = ucu_nonempty(ucu_clean(v[A_SUBROLE])) ?: @"";
    if ([role isEqualToString:@"AXMenuBar"]) return;
    if ([subrole isEqualToString:@"AXMinimizeButton"] || [subrole isEqualToString:@"AXZoomButton"] ||
        [subrole isEqualToString:@"AXFullScreenButton"]) return;

    CGRect f = ucu_rect(ucu_clean(v[A_POS]), ucu_clean(v[A_SIZE]));
    BOOL hasFrame = !CGRectIsNull(f) && f.size.width > 0 && f.size.height > 0;
    if (depth > 0 && hasFrame && !CGRectIntersectsRect(f, clip)) return;

    BOOL isWeb = [role isEqualToString:@"AXWebArea"];
    BOOL inWeb = web || isWeb;
    CGRect childClip = clip;
    if (hasFrame && (isWeb || [role isEqualToString:@"AXScrollArea"])) childClip = CGRectIntersection(clip, f);

    NSString *label = ucu_nonempty(ucu_clean(v[A_TITLE])) ?: ucu_nonempty(ucu_clean(v[A_DESC]));
    BOOL textInput = ucu_is_text_input(role, subrole);
    if (!label && textInput) label = ucu_nonempty(ucu_clean(v[A_PLACEHOLDER]));
    id value = ucu_value_json(ucu_clean(v[A_VALUE]), role, subrole);
    NSString *valueText = [value isKindOfClass:NSString.class] ? value : nil;
    BOOL staticText = [role isEqualToString:@"AXStaticText"];
    NSArray *actions = staticText || [role isEqualToString:@"AXImage"] ? @[] : ucu_actions(el);

    // AppKit gives each item of a toolbar actions to move it or take it off: in Finder a third
    // of the listing's toolbar, and nothing an agent is after.
    if (toolbarItem) actions = [actions filteredArrayUsingPredicate:[NSPredicate predicateWithFormat:@"NOT SELF BEGINSWITH 'Name:'"]];

    // VS Code's editor takes its text in a field without a width while its lines are not
    // wrapped: left out, it lost its id with every listing, and the text that followed a click
    // in the editor was refused, as another field seemed to have the keyboard (2026-12-12).
    BOOL focused = w.focused && CFEqual(el, (__bridge CFTypeRef)w.focused);
    BOOL emit = NO;
    if (depth > 0 && (hasFrame || (focused && textInput))) {
        if (ucu_interactive_role(role) || ucu_meaningful_actions(actions)) emit = YES;
        else if (staticText) emit = (valueText.length || label.length) &&
                                     ![(valueText ?: label) isEqualToString:parentLabel ?: @""];
        else emit = label.length > 0 || valueText.length > 0;
    }

    // Overview: below the depth limit, only count what an expansion would show.
    if (emit && w.maxDepth > 0 && emitDepth >= w.maxDepth) {
        if (parentNode) parentNode[@"more"] = @([parentNode[@"more"] intValue] + 1);
        emit = NO;
    }
    int nextDepth = emitDepth;
    NSMutableDictionary *ownNode = parentNode;
    if (emit) {
        if ((int)w.nodes.count >= w.maxNodes) { w.truncated = YES; return; }
        int ident = [w.reg idForElement:el web:inWeb];
        NSMutableDictionary *n = ucu_node_json(el, ident, role, subrole, label, value, f, actions, inWeb);
        n[@"depth"] = @(emitDepth);
        if (w.inMenu) n[@"menu"] = @YES;
        if (focused) n[@"focused"] = @YES;
        if ([ucu_clean(v[A_SELECTED]) boolValue]) n[@"selected"] = @YES;
        id enabled = ucu_clean(v[A_ENABLED]);
        if (enabled && ![enabled boolValue]) n[@"disabled"] = @YES;
        [w.nodes addObject:n];
        nextDepth = emitDepth + 1;
        ownNode = n;
    }

    // Anything under an open menu is a menu item, wherever the menu hangs.
    BOOL wasInMenu = w.inMenu;
    if ([role isEqualToString:@"AXMenu"]) w.inMenu = YES;
    if ([role isEqualToString:@"AXGroup"] && !ucu_clean(v[A_CHILDREN]) && hasFrame &&
        f.size.width >= 100 && f.size.height >= 100) w.webPending = YES;
    NSArray *kids = ucu_children(el, role, ucu_clean(v[A_CHILDREN]));
    if (isWeb && kids.count > 0) w.webContent = YES;
    NSString *ownLabel = emit ? (label ?: valueText) : parentLabel;
    for (id child in kids) {
        w.inToolbar = [role isEqualToString:@"AXToolbar"];
        ucu_walk(w, (__bridge AXUIElementRef)child, depth + 1, nextDepth, inWeb,
                 w.inMenu ? CGRectInfinite : childClip, ownLabel, ownNode);
        if (w.truncated) break;
    }
    w.inMenu = wasInMenu;
}

char *ucu_ax_snapshot(int pid, uint32_t wid, int max_nodes, int scope, int max_depth, char **err) {
    UCU_POOL;
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    BOOL fresh = ucu_enable_web_accessibility(pid, app);
    AXUIElementRef win = ucu_window_element(app, wid);
    uint32_t hostWid = 0;
    BOOL popupRootIsMenu = NO;
    if (!win) {
        AXUIElementRef popupEl = NULL;
        hostWid = ucu_popup_host_window(pid, wid, &popupEl);
        if (popupEl) {
            win = popupEl;
            popupRootIsMenu = [ucu_attr(win, kAXRoleAttribute) isEqualToString:@"AXMenu"];
        } else if (hostWid != 0) {
            win = ucu_window_element(app, hostWid);
        }
    }
    id focused = ucu_attr(app, kAXFocusedUIElementAttribute);
    // Context and pop-up menus hang off the application element while open.
    NSMutableArray *menus = [NSMutableArray array];
    for (id child in ucu_attr(app, kAXChildrenAttribute) ?: @[]) {
        if ([ucu_attr((__bridge AXUIElementRef)child, kAXRoleAttribute) isEqualToString:@"AXMenu"]) [menus addObject:child];
    }
    CFRelease(app);
    if (!win) {
        ucu_set_err(err, @"the app exposes no accessibility element for this window (it may be closing); its picture may still show");
        return NULL;
    }
    if (fresh) [NSThread sleepForTimeInterval:0.3];
    double age = ucu_web_warmup_age(pid);

    // A scope narrows the walk to one element's subtree (an id from an earlier snapshot).
    id root = (__bridge id)win;
    BOOL inWeb = NO;
    if (scope > 0) {
        @synchronized(ucu_ax_lock(pid)) {
            AXUIElementRef el = [ucu_registry(pid, wid) elementForId:scope];
            if (!el) {
                CFRelease(win);
                ucu_set_err(err, [NSString stringWithFormat:@"element %d is not in the latest state of this window", scope]);
                return NULL;
            }
            root = (__bridge id)el;
            inWeb = [ucu_registry(pid, wid).web[@(scope)] boolValue];
        }
    }

    UCUWalk *w = nil;
    CGRect wf = ucu_frame(win);
    NSString *title = ucu_attr(win, kAXTitleAttribute) ?: @"";
    for (int attempt = 0; attempt < 12; attempt++) {
        UCU_POOL; // each walk's leftovers go before the next
        @synchronized(ucu_ax_lock(pid)) {
            UCURegistry *reg = ucu_registry(pid, wid);
            // A scoped walk adds to the registry; a full walk replaces it.
            if (scope == 0) [reg beginSnapshot];
            w = [UCUWalk new];
            w.reg = reg;
            w.nodes = [NSMutableArray array];
            w.maxNodes = max_nodes > 0 ? max_nodes : 400;
            w.maxDepth = max_depth;
            w.focused = focused;
            w.inMenu = popupRootIsMenu;
            CGRect clip = (popupRootIsMenu || CGRectIsNull(wf)) ? CGRectInfinite : wf;
            ucu_walk(w, (__bridge AXUIElementRef)root, scope > 0 ? 1 : 0, 0, inWeb, clip, nil, nil);
            if (scope == 0 && !popupRootIsMenu) {
                for (id menu in menus) ucu_walk(w, (__bridge AXUIElementRef)menu, 1, 0, NO, CGRectInfinite, nil, nil);
                [reg endSnapshot];
            } else if (scope == 0) {
                [reg endSnapshot];
            }
        }
        // Chromium builds its web tree asynchronously after accessibility is switched on:
        // during the first seconds, wait for page content instead of returning chrome only.
        // WebKit builds a web view's tree once something first asks for it: that read finds
        // the view as a group with no children at all, and one a moment later the page. A
        // process whose groups stay so for a second is not waking up, and is not waited for
        // again.
        if (w.webContent || scope > 0 || popupRootIsMenu) break;
        BOOL chromiumWarming = age >= 0 && age + attempt * 0.25 <= 4;
        BOOL webkitWaking = w.webPending && attempt < 4 && !ucu_web_settled(pid, NO);
        if (!chromiumWarming && !webkitWaking) {
            if (w.webPending) ucu_web_settled(pid, YES);
            break;
        }
        [NSThread sleepForTimeInterval:0.25];
    }
    CFRelease(win);
    NSMutableDictionary *res = [@{@"title": title, @"nodes": w.nodes, @"truncated": @((BOOL)(w.truncated || w.tooDeep)),
                                  @"x": @(wf.origin.x), @"y": @(wf.origin.y), @"w": @(wf.size.width), @"h": @(wf.size.height)} mutableCopy];
    if (hostWid != 0 && hostWid != wid) res[@"host_window"] = @(hostWid);
    return ucu_json(res);
}
