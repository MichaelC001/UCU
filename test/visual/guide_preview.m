// Offscreen preview of the floating permission guide docked beneath a mock System Settings
// window, composed below the wallpaper over a soft backdrop so Liquid Glass renders cleanly
// without showing anything on the user's screen.
// Usage: guide_preview <out.png> <window_still> [light|dark] [step1|step2|done] -AppleLanguages '(zh-Hans)'
#import <objc/runtime.h>
#include "uikit.m"
#include "ui_state.m"
#include "permissions.m"
#include "permission_guide.m"

UCUState *ucu_status_state(void) { return [UCUState stateWithJSON:nil]; }
void ucu_status_send(NSString *action, NSString *arg) {}
void ucu_status_highlight(BOOL on) {}
NSString *ucu_site_input(NSString *text, BOOL *listed) { return @""; }
int ucu_ax_trusted(int prompt) { return 0; }
int ucu_screen_access(int request) { return 0; }
int ucu_listen_access(void) { return 0; }

static void hide(NSWindow *w, int below) {
    w.level = CGWindowLevelForKey(kCGDesktopWindowLevelKey) - below;
    w.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorStationary;
    [w orderFrontRegardless];
}

static int run(NSString *tool, NSArray<NSString *> *args) {
    NSTask *t = [NSTask new];
    t.executableURL = [NSURL fileURLWithPath:tool];
    t.arguments = args;
    if (![t launchAndReturnError:nil]) return 1;
    [t waitUntilExit];
    return t.terminationStatus;
}

static NSWindow *makeMockSettings(NSRect frame, BOOL dark, BOOL zh, NSString *stepTitle, BOOL switchOn) {
    NSWindow *w = [[NSWindow alloc] initWithContentRect:frame
        styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskFullSizeContentView
          backing:NSBackingStoreBuffered defer:NO];
    w.titlebarAppearsTransparent = YES;
    w.titleVisibility = NSWindowTitleHidden;
    w.hasShadow = YES;

    NSVisualEffectView *bg = [[NSVisualEffectView alloc] initWithFrame:NSMakeRect(0, 0, frame.size.width, frame.size.height)];
    bg.material = NSVisualEffectMaterialWindowBackground;
    bg.blendingMode = NSVisualEffectBlendingModeBehindWindow;
    bg.state = NSVisualEffectStateActive;

    // Simple left sidebar strip + right content header mimicking macOS System Settings.
    NSView *sidebar = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, 170, frame.size.height)];
    sidebar.wantsLayer = YES;
    sidebar.layer.backgroundColor = (dark ? [NSColor colorWithWhite:1 alpha:0.05] : [NSColor colorWithWhite:0 alpha:0.04]).CGColor;
    [bg addSubview:sidebar];

    NSTextField *sideTitle = ucu_text(zh ? @"隐私与安全性" : @"Privacy & Security", 12.5, NSFontWeightMedium, NSColor.labelColor);
    sideTitle.frame = NSMakeRect(16, frame.size.height - 64, 140, 20);
    [sidebar addSubview:sideTitle];

    NSTextField *paneTitle = ucu_text(stepTitle, 15, NSFontWeightSemibold, NSColor.labelColor);
    paneTitle.frame = NSMakeRect(192, frame.size.height - 44, 340, 24);
    [bg addSubview:paneTitle];

    NSView *card = [[NSView alloc] initWithFrame:NSMakeRect(192, frame.size.height - 134, frame.size.width - 216, 68)];
    card.wantsLayer = YES;
    card.layer.cornerRadius = 10;
    card.layer.backgroundColor = (dark ? [NSColor colorWithWhite:1 alpha:0.06] : [NSColor colorWithWhite:0 alpha:0.04]).CGColor;
    [bg addSubview:card];

    NSImage *appIcon = [[NSImage alloc] initWithContentsOfFile:@"packaging/AppIcon.icns"];
    NSImageView *iv = [[NSImageView alloc] initWithFrame:NSMakeRect(14, 18, 32, 32)];
    iv.image = appIcon;
    [card addSubview:iv];

    NSTextField *appName = ucu_text(@"UCU", 13.5, NSFontWeightMedium, NSColor.labelColor);
    appName.frame = NSMakeRect(56, 24, 120, 20);
    [card addSubview:appName];

    NSSwitch *sw = [[NSSwitch alloc] initWithFrame:NSMakeRect(card.frame.size.width - 54, 21, 38, 24)];
    sw.state = switchOn ? NSControlStateValueOn : NSControlStateValueOff;
    [card addSubview:sw];

    w.contentView = bg;
    return w;
}

int main(int argc, char **argv) {
    @autoreleasepool {
        NSString *out = @(argv[1]);
        NSString *still = @(argv[2]);
        BOOL dark = argc > 3 && !strcmp(argv[3], "dark");
        NSString *mode = argc > 4 ? @(argv[4]) : @"step1";

        [NSApplication sharedApplication];
        NSApp.activationPolicy = NSApplicationActivationPolicyAccessory;
        NSApp.appearance = [NSAppearance appearanceNamed:dark ? NSAppearanceNameDarkAqua : NSAppearanceNameAqua];

        dispatch_async(dispatch_get_main_queue(), ^{
            [NSApp.effectiveAppearance performAsCurrentDrawingAppearance:^{
                NSScreen *screen = NSScreen.screens[0];
                CGFloat ph = screen.frame.size.height;
                BOOL zh = [NSBundle.mainBundle.preferredLocalizations.firstObject hasPrefix:@"zh"];

                static NSWindow *back;
                back = [[NSWindow alloc] initWithContentRect:screen.frame styleMask:NSWindowStyleMaskBorderless
                                                     backing:NSBackingStoreBuffered defer:NO];
                back.backgroundColor = dark ? [NSColor colorWithSRGBRed:0.13 green:0.16 blue:0.20 alpha:1]
                                            : [NSColor colorWithSRGBRed:0.42 green:0.50 blue:0.58 alpha:1];
                hide(back, 3);

                NSArray<NSDictionary *> *perms = ucu_permissions();
                NSArray<NSNumber *> *grants = @[@NO, @NO, @NO];
                NSString *paneTitle = perms[0][@"title"];
                if ([mode isEqualToString:@"step2"]) {
                    grants = @[@YES, @NO, @NO];
                    paneTitle = perms[1][@"title"];
                } else if ([mode isEqualToString:@"done"]) {
                    grants = @[@YES, @YES, @YES];
                    paneTitle = perms[2][@"title"];
                }

                // Mock System Settings positioned cleanly inside the primary screen.
                NSRect settingsFrame = NSMakeRect(NSMinX(screen.frame) + 120, NSMaxY(screen.frame) - 340, 560, 220);
                static NSWindow *settings;
                settings = makeMockSettings(settingsFrame, dark, zh, paneTitle, [mode isEqualToString:@"done"]);
                hide(settings, 2);

                CGRect settingsCG = CGRectMake(NSMinX(settingsFrame), ph - NSMaxY(settingsFrame),
                                               NSWidth(settingsFrame), NSHeight(settingsFrame));
                CGFloat guideW = MAX(kGuideMinWidth, MIN(kGuideMaxWidth, settingsCG.size.width));
                NSView *glass = ucu_guide_build_content(perms, grants, guideW, nil, NULL, NULL);
                [glass layoutSubtreeIfNeeded];
                NSSize fit = ucu_glass_fitting(glass);
                fit.width = guideW;
                NSRect guideFrame = ucu_guide_dock_frame(settingsCG, fit, screen.visibleFrame, ph);

                static NSPanel *panel;
                panel = ucu_floating_panel(UCUGuidePanel.class, guideFrame,
                                           CGWindowLevelForKey(kCGDesktopWindowLevelKey) - 1,
                                           NSWindowCollectionBehaviorStationary);
                panel.contentView = glass;
                [panel setFrame:guideFrame display:YES];
                hide(panel, 1);

                NSRect unionRect = NSInsetRect(NSUnionRect(settingsFrame, guideFrame), -28, -28);
                dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(0.6 * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
                    NSMutableArray *args = [NSMutableArray arrayWithObject:@(getpid()).stringValue];
                    for (NSNumber *n in @[@(NSMinX(unionRect)), @(ph - NSMaxY(unionRect)),
                                          @(NSWidth(unionRect)), @(NSHeight(unionRect))]) {
                        [args addObject:n.stringValue];
                    }
                    exit(run(still, [args arrayByAddingObject:out]));
                });
            }];
        });
        [NSApp run];
    }
}
