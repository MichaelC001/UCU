// Helpers shared by the Objective-C files.
#ifndef UCU_UTIL_H
#define UCU_UTIL_H

#import <AppKit/AppKit.h>
#import <ImageIO/ImageIO.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#include <stdlib.h>
#include <string.h>
#include <math.h>

// The Go threads that call into this layer run no event loop, so nothing would ever drain
// what the frameworks autorelease on them. UCU_POOL, first in an entry point, gives the
// rest of its scope a pool of its own. What goes back to Go must not live in it: strings
// and buffers are malloc'd copies (ucu_cstr, ucu_json), never a [string UTF8String].
void *objc_autoreleasePoolPush(void);
void objc_autoreleasePoolPop(void *pool);
static inline void ucu_pool_pop(void **pool) { objc_autoreleasePoolPop(*pool); }
#define UCU_POOL __attribute__((cleanup(ucu_pool_pop), unused)) void *ucu_pool_ = objc_autoreleasePoolPush()

static inline char *ucu_cstr(NSString *s) {
    const char *u = s ? s.UTF8String : "";
    return strdup(u ? u : "");
}

// A copy JSON can hold: numbers it cannot (NaN, infinity, as some apps report for a frame
// or a value) made 0, keys made strings, and values of other types (a date, a URL) null.
static inline id ucu_json_clean(id obj) {
    if ([obj isKindOfClass:NSNumber.class]) return isfinite([obj doubleValue]) ? obj : @0;
    if ([obj isKindOfClass:NSString.class]) return obj;
    if ([obj isKindOfClass:NSArray.class]) {
        NSMutableArray *out = [NSMutableArray arrayWithCapacity:[obj count]];
        for (id v in obj) [out addObject:ucu_json_clean(v)];
        return out;
    }
    if ([obj isKindOfClass:NSDictionary.class]) {
        NSMutableDictionary *out = [NSMutableDictionary dictionaryWithCapacity:[obj count]];
        for (id k in obj) out[[k isKindOfClass:NSString.class] ? k : [k description]] = ucu_json_clean(obj[k]);
        return out;
    }
    return NSNull.null;
}

static inline char *ucu_json(id obj) {
    if (!obj) return strdup("null");
    NSData *d = nil;
    NSError *err = nil;
    @try {
        d = [NSJSONSerialization dataWithJSONObject:obj options:0 error:&err];
    } @catch (NSException *e) { // one odd value must not end the daemon
        err = nil;
        @try { d = [NSJSONSerialization dataWithJSONObject:ucu_json_clean(obj) options:0 error:&err]; }
        @catch (NSException *again) {
            NSLog(@"ucu_json: encoding %@ failed after clean: %@ (%@)", [obj class], again.name, again.reason);
            return NULL;
        }
    }
    if (!d) {
        NSLog(@"ucu_json: encoding %@ returned nil: %@", [obj class], err);
        return NULL;
    }
    char *out = (char *)malloc(d.length + 1);
    memcpy(out, d.bytes, d.length);
    out[d.length] = 0;
    return out;
}

// A JSON value Go passed as a C string, or nil when it is not JSON.
static inline id ucu_json_parse(const char *json) {
    if (!json) return nil;
    NSData *d = [NSData dataWithBytesNoCopy:(void *)json length:strlen(json) freeWhenDone:NO];
    return [NSJSONSerialization JSONObjectWithData:d options:0 error:nil];
}

static inline void ucu_set_err(char **err, NSString *msg) {
    if (err) *err = ucu_cstr(msg);
}

// An image as a PNG malloc'd for Go, with its length; NULL with *err set when it cannot be
// encoded.
static inline unsigned char *ucu_png_bytes(CGImageRef image, int *out_len, char **err) {
    NSMutableData *png = [NSMutableData data];
    CGImageDestinationRef dest = image ? CGImageDestinationCreateWithData(
        (__bridge CFMutableDataRef)png, (__bridge CFStringRef)UTTypePNG.identifier, 1, NULL) : NULL;
    BOOL ok = NO;
    if (dest) {
        CGImageDestinationAddImage(dest, image, NULL);
        ok = CGImageDestinationFinalize(dest);
        CFRelease(dest);
    }
    unsigned char *buf = ok ? (unsigned char *)malloc(png.length) : NULL;
    if (!buf) { ucu_set_err(err, @"PNG encoding failed"); return NULL; }
    memcpy(buf, png.bytes, png.length);
    *out_len = (int)png.length;
    return buf;
}

// An image as a JPEG malloc'd for Go, with quality in (0, 1] and its length; NULL with
// *err set when encoding fails.
static inline unsigned char *ucu_jpeg_bytes(CGImageRef image, double quality, int *out_len, char **err) {
    if (quality <= 0.0 || quality > 1.0) quality = 0.85;
    NSMutableData *jpg = [NSMutableData data];
    CGImageDestinationRef dest = image ? CGImageDestinationCreateWithData(
        (__bridge CFMutableDataRef)jpg, (__bridge CFStringRef)UTTypeJPEG.identifier, 1, NULL) : NULL;
    BOOL ok = NO;
    if (dest) {
        NSDictionary *props = @{(__bridge NSString *)kCGImageDestinationLossyCompressionQuality: @(quality)};
        CGImageDestinationAddImage(dest, image, (__bridge CFDictionaryRef)props);
        ok = CGImageDestinationFinalize(dest);
        CFRelease(dest);
    }
    unsigned char *buf = ok ? (unsigned char *)malloc(jpg.length) : NULL;
    if (!buf) { ucu_set_err(err, @"JPEG encoding failed"); return NULL; }
    memcpy(buf, jpg.bytes, jpg.length);
    *out_len = (int)jpg.length;
    return buf;
}

// A PNG from Go decoded, +1 retained, or NULL. The image reads from png's bytes, so it must
// not outlive the call that was given them.
static inline CGImageRef ucu_png_image(const unsigned char *png, int len) {
    NSData *data = [NSData dataWithBytesNoCopy:(void *)png length:(NSUInteger)len freeWhenDone:NO];
    CGImageSourceRef src = CGImageSourceCreateWithData((__bridge CFDataRef)data, NULL);
    CGImageRef image = src ? CGImageSourceCreateImageAtIndex(src, 0, NULL) : NULL;
    if (src) CFRelease(src);
    return image;
}

// Waits up to `seconds` for an asynchronous call that `start` makes. Its completion handler
// hands its results over by passing finish a block that stores them. Once the wait has
// given up that block is not run: a late handler keeps nothing (an image it is given is
// never retained) and writes nothing the waiting thread reads. Returns whether the results
// came in time.
typedef void (^UCUFinish)(void (^store)(void));
static inline BOOL ucu_await(double seconds, void (^start)(UCUFinish finish)) {
    dispatch_semaphore_t done = dispatch_semaphore_create(0);
    NSObject *lock = [NSObject new];
    __block BOOL over = NO, stored = NO;
    start(^(void (^store)(void)) {
        @synchronized(lock) {
            if (over) return;
            store();
            stored = YES;
        }
        dispatch_semaphore_signal(done);
    });
    dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, (int64_t)(seconds * NSEC_PER_SEC)));
    @synchronized(lock) {
        over = YES;
        return stored;
    }
}

// Runs a block on the main thread and waits. Text Input Source (TIS) calls trap when made
// from other threads; the daemon's main thread is always running the AppKit loop.
static inline void ucu_main_sync(void (^block)(void)) {
    if (NSThread.isMainThread) block();
    else dispatch_sync(dispatch_get_main_queue(), block);
}

// A scroll of dx, dy pixels goes out as wheel events of at most 160 pixels each; the
// remainder of the division rides on the last one.
static inline int ucu_scroll_steps(int dx, int dy) { return MAX(1, (MAX(abs(dx), abs(dy)) + 159) / 160); }
static inline int ucu_scroll_part(int d, int steps, int i) { return d / steps + (i == steps - 1 ? d % steps : 0); }

// The tag events ucu posts to the HID system in foreground mode carry (in their source user
// data, "UCUF"), so its own key monitors skip them.
static const int64_t kUCUForegroundEventTag = 0x55435546;

// Height of the primary display, used to flip between AppKit and Quartz coordinates.
static inline double ucu_primary_height(void) {
    NSArray *screens = NSScreen.screens;
    return screens.count ? ((NSScreen *)screens[0]).frame.size.height : 0;
}


int ucu_candidates_near(CGRect caret); // keymap.m
NSDictionary *ucu_window_info(uint32_t wid); // app.m
#endif
