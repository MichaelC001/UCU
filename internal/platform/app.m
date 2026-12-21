// Process setup, permissions, running apps, windows, displays, background launch.
#import <AppKit/AppKit.h>
#import <Carbon/Carbon.h>
#import <ApplicationServices/ApplicationServices.h>
#import <IOKit/hidsystem/IOHIDLib.h>
#import <libproc.h>
#import <sys/sysctl.h>
#import "ax_internal.h"
#import "bridge.h"
#import "skylight.h"
#import "ui_internal.h"
#import "ui_state.h"
#import "util.h"

// Reopening the app (Finder, Dock, Spotlight) while it runs shows the window.
@interface UCUAppDelegate : NSObject <NSApplicationDelegate>
@end
@implementation UCUAppDelegate
- (BOOL)applicationShouldHandleReopen:(NSApplication *)app hasVisibleWindows:(BOOL)visible {
    ucu_status_send(UCUActionOpened, @""); // opened by the user: stay in the menu bar
    ucu_main_window_show_now(NO);
    return NO;
}
- (BOOL)applicationSupportsSecureRestorableState:(NSApplication *)app { return YES; }
- (BOOL)applicationShouldTerminateAfterLastWindowClosed:(NSApplication *)app { return NO; }
@end

void ucu_app_init(void) {
    static UCUAppDelegate *delegate; // NSApp holds its delegate weakly
    [NSApplication sharedApplication];
    // Accessory: no Dock icon; it becomes active only to show its own window.
    [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
    delegate = [UCUAppDelegate new];
    NSApp.delegate = delegate;
}

void ucu_app_run(void) { [NSApp run]; }

void ucu_app_stop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{ [NSApp terminate:nil]; });
}

int ucu_ax_trusted(int prompt) {
    UCU_POOL;
    if (prompt) {
        NSDictionary *opts = @{(__bridge NSString *)kAXTrustedCheckOptionPrompt: @YES};
        return AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)opts);
    }
    return AXIsProcessTrusted();
}

// Input Monitoring, which the pause shortcut's key monitor needs: 1 granted, 0 not.
int ucu_listen_access(void) { return IOHIDCheckAccess(kIOHIDRequestTypeListenEvent) == kIOHIDAccessTypeGranted; }

// Asks for Input Monitoring: macOS shows its prompt once, then points to System Settings.
void ucu_listen_request(void) {
    UCU_POOL;
    if (!IOHIDRequestAccess(kIOHIDRequestTypeListenEvent))
        [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_ListenEvent"]];
}

int ucu_screen_access(int request) {
    if (CGPreflightScreenCaptureAccess()) return 1;
    return request ? CGRequestScreenCaptureAccess() : 0;
}

static NSDictionary *ucu_running_app_dict(NSRunningApplication *app) {
    return @{
        @"pid": @(app.processIdentifier),
        @"name": app.localizedName ?: @"",
        @"bundle_id": app.bundleIdentifier ?: @"",
        @"path": app.bundleURL.path ?: @"",
        @"active": @(app.active),
        @"hidden": @(app.hidden),
    };
}

char *ucu_apps_json(void) {
    UCU_POOL;
    NSMutableArray *out = [NSMutableArray array];
    for (NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications) {
        if (app.activationPolicy != NSApplicationActivationPolicyRegular) continue;
        [out addObject:ucu_running_app_dict(app)];
    }
    return ucu_json(out);
}

// One app asked for by pid. The workspace's list of running apps reaches this process only
// as its main run loop hears of launches, so an app started a moment ago may be missing
// there; asking for the pid itself finds it. NULL for none, or one without a Dock icon.
char *ucu_app_json(int pid) {
    UCU_POOL;
    NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
    if (!app || app.activationPolicy != NSApplicationActivationPolicyRegular) return NULL;
    return ucu_json(ucu_running_app_dict(app));
}

// The normal windows and modal panels of one app (pid), or of every app (0).
static NSArray<NSDictionary *> *ucu_window_dicts(int pid) {
    NSMutableArray *out = [NSMutableArray array];
    CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID);
    if (!list) return out;
    NSArray *windows = CFBridgingRelease(list);
    int order = 0;
    for (NSDictionary *w in windows) {
        order++;
        if (pid && [w[(id)kCGWindowOwnerPID] intValue] != pid) continue;
        // Normal windows, and modal panels: an open panel an app runs on its own sits at the
        // modal panel level while the app is active (System Settings' "+" in Privacy).
        int layer = [w[(id)kCGWindowLayer] intValue];
        if (layer != 0 && layer != kCGModalPanelWindowLevel) continue;
        // What an app adds to a save panel is drawn in the panel, from a window never shown.
        if ([w[(id)kCGWindowName] isEqual:@"Save Panel Accessory View"]) continue;
        CGRect r;
        if (!CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)w[(id)kCGWindowBounds], &r)) continue;
        [out addObject:@{
            @"id": w[(id)kCGWindowNumber],
            @"pid": w[(id)kCGWindowOwnerPID],
            @"title": w[(id)kCGWindowName] ?: @"",
            @"x": @(r.origin.x), @"y": @(r.origin.y),
            @"w": @(r.size.width), @"h": @(r.size.height),
            @"onscreen": @([w[(id)kCGWindowIsOnscreen] boolValue]),
            @"alpha": w[(id)kCGWindowAlpha] ?: @1,
            @"order": @(order),
        }];
    }
    return out;
}

char *ucu_windows_json(int pid) {
    UCU_POOL;
    return ucu_json(ucu_window_dicts(pid));
}

// Which of these windows are open: shown on some desktop, minimized, or hidden with their
// app. The system lists the others too, made by an app and kept unshown: one it closed, or
// WeChat's login window. nil when SkyLight's calls are missing. The call and the minimized
// tag are yabai's (MIT); the other two bits measured on macOS 27.2, 2026-12-12.
static NSSet<NSNumber *> *ucu_open_window_ids(NSArray<NSNumber *> *wids) {
    static int (*connection)(void);
    static CFTypeRef (*query)(int cid, CFArrayRef wids, int options);
    static CFTypeRef (*copyWindows)(CFTypeRef query);
    static bool (*advance)(CFTypeRef iterator);
    static uint32_t (*windowID)(CFTypeRef iterator);
    static uint64_t (*tags)(CFTypeRef iterator), (*attributes)(CFTypeRef iterator);
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        connection = ucu_resolve(kUCUSkyLight, "SLSMainConnectionID");
        query = ucu_resolve(kUCUSkyLight, "SLSWindowQueryWindows");
        copyWindows = ucu_resolve(kUCUSkyLight, "SLSWindowQueryResultCopyWindows");
        advance = ucu_resolve(kUCUSkyLight, "SLSWindowIteratorAdvance");
        windowID = ucu_resolve(kUCUSkyLight, "SLSWindowIteratorGetWindowID");
        tags = ucu_resolve(kUCUSkyLight, "SLSWindowIteratorGetTags");
        attributes = ucu_resolve(kUCUSkyLight, "SLSWindowIteratorGetAttributes");
    });
    if (!connection || !query || !copyWindows || !advance || !windowID || !tags || !attributes) return nil;
    const uint64_t kShown = 1 << 1, kMinimized = 1ULL << 60, kAppHidden = 1ULL << 39;
    id found = CFBridgingRelease(query(connection(), (__bridge CFArrayRef)wids, (int)wids.count));
    id iterator = found ? CFBridgingRelease(copyWindows((__bridge CFTypeRef)found)) : nil;
    if (!iterator) return nil;
    NSMutableSet *open = [NSMutableSet set];
    CFTypeRef it = (__bridge CFTypeRef)iterator;
    while (advance(it))
        if ((attributes(it) & kShown) || (tags(it) & (kMinimized | kAppHidden))) [open addObject:@(windowID(it))];
    return open;
}

uint32_t ucu_parent_window(uint32_t wid) {
    static int (*connection)(void);
    static CFTypeRef (*query)(int cid, CFArrayRef wids, int options);
    static CFTypeRef (*copyWindows)(CFTypeRef query);
    static bool (*advance)(CFTypeRef iterator);
    static uint32_t (*parentID)(CFTypeRef iterator);
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        connection = ucu_resolve(kUCUSkyLight, "SLSMainConnectionID");
        query = ucu_resolve(kUCUSkyLight, "SLSWindowQueryWindows");
        copyWindows = ucu_resolve(kUCUSkyLight, "SLSWindowQueryResultCopyWindows");
        advance = ucu_resolve(kUCUSkyLight, "SLSWindowIteratorAdvance");
        parentID = ucu_resolve(kUCUSkyLight, "SLSWindowIteratorGetParentID");
    });
    if (!connection || !query || !copyWindows || !advance || !parentID) return 0;
    id found = CFBridgingRelease(query(connection(), (__bridge CFArrayRef)@[@(wid)], 1));
    id iterator = found ? CFBridgingRelease(copyWindows((__bridge CFTypeRef)found)) : nil;
    if (!iterator || !advance((__bridge CFTypeRef)iterator)) return 0;
    uint32_t parent = parentID((__bridge CFTypeRef)iterator);
    return parent == wid ? 0 : parent;
}

// What the window server knows of a window, nil when there is none. One that an app closed and
// kept is told like a tab that is not in front. kCGWindowListOptionIncludingWindow leaves out
// minimized windows, those of a hidden app and such tabs (macOS 27.2, 2026-12-14).
NSDictionary *ucu_window_info(uint32_t wid) {
    const void *ids[] = {(const void *)(uintptr_t)wid};
    CFArrayRef list = CFArrayCreate(NULL, ids, 1, NULL);
    NSArray *windows = CFBridgingRelease(CGWindowListCreateDescriptionFromArray(list));
    CFRelease(list);
    return windows.firstObject;
}

// Whether a window is on the level of documents and modal panels, rather than a menu's.
BOOL ucu_normal_window(uint32_t wid) {
    NSDictionary *w = ucu_window_info(wid);
    int layer = [w[(__bridge NSString *)kCGWindowLayer] intValue];
    return w && (layer == 0 || layer == kCGModalPanelWindowLevel);
}

// Reports 1 when the rect (x, y, w, h) inside wid is covered by another visible app window
// or when wid is not on screen; 0 when the rect is uncovered on the current Space.
int ucu_window_rect_covered(int pid, uint32_t wid, double x, double y, double w, double h) {
    UCU_POOL;
    CGRect target = CGRectMake(x, y, w, h);
    if (CGRectIsEmpty(target)) return 0;
    NSArray *windows = CFBridgingRelease(CGWindowListCopyWindowInfo(
        kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID));
    pid_t selfPID = getpid();
    for (NSDictionary *win in windows) {
        uint32_t curID = [win[(id)kCGWindowNumber] unsignedIntValue];
        if (curID == wid) return 0;
        pid_t owner = [win[(id)kCGWindowOwnerPID] intValue];
        if (owner == pid || owner == selfPID) continue;
        int layer = [win[(id)kCGWindowLayer] intValue];
        if (layer != 0 && layer != kCGFloatingWindowLevel && layer != kCGModalPanelWindowLevel) continue;
        double alpha = win[(id)kCGWindowAlpha] ? [win[(id)kCGWindowAlpha] doubleValue] : 1.0;
        if (alpha <= 0.05) continue;
        CGRect r = CGRectNull;
        if (!CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)win[(id)kCGWindowBounds], &r)) continue;
        if (r.size.width < 20 || r.size.height < 20) continue;
        if (CGRectIntersectsRect(r, target)) return 1;
    }
    // wid was not among on-screen windows (e.g., on another Space or minimized).
    return 1;
}

// The windows every app has open, front to back.
char *ucu_open_windows_json(void) {
    UCU_POOL;
    NSArray<NSDictionary *> *all = ucu_window_dicts(0);
    NSSet<NSNumber *> *open = ucu_open_window_ids([all valueForKey:@"id"]);
    return ucu_json([all filteredArrayUsingPredicate:[NSPredicate predicateWithBlock:^BOOL(NSDictionary *w, id _) {
        return open ? [open containsObject:w[@"id"]] : [w[@"onscreen"] boolValue] || [w[@"title"] length];
    }]]);
}

char *ucu_screens_json(void) {
    UCU_POOL;
    NSMutableArray *out = [NSMutableArray array];
    double ph = ucu_primary_height();
    for (NSScreen *s in NSScreen.screens) {
        NSRect f = s.frame;
        [out addObject:@{
            @"x": @(f.origin.x), @"y": @(ph - f.origin.y - f.size.height),
            @"w": @(f.size.width), @"h": @(f.size.height),
            @"scale": @(s.backingScaleFactor),
        }];
    }
    return ucu_json(out);
}

// One messaging timeout for every accessibility call of the process (set on the
// system-wide element, it is the default of all): an app that hangs holds a call up to a
// second, not the system's six.
void ucu_ax_set_timeout(void) {
    AXUIElementRef sys = AXUIElementCreateSystemWide();
    AXUIElementSetMessagingTimeout(sys, 1.0);
    CFRelease(sys);
}

// The windows on screen at a global point, front to back, as JSON: id, owner pid, level
// and alpha. The desktop's own (wallpaper, icons) are left out.
char *ucu_windows_at(double x, double y) {
    UCU_POOL;
    NSArray *windows = CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID));
    NSMutableArray *out = [NSMutableArray array];
    for (NSDictionary *w in windows) {
        CGRect r;
        if (!CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)w[(id)kCGWindowBounds], &r) ||
            !CGRectContainsPoint(r, CGPointMake(x, y))) continue;
        [out addObject:@{@"id": w[(id)kCGWindowNumber] ?: @0, @"pid": w[(id)kCGWindowOwnerPID] ?: @0,
                         @"level": w[(id)kCGWindowLayer] ?: @0, @"alpha": w[(id)kCGWindowAlpha] ?: @0,
                         @"x": @(r.origin.x), @"y": @(r.origin.y), @"w": @(r.size.width), @"h": @(r.size.height)}];
    }
    return ucu_json(out);
}

int ucu_launched(int pid) {
    UCU_POOL;
    return [NSRunningApplication runningApplicationWithProcessIdentifier:pid].finishedLaunching;
}

int ucu_is_desktop_shell(int pid) {
    UCU_POOL;
    NSString *bid = [NSRunningApplication runningApplicationWithProcessIdentifier:pid].bundleIdentifier.lowercaseString;
    return [bid isEqualToString:@"com.apple.finder"] || [bid isEqualToString:@"com.apple.dock"];
}

// The front process by the window server, asking no app: NSWorkspace.frontmostApplication
// learns of a switch only later.
int ucu_frontmost_pid(void) {
    UCU_POOL;
    typedef int (*GetFrontFn)(void *psn);
    typedef int (*GetPIDFn)(const void *psn, pid_t *pid);
    static GetFrontFn getFront;
    static GetPIDFn getPID;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        getFront = (GetFrontFn)ucu_resolve(kUCUAppServices, "GetFrontProcess");
        getPID = (GetPIDFn)ucu_resolve(kUCUAppServices, "GetProcessPID");
    });
    uint8_t psn[8] = {0};
    pid_t pid = 0;
    if (getFront && getPID && getFront(psn) == 0 && getPID(psn, &pid) == 0) return pid;
    return NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier;
}

// Seconds since the last physical keyboard/mouse input. Events posted to a single
// process do not update the HID state, so the engine never trips over its own input.
double ucu_user_idle_seconds(void) {
    return CGEventSourceSecondsSinceLastEventType(kCGEventSourceStateHIDSystemState, kCGAnyInputEventType);
}

// What the user just pressed by which an app comes forward: 1 for a mouse button, or
// Command with Tab; 2 for Return.
int ucu_switch_input(void) {
    const CGEventSourceStateID hid = kCGEventSourceStateHIDSystemState;
    const CGEventType clicks[] = {kCGEventLeftMouseDown, kCGEventRightMouseDown, kCGEventOtherMouseDown};
    int in = 0;
    for (int i = 0; i < 3; i++)
        if (CGEventSourceSecondsSinceLastEventType(hid, clicks[i]) < 0.03) in = 1;
    if ((CGEventSourceFlagsState(hid) & kCGEventFlagMaskCommand) && CGEventSourceKeyState(hid, kVK_Tab)) in = 1;
    if (CGEventSourceKeyState(hid, kVK_Return) || CGEventSourceKeyState(hid, kVK_ANSI_KeypadEnter)) in |= 2;
    return in;
}

static NSURL *ucu_find_app(NSString *target) {
    NSWorkspace *ws = NSWorkspace.sharedWorkspace;
    if ([target hasSuffix:@".app"] && [NSFileManager.defaultManager fileExistsAtPath:target])
        return [NSURL fileURLWithPath:target];
    NSURL *byID = [ws URLForApplicationWithBundleIdentifier:target];
    if (byID) return byID;
    NSString *name = [target hasSuffix:@".app"] ? target : [target stringByAppendingString:@".app"];
    NSArray *dirs = @[@"/Applications", @"/System/Applications", @"/System/Applications/Utilities",
                      @"/Applications/Utilities", [NSHomeDirectory() stringByAppendingPathComponent:@"Applications"]];
    for (NSString *dir in dirs) {
        NSString *p = [dir stringByAppendingPathComponent:name];
        if ([NSFileManager.defaultManager fileExistsAtPath:p]) return [NSURL fileURLWithPath:p];
    }
    return nil;
}

// Chromium and Electron apps carry their engine among the frameworks in their bundle.
static BOOL ucu_bundle_is_chromium(NSURL *bundle) {
    NSString *dir = [bundle.path stringByAppendingPathComponent:@"Contents/Frameworks"];
    for (NSString *name in [NSFileManager.defaultManager contentsOfDirectoryAtPath:dir error:nil]) {
        NSString *lower = name.lowercaseString;
        if ([lower containsString:@"electron"] || [lower containsString:@"chrom"] ||
            [lower containsString:@"edge"] || [lower containsString:@"brave"]) return YES;
    }
    return NO;
}

BOOL ucu_app_is_chromium(int pid) {
    NSURL *bundle = [NSRunningApplication runningApplicationWithProcessIdentifier:pid].bundleURL;
    return bundle && ucu_bundle_is_chromium(bundle);
}

int ucu_chromium(int pid) {
    UCU_POOL;
    return ucu_app_is_chromium(pid);
}

// Whether an installed app (name, bundle id or path) brings itself forward when launched,
// as Chromium and Electron apps do.
int ucu_app_self_activates(const char *target) {
    UCU_POOL;
    NSURL *url = ucu_find_app([NSString stringWithUTF8String:target]);
    return url && ucu_bundle_is_chromium(url);
}

// Launches (or reuses) an app without activating it. Returns its pid, or -1.
int ucu_launch_app(const char *target, char **err) {
    UCU_POOL;
    NSURL *url = ucu_find_app([NSString stringWithUTF8String:target]);
    if (!url) {
        ucu_set_err(err, [NSString stringWithFormat:@"app not found: %s", target]);
        return -1;
    }
    NSWorkspaceOpenConfiguration *cfg = [NSWorkspaceOpenConfiguration configuration];
    cfg.activates = NO;
    cfg.addsToRecentItems = NO;
    __block int pid = -1;
    __block NSString *failure = nil;
    BOOL inTime = ucu_await(15, ^(UCUFinish finish) {
        [NSWorkspace.sharedWorkspace openApplicationAtURL:url configuration:cfg
            completionHandler:^(NSRunningApplication *app, NSError *error) {
                finish(^{
                    if (app) pid = app.processIdentifier;
                    else failure = error.localizedDescription ?: @"launch failed";
                });
            }];
    });
    if (pid < 0) ucu_set_err(err, inTime ? failure : @"launch timed out");
    return pid;
}

// Opens a URL with a given app (bundle id, name or path; empty = the default handler)
// without activating it. Browsers open it in a new tab of their front window. Returns the
// app's pid, or -1.
int ucu_open_url(const char *url, const char *target, char **err) {
    UCU_POOL;
    NSURL *u = [NSURL URLWithString:[NSString stringWithUTF8String:url]];
    if (!u || !u.scheme) { ucu_set_err(err, @"not a valid URL (include the scheme, e.g. https://)"); return -1; }
    NSURL *appURL = nil;
    NSString *t = [NSString stringWithUTF8String:target];
    if (t.length) {
        appURL = ucu_find_app(t);
        if (!appURL) { // a running app by its name, or by its pid when the target is just that number
            int asPid = [t isEqualToString:@(t.intValue).stringValue] ? t.intValue : 0;
            for (NSRunningApplication *a in NSWorkspace.sharedWorkspace.runningApplications)
                if ([a.localizedName caseInsensitiveCompare:t] == NSOrderedSame || (asPid > 0 && a.processIdentifier == asPid)) appURL = a.bundleURL;
        }
        if (!appURL) { ucu_set_err(err, [NSString stringWithFormat:@"app not found: %@", t]); return -1; }
    } else {
        appURL = [NSWorkspace.sharedWorkspace URLForApplicationToOpenURL:u];
        if (!appURL) { ucu_set_err(err, [NSString stringWithFormat:@"no app opens %@ links", u.scheme]); return -1; }
    }
    NSWorkspaceOpenConfiguration *cfg = [NSWorkspaceOpenConfiguration configuration];
    cfg.activates = NO;
    __block NSString *failure = nil;
    __block int pid = -1;
    BOOL inTime = ucu_await(15, ^(UCUFinish finish) {
        [NSWorkspace.sharedWorkspace openURLs:@[u] withApplicationAtURL:appURL configuration:cfg
            completionHandler:^(NSRunningApplication *app, NSError *e) {
                finish(^{ if (app) pid = app.processIdentifier; else failure = e.localizedDescription ?: @"open failed"; });
            }];
    });
    if (pid < 0) { ucu_set_err(err, inTime ? failure : @"open timed out"); return -1; }
    return pid;
}

int ucu_screen_locked(void) {
    UCU_POOL;
    CFDictionaryRef d = CGSessionCopyCurrentDictionary();
    if (!d) return 0;
    NSDictionary *session = CFBridgingRelease(d);
    return [session[@"CGSSessionScreenIsLocked"] boolValue];
}

int ucu_display_asleep(void) { return CGDisplayIsAsleep(CGMainDisplayID()); }

// What a process of this user was started with: argc, argv and the environment, each a C
// string within the returned buffer, which keeps them.
typedef struct { int argc; const char *argv, *env, *end; } UCUProcessArgs;

static NSData *ucu_process_args(pid_t pid, UCUProcessArgs *args) {
    int mib[3] = {CTL_KERN, KERN_PROCARGS2, pid};
    size_t size = 0;
    if (sysctl(mib, 3, NULL, &size, NULL, 0) != 0 || size < sizeof(int)) return nil;
    NSMutableData *buf = [NSMutableData dataWithLength:size];
    if (sysctl(mib, 3, buf.mutableBytes, &size, NULL, 0) != 0) return nil;
    // argc, the executable's path, padding, argv, then the environment.
    const char *p = buf.bytes, *end = p + size;
    args->argc = *(const int *)p;
    p += sizeof(int);
    p += strnlen(p, end - p);
    while (p < end && *p == 0) p++;
    args->argv = p;
    for (int i = 0; i < args->argc && p < end; i++) p += strnlen(p, end - p) + 1;
    while (p < end && *p == 0) p++; // a program that set its title (pi) leaves blanks here
    args->env = p;
    args->end = end;
    return buf;
}

// argv[1] of a process: the script an interpreter (node, python) runs. A program that sets
// its own title (process.title in pi) blanks the rest and leaves its name in argv[0].
static NSString *ucu_script_of(pid_t pid) {
    UCUProcessArgs args;
    NS_VALID_UNTIL_END_OF_SCOPE NSData *buf = ucu_process_args(pid, &args);
    if (!buf) return nil;
    const char *p = args.argv;
    NSString *first = nil;
    for (int i = 0; i < args.argc && p < args.end; i++) {
        if (i == 0) first = [NSString stringWithUTF8String:p];
        if (i == 1 && *p) return [[NSString stringWithUTF8String:p] lastPathComponent];
        p += strnlen(p, args.end - p) + 1;
    }
    return first.lastPathComponent;
}

// The program a command-line call comes from: the first ancestor of pid that is not a
// shell, named by its script when it is an interpreter ("pi" rather than "node").
char *ucu_client_name(int pid) {
    UCU_POOL;
    NSSet *shells = [NSSet setWithArray:@[@"sh", @"bash", @"zsh", @"fish", @"dash", @"env", @"login", @"sudo", @"timeout", @"gtimeout"]];
    NSSet *interpreters = [NSSet setWithArray:@[@"node", @"python", @"bun", @"deno", @"ruby", @"perl"]];
    for (int depth = 0; pid > 1 && depth < 8; depth++) {
        struct proc_bsdinfo info;
        if (proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, sizeof(info)) != sizeof(info)) break;
        NSString *name = [NSString stringWithUTF8String:info.pbi_name[0] ? info.pbi_name : info.pbi_comm];
        if (![shells containsObject:name]) {
            if ([interpreters containsObject:name] || [name hasPrefix:@"python3"]) {
                NSString *script = ucu_script_of(pid);
                if (script.length) name = [script stringByDeletingPathExtension];
            }
            return ucu_cstr(name);
        }
        pid = (int)info.pbi_ppid;
    }
    return NULL;
}

// The environment of a process of this user.
static NSDictionary *ucu_env_of(pid_t pid) {
    UCUProcessArgs args;
    NS_VALID_UNTIL_END_OF_SCOPE NSData *buf = ucu_process_args(pid, &args);
    if (!buf) return @{};
    NSMutableDictionary *env = [NSMutableDictionary dictionary];
    for (const char *p = args.env; p < args.end && *p; p += strnlen(p, args.end - p) + 1) {
        NSString *line = [NSString stringWithUTF8String:p]; // nil for a line that is not UTF-8
        NSRange eq = line ? [line rangeOfString:@"="] : NSMakeRange(NSNotFound, 0);
        if (eq.location != NSNotFound) env[[line substringToIndex:eq.location]] = [line substringFromIndex:eq.location + 1];
    }
    return env;
}

// pid and its ancestors with their paths and environments, as JSON.
char *ucu_process_chain(int pid) {
    UCU_POOL;
    NSMutableArray *chain = [NSMutableArray array];
    for (int depth = 0; pid > 1 && depth < 12; depth++) {
        struct proc_bsdinfo info;
        if (proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, sizeof(info)) != sizeof(info)) break;
        char path[PROC_PIDPATHINFO_MAXSIZE] = {0};
        proc_pidpath(pid, path, sizeof(path));
        [chain addObject:@{@"pid": @(pid), @"path": @(path), @"env": ucu_env_of(pid)}];
        pid = (int)info.pbi_ppid;
    }
    return ucu_json(chain);
}

// Installed app facts for a name, bundle id or path: {bundle_id, name, path}, or NULL.
char *ucu_app_info(const char *target) {
    UCU_POOL;
    NSURL *url = ucu_find_app([NSString stringWithUTF8String:target]);
    if (!url) return NULL;
    NSBundle *b = [NSBundle bundleWithURL:url];
    return ucu_json(@{@"bundle_id": b.bundleIdentifier ?: @"", @"path": url.path ?: @"",
                      @"name": [NSFileManager.defaultManager displayNameAtPath:url.path].stringByDeletingPathExtension ?: @""});
}

// The names an app's bundle has for it, in every language: WeChat.app is also "微信".
char *ucu_app_names(const char *path) {
    UCU_POOL;
    NSBundle *b = [NSBundle bundleWithPath:@(path)];
    NSMutableSet *names = [NSMutableSet set];
    void (^add)(id) = ^(id info) {
        if (![info isKindOfClass:NSDictionary.class]) return;
        for (NSString *key in @[@"CFBundleName", @"CFBundleDisplayName"])
            if ([info[key] isKindOfClass:NSString.class]) [names addObject:info[key]];
    };
    add(b.infoDictionary);
    NSURL *table = [b URLForResource:@"InfoPlist" withExtension:@"loctable"];
    if (table)
        for (id strings in [NSDictionary dictionaryWithContentsOfURL:table error:nil].allValues) add(strings);
    for (NSString *language in b.localizations) {
        NSURL *strings = [b URLForResource:@"InfoPlist" withExtension:@"strings" subdirectory:nil localization:language];
        if (strings) add([NSDictionary dictionaryWithContentsOfURL:strings error:nil]);
    }
    return ucu_json(names.allObjects);
}

// The app that opens a URL by default, as ucu_app_info.
char *ucu_url_handler(const char *url) {
    UCU_POOL;
    NSURL *u = [NSURL URLWithString:[NSString stringWithUTF8String:url]];
    NSURL *app = u ? [NSWorkspace.sharedWorkspace URLForApplicationToOpenURL:u] : nil;
    return app ? ucu_app_info(app.path.UTF8String) : NULL;
}

// Starts an app bundle as a new instance with arguments and environment, in the
// background. LaunchServices makes it its own responsible process for privacy grants.
int ucu_launch_with(const char *path, const char *args_json, const char *env_json, char **err) {
    UCU_POOL;
    NSURL *url = [NSURL fileURLWithPath:[NSString stringWithUTF8String:path]];
    NSArray *args = ucu_json_parse(args_json);
    NSDictionary *env = ucu_json_parse(env_json);
    NSWorkspaceOpenConfiguration *cfg = [NSWorkspaceOpenConfiguration configuration];
    cfg.activates = NO;
    cfg.addsToRecentItems = NO;
    cfg.createsNewApplicationInstance = YES;
    cfg.arguments = [args isKindOfClass:NSArray.class] ? args : @[];
    if ([env isKindOfClass:NSDictionary.class] && env.count) cfg.environment = env;
    __block NSString *failure = nil;
    BOOL inTime = ucu_await(15, ^(UCUFinish finish) {
        [NSWorkspace.sharedWorkspace openApplicationAtURL:url configuration:cfg
            completionHandler:^(NSRunningApplication *app, NSError *e) {
                finish(^{ if (!app) failure = e.localizedDescription ?: @"launch failed"; });
            }];
    });
    if (!inTime) failure = @"launch timed out";
    if (failure) { ucu_set_err(err, failure); return 0; }
    return 1;
}
