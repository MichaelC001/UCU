// The permissions ucu needs, as the window lists them and asks for them.
#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import <IOKit/hidsystem/IOHIDLib.h>
#import "ui_internal.h"
#import "ui_state.h"

NSArray<NSDictionary *> *ucu_permissions(void) {
    return @[
        @{@"key": @"accessibility", @"title": NSLocalizedString(@"Accessibility", nil), @"detail": NSLocalizedString(@"Read apps and click and type in the background", nil), @"symbol": @"accessibility",
          @"pane": @"Privacy_Accessibility"},
        @{@"key": @"screen", @"title": NSLocalizedString(@"Screen & System Audio Recording", nil), @"detail": NSLocalizedString(@"Capture the windows agents work in", nil), @"symbol": @"rectangle.dashed.badge.record",
          @"pane": @"Privacy_ScreenCapture"},
        @{@"key": @"input", @"title": NSLocalizedString(@"Input Monitoring", nil), @"detail": NSLocalizedString(@"Let the pause shortcut work in every app", nil), @"symbol": @"keyboard",
          @"pane": @"Privacy_ListenEvent"},
    ];
}

BOOL ucu_permission_granted(NSString *key) {
    if ([key isEqual:@"accessibility"]) return AXIsProcessTrusted();
    if ([key isEqual:@"screen"]) return CGPreflightScreenCaptureAccess();
    return IOHIDCheckAccess(kIOHIDRequestTypeListenEvent) == kIOHIDAccessTypeGranted;
}

// The first request shows macOS's own prompt; later ones open the System Settings pane,
// since macOS prompts only once per app.
void ucu_permission_request(NSDictionary *perm) {
    NSString *key = perm[@"key"];
    NSString *asked = [@"ucu.requested." stringByAppendingString:key];
    if (![NSUserDefaults.standardUserDefaults boolForKey:asked]) {
        [NSUserDefaults.standardUserDefaults setBool:YES forKey:asked];
        if ([key isEqual:@"accessibility"]) AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)@{(__bridge NSString *)kAXTrustedCheckOptionPrompt: @YES});
        else if ([key isEqual:@"screen"]) CGRequestScreenCaptureAccess();
        else IOHIDRequestAccess(kIOHIDRequestTypeListenEvent);
        if ([key isEqual:@"input"]) ucu_status_send(UCUActionWatchInput, @""); // install the shortcut once granted
        return;
    }
    NSString *url = [@"x-apple.systempreferences:com.apple.preference.security?" stringByAppendingString:perm[@"pane"]];
    [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:url]];
    if ([key isEqual:@"input"]) ucu_status_send(UCUActionWatchInput, @"");
}
