#import "ui_state.h"

static NSString *ucu_str(NSDictionary *d, NSString *key) {
    id v = d[key];
    return [v isKindOfClass:NSString.class] ? v : @"";
}
static BOOL ucu_bool(NSDictionary *d, NSString *key) {
    id v = d[key];
    return [v isKindOfClass:NSNumber.class] && [v boolValue];
}
// The dictionaries of a list, each made into an item by make.
static NSArray *ucu_items(id list, id (^make)(NSDictionary *d)) {
    NSMutableArray *out = [NSMutableArray array];
    if ([list isKindOfClass:NSArray.class])
        for (id d in list)
            if ([d isKindOfClass:NSDictionary.class]) [out addObject:make(d)];
    return out;
}

// Written only here, as the state is read.
@interface UCUActivity ()
@property(nonatomic, readwrite) NSString *client, *name, *icon, *verb;
@property(nonatomic, readwrite) int64_t at;
@end
@interface UCUApproval ()
@property(nonatomic, readwrite) NSString *label, *key, *domain;
@property(nonatomic, readwrite) BOOL allow;
@end
@interface UCURule ()
@property(nonatomic, readwrite) NSString *label, *key;
@end
@interface UCUIntegration ()
@property(nonatomic, readwrite) NSString *ident, *name;
@property(nonatomic, readwrite) BOOL connected, disabled, available;
@end
@interface UCUShortcut ()
@property(nonatomic, readwrite) NSString *value, *title;
@end

@implementation UCUActivity
@end
@implementation UCUApproval
- (BOOL)site { return [self.key hasPrefix:@"site:"]; }
- (BOOL)wholeDomain { return [self.key hasPrefix:@"site:*."]; }
@end
@implementation UCURule
@end
@implementation UCUIntegration
@end
@implementation UCUShortcut
@end

@interface UCUState ()
@property(nonatomic) NSDictionary *json; // as it came, for drawnAt:
@property(nonatomic, readwrite) BOOL paused, confirm, needsInputMonitoring, allSites;
@property(nonatomic, readwrite) BOOL extensionOutdated;
@property(nonatomic, readwrite) NSString *extensionState, *extensionButton, *extensionAction;
@property(nonatomic, readwrite, copy) NSString *manualUpdate;
@property(nonatomic, readwrite) NSString *shortcut, *version, *update;
@property(nonatomic, readwrite) NSArray *shortcuts, *approvals, *activity, *rules, *integrations;
@end

@implementation UCUState
+ (instancetype)stateWithJSON:(NSData *)data {
    id parsed = data ? [NSJSONSerialization JSONObjectWithData:data options:0 error:nil] : nil;
    NSDictionary *j = [parsed isKindOfClass:NSDictionary.class] ? parsed : @{};
    UCUState *s = [UCUState new];
    s.json = j;
    s.paused = ucu_bool(j, @"paused");
    s.confirm = ucu_bool(j, @"confirm");
    s.needsInputMonitoring = ucu_bool(j, @"needs_input_monitoring");
    s.allSites = ucu_bool(j, @"all_sites");
    s.shortcut = ucu_str(j, @"shortcut");
    s.version = ucu_str(j, @"version");
    s.extensionOutdated = ucu_bool(j, @"extensionOutdated");
    NSDictionary *extension = [j[@"extension"] isKindOfClass:NSDictionary.class] ? j[@"extension"] : @{};
    s.extensionState = ucu_str(extension, @"state");
    s.extensionButton = ucu_str(extension, @"button");
    s.extensionAction = ucu_str(extension, @"action");
    s.manualUpdate = ucu_str(j, @"manualUpdate");
    s.update = ucu_str(j, @"update");
    NSMutableArray *shortcuts = [NSMutableArray array];
    for (id pair in [j[@"shortcuts"] isKindOfClass:NSArray.class] ? j[@"shortcuts"] : @[]) {
        if (![pair isKindOfClass:NSArray.class] || [pair count] != 2) continue;
        UCUShortcut *o = [UCUShortcut new];
        o.value = pair[0];
        o.title = pair[1];
        [shortcuts addObject:o];
    }
    s.shortcuts = shortcuts;
    s.approvals = ucu_items(j[@"approvals"], ^id(NSDictionary *d) {
        UCUApproval *o = [UCUApproval new];
        o.label = ucu_str(d, @"label");
        o.key = ucu_str(d, @"key");
        o.allow = ucu_bool(d, @"allow");
        o.domain = ucu_str(d, @"domain");
        return o;
    });
    s.activity = ucu_items(j[@"activity"], ^id(NSDictionary *d) {
        UCUActivity *o = [UCUActivity new];
        o.client = ucu_str(d, @"client");
        o.name = ucu_str(d, @"name");
        o.icon = ucu_str(d, @"icon");
        o.verb = ucu_str(d, @"verb");
        o.at = [d[@"at"] isKindOfClass:NSNumber.class] ? [d[@"at"] longLongValue] : 0;
        return o;
    });
    s.rules = ucu_items(j[@"rules"], ^id(NSDictionary *d) {
        UCURule *o = [UCURule new];
        o.label = ucu_str(d, @"label");
        o.key = ucu_str(d, @"key");
        return o;
    });
    s.integrations = ucu_items(j[@"integrations"], ^id(NSDictionary *d) {
        UCUIntegration *o = [UCUIntegration new];
        o.ident = ucu_str(d, @"id");
        o.name = ucu_str(d, @"name");
        o.connected = ucu_bool(d, @"connected");
        o.disabled = ucu_bool(d, @"disabled");
        o.available = ucu_bool(d, @"available");
        return o;
    });
    return s;
}

- (NSData *)drawnAt:(int64_t)now {
    NSMutableDictionary *drawn = [self.json mutableCopy];
    NSMutableArray *activity = [NSMutableArray array];
    for (UCUActivity *a in self.activity)
        [activity addObject:@[a.client, a.name, a.icon, a.verb, ucu_ago(a.at, now)]];
    drawn[@"activity"] = activity;
    return [NSJSONSerialization dataWithJSONObject:drawn options:NSJSONWritingSortedKeys error:nil] ?: [NSData data];
}
@end

// Agents seen in the last two minutes count as working.
static const int64_t kWorkingSeconds = 120;

NSArray<UCUActivity *> *ucu_working(UCUState *state) {
    if (state.paused) return @[];
    int64_t now = (int64_t)NSDate.date.timeIntervalSince1970;
    NSMutableArray *out = [NSMutableArray array];
    for (UCUActivity *a in state.activity)
        if (now - a.at < kWorkingSeconds) [out addObject:a];
    return out;
}

NSString *ucu_status_line(UCUState *state) {
    if (state.paused) return NSLocalizedString(@"All agents are paused", nil);
    NSArray<UCUActivity *> *working = ucu_working(state);
    if (working.count == 1) return [NSString stringWithFormat:NSLocalizedString(@"%@ is working in the background", nil), working[0].client];
    if (working.count == 2) return NSLocalizedString(@"Two agents are working in the background", nil);
    if (working.count > 2) return [NSString stringWithFormat:NSLocalizedString(@"%lu agents are working in the background", nil), (unsigned long)working.count];
    return NSLocalizedString(@"No agents are working", nil);
}

NSString *ucu_ago(int64_t at, int64_t now) {
    int64_t s = now - at;
    if (s < 60) return NSLocalizedString(@"Now", nil);
    return [NSString stringWithFormat:NSLocalizedString(@"%lld min", nil), s / 60];
}
