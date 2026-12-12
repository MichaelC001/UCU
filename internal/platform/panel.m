// Prompts the daemon shows the user: app approval, confirmation before a risky action or
// on a payment page, and handing a step to the user. They look and sit like the system's
// notification banners: top right, stacked downward, glass, system buttons. They never
// take keyboard focus: the panel does not activate ucu and cannot become the key window.
// One click answers; buttons accept the first click.
#import <AppKit/AppKit.h>
#import "bridge.h"
#import "uikit.h"
#import "util.h"

static const CGFloat kBannerWidth = 356, kBannerPad = 12, kBannerRadius = 22, kBannerGap = 10;

@interface UCUPromptPanel : NSPanel
@end
@implementation UCUPromptPanel
- (BOOL)canBecomeKeyWindow { return NO; }
- (BOOL)canBecomeMainWindow { return NO; }
@end

@interface UCUPrompt : NSObject
@property(nonatomic) UCUPromptPanel *panel;
@property(nonatomic) NSView *root;
@property(nonatomic) NSStackView *moreRow;
@property(nonatomic) NSTextField *when;
@property(nonatomic) NSTimer *timer;
@property(nonatomic) double remaining, countdown;
@property(nonatomic) NSInteger defaultIndex;
@property(nonatomic) NSView *progress; // fills along the bottom during a countdown
@property(nonatomic, copy) void (^done)(NSInteger choice);
@property(nonatomic) NSString *token;
@property(nonatomic) NSScreen *screen; // where it shows: the pointer's screen when it opened
@end

static NSMutableArray<UCUPrompt *> *ucu_open_prompts(void) {
    static NSMutableArray *open;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ open = [NSMutableArray array]; });
    return open;
}

// The screen the pointer is on: the one the user is looking at, if any.
static NSScreen *ucu_pointer_screen(void) {
    NSPoint p = NSEvent.mouseLocation;
    for (NSScreen *s in NSScreen.screens)
        if (NSPointInRect(p, s.frame)) return s;
    return NSScreen.mainScreen ?: NSScreen.screens.firstObject;
}

// Top right of each screen, oldest first, like notifications.
static void ucu_prompts_restack(BOOL animate) {
    NSMutableDictionary<NSValue *, NSNumber *> *tops = [NSMutableDictionary dictionary];
    for (UCUPrompt *p in ucu_open_prompts()) {
        // Kept apart from the panel's own screen, which is wherever its frame is now: just
        // above a screen's top edge is on the screen above, where two are stacked.
        NSScreen *screen = [NSScreen.screens containsObject:p.screen] ? p.screen : ucu_pointer_screen();
        NSValue *key = [NSValue valueWithRect:screen.frame];
        NSRect vis = screen.visibleFrame;
        CGFloat top = tops[key] ? tops[key].doubleValue : NSMaxY(vis) - kBannerGap;
        NSSize size = ucu_glass_fitting(p.root);
        NSRect frame = NSMakeRect(NSMaxX(vis) - size.width - 14, top - size.height, size.width, size.height);
        if (animate) [p.panel.animator setFrame:frame display:YES];
        else [p.panel setFrame:frame display:YES];
        tops[key] = @(NSMinY(frame) - kBannerGap);
    }
}

@implementation UCUPrompt
- (void)pressed:(NSButton *)sender { [self finish:sender.tag]; }

- (void)showMore:(NSButton *)sender {
    sender.hidden = YES;
    self.moreRow.hidden = NO;
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
        ctx.duration = 0.2;
        ucu_prompts_restack(YES);
    }];
}

- (void)tick {
    self.remaining -= 1;
    if (self.remaining <= 0) { [self finish:self.defaultIndex]; return; }
    self.when.stringValue = [NSString stringWithFormat:NSLocalizedString(@"in %d s", nil), (int)self.remaining];
}

- (void)finish:(NSInteger)choice {
    if (!self.done) return;
    void (^done)(NSInteger) = self.done;
    self.done = nil;
    [self.timer invalidate];
    [ucu_open_prompts() removeObject:self];
    UCUPromptPanel *panel = self.panel;
    panel.ignoresMouseEvents = YES; // answered: nothing on it can be pressed while it fades
    NSMutableArray<NSView *> *views = [NSMutableArray arrayWithObject:panel.contentView];
    while (views.count) {
        NSView *v = views.lastObject;
        [views removeLastObject];
        if ([v isKindOfClass:NSButton.class]) ((NSButton *)v).enabled = NO;
        [views addObjectsFromArray:v.subviews];
    }
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
        ctx.duration = 0.18;
        panel.animator.alphaValue = 0;
        ucu_prompts_restack(YES);
    } completionHandler:^{ [panel orderOut:nil]; }];
    done(choice);
}
@end

// The icon: an app's (a bundle path) or a symbol, with a small second icon on its corner.
static NSView *ucu_prompt_icon(NSDictionary *spec) {
    const CGFloat side = 38, badge = 18;
    NSView *box = [NSView new];
    box.translatesAutoresizingMaskIntoConstraints = NO;
    NSString *icon = spec[@"icon"];
    NSImageView *main;
    if ([icon hasPrefix:@"/"]) {
        main = [NSImageView imageViewWithImage:[NSWorkspace.sharedWorkspace iconForFile:icon]];
        main.imageScaling = NSImageScaleProportionallyUpOrDown;
    } else {
        NSColor *tint = [spec[@"tint"] isEqual:@"yellow"] ? NSColor.systemYellowColor : NSColor.secondaryLabelColor;
        main = ucu_symbol(icon.length ? icon : @"hand.raised", 25, tint);
    }
    main.translatesAutoresizingMaskIntoConstraints = NO;
    [box addSubview:main];
    [NSLayoutConstraint activateConstraints:@[
        [box.widthAnchor constraintEqualToConstant:side], [box.heightAnchor constraintEqualToConstant:side],
        [main.centerXAnchor constraintEqualToAnchor:box.centerXAnchor], [main.centerYAnchor constraintEqualToAnchor:box.centerYAnchor],
        [main.widthAnchor constraintLessThanOrEqualToConstant:side], [main.heightAnchor constraintLessThanOrEqualToConstant:side],
    ]];
    NSString *b = spec[@"badge"];
    NSImage *small = [b isEqual:@"ucu"] ? NSApp.applicationIconImage : [b hasPrefix:@"/"] ? [NSWorkspace.sharedWorkspace iconForFile:b] : nil;
    if (small) {
        NSImageView *bv = [NSImageView imageViewWithImage:small];
        bv.imageScaling = NSImageScaleProportionallyUpOrDown;
        bv.translatesAutoresizingMaskIntoConstraints = NO;
        bv.shadow = [NSShadow new];
        bv.shadow.shadowBlurRadius = 2;
        bv.shadow.shadowOffset = NSMakeSize(0, -1);
        bv.shadow.shadowColor = [NSColor colorWithWhite:0 alpha:0.35];
        [box addSubview:bv];
        [NSLayoutConstraint activateConstraints:@[
            [bv.widthAnchor constraintEqualToConstant:badge], [bv.heightAnchor constraintEqualToConstant:badge],
            [bv.trailingAnchor constraintEqualToAnchor:box.trailingAnchor constant:4],
            [bv.bottomAnchor constraintEqualToAnchor:box.bottomAnchor constant:3],
        ]];
    }
    return box;
}

static UCUButton *ucu_prompt_button(UCUPrompt *p, NSString *title, NSInteger tag, BOOL danger) {
    UCUButton *b = [UCUButton buttonWithTitle:title target:p action:@selector(pressed:)];
    b.controlSize = NSControlSizeLarge;
    b.tag = tag;
    b.hasDestructiveAction = danger;
    if (danger) { // red even in a panel that is never key, where the system draws it grey
        NSMutableParagraphStyle *center = [NSMutableParagraphStyle new];
        center.alignment = NSTextAlignmentCenter;
        b.attributedTitle = [[NSAttributedString alloc] initWithString:title attributes:@{
            NSForegroundColorAttributeName: NSColor.systemRedColor, NSFontAttributeName: b.font, NSParagraphStyleAttributeName: center}];
    }
    if (@available(macOS 26.0, *)) b.borderShape = NSControlBorderShapeCapsule;
    return b;
}

static NSStackView *ucu_prompt_row(NSArray<NSView *> *views) {
    NSStackView *row = [NSStackView stackViewWithViews:views];
    row.distribution = NSStackViewDistributionFillEqually;
    row.spacing = 6;
    return row;
}

static NSArray<NSNumber *> *ucu_indices(id v) { return [v isKindOfClass:NSArray.class] ? v : @[]; }

static UCUPrompt *ucu_prompt_build(NSDictionary *spec) {
    UCUPrompt *p = [UCUPrompt new];
    NSArray<NSString *> *titles = spec[@"buttons"];
    p.token = spec[@"token"];
    p.defaultIndex = [spec[@"default"] integerValue];
    p.remaining = p.countdown = [spec[@"countdown"] doubleValue];
    NSSet *danger = [NSSet setWithArray:ucu_indices(spec[@"danger"])];
    const CGFloat textWidth = kBannerWidth - 2 * kBannerPad - 38 - 10;

    NSTextField *title = ucu_wrapping_label(spec[@"title"], 13, NSColor.labelColor, textWidth - 44);
    title.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
    p.when = ucu_text(p.countdown > 0 ? [NSString stringWithFormat:NSLocalizedString(@"in %d s", nil), (int)p.countdown] : NSLocalizedString(@"now", nil), 11,
                      NSFontWeightRegular, NSColor.secondaryLabelColor);
    [p.when setContentCompressionResistancePriority:NSLayoutPriorityRequired forOrientation:NSLayoutConstraintOrientationHorizontal];
    NSStackView *head = [NSStackView stackViewWithViews:@[title]];
    head.alignment = NSLayoutAttributeFirstBaseline;
    [head addView:p.when inGravity:NSStackViewGravityTrailing];
    NSTextField *message = ucu_wrapping_label(spec[@"message"], 12.5, [NSColor.labelColor colorWithAlphaComponent:0.82], textWidth);
    message.hidden = ![spec[@"message"] length];
    NSStackView *text = [NSStackView stackViewWithViews:@[head, message]];
    text.orientation = NSUserInterfaceLayoutOrientationVertical;
    text.alignment = NSLayoutAttributeLeading;
    text.spacing = 2;
    [text.widthAnchor constraintEqualToConstant:textWidth].active = YES;
    [head.widthAnchor constraintEqualToAnchor:text.widthAnchor].active = YES;
    [title setContentHuggingPriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
    NSStackView *top = [NSStackView stackViewWithViews:@[ucu_prompt_icon(spec), text]];
    top.alignment = NSLayoutAttributeTop;
    top.spacing = 10;

    // The row of buttons, and the ones held back behind "more" until asked for.
    NSMutableArray *rowViews = [NSMutableArray array], *moreViews = [NSMutableArray array];
    for (NSNumber *i in ucu_indices(spec[@"row"]))
        if (i.integerValue < (NSInteger)titles.count)
            [rowViews addObject:ucu_prompt_button(p, titles[i.integerValue], i.integerValue, [danger containsObject:i])];
    for (NSNumber *i in ucu_indices(spec[@"more"]))
        if (i.integerValue < (NSInteger)titles.count)
            [moreViews addObject:ucu_prompt_button(p, titles[i.integerValue], i.integerValue, [danger containsObject:i])];
    NSStackView *row = ucu_prompt_row(rowViews);
    NSMutableArray *stackViews = [NSMutableArray arrayWithObjects:top, row, nil];
    if (moreViews.count) {
        UCUButton *more = [UCUButton buttonWithTitle:@"" target:p action:@selector(showMore:)];
        more.image = [NSImage imageWithSystemSymbolName:@"ellipsis" accessibilityDescription:NSLocalizedString(@"More Options", nil)];
        more.imagePosition = NSImageOnly;
        more.controlSize = NSControlSizeLarge;
        if (@available(macOS 26.0, *)) more.borderShape = NSControlBorderShapeCircle;
        [more setAccessibilityLabel:NSLocalizedString(@"More Options", nil)];
        [row addView:more inGravity:NSStackViewGravityTrailing];
        row.distribution = NSStackViewDistributionFill;
        for (NSUInteger i = 1; i < rowViews.count; i++)
            [((NSView *)rowViews[i]).widthAnchor constraintEqualToAnchor:((NSView *)rowViews[0]).widthAnchor].active = YES;
        p.moreRow = ucu_prompt_row(moreViews);
        p.moreRow.hidden = YES;
        [stackViews addObject:p.moreRow];
    }
    NSStackView *stack = [NSStackView stackViewWithViews:stackViews];
    stack.orientation = NSUserInterfaceLayoutOrientationVertical;
    stack.alignment = NSLayoutAttributeLeading;
    stack.spacing = 11;
    stack.edgeInsets = NSEdgeInsetsMake(kBannerPad, kBannerPad, kBannerPad, kBannerPad);
    for (NSView *v in stackViews) [v.widthAnchor constraintEqualToConstant:kBannerWidth - 2 * kBannerPad].active = YES;
    [stack.widthAnchor constraintEqualToConstant:kBannerWidth].active = YES;

    // A countdown fills a thin line under the buttons.
    if (p.countdown > 0) {
        NSView *track = [NSView new];
        track.wantsLayer = YES;
        track.layer.cornerRadius = 1.5;
        track.layer.backgroundColor = [NSColor.labelColor colorWithAlphaComponent:0.12].CGColor;
        [track.heightAnchor constraintEqualToConstant:3].active = YES;
        [stack addArrangedSubview:track];
        [track.widthAnchor constraintEqualToConstant:kBannerWidth - 2 * kBannerPad - 8].active = YES;
        [stack setCustomSpacing:10 afterView:row];
        NSView *fill = [NSView new];
        fill.wantsLayer = YES;
        fill.layer.cornerRadius = 1.5;
        fill.layer.backgroundColor = NSColor.secondaryLabelColor.CGColor;
        fill.frame = NSMakeRect(0, 0, 0, 3);
        [track addSubview:fill];
        p.progress = fill;
    }

    p.root = ucu_glass(kBannerRadius, stack);
    UCUPromptPanel *panel = (UCUPromptPanel *)ucu_floating_panel(UCUPromptPanel.class, NSMakeRect(0, 0, kBannerWidth, 120),
                                                                 NSStatusWindowLevel + 1, // above the agent cursor
                                                                 NSWindowCollectionBehaviorStationary);
    panel.title = spec[@"title"] ?: @"ucu";
    panel.contentView = p.root;
    [p.root layoutSubtreeIfNeeded];
    NSScreen *screen = p.screen = ucu_pointer_screen();
    [panel setFrame:NSMakeRect(NSMaxX(screen.visibleFrame) - kBannerWidth - 14, NSMaxY(screen.visibleFrame), kBannerWidth, ucu_glass_fitting(p.root).height)
            display:NO];
    [panel invalidateShadow];
    p.panel = panel;
    return p;
}

// Tokens of prompts dismissed before they were shown. Main thread only.
static NSMutableSet *ucu_dismissed_early(void) {
    static NSMutableSet *tokens;
    if (!tokens) tokens = [NSMutableSet set];
    return tokens;
}

// Shows a prompt and blocks the calling (non-main) thread until a button is pressed.
// Returns the button index, or -1 when the timeout passes first. With a countdown, the
// default button is chosen when it ends.
int ucu_prompt(const char *spec_json, double timeout) {
    UCU_POOL;
    NSData *data = [NSData dataWithBytes:spec_json length:strlen(spec_json)];
    NSDictionary *spec = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if (![spec isKindOfClass:NSDictionary.class] || NSThread.isMainThread) return -1;
    __block NSInteger choice = -1;
    __block UCUPrompt *prompt = nil;
    __block BOOL early = NO;
    dispatch_semaphore_t answered = dispatch_semaphore_create(0);
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSString *token = spec[@"token"];
        if ([token isKindOfClass:NSString.class] && [ucu_dismissed_early() containsObject:token]) {
            [ucu_dismissed_early() removeObject:token];
            early = YES;
            return;
        }
        prompt = ucu_prompt_build(spec);
        prompt.done = ^(NSInteger c) { choice = c; dispatch_semaphore_signal(answered); };
        [ucu_open_prompts() addObject:prompt];
        ucu_prompts_restack(NO);
        // Slides in from the right edge, as a notification does.
        NSRect to = prompt.panel.frame;
        [prompt.panel setFrame:NSOffsetRect(to, 24, 0) display:NO];
        prompt.panel.alphaValue = 0;
        [prompt.panel orderFrontRegardless];
        [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
            ctx.duration = 0.24;
            ctx.timingFunction = [CAMediaTimingFunction functionWithName:kCAMediaTimingFunctionEaseOut];
            prompt.panel.animator.alphaValue = 1;
            [prompt.panel.animator setFrame:to display:YES];
        }];
        if (prompt.countdown > 0) {
            // In every run loop mode: it counts down while the user drags or holds a menu open.
            prompt.timer = [NSTimer timerWithTimeInterval:1 target:prompt selector:@selector(tick) userInfo:nil repeats:YES];
            [NSRunLoop.mainRunLoop addTimer:prompt.timer forMode:NSRunLoopCommonModes];
            NSView *fill = prompt.progress;
            [fill.superview layoutSubtreeIfNeeded];
            [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
                ctx.duration = prompt.countdown;
                ctx.timingFunction = [CAMediaTimingFunction functionWithName:kCAMediaTimingFunctionLinear];
                fill.animator.frame = NSMakeRect(0, 0, fill.superview.bounds.size.width, 3);
            }];
        }
    });
    if (early) return -1;
    if (dispatch_semaphore_wait(answered, dispatch_time(DISPATCH_TIME_NOW, (int64_t)(timeout * NSEC_PER_SEC))) != 0) {
        dispatch_sync(dispatch_get_main_queue(), ^{ [prompt finish:-1]; });
    }
    return (int)choice;
}

// Closes one prompt as if it timed out (the phone answered first). One answered before it
// was shown is not shown at all.
void ucu_prompt_dismiss(const char *token) {
    UCU_POOL;
    NSString *t = @(token);
    dispatch_async(dispatch_get_main_queue(), ^{
        BOOL open = NO;
        for (UCUPrompt *p in [ucu_open_prompts() copy])
            if ([p.token isEqual:t]) {
                open = YES;
                [p finish:-1];
            }
        if (!open) [ucu_dismissed_early() addObject:t];
    });
}

// Closes every open prompt as if it timed out (used when the user pauses all agents).
void ucu_prompt_dismiss_all(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        for (UCUPrompt *p in [ucu_open_prompts() copy]) [p finish:-1];
    });
}
