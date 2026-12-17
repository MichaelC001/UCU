// The panel under the menu bar item, written like the system's Wi-Fi and Bluetooth menus:
// "UCU" with a switch that pauses every agent, the apps agents work in now, and opening the
// window or quitting; settings live in the window. It takes the
// keyboard (Esc closes it) without activating ucu, and closes on any click elsewhere.
#import <AppKit/AppKit.h>
#import "bridge.h"
#import "ui_internal.h"
#import "ui_state.h"
#import "uikit.h"

static const CGFloat kPopMinWidth = 220, kPopMaxWidth = 300, kPopPad = 5, kPopGap = 5; // kPopGap: the space between groups

@interface UCUPopoverPanel : NSPanel
@end

@interface UCUPopover : NSObject
@property(nonatomic) UCUPopoverPanel *panel;
@property(nonatomic) id outsideMonitor, resignObserver;
- (void)close;
- (void)openWindow;
- (void)quit;
@end

static UCUPopover *ucu_popover(void) {
    static UCUPopover *p;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ p = [UCUPopover new]; });
    return p;
}

@implementation UCUPopoverPanel
- (BOOL)canBecomeKeyWindow { return YES; }
- (void)cancelOperation:(id)sender { [ucu_popover() close]; }
- (BOOL)performKeyEquivalent:(NSEvent *)e {
    NSEventModifierFlags mods = e.modifierFlags & NSEventModifierFlagDeviceIndependentFlagsMask;
    if (mods == NSEventModifierFlagCommand && [e.charactersIgnoringModifiers isEqual:@","]) { [ucu_popover() openWindow]; return YES; }
    if (mods == NSEventModifierFlagCommand && [e.charactersIgnoringModifiers isEqual:@"q"]) { [ucu_popover() quit]; return YES; }
    return [super performKeyEquivalent:e];
}
@end

// A row that highlights under the pointer, as a menu item does, and acts on a click.
@interface UCUMenuRow : NSStackView
@property(nonatomic, copy) void (^action)(void);
@property(nonatomic) BOOL hot;
@property(nonatomic) NSArray<NSTextField *> *tinted; // drawn white while highlighted
@end
@implementation UCUMenuRow
- (BOOL)wantsUpdateLayer { return YES; }
- (void)updateLayer {
    self.layer.cornerRadius = 7; // concentric with the panel: its radius less the padding
    self.layer.backgroundColor = self.hot ? NSColor.controlAccentColor.CGColor : NSColor.clearColor.CGColor;
}
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    for (NSTrackingArea *a in self.trackingAreas) [self removeTrackingArea:a];
    [self addTrackingArea:[[NSTrackingArea alloc] initWithRect:self.bounds
        options:NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways | NSTrackingInVisibleRect owner:self userInfo:nil]];
}
- (void)setHot:(BOOL)hot {
    _hot = hot;
    self.needsDisplay = YES;
    for (NSTextField *t in self.tinted) t.textColor = hot ? NSColor.whiteColor : NSColor.labelColor;
}
- (void)mouseEntered:(NSEvent *)e { self.hot = YES; }
- (void)mouseExited:(NSEvent *)e { self.hot = NO; }
- (BOOL)acceptsFirstMouse:(NSEvent *)e { return YES; }
- (void)mouseDown:(NSEvent *)e {}
- (void)mouseUp:(NSEvent *)e {
    if (NSPointInRect([self convertPoint:e.locationInWindow fromView:nil], self.bounds) && self.action) self.action();
}
@end

// Rows as in the system's own menus (Wi-Fi, Bluetooth): 13-point text set 9 points in, 24
// points tall; a section's title in 11-point bold grey.
static NSTextField *ucu_pop_text(NSString *text, CGFloat size, NSFontWeight weight, NSColor *color) {
    NSTextField *t = ucu_text(text, size, weight, color);
    t.lineBreakMode = NSLineBreakByTruncatingTail;
    [t setContentCompressionResistancePriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
    return t;
}

static NSStackView *ucu_pop_line(NSArray<NSView *> *views, CGFloat height) {
    NSStackView *row = [NSStackView stackViewWithViews:views];
    row.spacing = 8;
    row.edgeInsets = NSEdgeInsetsMake(0, 9, 0, 9);
    [row.heightAnchor constraintEqualToConstant:height].active = YES;
    return row;
}

// A row that acts, highlighting under the pointer: "打开 UCU…", "退出".
static UCUMenuRow *ucu_pop_item(NSString *title, void (^action)(void)) {
    NSTextField *t = ucu_pop_text(title, 13, NSFontWeightRegular, NSColor.labelColor);
    UCUMenuRow *row = [UCUMenuRow stackViewWithViews:@[t]];
    row.wantsLayer = YES;
    row.edgeInsets = NSEdgeInsetsMake(0, 9, 0, 9);
    [row.heightAnchor constraintEqualToConstant:24].active = YES;
    row.tinted = @[t];
    row.action = action;
    [row setAccessibilityRole:NSAccessibilityButtonRole];
    [row setAccessibilityLabel:title];
    return row;
}

@implementation UCUPopover
- (NSView *)content {
    UCUState *state = ucu_status_state();
    BOOL paused = state.paused;
    __weak UCUPopover *weakSelf = self;
    NSMutableArray<NSArray<NSView *> *> *groups = [NSMutableArray array];

    // "UCU" and a switch, on while agents may act: turning it off pauses them all.
    NSSwitch *on = [NSSwitch new];
    on.controlSize = NSControlSizeSmall;
    on.state = paused ? NSControlStateValueOff : NSControlStateValueOn;
    on.target = self;
    on.action = @selector(toggle:);
    [on setAccessibilityLabel:NSLocalizedString(@"Agents Can Work", nil)];
    NSStackView *head = ucu_pop_line(@[ucu_pop_text(@"UCU", 13, NSFontWeightSemibold, NSColor.labelColor)], 30);
    [head addView:on inGravity:NSStackViewGravityTrailing];
    NSMutableArray *top = [NSMutableArray arrayWithObject:head];
    if (paused) {
        [top addObject:ucu_pop_line(@[ucu_pop_text(NSLocalizedString(@"Paused. Agents wait until you turn this on.", nil), 12, NSFontWeightRegular, NSColor.secondaryLabelColor)], 22)];
    }
    [groups addObject:top];

    // The apps agents work in now, each with the agent's name.
    NSArray<UCUActivity *> *working = ucu_working(state);
    if (working.count) {
        NSMutableArray *g = [NSMutableArray arrayWithObject:ucu_pop_line(@[ucu_pop_text(NSLocalizedString(@"Working Now", nil), 11, NSFontWeightSemibold, NSColor.secondaryLabelColor)], 20)];
        for (UCUActivity *a in [working subarrayWithRange:NSMakeRange(0, MIN(4, working.count))]) {
            NSStackView *row = ucu_pop_line(@[ucu_thing_icon(a.icon, 18), ucu_pop_text(a.name, 13, NSFontWeightRegular, NSColor.labelColor)], 24);
            NSTextField *who = ucu_pop_text(a.client, 11, NSFontWeightRegular, NSColor.tertiaryLabelColor);
            [who setContentCompressionResistancePriority:NSLayoutPriorityRequired forOrientation:NSLayoutConstraintOrientationHorizontal];
            [row addView:who inGravity:NSStackViewGravityTrailing];
            [g addObject:row];
        }
        [groups addObject:g];
    }

    // A newer version, downloaded: it is installed when agents are idle, or now.
    if (state.extensionOutdated) {
        [groups addObject:@[
            ucu_pop_line(@[ucu_pop_text(NSLocalizedString(@"Chrome Extensions", nil), 13, NSFontWeightMedium, NSColor.labelColor)], 24),
            ucu_pop_line(@[ucu_pop_text(NSLocalizedString(@"Enable Developer mode", nil), 12, NSFontWeightRegular, NSColor.labelColor)], 24),
            ucu_pop_line(@[ucu_pop_text(NSLocalizedString(@"Switch UCU on and reload it", nil), 12, NSFontWeightRegular, NSColor.labelColor)], 24)
        ]];
    }
    if (state.manualUpdate.length) {
        if ([state.manualUpdate isEqual:@"recovery"]) {
            [groups addObject:@[
                ucu_pop_line(@[ucu_pop_text(NSLocalizedString(@"Old copy beside UCU.app: .UCU-update.app", nil), 12, NSFontWeightRegular, NSColor.labelColor)], 24),
                ucu_pop_line(@[ucu_pop_text(NSLocalizedString(@"Show hidden files in Finder with ⇧⌘.", nil), 12, NSFontWeightRegular, NSColor.labelColor)], 24)
            ]];
        } else {
            [groups addObject:@[ucu_pop_line(@[ucu_pop_text(NSLocalizedString(@"Install the update manually", nil), 13, NSFontWeightRegular, NSColor.labelColor)], 30)]];
        }
    } else if (state.update.length) {
        NSStackView *row = ucu_pop_line(@[ucu_pop_text([NSString stringWithFormat:NSLocalizedString(@"Version %@ Available", nil), state.update], 13, NSFontWeightRegular, NSColor.labelColor)], 30);
        UCUButton *now = [UCUButton buttonWithTitle:NSLocalizedString(@"Update Now", nil) target:self action:@selector(updateNow:)];
        now.controlSize = NSControlSizeSmall;
        [now setContentCompressionResistancePriority:NSLayoutPriorityRequired forOrientation:NSLayoutConstraintOrientationHorizontal];
        [row addView:now inGravity:NSStackViewGravityTrailing];
        [groups addObject:@[row]];
    }

    [groups addObject:@[ucu_pop_item(NSLocalizedString(@"Open UCU…", nil), ^{ [weakSelf openWindow]; }), ucu_pop_item(NSLocalizedString(@"Quit", nil), ^{ [weakSelf quit]; })]];

    NSMutableArray *views = [NSMutableArray array];
    for (NSArray *g in groups) [views addObjectsFromArray:g];
    NSStackView *stack = [NSStackView stackViewWithViews:views];
    stack.orientation = NSUserInterfaceLayoutOrientationVertical;
    stack.spacing = 0;
    stack.edgeInsets = NSEdgeInsetsMake(kPopPad, kPopPad, kPopPad, kPopPad);
    // Groups are told apart by space alone.
    for (NSArray *g in groups) [stack setCustomSpacing:kPopGap afterView:g.lastObject];
    // As wide as the widest row needs, within limits.
    CGFloat width = kPopMinWidth;
    for (NSView *v in views) width = MAX(width, v.fittingSize.width + 2 * kPopPad);
    width = MIN(width, kPopMaxWidth);
    for (NSView *v in views) [v.widthAnchor constraintEqualToConstant:width - 2 * kPopPad].active = YES;
    [stack.widthAnchor constraintEqualToConstant:width].active = YES;
    return ucu_glass(12, stack);
}

- (void)ensurePanel {
    if (!self.panel) {
        self.panel = (UCUPopoverPanel *)ucu_floating_panel(UCUPopoverPanel.class, NSMakeRect(0, 0, kPopMinWidth, 200), NSPopUpMenuWindowLevel,
                                                          NSWindowCollectionBehaviorTransient);
    }
}

- (void)showUnder:(NSStatusBarButton *)button {
    [self ensurePanel];
    [self refresh];
    NSRect item = button.window.frame;
    NSRect vis = button.window.screen.visibleFrame;
    NSSize size = self.panel.frame.size;
    CGFloat x = MIN(NSMinX(item) - 8, NSMaxX(vis) - size.width - 8);
    [self.panel setFrameTopLeftPoint:NSMakePoint(MAX(NSMinX(vis) + 8, x), NSMinY(item) - 6)];
    self.panel.alphaValue = 0;
    [self.panel makeKeyAndOrderFront:nil];
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
        ctx.duration = 0.12;
        self.panel.animator.alphaValue = 1;
    }];
    ucu_status_highlight(YES);
    // A click in another app, or anything that takes the keyboard from the panel: a click
    // in ucu's window, switching apps.
    __weak UCUPopover *weakSelf = self;
    self.outsideMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown
                                                                 handler:^(NSEvent *e) { [weakSelf close]; }];
    self.resignObserver = [NSNotificationCenter.defaultCenter addObserverForName:NSWindowDidResignKeyNotification object:self.panel
        queue:nil usingBlock:^(NSNotification *n) { [weakSelf close]; }];
}

- (void)refresh {
    if (!self.panel) return;
    NSRect old = self.panel.frame;
    NSView *content = [self content];
    self.panel.contentView = content;
    [content layoutSubtreeIfNeeded];
    NSSize size = ucu_glass_fitting(content);
    if (self.panel.visible) { // grown wider near the screen's right edge: still on screen
        NSRect vis = self.panel.screen.visibleFrame;
        CGFloat x = MAX(NSMinX(vis) + 8, MIN(NSMinX(old), NSMaxX(vis) - size.width - 8));
        [self.panel setFrame:NSMakeRect(x, NSMaxY(old) - size.height, size.width, size.height) display:YES];
    }
    else [self.panel setContentSize:size];
    [self.panel invalidateShadow]; // the rounded glass, not the window's rectangle
}

- (void)close {
    if (self.outsideMonitor) [NSEvent removeMonitor:self.outsideMonitor];
    if (self.resignObserver) [NSNotificationCenter.defaultCenter removeObserver:self.resignObserver];
    self.outsideMonitor = self.resignObserver = nil;
    [self.panel orderOut:nil];
    ucu_status_highlight(NO);
}

- (void)toggle:(NSSwitch *)sender { ucu_status_send(sender.state == NSControlStateValueOn ? UCUActionResume : UCUActionPause, @""); }
- (void)updateNow:(id)sender {
    [self close];
    ucu_status_send(UCUActionUpdateNow, @"");
}
- (void)openWindow {
    [self close];
    ucu_main_window_show_now(NO);
}
- (void)quit {
    [self close];
    ucu_status_send(UCUActionQuit, @"");
}
@end

void ucu_popover_toggle(NSStatusBarButton *button) {
    UCUPopover *p = ucu_popover();
    if (p.panel.visible) [p close];
    else [p showUnder:button];
}

void ucu_popover_refresh(void) {
    UCUPopover *p = ucu_popover();
    if (p.panel.visible) [p refresh];
}
