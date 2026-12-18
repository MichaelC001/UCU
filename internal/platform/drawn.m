// A browser window that stays behind the user's yet keeps drawing its page.
#import <Foundation/Foundation.h>
#import "bridge.h"
#import "skylight.h"

typedef int32_t (*UCUConnectionFn)(void);
typedef int32_t (*UCUOcclusionFn)(int32_t cid, uint32_t wid, bool enable, uint8_t *previous);

// SLSPackagesEnableWindowOcclusionNotifications stops the window server from telling an app
// that one of its windows is covered. Chrome stops drawing the page of a covered window: its
// screenshot then stays as it was. Told nothing, it draws on. It must be said while the app
// still takes the window for visible: said later, the app waits for the window to show again.
// Signature from open-codex-computer-use's research (MIT); measured with Chrome for Testing 154
// on macOS 27.2, 2026-12-18. Returns 0 when the call is missing or failed.
int ucu_window_told_covered(uint32_t wid, int tell) {
    static UCUConnectionFn connection;
    static UCUOcclusionFn occlusion;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        connection = (UCUConnectionFn)ucu_resolve(kUCUSkyLight, "SLSMainConnectionID");
        occlusion = (UCUOcclusionFn)ucu_resolve(kUCUSkyLight, "SLSPackagesEnableWindowOcclusionNotifications");
    });
    if (!connection || !occlusion) return 0;
    uint8_t previous = 0;
    return occlusion(connection(), wid, tell != 0, &previous) == 0;
}
