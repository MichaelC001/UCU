// The apps and the websites agents may always or never operate, as two lists a segmented
// control switches between, with a "Manage" mode to delete several at once. A website's
// decision can cover its whole domain, from its menu or a button shown while the pointer
// is over the row; above the websites, a switch allows every website. + denies an app, or
// adds a website typed in a field under the list.
#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#import "form.h"
#import "ui_internal.h"
#import "ui_state.h"
#import "uikit.h"
#import "window_internal.h"

static const CGFloat kCircle = 28; // the check circle's column, its gap to the icon included
static const NSInteger kWholeDomainTag = 1;
static const CGFloat kFieldRadius = 6; // a rounded text field's corners on macOS 26

// The icon of an approved app, or a symbol for a site, the whole screen or window titles.
static NSView *ucu_approval_icon(NSString *key) {
    if ([key hasPrefix:@"site:"]) return ucu_mono(@"globe");
    if ([key isEqual:@"desktop"]) return ucu_mono(@"display");
    if ([key isEqual:@"window_titles"]) return ucu_mono(@"macwindow.on.rectangle");
    if ([key isEqual:@"browser"]) return ucu_mono(@"safari");
    NSURL *url = [NSWorkspace.sharedWorkspace URLForApplicationWithBundleIdentifier:key];
    return url ? ucu_icon_view([NSWorkspace.sharedWorkspace iconForFile:url.path], 22) : ucu_mono(@"app.dashed");
}

@implementation UCUMainWindow (Approvals)

- (NSImage *)circle:(BOOL)on {
    NSImage *i = [NSImage imageWithSystemSymbolName:on ? @"checkmark.circle.fill" : @"circle" accessibilityDescription:nil];
    return [i imageWithSymbolConfiguration:[NSImageSymbolConfiguration configurationWithPointSize:16 weight:NSFontWeightRegular]];
}

// Always allow or deny; for a website, also the whole of its domain, checked when the
// decision already covers it.
- (NSPopUpButton *)choiceFor:(UCUApproval *)a {
    NSPopUpButton *choice = [NSPopUpButton new];
    [choice addItemsWithTitles:@[NSLocalizedString(@"Always Allow", nil), NSLocalizedString(@"Always Deny", nil)]];
    [choice selectItemAtIndex:a.allow ? 0 : 1];
    [choice.widthAnchor constraintEqualToConstant:choice.fittingSize.width].active = YES; // not as wide as "All of"
    if (a.domain.length) {
        [choice.menu addItem:NSMenuItem.separatorItem];
        NSMenuItem *whole = [choice.menu addItemWithTitle:[NSString stringWithFormat:NSLocalizedString(@"All of %@", nil), a.domain] action:nil keyEquivalent:@""];
        whole.tag = kWholeDomainTag;
        whole.state = a.wholeDomain ? NSControlStateValueOn : NSControlStateValueOff;
    }
    choice.tag = a.allow ? 0 : 1; // where the selection goes back to after "All of"
    choice.identifier = a.key;
    choice.target = self;
    choice.action = @selector(decide:);
    return choice;
}

- (NSView *)approvalsSection {
    UCUState *state = ucu_status_state();
    NSMutableArray<UCUApproval *> *approvals = [NSMutableArray array];
    for (UCUApproval *a in state.approvals)
        if (a.site == self.showSites) [approvals addObject:a];
    if (approvals.count == 0) self.managing = NO;
    NSMutableSet *keys = [NSMutableSet set];
    for (UCUApproval *a in approvals) [keys addObject:a.key];
    [self.checked intersectSet:keys]; // what is gone, or in the other list, is no longer checked
    self.swapped = [NSMutableArray array];
    self.circleWidths = [NSMutableArray array];
    self.approvalRows = [NSMutableArray array];
    NSMutableArray *rows = [NSMutableArray array];
    BOOL selectedExists = NO;
    __weak UCUMainWindow *weakSelf = self;
    for (UCUApproval *a in approvals) {
        NSView *leading = ucu_approval_icon(a.key), *trailing;
        UCUButton *hover = nil;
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
            trailing = [self choiceFor:a];
            if (a.domain.length) {
                hover = [UCUButton buttonWithTitle:[NSString stringWithFormat:a.wholeDomain ? NSLocalizedString(@"Change to Only %@", nil) : NSLocalizedString(@"Change to All of %@", nil), a.domain]
                                            target:self action:@selector(wholeDomain:)];
                hover.identifier = a.key;
                trailing = [NSStackView stackViewWithViews:@[hover, trailing]];
            }
        }
        [self.swapped addObject:trailing];
        UCURow *row = ucu_row(leading, a.label, a.wholeDomain ? NSLocalizedString(@"Including subdomains", nil) : nil, trailing);
        row.key = a.key;
        row.hoverView = hover;
        row.selected = !self.managing && [row.key isEqual:self.selected];
        selectedExists |= row.selected;
        row.onSelect = ^(UCURow *r) { [weakSelf select:r]; };
        [rows addObject:row];
        [self.approvalRows addObject:row];
        if (row.selected && self.revealSelected) {
            self.revealSelected = NO;
            dispatch_async(dispatch_get_main_queue(), ^{ [row scrollRectToVisible:NSInsetRect(row.bounds, 0, -40)]; });
        }
    }
    if (self.managing || !self.showSites) self.addingSite = NO;
    if (rows.count == 0 && !self.addingSite) {
        if (self.showSites)
            [rows addObject:ucu_row(nil, NSLocalizedString(@"No websites are always allowed or denied yet", nil),
                                    state.allSites ? nil : NSLocalizedString(@"Agents ask you the first time they open a website", nil), nil)];
        else
            [rows addObject:ucu_row(nil, NSLocalizedString(@"No apps are always allowed or denied yet", nil), NSLocalizedString(@"Agents ask you the first time they use an app", nil), nil)];
    }
    if (self.addingSite) [rows addObject:[self siteEntry]];
    [rows addObject:self.managing ? [self manageBar] : [self listBar:selectedExists]];

    // Switches the list as System Settings switches views: centered over it, at the regular size.
    NSSegmentedControl *lists = [NSSegmentedControl segmentedControlWithLabels:@[NSLocalizedString(@"Apps", nil), NSLocalizedString(@"Websites", nil)]
                                                                 trackingMode:NSSegmentSwitchTrackingSelectOne target:self action:@selector(switchList:)];
    lists.selectedSegment = self.showSites ? 1 : 0;
    lists.segmentDistribution = NSSegmentDistributionFillEqually;
    [lists.widthAnchor constraintEqualToConstant:200].active = YES;
    NSTextField *title = ucu_text(NSLocalizedString(@"Apps and Websites", nil), 13, NSFontWeightBold, NSColor.labelColor);
    UCUButton *manage = nil;
    if (approvals.count) {
        manage = [UCUButton buttonWithTitle:self.managing ? NSLocalizedString(@"Done", nil) : NSLocalizedString(@"Manage", nil)
                                     target:self action:@selector(toggleManage:)];
        manage.controlSize = NSControlSizeSmall;
        if (self.managing) manage.keyEquivalent = @"\r"; // Return finishes
    }
    if (!self.showSites)
        return [self section:title accessory:manage switcher:lists groups:@[rows]
                        note:NSLocalizedString(@"Applies to every agent. Click + to choose an app agents may not see or use.", nil)];

    // Every website: a warning sign while it is on.
    NSSwitch *all = [NSSwitch new];
    all.state = state.allSites ? NSControlStateValueOn : NSControlStateValueOff;
    all.target = self;
    all.action = @selector(toggleAllSites:);
    NSView *mark = state.allSites ? ucu_symbol(@"exclamationmark.triangle.fill", 15, NSColor.systemYellowColor) : ucu_mono(@"globe");
    if (state.allSites) {
        [mark.widthAnchor constraintEqualToConstant:22].active = YES;
        [mark.heightAnchor constraintEqualToConstant:22].active = YES;
    }
    UCURow *allRow = ucu_row(mark, NSLocalizedString(@"Allow All Websites", nil), nil, all);
    return [self section:title accessory:manage switcher:lists groups:@[@[allRow], rows]
                    note:NSLocalizedString(@"Applies to every agent.", nil)];
}

// Under the list: + and − as System Settings has them.
- (NSView *)listBar:(BOOL)selectedExists {
    UCUButton *add = [UCUButton buttonWithTitle:@"" target:self action:self.showSites ? @selector(addSite:) : @selector(denyApp:)];
    add.image = [NSImage imageWithSystemSymbolName:@"plus" accessibilityDescription:self.showSites ? NSLocalizedString(@"Add a Website", nil) : NSLocalizedString(@"Deny an App", nil)];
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
    remove.enabled = selectedExists;
    self.removeButton = remove;
    NSStackView *bar = [NSStackView stackViewWithViews:@[add, remove]];
    bar.spacing = 4;
    bar.edgeInsets = NSEdgeInsetsMake(4, 2, 6, 0);
    return [NSStackView stackViewWithViews:@[bar]];
}

// The row a website is typed in: an address or a domain, or *.domain for a whole domain.
// What cannot be added is kept, in a red border, with a shake like a wrong login password.
- (NSView *)siteEntry {
    NSTextField *field = [NSTextField textFieldWithString:self.siteDraft ?: @""];
    field.placeholderString = NSLocalizedString(@"Website or domain", nil);
    field.bezelStyle = NSTextFieldRoundedBezel;
    field.target = self;
    field.action = @selector(confirmSite:);
    field.delegate = self;
    field.wantsLayer = YES;
    [field setContentHuggingPriority:NSLayoutPriorityDefaultLow forOrientation:NSLayoutConstraintOrientationHorizontal];
    self.siteField = field;
    [self showRefused];
    UCUButton *cancel = [UCUButton buttonWithTitle:NSLocalizedString(@"Cancel", nil) target:self action:@selector(cancelSite:)];
    UCUButton *add = [UCUButton buttonWithTitle:NSLocalizedString(@"Add", nil) target:self action:@selector(confirmSite:)];
    UCURow *row = [UCURow new];
    row.spacing = 10;
    row.alignment = NSLayoutAttributeCenterY;
    row.edgeInsets = NSEdgeInsetsMake(8, 8, 8, 8);
    for (NSView *v in @[ucu_mono(@"globe"), field, cancel, add]) [row addArrangedSubview:v];
    [row setCustomSpacing:6 afterView:cancel];
    [row.heightAnchor constraintGreaterThanOrEqualToConstant:42].active = YES;
    // Typing goes on where it was when the window redraws, as it does whenever an agent works.
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!field.window) return;
        [field.window makeFirstResponder:field];
        field.currentEditor.selectedRange = NSMakeRange(field.stringValue.length, 0);
    });
    return row;
}

- (void)showRefused {
    CALayer *l = self.siteField.layer;
    l.cornerRadius = kFieldRadius;
    l.borderWidth = self.siteRefused ? 1.5 : 0;
    l.borderColor = NSColor.systemRedColor.CGColor;
}

- (void)addSite:(id)sender {
    self.addingSite = YES;
    self.siteDraft = nil;
    self.siteRefused = NO;
    [self rebuild];
}

- (void)cancelSite:(id)sender {
    self.addingSite = NO;
    self.siteDraft = nil;
    self.siteRefused = NO;
    [self rebuild];
}

// A website already listed, itself or by its whole domain, is selected instead of added again.
- (void)confirmSite:(id)sender {
    NSString *text = [self.siteField.stringValue stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceCharacterSet];
    if (text.length == 0) return;
    BOOL listed = NO;
    NSString *key = ucu_site_input(text, &listed);
    if (key.length == 0) {
        self.siteRefused = YES;
        [self showRefused];
        CAKeyframeAnimation *shake = [CAKeyframeAnimation animationWithKeyPath:@"transform.translation.x"];
        shake.values = @[@0, @-7, @7, @-5, @5, @-2, @2, @0];
        shake.duration = 0.32;
        shake.additive = YES;
        [self.siteField.layer addAnimation:shake forKey:@"shake"];
        return;
    }
    if (!listed) ucu_status_send(UCUActionAddSite, key);
    self.addingSite = NO;
    self.siteDraft = nil;
    self.siteRefused = NO;
    self.selected = key;
    self.revealSelected = YES;
    [self rebuild];
}

- (void)controlTextDidChange:(NSNotification *)n {
    self.siteDraft = self.siteField.stringValue;
    if (self.siteRefused) {
        self.siteRefused = NO;
        [self showRefused];
    }
}

- (BOOL)control:(NSControl *)control textView:(NSTextView *)textView doCommandBySelector:(SEL)command {
    if (command != @selector(cancelOperation:)) return NO;
    [self cancelSite:nil]; // Esc
    return YES;
}

// Under the list in the mode: select all, and delete what is checked.
- (NSView *)manageBar {
    self.checkAllButton = [UCUButton buttonWithTitle:@"" target:self action:@selector(checkAll:)];
    UCUButton *del = [UCUButton buttonWithTitle:@"" target:self action:@selector(deleteChecked:)];
    del.hasDestructiveAction = YES;
    self.deleteButton = del;
    NSStackView *bar = [NSStackView stackViewWithViews:@[self.checkAllButton]];
    [bar addView:del inGravity:NSStackViewGravityTrailing];
    bar.edgeInsets = NSEdgeInsetsMake(6, 6, 8, 8);
    [self updateManageBar];
    NSStackView *barRow = [NSStackView stackViewWithViews:@[bar]];
    [bar.widthAnchor constraintEqualToAnchor:barRow.widthAnchor].active = YES;
    return barRow;
}

- (void)switchList:(NSSegmentedControl *)sender {
    if (self.showSites == (sender.selectedSegment == 1)) return;
    self.showSites = sender.selectedSegment == 1;
    [self.checked removeAllObjects];
    self.selected = nil;
    [self rebuild];
}

// Turning every website on asks first; off goes back to the websites allowed one by one.
- (void)toggleAllSites:(NSSwitch *)sender {
    if (sender.state == NSControlStateValueOff) {
        ucu_status_send(UCUActionAllSites, @"off");
        return;
    }
    NSAlert *alert = [NSAlert new];
    alert.alertStyle = NSAlertStyleCritical;
    alert.messageText = NSLocalizedString(@"Allow All Websites?", nil);
    alert.informativeText = NSLocalizedString(@"Agents can read and operate any website without asking, including accounts you are signed in to. Websites you denied stay denied.", nil);
    NSButton *ok = [alert addButtonWithTitle:NSLocalizedString(@"Allow All Websites", nil)];
    ok.hasDestructiveAction = YES;
    ok.keyEquivalent = @"";
    [alert addButtonWithTitle:NSLocalizedString(@"Cancel", nil)].keyEquivalent = @"\r"; // Return keeps things as they were
    [alert beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse r) {
        if (r == NSAlertFirstButtonReturn) ucu_status_send(UCUActionAllSites, @"on");
        else sender.state = NSControlStateValueOff;
    }];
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

// A row's click selects it for "−", or in the mode checks it or takes the check away.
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

- (void)removeSelected:(id)sender {
    if (self.selected) ucu_status_send(UCUActionRevoke, self.selected);
    self.selected = nil;
}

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

- (void)wholeDomain:(NSButton *)sender { ucu_status_send(UCUActionWholeDomain, sender.identifier); }

- (void)decide:(NSPopUpButton *)sender {
    if (sender.selectedItem.tag == kWholeDomainTag) {
        [sender selectItemAtIndex:sender.tag];
        ucu_status_send(UCUActionWholeDomain, sender.identifier);
        return;
    }
    ucu_status_send(sender.indexOfSelectedItem == 0 ? UCUActionAllow : UCUActionDeny, sender.identifier);
}

@end
