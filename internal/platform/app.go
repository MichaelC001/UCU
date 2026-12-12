package platform

/*
#include "bridge.h"
*/
import "C"

import "encoding/json"

// App is a running regular application.
type App struct {
	PID      int    `json:"pid"`
	Name     string `json:"name"`
	BundleID string `json:"bundle_id"`
	Path     string `json:"path"`
	Active   bool   `json:"active"`
	Hidden   bool   `json:"hidden"`
}

// Window is a WindowServer window in global Quartz points.
type Window struct {
	ID       uint32  `json:"id"`
	Title    string  `json:"title"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	W        float64 `json:"w"`
	H        float64 `json:"h"`
	Onscreen bool    `json:"onscreen"`
	Alpha    float64 `json:"alpha"`
	Order    int     `json:"order"` // front-to-back position among all windows
}

// Screen is a display frame in global Quartz points.
type Screen struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Scale float64 `json:"scale"`
}

// InitApp prepares NSApplication; call on the main thread before RunApp.
func InitApp() { C.ucu_app_init() }

// RunApp runs the AppKit main loop on the calling (main) thread until StopApp.
func RunApp() { C.ucu_app_run() }

// StopApp ends the main loop.
func StopApp() { C.ucu_app_stop() }

// AccessibilityTrusted reports the Accessibility grant, optionally showing the system prompt.
func AccessibilityTrusted(prompt bool) bool { return C.ucu_ax_trusted(cbool(prompt)) != 0 }

// ScreenRecordingGranted reports the Screen Recording grant, optionally requesting it.
func ScreenRecordingGranted(request bool) bool { return C.ucu_screen_access(cbool(request)) != 0 }

func cbool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

// Apps lists running regular applications.
func Apps() ([]App, error) {
	var out []App
	err := decode(C.ucu_apps_json(), &out)
	return out, err
}

// AppByPID is the running app with this pid, asked for directly: Apps may not list one
// launched a moment ago yet.
func AppByPID(pid int) (App, bool) {
	res := C.ucu_app_json(C.int(pid))
	if res == nil {
		return App{}, false
	}
	var a App
	return a, decode(res, &a) == nil
}

// Windows lists the normal windows and modal panels of pid, front to back.
func Windows(pid int) ([]Window, error) {
	var out []Window
	err := decode(C.ucu_windows_json(C.int(pid)), &out)
	return out, err
}

// OpenWindows lists the windows every app has open, by pid: on any desktop, minimized or
// hidden with their app too, but none an app keeps unshown, which Windows also lists.
func OpenWindows() (map[int][]Window, error) {
	var all []struct {
		Window
		PID int `json:"pid"`
	}
	if err := decode(C.ucu_open_windows_json(), &all); err != nil {
		return nil, err
	}
	out := map[int][]Window{}
	for _, w := range all {
		out[w.PID] = append(out[w.PID], w.Window)
	}
	return out, nil
}

// Screens lists the displays.
func Screens() ([]Screen, error) {
	var out []Screen
	err := decode(C.ucu_screens_json(), &out)
	return out, err
}

// FrontmostPID returns the pid of the app receiving the user's keyboard input.
func FrontmostPID() int { return int(C.ucu_frontmost_pid()) }

func init() { C.ucu_ax_set_timeout() }

// UserIdleSeconds is the time since the last physical keyboard or mouse input.
func UserIdleSeconds() float64 { return float64(C.ucu_user_idle_seconds()) }

// Chromium reports whether a running app is built on Chromium or Electron.
func Chromium(pid int) bool { return C.ucu_chromium(C.int(pid)) != 0 }

// SelfActivates reports whether an installed app (name, bundle id or path) brings itself
// forward when launched: Chromium and Electron apps do.
func SelfActivates(target string) bool {
	c, free := cstr(target)
	defer free()
	return C.ucu_app_self_activates(c) != 0
}

// SecondsSinceClick is the time since the user last pressed a mouse button.
func SecondsSinceClick() float64 { return float64(C.ucu_seconds_since_click()) }

// LaunchApp starts an app by name, bundle id or path without activating it.
func LaunchApp(target string) (int, error) {
	c, free := cstr(target)
	defer free()
	var cerr *C.char
	pid := int(C.ucu_launch_app(c, &cerr))
	if pid < 0 {
		return 0, takeError(cerr, "launch failed")
	}
	return pid, nil
}

// OpenURL opens a URL with an app (empty = default handler) without activating it and
// returns the app's pid.
func OpenURL(url, app string) (int, error) {
	u, fu := cstr(url)
	defer fu()
	a, fa := cstr(app)
	defer fa()
	var cerr *C.char
	pid := int(C.ucu_open_url(u, a, &cerr))
	if pid < 0 {
		return 0, takeError(cerr, "open failed")
	}
	return pid, nil
}

// AppInfo describes an installed app.
type AppInfo struct {
	BundleID string `json:"bundle_id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
}

// FindApp looks up an installed app by name, bundle id or path.
func FindApp(target string) (AppInfo, bool) {
	c, free := cstr(target)
	defer free()
	var info AppInfo
	return info, decode(C.ucu_app_info(c), &info) == nil && info.Path != ""
}

// URLHandler returns the app that opens url by default.
func URLHandler(url string) (AppInfo, bool) {
	c, free := cstr(url)
	defer free()
	var info AppInfo
	return info, decode(C.ucu_url_handler(c), &info) == nil && info.Path != ""
}

// AppNameForBundle returns an installed app's name, or the id when it is not found.
func AppNameForBundle(id string) string {
	if info, ok := FindApp(id); ok && info.Name != "" {
		return info.Name
	}
	return id
}

// LaunchAppWith starts a new instance of an app bundle in the background with arguments
// and environment variables.
func LaunchAppWith(bundle string, args []string, env map[string]string) error {
	a, _ := json.Marshal(args)
	e, _ := json.Marshal(env)
	cp, fp := cstr(bundle)
	defer fp()
	ca, fa := cstr(string(a))
	defer fa()
	ce, fe := cstr(string(e))
	defer fe()
	var cerr *C.char
	if C.ucu_launch_with(cp, ca, ce, &cerr) == 0 {
		return takeError(cerr, "launch failed")
	}
	return nil
}
