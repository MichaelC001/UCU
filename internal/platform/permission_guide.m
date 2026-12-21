// Floating permission guide panel for first-run macOS onboarding. Docks beneath System
// Settings by polling CGWindowListCopyWindowInfo at 30 Hz (requires no permissions),
// narrows to match System Settings within [340, 480] pt, flips above near the screen
// bottom, and polls permissions at 1 Hz to advance automatically through each step.
#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#import "bridge.h"
#import "ui_internal.h"
#import "uikit.h"

static const CGFloat kGuideMinWidth = 340, kGuideMaxWidth = 480, kGuideDefaultWidth = 384;
static const CGFloat kGuideGap = 8, kGuideRadius = 20, kGuidePadH = 16, kGuidePadV = 14;

// Computes the AppKit frame for the guide panel docked beneath (or above) a System Settings
// window given in global top-left CG coordinates. Exported for unit tests and offscreen previews.
NSRect ucu_guide_dock_frame(CGRect settingsCG, NSSize panelSize, NSRect visFrame, CGFloat primaryHeight) {
    CGFloat w = MAX(kGuideMinWidth, MIN(kGuideMaxWidth, settingsCG.size.width > 0 ? settingsCG.size.width : kGuideDefaultWidth));
    CGFloat h = panelSize.height > 0 ? panelSize.height : 120;
    if (CGRectIsEmpty(settingsCG)) {
        // System Settings not visible: rest unobtrusively at bottom-right of visible frame.
        CGFloat x = NSMaxX(visFrame) - w - 20;
        CGFloat y = NSMinY(visFrame) + 20;
        return NSMakeRect(round(x), round(y), round(w), round(h));
    }
    // Convert CG top-left rect to AppKit bottom-left rect.
    CGFloat settingsMinY = primaryHeight - settingsCG.origin.y - settingsCG.size.height;
    CGFloat settingsMaxY = primaryHeight - settingsCG.origin.y;
    CGFloat settingsMidX = settingsCG.origin.x + settingsCG.size.width * 0.5;

    CGFloat x = settingsMidX - w * 0.5;
    CGFloat minX = NSMinX(visFrame) + 12;
    CGFloat maxX = NSMaxX(visFrame) - w - 12;
    if (maxX >= minX) x = MAX(minX, MIN(maxX, x));

    // Prefer docking directly below System Settings; flip above if too close to the bottom edge.
    CGFloat y = settingsMinY - kGuideGap - h;
    if (y < NSMinY(visFrame) + 8) {
        CGFloat above = settingsMaxY + kGuideGap;
        if (above + h <= NSMaxY(visFrame) - 8) {
            y = above;
        } else {
            y = NSMinY(visFrame) + 8;
        }
    }
    return NSMakeRect(round(x), round(y), round(w), round(h));
}

typedef struct { double x, y, w, h; } ucu_rect_t;

ucu_rect_t ucu_guide_dock_frame_c(double sx, double sy, double sw, double sh,
                                  double pw, double ph,
                                  double vx, double vy, double vw, double vh,
                                  double primaryH) {
    NSRect r = ucu_guide_dock_frame(CGRectMake(sx, sy, sw, sh), NSMakeSize(pw, ph),
                                    NSMakeRect(vx, vy, vw, vh), primaryH);
    ucu_rect_t out = {r.origin.x, r.origin.y, r.size.width, r.size.height};
    return out;
}

// Finds the frontmost visible System Settings main window in CG top-left coordinates.
// Uses only CGWindowListCopyWindowInfo, which needs no Accessibility or Screen Recording permission.
static BOOL ucu_find_system_settings_window(CGRect *outRect) {
    NSArray<NSRunningApplication *> *apps =
        [NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apple.systempreferences"];
    if (apps.count == 0) return NO;
    NSMutableSet<NSNumber *> *pids = [NSMutableSet setWithCapacity:apps.count];
    for (NSRunningApplication *a in apps) [pids addObject:@(a.processIdentifier)];

    NSArray *list = CFBridgingRelease(CGWindowListCopyWindowInfo(
        kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID));
    for (NSDictionary *w in list) {
        if (![pids containsObject:w[(id)kCGWindowOwnerPID]]) continue;
        if ([w[(id)kCGWindowLayer] intValue] != 0) continue;
        double alpha = w[(id)kCGWindowAlpha] ? [w[(id)kCGWindowAlpha] doubleValue] : 1.0;
        if (alpha <= 0.05) continue;
        CGRect r = CGRectNull;
        if (!CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)w[(id)kCGWindowBounds], &r)) continue;
        if (r.size.width < 300 || r.size.height < 200) continue;
        if (outRect) *outRect = r;
        return YES;
    }
    return NO;
}

static NSScreen *ucu_screen_for_cg_rect(CGRect cgRect) {
    if (NSScreen.screens.count == 0) return NSScreen.mainScreen;
    CGFloat ph = NSScreen.screens[0].frame.size.height;
    if (!CGRectIsEmpty(cgRect)) {
        NSPoint mid = NSMakePoint(CGRectGetMidX(cgRect), ph - CGRectGetMidY(cgRect));
        for (NSScreen *s in NSScreen.screens) {
            if (NSPointInRect(mid, s.frame)) return s;
        }
    }
    return NSScreen.mainScreen ?: NSScreen.screens[0];
}

@interface UCUGuidePanel : NSPanel
@end
@implementation UCUGuidePanel
- (BOOL)canBecomeKeyWindow { return NO; }
- (BOOL)canBecomeMainWindow { return NO; }
@end

@interface UCUPermissionGuide : NSObject
@property(nonatomic) UCUGuidePanel *panel;
@property(nonatomic) NSView *glass;
@property(nonatomic) NSTimer *dockTimer;
@property(nonatomic) NSTimer *pollTimer;
@property(nonatomic) NSString *currentKey;
@property(nonatomic) NSMutableSet<NSString *> *autoOpened;
@property(nonatomic) BOOL dismissed;
@property(nonatomic) BOOL finished;
@property(nonatomic) CGFloat targetWidth;
@end

static UCUPermissionGuide *ucu_guide(void) {
    static UCUPermissionGuide *g;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        g = [UCUPermissionGuide new];
        g.autoOpened = [NSMutableSet set];
        g.targetWidth = kGuideDefaultWidth;
    });
    return g;
}

static NSView *ucu_guide_dot(NSColor *color, BOOL active) {
    NSView *dot = [NSView new];
    dot.translatesAutoresizingMaskIntoConstraints = NO;
    dot.wantsLayer = YES;
    dot.layer.cornerRadius = 3;
    dot.layer.backgroundColor = color.CGColor;
    [dot.widthAnchor constraintEqualToConstant:active ? 14 : 6].active = YES;
    [dot.heightAnchor constraintEqualToConstant:6].active = YES;
    return dot;
}

// Builds the card view for a given permission state (used live and by offscreen visual preview).
static NSView *ucu_guide_build_content(NSArray<NSDictionary *> *perms, NSArray<NSNumber *> *granted,
                                       CGFloat width, id target, SEL openSel, SEL laterSel) {
    NSUInteger activeIdx = NSNotFound;
    for (NSUInteger i = 0; i < perms.count; i++) {
        if (![granted[i] boolValue]) { activeIdx = i; break; }
    }
    BOOL allDone = (activeIdx == NSNotFound);
    CGFloat innerW = width - 2 * kGuidePadH;

    NSStackView *root = [NSStackView new];
    root.orientation = NSUserInterfaceLayoutOrientationVertical;
    root.alignment = NSLayoutAttributeLeading;
    root.spacing = 12;
    root.edgeInsets = NSEdgeInsetsMake(kGuidePadV, kGuidePadH, kGuidePadV, kGuidePadH);
    root.translatesAutoresizingMaskIntoConstraints = NO;
    [root.widthAnchor constraintEqualToConstant:width].active = YES;

    // Step indicator: green dot for granted, wider label-tinted pill for current, subtle dot for remaining.
    NSMutableArray<NSView *> *dots = [NSMutableArray arrayWithCapacity:perms.count];
    for (NSUInteger i = 0; i < perms.count; i++) {
        BOOL cur = (i == activeIdx);
        NSColor *c = [granted[i] boolValue] ? NSColor.systemGreenColor
                     : (cur ? NSColor.labelColor : NSColor.tertiaryLabelColor);
        [dots addObject:ucu_guide_dot(c, cur)];
    }
    NSStackView *dotRow = [NSStackView stackViewWithViews:dots];
    dotRow.spacing = 5;
    dotRow.alignment = NSLayoutAttributeCenterY;
    [dotRow setContentCompressionResistancePriority:NSLayoutPriorityRequired forOrientation:NSLayoutConstraintOrientationHorizontal];

    if (allDone) {
        NSImageView *okIcon = ucu_symbol(@"checkmark.circle.fill", 22, NSColor.systemGreenColor);
        [okIcon.widthAnchor constraintEqualToConstant:28].active = YES;
        [okIcon.heightAnchor constraintEqualToConstant:28].active = YES;
        NSTextField *doneTitle = ucu_text(NSLocalizedString(@"All Permissions Granted", nil), 13.5, NSFontWeightSemibold, NSColor.labelColor);
        NSView *spacer = [NSView new];
        [spacer setContentHuggingPriority:1 forOrientation:NSLayoutConstraintOrientationHorizontal];
        NSStackView *top = [NSStackView stackViewWithViews:@[okIcon, doneTitle, spacer, dotRow]];
        top.spacing = 10;
        top.alignment = NSLayoutAttributeCenterY;
        [top.widthAnchor constraintEqualToConstant:innerW].active = YES;
        [root addArrangedSubview:top];
        return ucu_glass(kGuideRadius, root);
    }

    NSDictionary *perm = perms[activeIdx];
    NSImageView *icon = ucu_symbol(perm[@"symbol"], 21, NSColor.secondaryLabelColor);
    [icon.widthAnchor constraintEqualToConstant:28].active = YES;
    [icon.heightAnchor constraintEqualToConstant:28].active = YES;

    NSTextField *stepText = ucu_text([NSString stringWithFormat:NSLocalizedString(@"Step %lu of %lu", nil),
                                      (unsigned long)(activeIdx + 1), (unsigned long)perms.count],
                                     11, NSFontWeightMedium, NSColor.tertiaryLabelColor);
    NSStackView *stepMeta = [NSStackView stackViewWithViews:@[stepText, dotRow]];
    stepMeta.spacing = 7;
    stepMeta.alignment = NSLayoutAttributeCenterY;
    [stepMeta setContentCompressionResistancePriority:NSLayoutPriorityRequired forOrientation:NSLayoutConstraintOrientationHorizontal];

    CGFloat textW = innerW - 28 - 10;
    NSTextField *title = ucu_text(perm[@"title"], 13.5, NSFontWeightSemibold, NSColor.labelColor);
    title.lineBreakMode = NSLineBreakByTruncatingTail;
    [title setContentHuggingPriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
    [title setContentCompressionResistancePriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];

    NSStackView *titleRow = [NSStackView stackViewWithViews:@[title]];
    titleRow.alignment = NSLayoutAttributeCenterY;
    [titleRow addView:stepMeta inGravity:NSStackViewGravityTrailing];
    [titleRow.widthAnchor constraintEqualToConstant:textW].active = YES;

    NSTextField *detail = ucu_wrapping_label(perm[@"detail"], 12, NSColor.secondaryLabelColor, textW);
    NSMutableArray<NSView *> *colViews = [NSMutableArray arrayWithObjects:titleRow, detail, nil];
    if ([perm[@"key"] isEqualToString:@"screen"]) {
        NSTextField *reopen = ucu_wrapping_label(
            NSLocalizedString(@"After you turn on screen recording, macOS asks to reopen UCU: choose Quit & Reopen.", nil),
            11, NSColor.tertiaryLabelColor, textW);
        [colViews addObject:reopen];
    }
    NSStackView *textCol = [NSStackView stackViewWithViews:colViews];
    textCol.orientation = NSUserInterfaceLayoutOrientationVertical;
    textCol.alignment = NSLayoutAttributeLeading;
    textCol.spacing = 4;
    if (colViews.count > 2) [textCol setCustomSpacing:6 afterView:detail];
    [textCol.widthAnchor constraintEqualToConstant:textW].active = YES;

    NSStackView *header = [NSStackView stackViewWithViews:@[icon, textCol]];
    header.spacing = 10;
    header.alignment = NSLayoutAttributeTop;
    [header.widthAnchor constraintEqualToConstant:innerW].active = YES;
    [root addArrangedSubview:header];

    UCUButton *later = [UCUButton buttonWithTitle:NSLocalizedString(@"Later", nil) target:target action:laterSel];
    UCUButton *open = [UCUButton buttonWithTitle:NSLocalizedString(@"Open System Settings", nil) target:target action:openSel];
    open.keyEquivalent = @"\r";
    if (@available(macOS 26.0, *)) {
        later.borderShape = NSControlBorderShapeCapsule;
        open.borderShape = NSControlBorderShapeCapsule;
    }

    NSStackView *actions = [NSStackView new];
    actions.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    actions.spacing = 8;
    [actions addView:later inGravity:NSStackViewGravityTrailing];
    [actions addView:open inGravity:NSStackViewGravityTrailing];
    [actions.widthAnchor constraintEqualToConstant:innerW].active = YES;
    [root addArrangedSubview:actions];

    return ucu_glass(kGuideRadius, root);
}

@implementation UCUPermissionGuide

- (NSArray<NSNumber *> *)currentGrants:(NSArray<NSDictionary *> *)perms {
    NSMutableArray<NSNumber *> *grants = [NSMutableArray arrayWithCapacity:perms.count];
    for (NSDictionary *p in perms) [grants addObject:@(ucu_permission_granted(p[@"key"]))];
    return grants;
}

- (NSDictionary *)firstMissingIn:(NSArray<NSDictionary *> *)perms grants:(NSArray<NSNumber *> *)grants {
    for (NSUInteger i = 0; i < perms.count; i++) {
        if (![grants[i] boolValue]) return perms[i];
    }
    return nil;
}

- (void)rebuildForPerms:(NSArray<NSDictionary *> *)perms grants:(NSArray<NSNumber *> *)grants {
    if (!self.panel) {
        self.panel = (UCUGuidePanel *)ucu_floating_panel(
            UCUGuidePanel.class, NSMakeRect(0, 0, self.targetWidth, 120),
            NSFloatingWindowLevel, NSWindowCollectionBehaviorStationary);
    }
    NSView *glass = ucu_guide_build_content(perms, grants, self.targetWidth, self, @selector(openSettings:), @selector(later:));
    self.glass = glass;
    self.panel.contentView = glass;
    [self updateDockForce:YES];
}

- (void)updateDockForce:(BOOL)force {
    if (!self.panel || !self.glass) return;
    CGRect settingsCG = CGRectZero;
    BOOL found = ucu_find_system_settings_window(&settingsCG);
    CGFloat desiredW = found ? MAX(kGuideMinWidth, MIN(kGuideMaxWidth, settingsCG.size.width)) : kGuideDefaultWidth;
    if (fabs(desiredW - self.targetWidth) >= 2.0) {
        self.targetWidth = desiredW;
        NSArray<NSDictionary *> *perms = ucu_permissions();
        NSArray<NSNumber *> *grants = [self currentGrants:perms];
        self.glass = ucu_guide_build_content(perms, grants, self.targetWidth, self, @selector(openSettings:), @selector(later:));
        self.panel.contentView = self.glass;
        force = YES;
    }
    [self.glass layoutSubtreeIfNeeded];
    NSSize fit = ucu_glass_fitting(self.glass);
    fit.width = self.targetWidth;
    NSScreen *screen = ucu_screen_for_cg_rect(found ? settingsCG : CGRectZero);
    CGFloat ph = NSScreen.screens.count > 0 ? NSScreen.screens[0].frame.size.height : screen.frame.size.height;
    NSRect next = ucu_guide_dock_frame(found ? settingsCG : CGRectZero, fit, screen.visibleFrame, ph);
    NSRect cur = self.panel.frame;
    if (force || fabs(cur.origin.x - next.origin.x) > 0.5 || fabs(cur.origin.y - next.origin.y) > 0.5 ||
        fabs(cur.size.width - next.size.width) > 0.5 || fabs(cur.size.height - next.size.height) > 0.5) {
        [self.panel setFrame:next display:YES];
    }
}

- (void)dockTick { [self updateDockForce:NO]; }

- (void)pollTick {
    if (self.finished) return;
    NSArray<NSDictionary *> *perms = ucu_permissions();
    NSArray<NSNumber *> *grants = [self currentGrants:perms];
    NSDictionary *missing = [self firstMissingIn:perms grants:grants];
    if (!missing) {
        self.finished = YES;
        self.currentKey = nil;
        [self rebuildForPerms:perms grants:grants];
        __weak UCUPermissionGuide *weakSelf = self;
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(1.5 * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
            [weakSelf closeAnimated:YES];
        });
        return;
    }
    NSString *key = missing[@"key"];
    if (![key isEqualToString:self.currentKey]) {
        BOOL advanced = (self.currentKey != nil);
        self.currentKey = key;
        [self rebuildForPerms:perms grants:grants];
        // When the user just toggled the previous switch on, advance System Settings to the next pane.
        if (advanced && ![self.autoOpened containsObject:key]) {
            [self.autoOpened addObject:key];
            ucu_permission_request(missing);
        }
    }
}

- (void)show {
    if (getenv("UCU_HOME")) return; // isolated test daemons never pop onboarding UI
    self.dismissed = NO;
    self.finished = NO;
    NSArray<NSDictionary *> *perms = ucu_permissions();
    NSArray<NSNumber *> *grants = [self currentGrants:perms];
    NSDictionary *missing = [self firstMissingIn:perms grants:grants];
    if (!missing) {
        [self closeAnimated:NO];
        return;
    }
    self.currentKey = missing[@"key"];
    [self.autoOpened addObject:self.currentKey];
    [self rebuildForPerms:perms grants:grants];
    self.panel.alphaValue = 1;
    [self.panel orderFrontRegardless];

    if (!self.dockTimer) {
        self.dockTimer = [NSTimer scheduledTimerWithTimeInterval:1.0 / 30.0 target:self selector:@selector(dockTick) userInfo:nil repeats:YES];
        self.dockTimer.tolerance = 0.008;
    }
    if (!self.pollTimer) {
        self.pollTimer = [NSTimer scheduledTimerWithTimeInterval:1.0 target:self selector:@selector(pollTick) userInfo:nil repeats:YES];
        self.pollTimer.tolerance = 0.2;
    }
}

- (void)closeAnimated:(BOOL)animate {
    [self.dockTimer invalidate];
    self.dockTimer = nil;
    [self.pollTimer invalidate];
    self.pollTimer = nil;
    UCUGuidePanel *p = self.panel;
    if (!p) return;
    if (!animate) {
        [p orderOut:nil];
        return;
    }
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
        ctx.duration = 0.25;
        p.animator.alphaValue = 0;
    } completionHandler:^{
        [p orderOut:nil];
        p.alphaValue = 1;
    }];
}

- (void)openSettings:(id)sender {
    NSArray<NSDictionary *> *perms = ucu_permissions();
    for (NSDictionary *p in perms) {
        if ([p[@"key"] isEqualToString:self.currentKey]) {
            ucu_permission_request(p);
            break;
        }
    }
}

- (void)later:(id)sender {
    self.dismissed = YES;
    [self closeAnimated:YES];
}

@end

void ucu_permission_guide_show(void) {
    dispatch_async(dispatch_get_main_queue(), ^{ [ucu_guide() show]; });
}

void ucu_permission_guide_hide(void) {
    dispatch_async(dispatch_get_main_queue(), ^{ [ucu_guide() closeAnimated:NO]; });
}
