#import "form.h"
#import "uikit.h"

// A section's rounded group: a light veil over the window's translucent material, as
// System Settings draws its groups.
@interface UCUGroup : NSView
@end
@implementation UCUGroup
- (BOOL)wantsUpdateLayer { return YES; }
- (void)updateLayer {
    BOOL dark = ucu_is_dark(self.effectiveAppearance);
    self.layer.cornerRadius = kGroupRadius;
    self.layer.backgroundColor = [NSColor colorWithWhite:1 alpha:dark ? 0.06 : 0.5].CGColor;
    self.layer.borderWidth = 1.0 / MAX(1, self.window.backingScaleFactor);
    self.layer.borderColor = [NSColor colorWithWhite:dark ? 1 : 0 alpha:dark ? 0.07 : 0.05].CGColor;
}
@end

@implementation UCURow
- (BOOL)wantsUpdateLayer { return YES; }
- (void)updateLayer {
    self.layer.cornerRadius = 6;
    self.layer.backgroundColor = self.selected ? NSColor.unemphasizedSelectedContentBackgroundColor.CGColor : NSColor.clearColor.CGColor;
}
- (void)setSelected:(BOOL)selected { _selected = selected; self.needsDisplay = YES; }
- (void)setHoverView:(NSView *)v {
    _hoverView = v;
    v.hidden = YES;
    [self updateTrackingAreas];
}
- (void)viewDidMoveToWindow {
    [super viewDidMoveToWindow];
    [self updateTrackingAreas];
}
- (void)setHovering:(BOOL)on { self.hoverView.hidden = !on; }
// The window redraws its rows when the state changes: a new row under the pointer shows
// its hover view at once, not after the pointer moves.
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    for (NSTrackingArea *t in self.trackingAreas) [self removeTrackingArea:t];
    if (!self.hoverView || !self.window) return;
    [self addTrackingArea:[[NSTrackingArea alloc] initWithRect:NSZeroRect
        options:NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways | NSTrackingInVisibleRect owner:self userInfo:nil]];
    [self setHovering:NSPointInRect([self convertPoint:self.window.mouseLocationOutsideOfEventStream fromView:nil], self.bounds)];
}
- (void)mouseEntered:(NSEvent *)event { [self setHovering:YES]; }
- (void)mouseExited:(NSEvent *)event { [self setHovering:NO]; }
- (void)mouseDown:(NSEvent *)event {
    if (self.onSelect) self.onSelect(self);
    else [super mouseDown:event];
}
@end

NSView *ucu_mono(NSString *symbol) { return ucu_mono_sized(symbol, 22); }

UCURow *ucu_row(NSView *leading, NSString *title, NSString *detail, NSView *trailing) {
    NSStackView *text = [NSStackView stackViewWithViews:@[ucu_text(title, 13, NSFontWeightRegular, NSColor.labelColor)]];
    text.orientation = NSUserInterfaceLayoutOrientationVertical;
    text.alignment = NSLayoutAttributeLeading;
    text.spacing = 1;
    if (detail.length) [text addArrangedSubview:ucu_wrapping_label(detail, 11, NSColor.secondaryLabelColor, 360)];
    [text setContentHuggingPriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
    UCURow *row = [UCURow new];
    row.wantsLayer = YES;
    row.spacing = 10;
    row.alignment = NSLayoutAttributeCenterY;
    row.edgeInsets = NSEdgeInsetsMake(8, 8, 8, 8);
    if (leading) [row addArrangedSubview:leading];
    [row addArrangedSubview:text];
    if (trailing) {
        // The text takes the spare width. A stack view stretches as easily as the text does,
        // and with nothing to choose between them each layout could pick another.
        if ([trailing isKindOfClass:NSStackView.class])
            [(NSStackView *)trailing setHuggingPriority:NSLayoutPriorityRequired - 1 forOrientation:NSLayoutConstraintOrientationHorizontal];
        [row addView:trailing inGravity:NSStackViewGravityTrailing];
    }
    [row.heightAnchor constraintGreaterThanOrEqualToConstant:42].active = YES;
    // A row centered on its line ignores the insets above and below it (macOS 27.2), so a detail
    // that wraps filled the row to its edges. 5.5 is the room a one-line detail has in 42. Not
    // on a title alone: its stack then stretches to the limit and the title sits too high.
    if (detail.length) [row.heightAnchor constraintGreaterThanOrEqualToAnchor:text.heightAnchor constant:2 * 5.5].active = YES;
    return row;
}

// Extra views (a list's +/− bar) go last.
NSView *ucu_group(NSArray<NSView *> *rows) {
    UCUGroup *g = [UCUGroup new];
    g.wantsLayer = YES;
    NSStackView *stack = [NSStackView new];
    stack.orientation = NSUserInterfaceLayoutOrientationVertical;
    stack.spacing = 0;
    stack.edgeInsets = NSEdgeInsetsMake(2, kRowPad - 8, 2, kRowPad - 8);
    stack.translatesAutoresizingMaskIntoConstraints = NO;
    for (NSUInteger i = 0; i < rows.count; i++) {
        if (i > 0) {
            NSBox *line = [NSBox new];
            line.boxType = NSBoxSeparator;
            [stack addArrangedSubview:line];
            [line.widthAnchor constraintEqualToAnchor:stack.widthAnchor constant:-2 * kRowPad].active = YES;
        }
        [stack addArrangedSubview:rows[i]];
        [rows[i].widthAnchor constraintEqualToAnchor:stack.widthAnchor constant:-2 * (kRowPad - 8)].active = YES;
    }
    [g addSubview:stack];
    [NSLayoutConstraint activateConstraints:@[
        [stack.leadingAnchor constraintEqualToAnchor:g.leadingAnchor], [stack.trailingAnchor constraintEqualToAnchor:g.trailingAnchor],
        [stack.topAnchor constraintEqualToAnchor:g.topAnchor], [stack.bottomAnchor constraintEqualToAnchor:g.bottomAnchor],
    ]];
    return g;
}

NSView *ucu_state(NSString *text) {
    NSStackView *s = [NSStackView stackViewWithViews:@[ucu_symbol(@"checkmark", 11, NSColor.secondaryLabelColor),
                                                       ucu_text(text, 13, NSFontWeightRegular, NSColor.secondaryLabelColor)]];
    s.spacing = 4;
    return s;
}
