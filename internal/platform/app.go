//go:build darwin

package platform

/*
#include "bridge.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// DialogsInside is whether browsers show dialogs of pages inside their own window.
const DialogsInside = false

// DialogWindows are the windows of a browser in which it may show a page's dialog: all it has.
func DialogWindows(pid int) ([]Window, error) { return Windows(pid) }

// BrowserScale is how many screen units one unit of a browser's window coordinates
// (chrome.windows) is: both count points on macOS.
func BrowserScale(wid uint32) float64 { return 1 }

// InitApp prepares NSApplication; call on the main thread before RunApp. The folder is
// for Windows.
func InitApp(string) { C.ucu_app_init() }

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
	if err := decode(C.ucu_windows_json(C.int(pid)), &out); err != nil || Quiet(pid) {
		return out, err
	}
	front, titled := -1, false
	for i, w := range out {
		if w.Onscreen && w.Alpha > 0 && w.W >= 40 && w.H >= 40 {
			titled = titled || w.Title != ""
			if front < 0 || w.Order < out[front].Order {
				front = i
			}
		}
	}
	if front < 0 {
		return out, nil
	}
	if titled && out[front].Title == "" {
		out[front].Popup = C.ucu_ax_is_list(C.int(pid), C.uint32_t(out[front].ID)) != 0
	}
	// The sheet of a window behind the user's is listed behind it, and holds it all the same.
	if sheet := uint32(C.ucu_ax_sheet(C.int(pid), C.uint32_t(out[front].ID))); sheet != 0 {
		for i, w := range out {
			if w.ID == sheet && w.Onscreen {
				out[i].Order = out[front].Order - 1
			}
		}
	}
	return out, nil
}

// Launched is whether an app is through with starting.
func Launched(pid int) bool { return C.ucu_launched(C.int(pid)) != 0 }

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
	c, free := cstr(located(target))
	defer free()
	return C.ucu_app_self_activates(c) != 0
}

// switchInput reports whether the user just pressed what switches apps (a mouse button,
// Command with Tab) or Return.
func switchInput() (switches, returns bool) {
	in := C.ucu_switch_input()
	return in&1 != 0, in&2 != 0
}

// SameWindow is for where the system goes by windows; here it goes by apps.
func SameWindow(a, b uint32) bool { return a == b }

// BesideUser is for where an app brings the window worked in forward by itself when the
// user is in another window of it; here only the window server moves windows.
func BesideUser(wid uint32) bool { return false }

// PressNeedsPointer is for windows whose buttons go by where the real pointer is.
func PressNeedsPointer(wid uint32) bool { return false }

// PointerOver is whether the user's pointer disturbs what is pressed in a window from the
// background, which it does on Windows.
func PointerOver(wid uint32) bool { return false }

// AXSlide is for a window PointerOver is true of.
func (t Target) AXSlide(id int, x, y float64) (handled bool, err error) { return false, nil }

// AXClick is the click for a window BesideUser tells of.
func AXClick(wid uint32, n *Node, x, y float64) error { return errors.New("not on macOS") }

// ModifiedPagePress is specific to Chromium's Windows accessibility provider.
func ModifiedPagePress(wid uint32, node *Node, x, y float64, flags uint64) (bool, error) {
	return false, nil
}

// PageShows reports whether a page shows an element of it at a point. Chromium answers the
// first test there by the frames it knows, and has its page look; the next one tells what the
// page found (Chrome 154, 2026-12-12).
func PageShows(pid int, wid uint32, n *Node, x, y float64) bool {
	if axHits(pid, wid, n.ID, x, y, 0) < 0 {
		return false
	}
	time.Sleep(30 * time.Millisecond)
	switch axHits(pid, wid, n.ID, x, y, 0) {
	case 1:
		return true
	case 2:
		return inView(pid, wid, n)
	}
	return false
}

func inView(pid int, wid uint32, n *Node) bool {
	return C.ucu_ax_in_view(C.int(pid), C.uint32_t(wid), C.int(n.ID)) == 1
}

// IntoView has a page scroll an element that its list or the page itself does not show to
// where it can be clicked, and returns it as it is then. A click at the place given for such
// an element went to what is there instead, "confirmed" (Chrome 154, 2026-12-12).
func IntoView(pid int, wid uint32, n *Node) *Node {
	if n == nil || !n.Web || n.Role == "AXWebArea" || n.W <= 0 || n.H <= 0 || inView(pid, wid, n) ||
		n.W > 1 && n.H > 1 && axHits(pid, wid, n.ID, n.X+n.W/2, n.Y+n.H/2, 0) == 1 || // a popover outside what it belongs to
		(Target{PID: pid, Window: wid}).AXPerform(n.ID, "AXScrollToVisible") != nil {
		return n
	}
	last := n
	for asked := time.Now(); time.Since(asked) < time.Second; {
		time.Sleep(60 * time.Millisecond)
		now, err := AXInfo(pid, wid, n.ID)
		if err != nil {
			break
		}
		still := now.X == last.X && now.Y == last.Y && now.W == last.W && now.H == last.H
		if last = now; still && (inView(pid, wid, now) || time.Since(asked) > 300*time.Millisecond) {
			break
		}
	}
	return last
}

// PageTakesKeys is for where the page can be given the keyboard without a click in it.
func PageTakesKeys(wid uint32) {}

// BarHasKeys reports whether the browser's own bar has the keyboard, not the page. A press
// leaves it there: after Command+L and Escape, a button of the page was pressed and the text
// typed next went into the address field (Chrome 154, 2026-12-12).
func BarHasKeys(pid int, wid uint32) bool {
	if !Chromium(pid) {
		return false
	}
	at := AXFocused(pid, wid)
	return at != nil && at.TextInput && !at.Web
}

// LaunchApp starts an app by name, bundle id or path without activating it. The window it
// opened is 0: the system does not say which.
func LaunchApp(target string) (pid int, window uint32, err error) {
	c, free := cstr(located(target))
	defer free()
	var cerr *C.char
	pid = int(C.ucu_launch_app(c, &cerr))
	if pid < 0 {
		return 0, 0, takeError(cerr, "launch failed")
	}
	return pid, 0, nil
}

// OpenURL opens a URL with an app (empty = default handler) without activating it and
// returns the app's pid.
func OpenURL(url, app string) (int, error) {
	u, fu := cstr(url)
	defer fu()
	a, fa := cstr(located(app))
	defer fa()
	var cerr *C.char
	pid := int(C.ucu_open_url(u, a, &cerr))
	time.Sleep(800 * time.Millisecond)
	if pid < 0 {
		return 0, takeError(cerr, "open failed")
	}
	return pid, nil
}

// FindApp looks up an installed app by name, bundle id or path.
func FindApp(target string) (AppInfo, bool) {
	c, free := cstr(target)
	defer free()
	var info AppInfo
	if decode(C.ucu_app_info(c), &info) == nil && info.Path != "" {
		return info, true
	}
	if path := installedAs(target); path != "" {
		return FindApp(path)
	}
	return AppInfo{}, false
}

// located is an app as the system finds it: target, or the path of the app that has it
// among its names.
func located(target string) string {
	if info, ok := FindApp(target); ok {
		return info.Path
	}
	return target
}

// installedAs is the one installed app that goes by name, where no file has it: "计算器"
// is Calculator.app.
func installedAs(name string) string {
	if name == "" || strings.Contains(name, "/") {
		return ""
	}
	called, _ := CalledAs(name)
	home, _ := os.UserHomeDir()
	found := ""
	for _, dir := range []string{"/Applications", "/System/Applications", filepath.Join(home, "Applications")} {
		for _, pattern := range []string{"*.app", "*/*.app"} { // Adobe's and others' have a folder of their own
			paths, _ := filepath.Glob(filepath.Join(dir, pattern))
			for _, path := range paths {
				if !called(append(programNames(path), filepath.Base(path))) {
					continue
				}
				if found != "" {
					return ""
				}
				found = path
			}
		}
	}
	return found
}

var bundleNames sync.Map // bundle path -> its names

// programNames are the names an app's bundle has for it, in every language.
func programNames(path string) []string {
	if known, ok := bundleNames.Load(path); ok {
		return known.([]string)
	}
	c, free := cstr(path)
	defer free()
	var names []string
	_ = decode(C.ucu_app_names(c), &names)
	names = slices.Clip(names) // callers append to it, several at once
	bundleNames.Store(path, names)
	return names
}

// NoAppFor is about documents, which open_app takes on Windows only.
func NoAppFor(target string) string { return "" }

// URLHandler returns the app that opens url by default.
func URLHandler(url string) (AppInfo, bool) {
	c, free := cstr(url)
	defer free()
	var info AppInfo
	return info, decode(C.ucu_url_handler(c), &info) == nil && info.Path != ""
}

// Identity is what the user's decisions about an app are kept under: its bundle id, or its
// path when it has none.
func Identity(bundleID, path string) string {
	if bundleID != "" {
		return bundleID
	}
	return path
}

// UserName is what the user calls an app. The system's name is in the user's language.
func UserName(path, name string) string { return name }

// AppNameForIdentity names the app an identity stands for, or is the identity.
func AppNameForIdentity(id string) string {
	if info, ok := FindApp(id); ok && info.Name != "" {
		return info.Name
	}
	return id
}

// IsDesktopShell reports whether pid is a macOS desktop shell process (Finder or Dock).
func IsDesktopShell(pid int) bool { return pid > 0 && C.ucu_is_desktop_shell(C.int(pid)) != 0 }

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
