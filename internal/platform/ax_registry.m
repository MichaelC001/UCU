// What the accessibility files share across calls, each under its lock: the element
// registries that give elements their ids, the per-app lock, and what is known of each
// process's web accessibility.
#import <libproc.h>
#import "ax_internal.h"
#import "util.h"

static NSMutableDictionary<NSString *, UCURegistry *> *ucu_registries(void) {
    static NSMutableDictionary *all;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ all = [NSMutableDictionary dictionary]; });
    return all;
}

// One lock per app: walks of different apps run in parallel, while ids within an app stay
// consistent. pid 0 is the desktop registry (menu bar and Dock items of many apps).
id ucu_ax_lock(int pid) {
    static NSMutableDictionary<NSNumber *, NSObject *> *locks;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ locks = [NSMutableDictionary dictionary]; });
    @synchronized(locks) {
        NSObject *l = locks[@(pid)];
        if (!l) { l = [NSObject new]; locks[@(pid)] = l; }
        return l;
    }
}

@implementation UCUIdCounter
@end

@implementation UCURegistry {
    CFMutableDictionaryRef _byElement;  // element -> NSNumber id, current set
    CFMutableDictionaryRef _previous;   // during a snapshot: the set being replaced
}

static CFMutableDictionaryRef ucu_element_map(void) {
    return CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
}

// Ids end in a digit that changes with every daemon run (kept in the user defaults), so an
// id from one of the nine runs before never resolves to a different element after a
// restart: it fails as unknown instead.
static int ucu_id_generation(void) {
    static int gen;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        NSUserDefaults *d = NSUserDefaults.standardUserDefaults;
        gen = (int)(([d integerForKey:@"ElementIdGeneration"] + 1) % 10);
        [d setInteger:gen forKey:@"ElementIdGeneration"];
    });
    return gen;
}

- (instancetype)init {
    if ((self = [super init])) {
        _elements = [NSMutableDictionary dictionary];
        _web = [NSMutableDictionary dictionary];
        _byElement = ucu_element_map();
    }
    return self;
}

- (void)dealloc {
    CFRelease(_byElement);
    if (_previous) CFRelease(_previous);
}

- (int)idForElement:(AXUIElementRef)el web:(BOOL)web {
    NSNumber *n = (__bridge NSNumber *)CFDictionaryGetValue(_byElement, el);
    if (!n && _previous) n = (__bridge NSNumber *)CFDictionaryGetValue(_previous, el);
    if (!n) n = @(10 * ++_counter.last + ucu_id_generation());
    CFDictionarySetValue(_byElement, el, (__bridge const void *)n);
    _elements[n] = (__bridge id)el;
    _web[n] = @(web);
    return n.intValue;
}

- (AXUIElementRef)elementForId:(int)ident {
    return (__bridge AXUIElementRef)_elements[@(ident)];
}

- (void)beginSnapshot {
    if (_previous) CFRelease(_previous);
    _previous = _byElement;
    _byElement = ucu_element_map();
    _elements = [NSMutableDictionary dictionary];
    _web = [NSMutableDictionary dictionary];
}

- (void)endSnapshot {
    if (_previous) CFRelease(_previous);
    _previous = NULL;
}
@end

// A window seen for the first time: the registries of apps that have quit since go.
UCURegistry *ucu_registry(int pid, uint32_t wid) {
    NSString *key = [NSString stringWithFormat:@"%d:%u", pid, wid];
    NSMutableDictionary *all = ucu_registries();
    @synchronized(all) {
        UCURegistry *r = all[key];
        if (r) return r;
        NSMutableArray *gone = [NSMutableArray array];
        for (NSString *k in all)
            if (k.intValue > 0 && kill(k.intValue, 0) != 0 && errno == ESRCH) [gone addObject:k];
        [all removeObjectsForKeys:gone];
        UCURegistry *fresh = [UCURegistry new];
        NSString *app = [NSString stringWithFormat:@"%d:", pid];
        for (NSString *k in all)
            if ([k hasPrefix:app]) fresh.counter = ((UCURegistry *)all[k]).counter;
        if (!fresh.counter) fresh.counter = [UCUIdCounter new];
        return all[key] = fresh;
    }
}

UCURegistry *ucu_registry_existing(int pid, uint32_t wid) {
    NSString *key = [NSString stringWithFormat:@"%d:%u", pid, wid];
    NSMutableDictionary *all = ucu_registries();
    @synchronized(all) { return all[key]; }
}

uint32_t ucu_registry_window(int pid, int ident) {
    NSString *app = [NSString stringWithFormat:@"%d:", pid];
    NSMutableDictionary *all = ucu_registries();
    @synchronized(all) {
        for (NSString *k in all)
            if ([k hasPrefix:app] && [all[k] elementForId:ident]) return (uint32_t)[k substringFromIndex:app.length].longLongValue;
        return 0;
    }
}

void ucu_registry_drop(int pid, uint32_t wid) {
    NSString *key = [NSString stringWithFormat:@"%d:%u", pid, wid];
    NSMutableDictionary *all = ucu_registries();
    id prev = nil;
    @synchronized(all) {
        UCURegistry *r = all[key];
        prev = r.hoveredElement;
        r.hoveredElement = nil;
        [all removeObjectForKey:key];
    }
    if (prev) {
        AXUIElementPerformAction((__bridge AXUIElementRef)prev, CFSTR("AXShowDefaultUI"));
    }
}

// Chromium and Electron only build their web accessibility tree once asked to.
// AXManualAccessibility has no side effects; AXEnhancedUserInterface is the
// fallback for Chromium builds that ignore it.
// Processes already looked at, by pid and start time (a later process may get the same
// pid): when web accessibility was switched on, or NSNull for one that is not Chromium.
// Snapshots of different apps run in parallel, so it is read and written under its lock.
static NSMutableDictionary<NSString *, id> *ucu_web_state(void) {
    static NSMutableDictionary *state;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ state = [NSMutableDictionary dictionary]; });
    return state;
}

static NSString *ucu_process_key(int pid) {
    struct proc_bsdinfo info = {0};
    proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, sizeof(info));
    return [NSString stringWithFormat:@"%d:%llu.%llu", pid, info.pbi_start_tvsec, info.pbi_start_tvusec];
}

// Whether a process's empty groups were waited for once already (they are not web views
// waking up); settle records that they were.
BOOL ucu_web_settled(int pid, BOOL settle) {
    static NSMutableSet *settled;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ settled = [NSMutableSet set]; });
    NSString *key = ucu_process_key(pid);
    @synchronized(settled) {
        if (settle) [settled addObject:key];
        return [settled containsObject:key];
    }
}

// Track each Chromium/Electron process's web accessibility enablement so snapshots wait
// for its asynchronous web tree even when macOS returns a non-zero AXError (Chrome 154 on
// macOS 27 returns -25205 for AXManualAccessibility and -25208 for AXEnhancedUserInterface
// while still enabling its web tree asynchronously, 2026-12-18). Retries stay bounded so
// an app that genuinely cannot enable web accessibility never loops forever or keeps
// extending the 4-second warmup window in ax_tree.m.
static const int ucu_web_max_attempts = 3;
static const double ucu_web_retry_gap = 2.0;

@interface UCUWebAXState : NSObject
@property(nonatomic) double firstAt;   // initial enable attempt, or first confirmed success
@property(nonatomic) double lastTry;   // most recent AX attribute set attempt
@property(nonatomic) int attempts;     // total AX attribute set attempts made
@property(nonatomic) BOOL confirmed;   // YES once an attempt returned kAXErrorSuccess
@property(nonatomic) BOOL inFlight;    // YES while an AX attribute set call is running
@end
@implementation UCUWebAXState
@end

// Testable core for web accessibility enablement & warmup age (used directly by
// ucu_enable_web_accessibility and ucu_web_warmup_age, and exercised by darwin unit tests).
double ucu_web_warmup_age_key(const char *ckey, double now) {
    NSString *key = [NSString stringWithUTF8String:ckey];
    NSMutableDictionary *state = ucu_web_state();
    @synchronized(state) {
        id cur = state[key];
        if (![cur isKindOfClass:UCUWebAXState.class]) return -1;
        return now - ((UCUWebAXState *)cur).firstAt;
    }
}

int ucu_web_enable_key(const char *ckey, int is_chromium, int (^enable_fn)(void), double now) {
    NSString *key = [NSString stringWithUTF8String:ckey];
    NSMutableDictionary *state = ucu_web_state();
    BOOL first = NO;
    @synchronized(state) {
        id cur = state[key];
        if (cur == NSNull.null) return 0;
        if ([cur isKindOfClass:UCUWebAXState.class]) {
            UCUWebAXState *s = (UCUWebAXState *)cur;
            if (s.confirmed || s.inFlight || s.attempts >= ucu_web_max_attempts ||
                now - s.lastTry < ucu_web_retry_gap) {
                return 0;
            }
            // Reserve the retry slot under the lock before releasing it for AX IPC so
            // concurrent snapshots of the same browser cannot breach the gap or cap.
            s.lastTry = now;
            s.attempts++;
            s.inFlight = YES;
        } else {
            if (!is_chromium) {
                state[key] = NSNull.null;
                return 0;
            }
            UCUWebAXState *s = [UCUWebAXState new];
            s.firstAt = now;
            s.lastTry = now;
            s.attempts = 1;
            s.inFlight = YES;
            state[key] = s;
            first = YES;
        }
    }
    AXError e = (AXError)enable_fn();
    @synchronized(state) {
        id cur = state[key];
        if ([cur isKindOfClass:UCUWebAXState.class]) {
            UCUWebAXState *s = (UCUWebAXState *)cur;
            s.inFlight = NO;
            if (e == kAXErrorSuccess && !s.confirmed) {
                s.confirmed = YES;
                if (!first) {
                    s.firstAt = now;
                    return 1;
                }
            }
        }
    }
    return first ? 1 : 0;
}

int ucu_web_enable_test_probe(const char *ckey, int is_chromium, int err_code, double now, int *calls) {
    return ucu_web_enable_key(ckey, is_chromium, ^int{
        if (calls) (*calls)++;
        return err_code;
    }, now);
}

int ucu_web_enable_test_probe_delay(const char *ckey, int is_chromium, int err_code, double now, int delay_ms, int *calls) {
    return ucu_web_enable_key(ckey, is_chromium, ^int{
        if (delay_ms > 0) usleep((useconds_t)delay_ms * 1000);
        if (calls) (*calls)++;
        return err_code;
    }, now);
}

void ucu_web_state_reset_key(const char *ckey) {
    NSString *key = [NSString stringWithUTF8String:ckey];
    NSMutableDictionary *state = ucu_web_state();
    @synchronized(state) { [state removeObjectForKey:key]; }
}

double ucu_web_warmup_age(int pid) {
    NSString *key = ucu_process_key(pid);
    return ucu_web_warmup_age_key(key.UTF8String, CFAbsoluteTimeGetCurrent());
}

BOOL ucu_enable_web_accessibility(int pid, AXUIElementRef app) {
    NSString *key = ucu_process_key(pid);
    return ucu_web_enable_key(key.UTF8String, ucu_app_is_chromium(pid) ? 1 : 0, ^int{
        AXError e = AXUIElementSetAttributeValue(app, CFSTR("AXManualAccessibility"), kCFBooleanTrue);
        if (e != kAXErrorSuccess)
            e = AXUIElementSetAttributeValue(app, CFSTR("AXEnhancedUserInterface"), kCFBooleanTrue);
        return (int)e;
    }, CFAbsoluteTimeGetCurrent()) != 0;
}
