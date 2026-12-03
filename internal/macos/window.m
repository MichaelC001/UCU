// The UCU window: a single page in the style of a grouped settings form. At the top the
// app and whether agents may act; then what agents are doing, permissions (asked for one
// at a time on first launch), controls, the apps and sites agents may always or never
// operate, password rules and connecting agents. Refreshed from the state Go pushes and
// a permission poll.
#import <AppKit/AppKit.h>
#import <CoreImage/CoreImage.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#import "bridge.h"
#import "form.h"
#import "ui_internal.h"
#import "ui_state.h"
#import "uikit.h"

static const CGFloat kWidth = 580, kPad = 20;
static const CGFloat kVeil = 48; // the blur under the title bar: full behind the traffic lights, then fading
static const CGFloat kVeilBleed = 24; // how far it reaches past the window's edges

// Measures from the top, so the view stays where it is when the content grows or shrinks.
@interface UCUFlippedClip : NSClipView
@end
@implementation UCUFlippedClip
- (BOOL)isFlipped { return YES; }
@end

@interface UCUMainWindow : NSObject <NSWindowDelegate>
@property(nonatomic) NSWindow *window;
@property(nonatomic) NSStackView *content;
@property(nonatomic) NSTimer *poll;
@property(nonatomic) BOOL autoRequest;
@property(nonatomic) NSMutableSet *requested;
@property(nonatomic) NSData *shown; // what was last drawn, to redraw on change only
@property(nonatomic) BOOL menuOpen; // a pop-up button's menu is open: redrawing would close it
@property(nonatomic, copy) NSString *selected; // the approval row picked for "−"
@property(nonatomic) NSButton *removeButton;
@property(nonatomic) BOOL managing; // the apps and sites show check circles, to delete several at once
@property(nonatomic) NSMutableSet<NSString *> *checked;
@property(nonatomic) NSMutableArray<UCURow *> *approvalRows;
@property(nonatomic) NSButton *deleteButton, *checkAllButton;
@property(nonatomic) NSMutableArray<NSView *> *swapped; // what entering or leaving the mode fades: the choices, the circles
@property(nonatomic) NSMutableArray<NSLayoutConstraint *> *circleWidths;
@property(nonatomic) NSView *veil; // the blur under the traffic lights
@property(nonatomic) CAGradientLayer *fade; // its mask
@end

static UCUMainWindow *ucu_main(void) {
    static UCUMainWindow *w;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ w = [UCUMainWindow new]; w.requested = [NSMutableSet set]; w.checked = [NSMutableSet set]; });
    return w;
}

@implementation UCUMainWindow
- (void)build {
    NSWindow *w = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, kWidth, 700)
        styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskFullSizeContentView
          backing:NSBackingStoreBuffered defer:NO];
    w.title = @"UCU";
    w.titlebarAppearsTransparent = YES;
    w.titleVisibility = NSWindowTitleHidden;
    w.movableByWindowBackground = YES;
    w.releasedWhenClosed = NO;
    w.delegate = self;
    w.opaque = NO;
    w.backgroundColor = NSColor.clearColor;
    // Opens on the Space the user is on, also over a full-screen app, like the windows of
    // other menu bar apps.
    w.collectionBehavior = NSWindowCollectionBehaviorMoveToActiveSpace | NSWindowCollectionBehaviorFullScreenAuxiliary;
    w.contentMinSize = NSMakeSize(kWidth, 420);
    w.contentMaxSize = NSMakeSize(kWidth, 2000);

    NSScrollView *scroll = [NSScrollView new];
    scroll.contentView = [UCUFlippedClip new];
    scroll.contentView.drawsBackground = NO;
    scroll.drawsBackground = NO;
    scroll.hasVerticalScroller = YES;
    scroll.autohidesScrollers = YES;
    // The scroll view keeps the content clear of the title bar and lets the system blur
    // what scrolls beneath it.
    scroll.automaticallyAdjustsContentInsets = YES;
    UCUFlippedView *doc = [UCUFlippedView new];
    doc.translatesAutoresizingMaskIntoConstraints = NO;
    scroll.documentView = doc;
    NSStackView *content = [NSStackView new];
    content.orientation = NSUserInterfaceLayoutOrientationVertical;
    content.alignment = NSLayoutAttributeCenterX;
    content.spacing = 22;
    content.edgeInsets = NSEdgeInsetsMake(8, kPad, 24, kPad);
    content.translatesAutoresizingMaskIntoConstraints = NO;
    [doc addSubview:content];
    // Content scrolling up under the traffic lights is blurred, most at the top and not at
    // all at the bottom of the band, with no tint of its own: it melts into the glass. It
    // shows only while something is under it.
    NSView *veil = [NSView new];
    veil.wantsLayer = YES;
    veil.layerUsesCoreImageFilters = YES;
    CIFilter *blur = [CIFilter filterWithName:@"CIGaussianBlur"];
    [blur setValue:@8 forKey:kCIInputRadiusKey];
    veil.backgroundFilters = @[blur];
    CAGradientLayer *fade = [CAGradientLayer layer];
    // A smoothstep from full to none, so the blur has no visible start or end.
    NSMutableArray *colors = [NSMutableArray array], *locations = [NSMutableArray array];
    for (int i = 0; i <= 12; i++) {
        double t = i / 12.0, start = (kVeilBleed + 0.2 * kVeil) / (kVeilBleed + kVeil);
        double rest = t < start ? 0 : (t - start) / (1 - start), a = 1 - rest * rest * (3 - 2 * rest);
        [colors addObject:(id)[NSColor colorWithWhite:0 alpha:a].CGColor];
        [locations addObject:@(t)];
    }
    fade.colors = colors;
    fade.locations = locations;
    fade.startPoint = CGPointMake(0.5, 1); // the layer is not flipped: 1 is the top
    fade.endPoint = CGPointMake(0.5, 0);
    veil.layer.mask = fade;
    self.fade = fade;
    veil.translatesAutoresizingMaskIntoConstraints = NO;
    veil.alphaValue = 0;
    self.veil = veil;
    scroll.contentView.postsBoundsChangedNotifications = YES;
    [NSNotificationCenter.defaultCenter addObserver:self selector:@selector(scrolled:)
                                               name:NSViewBoundsDidChangeNotification object:scroll.contentView];

    // Translucent glass behind everything: the desktop shows through, blurred.
    NSVisualEffectView *glass = [NSVisualEffectView new];
    glass.material = NSVisualEffectMaterialSidebar;
    glass.blendingMode = NSVisualEffectBlendingModeBehindWindow;
    glass.state = NSVisualEffectStateFollowsWindowActiveState;
    scroll.translatesAutoresizingMaskIntoConstraints = NO;
    [glass addSubview:scroll];
    [glass addSubview:veil];
    w.contentView = glass;
    [NSLayoutConstraint activateConstraints:@[
        [scroll.leadingAnchor constraintEqualToAnchor:glass.leadingAnchor], [scroll.trailingAnchor constraintEqualToAnchor:glass.trailingAnchor],
        [scroll.topAnchor constraintEqualToAnchor:glass.topAnchor], [scroll.bottomAnchor constraintEqualToAnchor:glass.bottomAnchor],
        // Past the window's sides and top, where the blur's own edges cannot be seen.
        [veil.leadingAnchor constraintEqualToAnchor:glass.leadingAnchor constant:-kVeilBleed],
        [veil.trailingAnchor constraintEqualToAnchor:glass.trailingAnchor constant:kVeilBleed],
        [veil.topAnchor constraintEqualToAnchor:glass.topAnchor constant:-kVeilBleed],
        [veil.heightAnchor constraintEqualToConstant:kVeil + kVeilBleed],
        [doc.leadingAnchor constraintEqualToAnchor:scroll.contentView.leadingAnchor],
        [doc.trailingAnchor constraintEqualToAnchor:scroll.contentView.trailingAnchor],
        [doc.topAnchor constraintEqualToAnchor:scroll.contentView.topAnchor],
        [content.leadingAnchor constraintEqualToAnchor:doc.leadingAnchor], [content.trailingAnchor constraintEqualToAnchor:doc.trailingAnchor],
        [content.topAnchor constraintEqualToAnchor:doc.topAnchor], [content.bottomAnchor constraintEqualToAnchor:doc.bottomAnchor],
        [content.widthAnchor constraintEqualToConstant:kWidth],
    ]];
    self.window = w;
    self.content = content;
}

// Fades the blur in over the first points of scrolling.
- (void)scrolled:(NSNotification *)n {
    NSClipView *clip = n.object;
    self.fade.frame = self.veil.bounds;
    self.veil.alphaValue = MAX(0, MIN(1, (NSMinY(clip.bounds) + clip.contentInsets.top) / 12));
}

- (NSView *)section:(NSString *)title rows:(NSArray<NSView *> *)rows note:(NSString *)note {
    return [self section:title accessory:nil rows:rows note:note];
}

// accessory sits at the end of the title's line, as "Edit" does above a list.
- (NSView *)section:(NSString *)title accessory:(NSView *)accessory rows:(NSArray<NSView *> *)rows note:(NSString *)note {
    NSStackView *s = [NSStackView new];
    s.orientation = NSUserInterfaceLayoutOrientationVertical;
    s.alignment = NSLayoutAttributeLeading;
    s.spacing = 7;
    if (title.length) {
        NSView *t = ucu_text(title, 13, NSFontWeightBold, NSColor.labelColor);
        if (accessory) {
            NSStackView *line = [NSStackView stackViewWithViews:@[t]];
            [line addView:accessory inGravity:NSStackViewGravityTrailing];
            [line.widthAnchor constraintEqualToConstant:kWidth - 2 * kPad - 20].active = YES;
            [line.heightAnchor constraintEqualToAnchor:t.heightAnchor].active = YES; // the title's line keeps its height
            t = line;
        }
        [s addArrangedSubview:t];
        [s setCustomSpacing:8 afterView:t];
    }
    NSView *g = ucu_group(rows);
    [s addArrangedSubview:g];
    [g.widthAnchor constraintEqualToConstant:kWidth - 2 * kPad].active = YES;
    if (note.length) [s addArrangedSubview:ucu_wrapping_label(note, 11, NSColor.secondaryLabelColor, kWidth - 2 * kPad - 20)];
    // Titles and notes sit a little in from the group's edge, as in System Settings.
    for (NSView *v in s.arrangedSubviews)
        if (v != g) [v.leadingAnchor constraintEqualToAnchor:s.leadingAnchor constant:10].active = YES;
    return s;
}

- (NSView *)header {
    UCUState *state = ucu_status_state();
    BOOL paused = state.paused;
    NSImageView *icon = [NSImageView imageViewWithImage:NSApp.applicationIconImage];
    [icon.widthAnchor constraintEqualToConstant:76].active = YES;
    [icon.heightAnchor constraintEqualToConstant:76].active = YES;
    NSTextField *name = ucu_text(@"UCU", 20, NSFontWeightSemibold, NSColor.labelColor);
    NSTextField *line = ucu_text(ucu_status_line(state), 12.5, NSFontWeightRegular, NSColor.secondaryLabelColor);
    UCUButton *pause = [UCUButton buttonWithTitle:paused ? NSLocalizedString(@"Resume", nil) : NSLocalizedString(@"Pause All Agents", nil) target:self action:@selector(togglePause:)];
    pause.controlSize = NSControlSizeLarge;
    if (@available(macOS 26.0, *)) pause.borderShape = NSControlBorderShapeCapsule;
    NSStackView *h = [NSStackView stackViewWithViews:@[icon, name, line, pause]];
    h.orientation = NSUserInterfaceLayoutOrientationVertical;
    h.alignment = NSLayoutAttributeCenterX;
    h.spacing = 4;
    [h setCustomSpacing:10 afterView:icon];
    [h setCustomSpacing:14 afterView:line];
    return h;
}

- (NSView *)workingSection {
    UCUState *state = ucu_status_state();
    NSArray<UCUActivity *> *working = ucu_working(state);
    if (working.count == 0) return nil;
    int64_t now = (int64_t)NSDate.date.timeIntervalSince1970;
    NSMutableArray *rows = [NSMutableArray array];
    for (UCUActivity *a in working)
        [rows addObject:ucu_row(ucu_thing_icon(a.icon, 22), a.name,
                                [NSString stringWithFormat:NSLocalizedString(@"%@ is %@", nil), a.client, a.verb],
                                ucu_text(ucu_ago(a.at, now), 12, NSFontWeightRegular, NSColor.tertiaryLabelColor))];
    NSString *note = NSLocalizedString(@"Run ucu log to see every step.", nil);
    for (UCUShortcut *opt in state.shortcuts)
        if ([opt.value isEqual:state.shortcut] && ![opt.value isEqual:@"off"])
            note = [NSString stringWithFormat:NSLocalizedString(@"Pause anytime with %@. Run ucu log to see every step.", nil), opt.title];
    return [self section:NSLocalizedString(@"Working Now", nil) rows:rows note:note];
}

- (NSView *)permissionsSection {
    NSMutableArray *rows = [NSMutableArray array];
    BOOL screenMissing = NO;
    for (NSDictionary *p in ucu_permissions()) {
        BOOL ok = ucu_permission_granted(p[@"key"]);
        if ([p[@"key"] isEqual:@"screen"] && !ok) screenMissing = YES;
        NSView *trailing = ucu_state(NSLocalizedString(@"Allowed", nil));
        if (!ok) {
            UCUButton *b = [UCUButton buttonWithTitle:NSLocalizedString(@"Grant…", nil) target:self action:@selector(requestPermission:)];
            b.identifier = p[@"key"];
            trailing = b;
        }
        [rows addObject:ucu_row(ucu_mono(p[@"symbol"]), p[@"title"], p[@"detail"], trailing)];
    }
    NSString *note = screenMissing ? NSLocalizedString(@"After you turn on screen recording, macOS asks to reopen UCU: choose Quit & Reopen.", nil) : nil;
    return [self section:NSLocalizedString(@"Permissions", nil) rows:rows note:note];
}

- (NSView *)controlsSection {
    UCUState *s = ucu_status_state();
    NSPopUpButton *keys = [NSPopUpButton new];
    for (UCUShortcut *opt in s.shortcuts) {
        [keys addItemWithTitle:opt.title];
        keys.lastItem.representedObject = opt.value;
        if ([opt.value isEqual:s.shortcut]) [keys selectItem:keys.lastItem];
    }
    keys.target = self;
    keys.action = @selector(pickShortcut:);
    NSSwitch *confirm = [NSSwitch new];
    confirm.state = s.confirm ? NSControlStateValueOn : NSControlStateValueOff;
    confirm.target = self;
    confirm.action = @selector(toggleConfirm:);
    NSString *keyDetail = s.needsInputMonitoring ? NSLocalizedString(@"Needs Input Monitoring", nil) : nil;
    return [self section:NSLocalizedString(@"Controls", nil) rows:@[
        ucu_row(ucu_mono(@"pause.circle"), NSLocalizedString(@"Pause Shortcut", nil), keyDetail, keys),
        ucu_row(ucu_mono(@"hand.raised"), NSLocalizedString(@"Confirm Risky Actions", nil), NSLocalizedString(@"A 2-second countdown before deleting, sending or buying; payment pages need your approval", nil), confirm),
        ucu_row(ucu_mono(@"list.bullet"), NSLocalizedString(@"Activity Log", nil), NSLocalizedString(@"Every step agents take, live in Terminal", nil),
                [UCUButton buttonWithTitle:NSLocalizedString(@"Show…", nil) target:self action:@selector(openLog:)]),
    ] note:nil];
}

// The icon of an approved app, or a symbol for a site or the whole screen.
static NSView *ucu_approval_icon(NSString *key) {
    if ([key hasPrefix:@"site:"]) return ucu_mono(@"globe");
    if ([key isEqual:@"desktop"]) return ucu_mono(@"display");
    if ([key isEqual:@"browser"]) return ucu_mono(@"safari");
    NSURL *url = [NSWorkspace.sharedWorkspace URLForApplicationWithBundleIdentifier:key];
    return url ? ucu_icon_view([NSWorkspace.sharedWorkspace iconForFile:url.path], 22) : ucu_mono(@"app.dashed");
}

static const CGFloat kCircle = 28; // the check circle's column, its gap to the icon included

- (NSImage *)circle:(BOOL)on {
    NSImage *i = [NSImage imageWithSystemSymbolName:on ? @"checkmark.circle.fill" : @"circle" accessibilityDescription:nil];
    return [i imageWithSymbolConfiguration:[NSImageSymbolConfiguration configurationWithPointSize:16 weight:NSFontWeightRegular]];
}

- (NSView *)approvalsSection {
    NSArray<UCUApproval *> *approvals = ucu_status_state().approvals;
    if (approvals.count == 0) self.managing = NO;
    NSMutableSet *keys = [NSMutableSet set];
    for (UCUApproval *a in approvals) [keys addObject:a.key];
    [self.checked intersectSet:keys]; // what is gone is no longer checked
    self.swapped = [NSMutableArray array];
    self.circleWidths = [NSMutableArray array];
    self.approvalRows = [NSMutableArray array];
    NSMutableArray *rows = [NSMutableArray array];
    BOOL selectedExists = NO;
    __weak UCUMainWindow *weakSelf = self;
    for (UCUApproval *a in approvals) {
        NSView *leading = ucu_approval_icon(a.key), *trailing;
        if (self.managing) {
            // A check circle before the icon; the decision shows as text, the row's click checks it.
            NSImageView *circle = [NSImageView imageViewWithImage:[self circle:[self.checked containsObject:a.key]]];
            circle.imageAlignment = NSImageAlignLeft;
            circle.imageScaling = NSImageScaleNone;
            circle.wantsLayer = YES;
            circle.layer.masksToBounds = YES; // revealed from the left as it slides in, never over the icon
            circle.contentTintColor = [self.checked containsObject:a.key] ? NSColor.controlAccentColor : NSColor.tertiaryLabelColor;
            NSLayoutConstraint *width = [circle.widthAnchor constraintEqualToConstant:kCircle];
            width.active = YES;
            [self.circleWidths addObject:width];
            [self.swapped addObject:circle];
            NSStackView *both = [NSStackView stackViewWithViews:@[circle, leading]];
            both.spacing = 0;
            [both setHuggingPriority:NSLayoutPriorityRequired - 1 forOrientation:NSLayoutConstraintOrientationHorizontal]; // the title takes the spare width
            leading = both;
            trailing = ucu_text(a.allow ? NSLocalizedString(@"Always Allow", nil) : NSLocalizedString(@"Always Deny", nil), 13, NSFontWeightRegular, NSColor.secondaryLabelColor);
        } else {
            NSPopUpButton *choice = [NSPopUpButton new];
            [choice addItemsWithTitles:@[NSLocalizedString(@"Always Allow", nil), NSLocalizedString(@"Always Deny", nil)]];
            [choice selectItemAtIndex:a.allow ? 0 : 1];
            choice.identifier = a.key;
            choice.target = self;
            choice.action = @selector(decide:);
            trailing = choice;
        }
        [self.swapped addObject:trailing];
        UCURow *row = ucu_row(leading, a.label, nil, trailing);
        row.key = a.key;
        row.selected = !self.managing && [row.key isEqual:self.selected];
        selectedExists |= row.selected;
        row.onSelect = ^(UCURow *r) { [weakSelf select:r]; };
        [rows addObject:row];
        [self.approvalRows addObject:row];
    }
    if (!selectedExists) self.selected = nil;
    if (rows.count == 0)
        [rows addObject:ucu_row(nil, NSLocalizedString(@"No apps are always allowed or denied yet", nil), NSLocalizedString(@"Agents ask you the first time they use an app", nil), nil)];

    NSStackView *bar;
    if (self.managing) {
        // Select all, and delete what is checked.
        self.checkAllButton = [UCUButton buttonWithTitle:@"" target:self action:@selector(checkAll:)];
        UCUButton *del = [UCUButton buttonWithTitle:@"" target:self action:@selector(deleteChecked:)];
        del.hasDestructiveAction = YES;
        self.deleteButton = del;
        bar = [NSStackView stackViewWithViews:@[self.checkAllButton]];
        [bar addView:del inGravity:NSStackViewGravityTrailing];
        bar.edgeInsets = NSEdgeInsetsMake(6, 6, 8, 8);
        [self updateManageBar];
    } else {
        // The list's own +/− bar, as System Settings has under its lists.
        UCUButton *add = [UCUButton buttonWithTitle:@"" target:self action:@selector(denyApp:)];
        add.image = [NSImage imageWithSystemSymbolName:@"plus" accessibilityDescription:NSLocalizedString(@"Deny an App", nil)];
        UCUButton *remove = [UCUButton buttonWithTitle:@"" target:self action:@selector(removeSelected:)];
        remove.image = [NSImage imageWithSystemSymbolName:@"minus" accessibilityDescription:NSLocalizedString(@"Remove", nil)];
        for (UCUButton *b in @[add, remove]) {
            b.bordered = NO;
            b.imagePosition = NSImageOnly;
            b.symbolConfiguration = [NSImageSymbolConfiguration configurationWithPointSize:13 weight:NSFontWeightMedium];
            b.contentTintColor = NSColor.secondaryLabelColor;
            [b.widthAnchor constraintEqualToConstant:24].active = YES;
            [b.heightAnchor constraintEqualToConstant:22].active = YES; // the same box for both, or the thin minus shrinks to its own height
        }
        remove.enabled = self.selected != nil;
        self.removeButton = remove;
        bar = [NSStackView stackViewWithViews:@[add, remove]];
        bar.spacing = 4;
        bar.edgeInsets = NSEdgeInsetsMake(4, 2, 6, 0);
    }
    NSStackView *barRow = [NSStackView stackViewWithViews:@[bar]];
    [rows addObject:barRow];
    if (self.managing) [bar.widthAnchor constraintEqualToAnchor:barRow.widthAnchor].active = YES;
    UCUButton *manage = nil;
    if (approvals.count) {
        manage = [UCUButton buttonWithTitle:self.managing ? NSLocalizedString(@"Done", nil) : NSLocalizedString(@"Manage", nil)
                                     target:self action:@selector(toggleManage:)];
        manage.controlSize = NSControlSizeSmall;
        if (self.managing) manage.keyEquivalent = @"\r"; // Return finishes
    }
    return [self section:NSLocalizedString(@"Apps and Websites", nil) accessory:manage rows:rows
                    note:NSLocalizedString(@"Applies to every agent. Click + to choose an app agents may not see or use.", nil)];
}

- (void)updateManageBar {
    NSUInteger n = self.checked.count;
    self.deleteButton.title = n ? [NSString stringWithFormat:NSLocalizedString(@"Delete (%lu)", nil), (unsigned long)n] : NSLocalizedString(@"Delete", nil);
    self.deleteButton.enabled = n > 0;
    BOOL all = n > 0 && n == self.approvalRows.count;
    self.checkAllButton.title = all ? NSLocalizedString(@"Deselect All", nil) : NSLocalizedString(@"Select All", nil);
}

// Into and out of the mode: what goes away fades, the circles slide in from the left or
// back out, and what comes fades in.
- (void)toggleManage:(id)sender {
    BOOL on = !self.managing;
    NSArray *leaving = self.swapped;
    NSArray *widths = self.circleWidths;
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
        ctx.duration = on ? 0.1 : 0.2;
        ctx.allowsImplicitAnimation = YES;
        for (NSView *v in leaving) v.animator.alphaValue = 0;
        for (NSLayoutConstraint *c in widths) c.animator.constant = 0;
    } completionHandler:^{
        self.managing = on;
        [self.checked removeAllObjects];
        self.selected = nil;
        [self rebuild];
        for (NSView *v in self.swapped) v.alphaValue = 0;
        for (NSLayoutConstraint *c in self.circleWidths) c.constant = 0;
        [self.window layoutIfNeeded];
        [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
            ctx.duration = on ? 0.22 : 0.15;
            ctx.allowsImplicitAnimation = YES;
            for (NSView *v in self.swapped) v.animator.alphaValue = 1;
            for (NSLayoutConstraint *c in self.circleWidths) c.animator.constant = kCircle;
        }];
    }];
}

- (void)checkAll:(id)sender {
    BOOL all = self.checked.count == self.approvalRows.count;
    [self.checked removeAllObjects];
    if (!all) for (UCURow *r in self.approvalRows) [self.checked addObject:r.key];
    for (UCURow *r in self.approvalRows) [self showChecked:r];
    [self updateManageBar];
}

- (void)showChecked:(UCURow *)row {
    BOOL on = [self.checked containsObject:row.key];
    NSImageView *circle = (NSImageView *)((NSStackView *)row.arrangedSubviews.firstObject).arrangedSubviews.firstObject;
    circle.image = [self circle:on];
    circle.contentTintColor = on ? NSColor.controlAccentColor : NSColor.tertiaryLabelColor;
}

// Withdraws every checked decision at once, as "−" does for one: agents ask again.
- (void)deleteChecked:(id)sender {
    if (self.checked.count == 0) return;
    ucu_status_send(UCUActionRevoke, [self.checked.allObjects componentsJoinedByString:@"\n"]);
    [self.checked removeAllObjects];
    [self updateManageBar];
}

// Password dialogs filled without asking, once there are any.
- (NSView *)rulesSection {
    NSMutableArray *rows = [NSMutableArray array];
    for (UCURule *r in ucu_status_state().rules) {
        UCUButton *remove = [UCUButton buttonWithTitle:NSLocalizedString(@"Remove", nil) target:self action:@selector(removeRule:)];
        remove.identifier = r.key;
        [rows addObject:ucu_row(ucu_mono(@"key"), r.label, NSLocalizedString(@"Filled in when a system password dialog appears", nil), remove)];
    }
    return rows.count ? [self section:NSLocalizedString(@"Passwords Filled In", nil) rows:rows note:nil] : nil;
}

- (NSView *)integrationsSection {
    NSMutableArray *rows = [NSMutableArray array];
    for (UCUIntegration *i in ucu_status_state().integrations) {
        NSView *trailing;
        if (i.connected) {
            trailing = ucu_state(NSLocalizedString(@"Connected", nil));
        } else if (i.available) {
            UCUButton *b = [UCUButton buttonWithTitle:NSLocalizedString(@"Connect", nil) target:self action:@selector(connect:)];
            b.identifier = i.ident;
            trailing = b;
        } else {
            trailing = ucu_text(NSLocalizedString(@"Not Installed", nil), 13, NSFontWeightRegular, NSColor.tertiaryLabelColor);
        }
        NSImageView *mark = [NSImageView imageViewWithImage:ucu_harness_icon(i.ident, 16)];
        mark.contentTintColor = NSColor.secondaryLabelColor;
        [mark.widthAnchor constraintEqualToConstant:22].active = YES;
        [mark.heightAnchor constraintEqualToConstant:22].active = YES;
        [rows addObject:ucu_row(mark, i.name, nil, trailing)];
    }
    if (rows.count == 0) return nil;
    return [self section:NSLocalizedString(@"Agents", nil) rows:rows note:NSLocalizedString(@"Other apps that support MCP connect by running ucu mcp.", nil)];
}

- (void)rebuild {
    if (!self.window) return;
    for (NSView *v in self.content.arrangedSubviews.copy) [v removeFromSuperview];
    NSMutableArray *views = [NSMutableArray arrayWithObject:[self header]];
    for (NSView *v in @[[self workingSection] ?: NSNull.null, [self permissionsSection], [self controlsSection],
                        [self approvalsSection], [self rulesSection] ?: NSNull.null, [self integrationsSection] ?: NSNull.null])
        if (v != (id)NSNull.null) [views addObject:v];
    UCUState *state = ucu_status_state();
    NSTextField *version = ucu_text([NSString stringWithFormat:NSLocalizedString(@"Version %@", nil), state.version], 11, NSFontWeightRegular, NSColor.tertiaryLabelColor);
    if (state.update.length) {
        UCUButton *update = [UCUButton buttonWithTitle:[NSString stringWithFormat:NSLocalizedString(@"Update to %@", nil), state.update] target:self action:@selector(updateNow:)];
        update.controlSize = NSControlSizeSmall;
        NSStackView *footer = [NSStackView stackViewWithViews:@[version, update]];
        footer.spacing = 8;
        [views addObject:footer];
    } else {
        [views addObject:version];
    }
    for (NSView *v in views) [self.content addArrangedSubview:v];
    [self.content setCustomSpacing:26 afterView:views[0]];
}

- (void)select:(UCURow *)row {
    if (self.managing) {
        if ([self.checked containsObject:row.key]) [self.checked removeObject:row.key];
        else [self.checked addObject:row.key];
        [self showChecked:row];
        [self updateManageBar];
        return;
    }
    self.selected = row.selected ? nil : row.key;
    for (NSView *v in row.superview.subviews)
        if ([v isKindOfClass:UCURow.class]) ((UCURow *)v).selected = [((UCURow *)v).key isEqual:self.selected];
    self.removeButton.enabled = self.selected != nil;
}

// Redraws when what the window shows changed: the state as drawn, with an activity's age
// as shown ("Now", "1 min") rather than in seconds, and the permissions. An agent at work
// pushes the state every few seconds; most pushes change nothing on screen. Waits while a
// menu is open, which redrawing would close.
- (void)redrawIfChanged {
    if (!self.window || self.menuOpen) return;
    NSMutableData *key = [[ucu_status_state() drawnAt:(int64_t)NSDate.date.timeIntervalSince1970] mutableCopy];
    for (NSDictionary *p in ucu_permissions()) [key appendBytes:ucu_permission_granted(p[@"key"]) ? "1" : "0" length:1];
    if ([key isEqual:self.shown]) return;
    self.shown = key;
    [self rebuild];
}

- (void)menuBegan:(NSNotification *)n { self.menuOpen = YES; }
- (void)menuEnded:(NSNotification *)n {
    self.menuOpen = NO;
    // After the menu's own action, which may change the state that comes back.
    dispatch_async(dispatch_get_main_queue(), ^{ if (self.window.visible) [self redrawIfChanged]; });
}

// Polls permissions and the age of the activity while the window is open; on first
// launch, asks for each missing permission in turn once the previous one is granted.
- (void)tick {
    [self redrawIfChanged];
    NSDictionary *missing = nil;
    for (NSDictionary *p in ucu_permissions())
        if (!missing && !ucu_permission_granted(p[@"key"])) missing = p;
    NSString *asked = missing ? [@"ucu.requested." stringByAppendingString:missing[@"key"]] : nil;
    if (self.autoRequest && missing && ![self.requested containsObject:missing[@"key"]] &&
        ![NSUserDefaults.standardUserDefaults boolForKey:asked]) {
        [self.requested addObject:missing[@"key"]];
        ucu_permission_request(missing);
    }
}

- (void)show:(BOOL)autoRequest {
    BOOL first = !self.window;
    if (first) {
        [self build];
        [NSNotificationCenter.defaultCenter addObserver:self selector:@selector(menuBegan:) name:NSMenuDidBeginTrackingNotification object:nil];
        [NSNotificationCenter.defaultCenter addObserver:self selector:@selector(menuEnded:) name:NSMenuDidEndTrackingNotification object:nil];
    }
    self.autoRequest = self.autoRequest || autoRequest;
    self.shown = nil;
    [self tick];
    if (first) { // as tall as the content, within the screen
        [self.content layoutSubtreeIfNeeded];
        CGFloat titlebar = NSHeight(self.window.frame) - NSHeight([self.window contentLayoutRect]);
        CGFloat h = MIN(self.content.fittingSize.height + titlebar, NSScreen.mainScreen.visibleFrame.size.height - 80);
        [self.window setContentSize:NSMakeSize(kWidth, MAX(420, h))];
        [self.window center];
    }
    [NSApp activateIgnoringOtherApps:YES];
    self.window.initialFirstResponder = nil;
    [self.window makeKeyAndOrderFront:nil];
    [self.window makeFirstResponder:nil]; // no control takes focus and scrolls itself into view
    if (first) { // open at the top
        [self.window layoutIfNeeded];
        NSScrollView *scroll = self.content.enclosingScrollView;
        [scroll.contentView scrollToPoint:NSMakePoint(0, -scroll.contentInsets.top)];
        [scroll reflectScrolledClipView:scroll.contentView];
    }
    if (!self.poll) {
        self.poll = [NSTimer scheduledTimerWithTimeInterval:1 target:self selector:@selector(tick) userInfo:nil repeats:YES];
        self.poll.tolerance = 0.3;
    }
}

- (void)windowWillClose:(NSNotification *)n {
    [self.poll invalidate];
    self.poll = nil;
}

- (void)requestPermission:(NSButton *)sender {
    for (NSDictionary *p in ucu_permissions())
        if ([p[@"key"] isEqual:sender.identifier]) ucu_permission_request(p);
}
- (void)togglePause:(id)sender { ucu_status_send(ucu_status_state().paused ? UCUActionResume : UCUActionPause, @""); }
- (void)pickShortcut:(NSPopUpButton *)sender { ucu_status_send(UCUActionShortcut, sender.selectedItem.representedObject); }
- (void)toggleConfirm:(NSSwitch *)sender { ucu_status_send(UCUActionConfirm, sender.state == NSControlStateValueOn ? @"on" : @"off"); }
- (void)removeSelected:(id)sender {
    if (self.selected) ucu_status_send(UCUActionRevoke, self.selected);
    self.selected = nil;
}
- (void)removeRule:(NSButton *)sender { ucu_status_send(UCUActionRuleRemove, sender.identifier); }
- (void)decide:(NSPopUpButton *)sender { ucu_status_send(sender.indexOfSelectedItem == 0 ? UCUActionAllow : UCUActionDeny, sender.identifier); }
- (void)denyApp:(id)sender {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.directoryURL = [NSURL fileURLWithPath:@"/Applications"];
    panel.allowedContentTypes = @[UTTypeApplicationBundle];
    panel.treatsFilePackagesAsDirectories = NO;
    panel.prompt = NSLocalizedString(@"Deny", nil);
    panel.message = NSLocalizedString(@"Choose an app no agent may see or use.", nil);
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse r) {
        NSString *bundle = r == NSModalResponseOK ? [NSBundle bundleWithURL:panel.URL].bundleIdentifier : nil;
        if (bundle.length) ucu_status_send(UCUActionDeny, bundle);
    }];
}
- (void)connect:(NSButton *)sender { ucu_status_send(UCUActionConnect, sender.identifier); }
- (void)updateNow:(NSButton *)sender { ucu_status_send(UCUActionUpdateNow, @""); }
// The action log, following along, in Terminal.
- (void)openLog:(id)sender {
    NSString *exe = NSBundle.mainBundle.executablePath;
    NSString *path = [NSTemporaryDirectory() stringByAppendingPathComponent:@"ucu-log.command"];
    NSString *script = [NSString stringWithFormat:@"#!/bin/sh\nclear\nexec '%@' log -f\n", [exe stringByReplacingOccurrencesOfString:@"'" withString:@"'\\''"]];
    if (![script writeToFile:path atomically:YES encoding:NSUTF8StringEncoding error:nil]) return;
    [NSFileManager.defaultManager setAttributes:@{NSFilePosixPermissions: @0755} ofItemAtPath:path error:nil];
    NSURL *terminal = [NSWorkspace.sharedWorkspace URLForApplicationWithBundleIdentifier:@"com.apple.Terminal"];
    [NSWorkspace.sharedWorkspace openURLs:@[[NSURL fileURLWithPath:path]] withApplicationAtURL:terminal
                            configuration:[NSWorkspaceOpenConfiguration configuration] completionHandler:nil];
}
@end

void ucu_main_window_refresh(void) {
    UCUMainWindow *m = ucu_main();
    if (m.window.visible) [m redrawIfChanged];
}

void ucu_main_window_show_now(BOOL autoRequest) { [ucu_main() show:autoRequest]; }

void ucu_main_window_show(int auto_request) {
    dispatch_async(dispatch_get_main_queue(), ^{ ucu_main_window_show_now(auto_request != 0); });
}
