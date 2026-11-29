// Calls the SDK leaves out, resolved at run time: SkyLight's (the window server's private
// framework), and the Process Manager's in ApplicationServices, which its headers no longer
// declare. A call this macOS lacks resolves to NULL.
#ifndef UCU_SKYLIGHT_H
#define UCU_SKYLIGHT_H

#include <dlfcn.h>
#include <stdint.h>
#include <unistd.h>

static const char *const kUCUSkyLight = "/System/Library/PrivateFrameworks/SkyLight.framework/SkyLight";
static const char *const kUCUAppServices = "/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices";

static inline void *ucu_resolve(const char *framework, const char *name) {
    void *lib = dlopen(framework, RTLD_LAZY);
    return lib ? dlsym(lib, name) : NULL;
}

// GetProcessForPID: a process's serial number (8 bytes), which the SLPS calls take.
typedef int32_t (*UCUPSNForPIDFn)(pid_t pid, void *psn);

// SLPSPostEventRecordTo: an event record posted to one process by its serial number. What is
// known of the record's layout comes from yabai (MIT) and Cua Driver (MIT).
typedef int32_t (*UCUPostRecordFn)(const void *psn, const uint8_t *record);
enum {
    kUCURecordSize = 0xF8,
    kUCURecordSizeAt = 0x04,   // the byte holding the record's size
    kUCURecordKindAt = 0x08,   // the byte saying what the record tells
    kUCURecordWindowAt = 0x3C, // the window it is about, a 4-byte window id
};

// The two records yabai sends to make a window key in its app, as a press and a release on
// it. Alone they do nothing to an app that is not active, even in its own eyes.
static inline void ucu_post_make_key(UCUPostRecordFn post, const void *psn, uint32_t wid) {
    for (uint8_t kind = 1; kind <= 2; kind++) {
        uint8_t r[kUCURecordSize] = {0};
        r[kUCURecordSizeAt] = kUCURecordSize;
        r[kUCURecordKindAt] = kind;
        r[0x3A] = 0x10;
        for (int i = 0; i < 4; i++) r[kUCURecordWindowAt + i] = (uint8_t)(wid >> (8 * i));
        for (int i = 0; i < 0x10; i++) r[0x20 + i] = 0xFF;
        post(psn, r);
    }
}

#endif
