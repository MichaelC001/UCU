// The state Go pushes to the menu bar item, its panel and the window (the status struct in
// internal/control/status.go), read in one place, and the choices sent back.
#ifndef UCU_UI_STATE_H
#define UCU_UI_STATE_H

#import <AppKit/AppKit.h>

// Choices sent back to Go, with ucu_status_send. The argument, if any, follows each.
static NSString *const UCUActionPause = @"pause";
static NSString *const UCUActionResume = @"resume";
static NSString *const UCUActionQuit = @"quit";
static NSString *const UCUActionOpened = @"opened";             // the user reopened the app
static NSString *const UCUActionConnect = @"connect";           // an integration's id
static NSString *const UCUActionSkipPrompts = @"skip_prompts";  // Codex's own questions: "on" to skip them, or "off"
static NSString *const UCUActionRefresh = @"refresh";           // read the agents' settings again
static NSString *const UCUActionRuleRemove = @"rule_remove";    // a rule's key
static NSString *const UCUActionWatchInput = @"input_monitoring_watch"; // install the shortcut once granted
static NSString *const UCUActionShortcut = @"shortcut";         // a shortcut's value
static NSString *const UCUActionConfirm = @"confirm";           // "on" or "off"
static NSString *const UCUActionAllow = @"allow";               // a bundle id or "site:<origin>"
static NSString *const UCUActionDeny = @"deny";                 // the same
static NSString *const UCUActionRevoke = @"revoke";             // the same, one or more, a line each
static NSString *const UCUActionWholeDomain = @"whole_domain";  // a site to cover its whole domain, or a whole domain back to its site
static NSString *const UCUActionAllSites = @"all_sites";        // "on" or "off"
static NSString *const UCUActionAddSite = @"add_site";          // the id ucu_site_input gave
static NSString *const UCUActionUpdateNow = @"update_now";      // install the downloaded version now

// What one agent session last did.
@interface UCUActivity : NSObject
@property(nonatomic, readonly) NSString *client, *name, *icon, *verb; // icon: a bundle path or a symbol name
@property(nonatomic, readonly) int64_t at;                           // unix seconds
@end

// An app, site or whole domain agents may always or never operate.
@interface UCUApproval : NSObject
@property(nonatomic, readonly) NSString *label, *key;
@property(nonatomic, readonly) NSString *domain; // a site's: what "whole domain" covers, or covers already; else ""
@property(nonatomic, readonly) BOOL allow, site, wholeDomain;
@end

// A password dialog filled in without asking.
@interface UCURule : NSObject
@property(nonatomic, readonly) NSString *label, *key;
@end

// An agent UCU can connect to.
@interface UCUIntegration : NSObject
@property(nonatomic, readonly) NSString *ident, *name;
@property(nonatomic, readonly) BOOL connected, available;
@property(nonatomic, readonly) NSNumber *skipsPrompts; // runs UCU's tools without asking by itself; nil when it has no such setting
@end

// A choice of pause shortcut.
@interface UCUShortcut : NSObject
@property(nonatomic, readonly) NSString *value, *title;
@end

@interface UCUState : NSObject
@property(nonatomic, readonly) BOOL paused, confirm, needsInputMonitoring;
@property(nonatomic, readonly) BOOL allSites; // every site allowed without asking
@property(nonatomic, readonly) NSString *shortcut, *version;
@property(nonatomic, readonly) NSString *update; // a newer version ready to install, or ""
@property(nonatomic, readonly) NSArray<UCUShortcut *> *shortcuts;
@property(nonatomic, readonly) NSArray<UCUApproval *> *approvals;
@property(nonatomic, readonly) NSArray<UCUActivity *> *activity; // the latest first
@property(nonatomic, readonly) NSArray<UCURule *> *rules;
@property(nonatomic, readonly) NSArray<UCUIntegration *> *integrations;
+ (instancetype)stateWithJSON:(NSData *)json; // an empty state when json is not one
// The state as the window draws it at now: an activity's age as shown ("Now", "1 min"),
// not in seconds. Two states that draw the same give equal data.
- (NSData *)drawnAt:(int64_t)now;
@end

NSArray<UCUActivity *> *ucu_working(UCUState *state); // activity of the last two minutes, none while paused
NSString *ucu_status_line(UCUState *state);           // "Two agents are working in the background"
NSString *ucu_ago(int64_t at, int64_t now);           // "Now", "3 min"

#endif
