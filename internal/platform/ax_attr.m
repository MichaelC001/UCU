// Attributes of accessibility elements, read and turned into what agents see: frames,
// labels, values, action names, and the one form of a node that snapshots and single
// elements share.
#import "ax_internal.h"
#import "util.h"

id ucu_attr(AXUIElementRef el, CFStringRef name) {
    CFTypeRef v = NULL;
    if (AXUIElementCopyAttributeValue(el, name, &v) != kAXErrorSuccess || !v) return nil;
    return CFBridgingRelease(v);
}

NSString *ucu_nonempty(id v) {
    return [v isKindOfClass:NSString.class] && [(NSString *)v length] ? v : nil;
}

CGRect ucu_rect(id position, id size) {
    CGPoint p; CGSize s;
    if (!position || !size) return CGRectNull;
    if (!AXValueGetValue((__bridge AXValueRef)position, kAXValueTypeCGPoint, &p)) return CGRectNull;
    if (!AXValueGetValue((__bridge AXValueRef)size, kAXValueTypeCGSize, &s)) return CGRectNull;
    return CGRectMake(p.x, p.y, s.width, s.height);
}

CGRect ucu_frame(AXUIElementRef el) {
    id pos = ucu_attr(el, kAXPositionAttribute), size = ucu_attr(el, kAXSizeAttribute);
    return ucu_rect(pos, size);
}

NSArray<NSString *> *ucu_actions(AXUIElementRef el) {
    CFArrayRef names = NULL;
    if (AXUIElementCopyActionNames(el, &names) != kAXErrorSuccess || !names) return @[];
    return CFBridgingRelease(names);
}

NSString *ucu_action_label(NSString *raw) {
    if ([raw hasPrefix:@"Name:"]) {
        NSString *name = [[raw substringFromIndex:5] componentsSeparatedByString:@"\n"].firstObject;
        return [name stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceCharacterSet];
    }
    return [raw hasPrefix:@"AX"] ? [raw substringFromIndex:2] : raw;
}

BOOL ucu_is_text_input(NSString *role, NSString *subrole) {
    static NSSet *roles;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ roles = [NSSet setWithArray:@[@"AXTextField", @"AXTextArea", @"AXComboBox", @"AXSearchField"]]; });
    return [roles containsObject:role] || [subrole isEqualToString:@"AXSecureTextField"];
}

NSString *ucu_label(AXUIElementRef el, NSString *role) {
    NSString *s = ucu_nonempty(ucu_attr(el, kAXTitleAttribute));
    if (!s) s = ucu_nonempty(ucu_attr(el, kAXDescriptionAttribute));
    if (!s && ucu_is_text_input(role, nil)) s = ucu_nonempty(ucu_attr(el, kAXPlaceholderValueAttribute));
    return s ?: @"";
}

id ucu_value_json(id value, NSString *role, NSString *subrole) {
    if ([subrole isEqualToString:@"AXSecureTextField"]) return nil;
    if ([value isKindOfClass:NSString.class]) {
        NSString *s = value;
        return s.length > 300 ? [[s substringToIndex:300] stringByAppendingString:@"…"] : s;
    }
    if ([value isKindOfClass:NSNumber.class]) return value;
    return nil;
}

// A web text area that is not a form control is a rich editor (contenteditable). Chromium
// gives form controls (input, textarea) an AXInvalid attribute, which editors lack; but one
// with a role of its own has it too, and tells itself only by the parts it has once there is
// something in it (Chrome 154, 2026-12-12).
BOOL ucu_is_rich_editor(AXUIElementRef el, NSString *role) {
    if (![role isEqualToString:@"AXTextArea"]) return NO;
    CFArrayRef names = NULL;
    if (AXUIElementCopyAttributeNames(el, &names) != kAXErrorSuccess || !names) return NO;
    NSArray *has = CFBridgingRelease(names);
    if (![has containsObject:@"AXInvalid"]) return YES;
    return [has containsObject:@"ChromeAXNodeId"] && [ucu_attr(el, kAXChildrenAttribute) count] > 0;
}

NSMutableDictionary *ucu_node_json(AXUIElementRef el, int ident, NSString *role, NSString *subrole,
                                   NSString *label, id value, CGRect frame, NSArray<NSString *> *actions, BOOL web) {
    NSMutableDictionary *n = [@{@"id": @(ident), @"role": role} mutableCopy];
    if (!CGRectIsNull(frame)) {
        n[@"x"] = @(frame.origin.x); n[@"y"] = @(frame.origin.y);
        n[@"w"] = @(frame.size.width); n[@"h"] = @(frame.size.height);
    }
    if (subrole.length) n[@"sub"] = subrole;
    if (label.length) n[@"label"] = label;
    if (value) n[@"value"] = value;
    NSMutableArray *names = [NSMutableArray array];
    for (NSString *a in actions)
        if (![a isEqualToString:@"AXScrollToVisible"]) [names addObject:ucu_action_label(a)];
    if (names.count) n[@"actions"] = names;
    if (web) n[@"web"] = @YES;
    BOOL textInput = ucu_is_text_input(role, subrole);
    if (textInput) n[@"text_input"] = @YES;
    // Rich editors (contenteditable) do not report value writes to the page as input. A page
    // that is one as a whole (designMode) is a web area whose value can be written.
    Boolean settable = false;
    if (web && (textInput ? ucu_is_rich_editor(el, role)
                          : [role isEqualToString:@"AXWebArea"] && AXUIElementIsAttributeSettable(el, kAXValueAttribute, &settable) == kAXErrorSuccess && settable))
        n[@"rich"] = @YES;
    if (web && textInput) {
        NSArray *classes = ucu_attr(el, CFSTR("AXDOMClassList"));
        if ([classes isKindOfClass:NSArray.class] && classes.count) n[@"classes"] = [classes componentsJoinedByString:@" "];
    }
    if (web && [role isEqualToString:@"AXPopUpButton"]) {
        // A <select> shows its option, also as a menu item of its own in Chromium; a button
        // that opens a menu of the page shows neither (Electron 44, macOS 27.2, 2026-12-12).
        BOOL shows = [value isKindOfClass:NSString.class] && [value length];
        id first = shows ? nil : [ucu_attr(el, kAXChildrenAttribute) firstObject];
        if (shows || (first && [ucu_attr((__bridge AXUIElementRef)first, kAXRoleAttribute) isEqual:(__bridge id)kAXMenuItemRole])) n[@"choice"] = @YES;
    }
    if (web && [role isEqualToString:@"AXIncrementor"]) {
        id min = ucu_attr(el, kAXMinValueAttribute), max = ucu_attr(el, kAXMaxValueAttribute);
        if ([min isKindOfClass:NSNumber.class]) n[@"min"] = min;
        if ([max isKindOfClass:NSNumber.class]) n[@"max"] = max;
    }
    return n;
}

NSDictionary *ucu_element_json(AXUIElementRef el, int ident, BOOL web) {
    NSString *role = ucu_attr(el, kAXRoleAttribute) ?: @"";
    NSString *subrole = ucu_attr(el, kAXSubroleAttribute) ?: @"";
    id value = ucu_attr(el, kAXValueAttribute);
    // A single field is also read back to verify an insertion beyond the listing's 300 characters.
    BOOL full = ucu_is_text_input(role, subrole) && ![subrole isEqual:@"AXSecureTextField"] && [value isKindOfClass:NSString.class];
    NSMutableDictionary *n = ucu_node_json(el, ident, role, subrole, ucu_label(el, role),
                                           full ? value : ucu_value_json(value, role, subrole),
                                           ucu_frame(el), ucu_actions(el), web);
    if ([ucu_attr(el, kAXFocusedAttribute) boolValue]) n[@"focused"] = @YES;
    if ([ucu_attr(el, kAXEnabledAttribute) isEqual:@NO]) n[@"disabled"] = @YES;
    n[@"window"] = @(ucu_window_id_of(el));
    return n;
}
