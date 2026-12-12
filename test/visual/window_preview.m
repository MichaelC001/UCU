// Draws the UCU window, whole, from made-up data, to review its look without showing
// anything: the window sits below the wallpaper, over a plain backdrop, and window_still
// has the window server compose the two, so the glass shows what is behind it (a capture of
// the window alone turns glass grey). It needs a display at least as tall as the window.
// Usage: window_preview <out.png> <window_still> [dark] -AppleLanguages '(zh-Hans)'
// The window's sources are compiled in here, so this follows them; the state is the JSON
// internal/control/status.go pushes.
#import <objc/runtime.h>
#include "uikit.m"
#include "ui_state.m"
#include "form.m"
#include "permissions.m"
#include "harness_icon.m"
#include "window.m"
#include "approvals.m"

static UCUState *gState;
UCUState *ucu_status_state(void) { return gState; }
void ucu_status_send(NSString *action, NSString *arg) {}
void ucu_status_highlight(BOOL on) {}
NSString *ucu_site_input(NSString *text, BOOL *listed) { return @""; }

static NSString *T(NSString *k) { return NSLocalizedString(k, nil); }

static void makeState(void) {
    int64_t now = (int64_t)NSDate.date.timeIntervalSince1970;
    BOOL zh = [NSBundle.mainBundle.preferredLocalizations.firstObject hasPrefix:@"zh"];
    NSString *calc = zh ? @"计算器" : @"Calculator", *edit = zh ? @"文本编辑" : @"TextEdit", *messages = zh ? @"信息" : @"Messages";
    NSDictionary *j = @{
        @"paused": @NO, @"confirm": @YES, @"needs_input_monitoring": @NO, @"all_sites": @NO, @"version": @"0.2.1",
        @"shortcut": @"esc3", @"shortcuts": @[@[@"esc3", T(@"Esc Three Times")]],
        @"activity": @[
            @{@"client": @"Claude Code", @"name": calc, @"icon": @"/System/Applications/Calculator.app", @"verb": T(@"clicking"), @"at": @(now)},
            @{@"client": @"Codex", @"name": edit, @"icon": @"/System/Applications/TextEdit.app", @"verb": T(@"typing"), @"at": @(now)}],
        @"approvals": @[
            @{@"label": calc, @"key": @"com.apple.calculator", @"allow": @YES},
            @{@"label": edit, @"key": @"com.apple.TextEdit", @"allow": @YES},
            @{@"label": messages, @"key": @"com.apple.MobileSMS", @"allow": @NO},
            @{@"label": T(@"Titles of All Windows"), @"key": @"window_titles", @"allow": @YES}],
        @"rules": @[@{@"label": @"installer", @"key": @"r1"}],
        @"integrations": @[
            @{@"id": @"claude", @"name": @"Claude Code", @"connected": @YES, @"available": @YES},
            @{@"id": @"codex", @"name": @"Codex", @"connected": @YES, @"available": @YES},
            @{@"id": @"antigravity", @"name": @"Antigravity", @"connected": @YES, @"available": @YES},
            @{@"id": @"pi", @"name": @"Pi", @"connected": @NO, @"available": @YES}],
    };
    gState = [UCUState stateWithJSON:[NSJSONSerialization dataWithJSONObject:j options:0 error:nil]];
}

// Controls and materials draw as in the window in use, though it never becomes active.
static BOOL yes(id self, SEL _cmd) { return YES; }
static void looksActive(void) {
    method_setImplementation(class_getInstanceMethod(NSWindow.class, @selector(isKeyWindow)), (IMP)yes);
    method_setImplementation(class_getInstanceMethod(NSWindow.class, @selector(isMainWindow)), (IMP)yes);
    method_setImplementation(class_getInstanceMethod(NSApplication.class, @selector(isActive)), (IMP)yes);
}
static void activeGlass(NSView *v) {
    if ([v isKindOfClass:NSVisualEffectView.class]) ((NSVisualEffectView *)v).state = NSVisualEffectStateActive;
    for (NSView *s in v.subviews) activeGlass(s);
}

static void hide(NSWindow *w, int below) {
    w.level = CGWindowLevelForKey(kCGDesktopWindowLevelKey) - below;
    w.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorStationary;
    [w orderFrontRegardless];
}

static void draw(NSString *out, NSString *still) {
    NSScreen *screen = NSScreen.screens[0];
    for (NSScreen *s in NSScreen.screens) if (NSHeight(s.frame) > NSHeight(screen.frame)) screen = s;
    static NSWindow *back;
    back = [[NSWindow alloc] initWithContentRect:screen.frame styleMask:NSWindowStyleMaskBorderless backing:NSBackingStoreBuffered defer:NO];
    back.backgroundColor = [NSColor colorWithSRGBRed:0.36 green:0.42 blue:0.48 alpha:1];
    hide(back, 2);

    UCUMainWindow *m = ucu_main();
    [m build];
    [m redrawIfChanged];
    [m.content layoutSubtreeIfNeeded];
    NSWindow *w = m.window;
    CGFloat titlebar = NSHeight(w.frame) - NSHeight(w.contentLayoutRect);
    [w setContentSize:NSMakeSize(kWidth, m.content.fittingSize.height + titlebar)];
    [w setFrameTopLeftPoint:NSMakePoint(NSMinX(screen.frame) + 60, NSMaxY(screen.frame) - 60)];
    hide(w, 1);
    NSScrollView *scroll = m.content.enclosingScrollView;
    [scroll.contentView scrollToPoint:NSMakePoint(0, -scroll.contentInsets.top)];
    [scroll reflectScrolledClipView:scroll.contentView];
    activeGlass(w.contentView);
    // The apps' icons load in the background.
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 3 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
        NSRect r = NSInsetRect(w.frame, -30, -30);
        NSTask *t = [NSTask new];
        t.executableURL = [NSURL fileURLWithPath:still];
        NSMutableArray *args = [NSMutableArray arrayWithObject:@(getpid()).stringValue];
        for (NSNumber *n in @[@(NSMinX(r)), @(NSMaxY(NSScreen.screens[0].frame) - NSMaxY(r)), @(NSWidth(r)), @(NSHeight(r))]) [args addObject:n.stringValue];
        t.arguments = [args arrayByAddingObject:out];
        [t launchAndReturnError:nil];
        [t waitUntilExit];
        exit(t.terminationStatus);
    });
}

int main(int argc, char **argv) {
    @autoreleasepool {
        NSString *out = @(argv[1]), *still = @(argv[2]);
        BOOL dark = argc > 3 && !strcmp(argv[3], "dark");
        [NSApplication sharedApplication];
        NSApp.activationPolicy = NSApplicationActivationPolicyAccessory;
        NSApp.appearance = [NSAppearance appearanceNamed:dark ? NSAppearanceNameDarkAqua : NSAppearanceNameAqua];
        NSApp.applicationIconImage = [[NSImage alloc] initWithContentsOfFile:@"packaging/AppIcon.icns"];
        looksActive();
        makeState();
        dispatch_async(dispatch_get_main_queue(), ^{
            // Colors with alpha are fixed when made, by the current drawing appearance.
            [NSApp.effectiveAppearance performAsCurrentDrawingAppearance:^{ draw(out, still); }];
        });
        [NSApp run];
    }
}
