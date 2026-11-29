// Apps UCU never reaches through accessibility (see docs/apps.md, "Apps that watch for
// automation"): nothing is read from them, written to them or performed on them that
// way. They are seen in screenshots and get pointer and key events sent to them alone,
// as UCU sends every app.
#import <AppKit/AppKit.h>
#import "bridge.h"
#import "util.h"

static NSArray<NSString *> *gQuiet; // bundle ids, lowercased; set once at startup

void ucu_set_quiet_apps(const char *json) {
    UCU_POOL;
    NSMutableArray *ids = [NSMutableArray array];
    for (NSString *s in ucu_json_parse(json) ?: @[]) [ids addObject:s.lowercaseString];
    @synchronized([NSProcessInfo class]) { gQuiet = ids; }
}

// An app on the list, or one of its helpers (their ids extend the app's: WeChat's
// mini programs run in com.tencent.xinWeChat.WeChatAppEx).
int ucu_ax_quiet(int pid) {
    UCU_POOL;
    if (pid <= 0) return 0;
    NSArray *quiet;
    @synchronized([NSProcessInfo class]) { quiet = gQuiet; }
    if (!quiet.count) return 0;
    NSString *bid = [NSRunningApplication runningApplicationWithProcessIdentifier:pid].bundleIdentifier.lowercaseString;
    if (!bid) return 0;
    for (NSString *q in quiet)
        if ([bid isEqualToString:q] || [bid hasPrefix:[q stringByAppendingString:@"."]]) return 1;
    return 0;
}
