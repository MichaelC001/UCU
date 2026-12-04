// Menu bar status item and the pause shortcut. A click opens the item's panel (popover.m);
// choices go back to Go.
#import <AppKit/AppKit.h>
#import <Carbon/Carbon.h> // key codes
#import "overlay_internal.h"
#import "bridge.h"
#import "ui_internal.h"
#import "ui_state.h"
#import "util.h"
#include "_cgo_export.h"


@interface UCUStatus : NSObject
@property(nonatomic) NSStatusItem *item;
@property(nonatomic) UCUState *state;
@end

static UCUStatus *ucu_status(void) {
    static UCUStatus *status;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ status = [UCUStatus new]; });
    return status;
}

UCUState *ucu_status_state(void) { return ucu_status().state ?: [UCUState stateWithJSON:nil]; }

void ucu_status_send(NSString *action, NSString *arg) {
    ucuStatusAction((char *)action.UTF8String, (char *)(arg ?: @"").UTF8String);
}

NSString *ucu_site_input(NSString *text, BOOL *listed, NSString **problem) {
    char *r = ucuSiteInput((char *)(text ?: @"").UTF8String);
    NSArray<NSString *> *lines = [@(r) componentsSeparatedByString:@"\n"];
    free(r);
    *listed = lines.count > 1 && [lines[1] isEqual:@"1"];
    *problem = lines.count > 2 ? lines[2] : @"";
    return lines[0];
}

@implementation UCUStatus
- (void)clicked:(NSStatusBarButton *)sender { ucu_popover_toggle(sender); }

// The agent cursor's arrowhead for the menu bar: its outline, lightly filled, as a
// template image that takes the menu bar's color.
static NSImage *ucu_status_arrow(void) {
    NSImage *img = [NSImage imageWithSize:NSMakeSize(18, 18) flipped:YES drawingHandler:^BOOL(NSRect r) {
        CGContextRef ctx = NSGraphicsContext.currentContext.CGContext;
        CGContextTranslateCTM(ctx, 2.6, 2.6);
        CGContextScaleCTM(ctx, 0.92, 0.92);
        CGContextAddPath(ctx, ucu_cursor_arrow_path());
        CGContextSetFillColorWithColor(ctx, [NSColor colorWithWhite:0 alpha:0.3].CGColor);
        CGContextFillPath(ctx);
        CGContextAddPath(ctx, ucu_cursor_arrow_path());
        CGContextSetStrokeColorWithColor(ctx, NSColor.blackColor.CGColor);
        CGContextSetLineWidth(ctx, 1.5);
        CGContextSetLineJoin(ctx, kCGLineJoinRound);
        CGContextStrokePath(ctx);
        return YES;
    }];
    img.accessibilityDescription = @"ucu";
    return img;
}

// The icon with a dot at its top right, as a template too: a newer version is ready.
static NSImage *ucu_status_dotted(NSImage *icon) {
    NSImage *img = [NSImage imageWithSize:NSMakeSize(18, 18) flipped:NO drawingHandler:^BOOL(NSRect r) {
        [icon drawInRect:r];
        NSRect dot = NSMakeRect(12.5, 12.5, 5, 5);
        [NSGraphicsContext.currentContext setCompositingOperation:NSCompositingOperationClear];
        [[NSBezierPath bezierPathWithOvalInRect:NSInsetRect(dot, -1.25, -1.25)] fill];
        [NSGraphicsContext.currentContext setCompositingOperation:NSCompositingOperationSourceOver];
        [NSColor.blackColor setFill];
        [[NSBezierPath bezierPathWithOvalInRect:dot] fill];
        return YES;
    }];
    img.accessibilityDescription = [NSString stringWithFormat:@"%@, %@", icon.accessibilityDescription ?: @"ucu", NSLocalizedString(@"Update Available", nil)];
    return img;
}

- (void)refreshIcon {
    NSImage *img = self.state.paused ? [NSImage imageWithSystemSymbolName:@"pause.circle" accessibilityDescription:NSLocalizedString(@"UCU is paused", nil)] : ucu_status_arrow();
    if (self.state.update.length) img = ucu_status_dotted(img);
    img.template = YES;
    self.item.button.image = img;
}

@end

void ucu_status_highlight(BOOL on) { ucu_status().item.button.highlighted = on; }

void ucu_status_update(const char *state_json) {
    UCU_POOL;
    UCUState *state = [UCUState stateWithJSON:[NSData dataWithBytes:state_json length:strlen(state_json)]];
    dispatch_async(dispatch_get_main_queue(), ^{
        UCUStatus *s = ucu_status();
        s.state = state;
        if (!s.item && !getenv("UCU_HOME")) { // a daemon of its own (tests) stays out of the user's menu bar
            s.item = [NSStatusBar.systemStatusBar statusItemWithLength:NSSquareStatusItemLength];
            s.item.button.target = s;
            s.item.button.action = @selector(clicked:);
            [s.item.button sendActionOn:NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown];
        }
        [s refreshIcon];
        ucu_main_window_refresh();
        ucu_popover_refresh();
    });
}

// The pause shortcut: "esc3"/"esc2" (Escape pressed that many times within a second),
// "ctrl+opt+cmd+p", or "off". A global monitor sees the keys typed in other apps and a local
// one those typed in ucu's own windows; ucu's own foreground events carry a tag and are
// skipped.
static NSString *ucu_shortcut = @"off";
static id ucu_global_monitor, ucu_local_monitor;

static void ucu_hotkey_key(NSEvent *e) {
    static NSMutableArray<NSNumber *> *escapes;
    if (!escapes) escapes = [NSMutableArray array];
    if (e.CGEvent && CGEventGetIntegerValueField(e.CGEvent, kCGEventSourceUserData) == kUCUForegroundEventTag) return; // ucu's own foreground keys
    NSEventModifierFlags mods = e.modifierFlags & NSEventModifierFlagDeviceIndependentFlagsMask &
                                ~(NSEventModifierFlagCapsLock | NSEventModifierFlagFunction | NSEventModifierFlagNumericPad);
    if ([ucu_shortcut hasPrefix:@"esc"]) {
        if (e.keyCode != kVK_Escape || mods != 0 || e.isARepeat) { [escapes removeAllObjects]; return; }
        NSUInteger need = (NSUInteger)[[ucu_shortcut substringFromIndex:3] integerValue];
        NSTimeInterval now = e.timestamp;
        [escapes addObject:@(now)];
        while (escapes.count && now - escapes.firstObject.doubleValue > 1.0) [escapes removeObjectAtIndex:0];
        if (need > 0 && escapes.count >= need) { [escapes removeAllObjects]; ucuHotkeyFired(); }
    } else if ([ucu_shortcut isEqualToString:@"ctrl+opt+cmd+p"]) {
        NSEventModifierFlags want = NSEventModifierFlagControl | NSEventModifierFlagOption | NSEventModifierFlagCommand;
        if (e.keyCode == kVK_ANSI_P && mods == want) ucuHotkeyFired();
    }
}

void ucu_hotkey_set(const char *spec) {
    UCU_POOL;
    NSString *s = [NSString stringWithUTF8String:spec];
    dispatch_async(dispatch_get_main_queue(), ^{
        ucu_shortcut = s;
        BOOL off = [s isEqualToString:@"off"];
        if (off && ucu_global_monitor) {
            [NSEvent removeMonitor:ucu_global_monitor];
            [NSEvent removeMonitor:ucu_local_monitor];
            ucu_global_monitor = ucu_local_monitor = nil;
        } else if (!off && !ucu_global_monitor) {
            ucu_global_monitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskKeyDown handler:^(NSEvent *e) { ucu_hotkey_key(e); }];
            ucu_local_monitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskKeyDown handler:^NSEvent *(NSEvent *e) {
                ucu_hotkey_key(e);
                return e;
            }];
        }
    });
}
