package platform

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"ucu/internal/l10n"
)

// Coordinates are physical pixels: the process is aware of each monitor's scale, so window
// rectangles, UI Automation's rectangles and screenshots agree.
func init() {
	procSetProcessDpiAwarenessContext.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
}

// AccessibilityTrusted: Windows asks for no permission to read or operate other apps.
func AccessibilityTrusted(prompt bool) bool { return true }

// ScreenRecordingGranted: nor to capture windows.
func ScreenRecordingGranted(request bool) bool { return true }

// appWindow reports whether a top-level window is one the user sees as an app's window, by
// the rules of the task switcher.
func appWindow(h hwnd) bool { return taskWindow(h) && !h.cloaked() }

// openWindow is appWindow on any desktop.
func openWindow(h hwnd) bool { return taskWindow(h) && (!h.cloaked() || h.onOtherDesktop()) }

func taskWindow(h hwnd) bool {
	if !h.visible() {
		return false
	}
	ex := h.exStyle()
	if ex&wsExToolWindow != 0 && ex&wsExAppWindow == 0 {
		return false
	}
	if h.owner() != 0 && ex&wsExAppWindow == 0 {
		return false
	}
	r := h.rect()
	return r.Right > r.Left && r.Bottom > r.Top
}

// ownerPID is the process whose app a window shows. A store app's frame belongs to
// ApplicationFrameHost; the app itself draws the CoreWindow inside it. Minimized, the app
// takes its CoreWindow out of the frame and hides it, under the frame's title, and neither
// window names the app: Settings, minimized, was ApplicationFrameHost's, and opening it
// waited 8 s for a window (2026-12-12). Not minimized, a frame without one is still starting:
// its title may name an earlier process of the app, suspended before it had shown.
func ownerPID(h hwnd) int {
	if h.class() != "ApplicationFrameWindow" {
		return h.pid()
	}
	for _, c := range enumChildren(h) {
		if c.class() == coreWindow {
			return c.pid()
		}
	}
	if title := h.title(); title != "" && (h.iconic() || h.cloaked()) {
		for _, c := range enumWindows() {
			if c.class() == coreWindow && c.title() == title {
				return c.pid()
			}
		}
	}
	return h.pid()
}

const coreWindow = "Windows.UI.Core.CoreWindow"

// ownedDialog reports whether a window is a dialog one of the app's windows owns, whichever
// process shows it: Chrome's folder chooser belongs to one of its utility processes, and
// could be used but not listed or captured (2026-12-12).
func ownedDialog(h hwnd, pid int) bool {
	if h.owner() == 0 || !h.visible() || h.cloaked() || !h.captioned() {
		return false
	}
	root := h.rootOwner()
	return root != h && ownerPID(root) == pid
}

// appWindows lists an app's windows on this desktop, front to back, or when it has none
// here those on other desktops.
func appWindows(pid int) []hwnd {
	var here, cloaked []hwnd
	for _, h := range enumWindows() {
		if !taskWindow(h) || ownerPID(h) != pid {
			continue
		}
		if h.cloaked() {
			cloaked = append(cloaked, h)
		} else {
			here = append(here, h)
		}
	}
	if len(here) > 0 {
		return here
	}
	return slices.DeleteFunc(cloaked, func(h hwnd) bool { return !h.onOtherDesktop() })
}

func processPath(pid int) string {
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(p)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(p, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

var (
	descMu sync.Mutex
	descs  = map[string]string{}
)

// fileDescription is the name a program gives itself in its version information
// ("Notepad"), or its file name without the extension.
func fileDescription(path string) string {
	descMu.Lock()
	defer descMu.Unlock()
	if d, ok := descs[path]; ok {
		return d
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	p := utf16Ptr(path)
	if size, _, _ := procGetFileVersionInfoSizeW.Call(uintptr(unsafe.Pointer(p)), 0); size > 0 {
		buf := make([]byte, size)
		if r, _, _ := procGetFileVersionInfoW.Call(uintptr(unsafe.Pointer(p)), 0, size, uintptr(unsafe.Pointer(&buf[0]))); r != 0 {
			var tr *[2]uint16
			var n uint32
			if r, _, _ := procVerQueryValueW.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(utf16Ptr(`\VarFileInfo\Translation`))),
				uintptr(unsafe.Pointer(&tr)), uintptr(unsafe.Pointer(&n))); r != 0 && n >= 4 {
				key := `\StringFileInfo\` + hex4(tr[0]) + hex4(tr[1]) + `\FileDescription`
				var s *uint16
				if r, _, _ := procVerQueryValueW.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(utf16Ptr(key))),
					uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&n))); r != 0 && n > 1 {
					if d := strings.TrimSpace(windows.UTF16PtrToString(s)); d != "" {
						name = d
					}
				}
			}
		}
	}
	descs[path] = name
	return name
}

func hex4(v uint16) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[v>>12&15], digits[v>>8&15], digits[v>>4&15], digits[v&15]})
}

func appFor(pid int, front int) App {
	path := processPath(pid)
	a := App{PID: pid, Name: UserName(path, fileDescription(path)), BundleID: strings.ToLower(filepath.Base(path)),
		Path: path, Active: pid == front}
	if a.BundleID == credentialHost {
		a.Name = l10n.T("Windows password prompt") // its own, "Credential Manager UI Host", says nothing to a user asked to allow it
	}
	return a
}

// Apps lists the running apps that have a window.
func Apps() ([]App, error) {
	front := FrontmostPID()
	seen := map[int]bool{os.Getpid(): true}
	var out []App
	for _, h := range allTopWindows() {
		if !openWindow(h) && !openFlyout(h) {
			continue
		}
		pid := ownerPID(h)
		if seen[pid] {
			continue
		}
		seen[pid] = true
		if a := appFor(pid, front); a.Path != "" {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// AppByPID is the running app with this pid.
func AppByPID(pid int) (App, bool) {
	a := appFor(pid, FrontmostPID())
	if a.Path == "" {
		return App{}, false
	}
	a.Hidden = len(appWindows(pid)) == 0
	return a, true
}

// Windows lists an app's windows front to back.
func Windows(pid int) ([]Window, error) {
	var out []Window
	for order, h := range enumWindows() {
		mine := (h.visible() && h.iconic() || openWindow(h)) && ownerPID(h) == pid
		if !mine && !ownedDialog(h, pid) {
			continue
		}
		if !mine && browserBubble(h) {
			order += behindAll
		}
		out = append(out, h.listed(order))
	}
	if Quiet(pid) {
		out = append(out, quietPopups(pid)...)
	}
	if len(out) == 0 && pid != os.Getpid() { // a program in the notification area or shell flyout: what it has open
		for order, h := range allTopWindows() {
			if openFlyout(h) && ownerPID(h) == pid {
				out = append(out, h.listed(order))
			}
		}
	}
	return out, nil
}

// DialogsInside is whether browsers show dialogs of pages inside their own window: alert,
// confirm and prompt are no window of the system's, but listed as one among the elements of
// the browser's, with the page and the toolbar gone from them. The question before leaving a
// page is a window the browser's owns (Chrome 158 and Edge 159, 2026-12-14).
const DialogsInside = true

// DialogWindows are the windows of a browser in which it may show a page's dialog: those it
// lists, and the ones without a title bar that its windows own, with the window each is over.
// One that lets clicks through is the address of a link under the pointer.
func DialogWindows(pid int) ([]Window, error) {
	out, err := Windows(pid)
	if err != nil {
		return nil, err
	}
	for order, h := range enumWindows() {
		if root := h.rootOwner(); h.visible() && !h.cloaked() && h.exStyle()&wsExTransparent == 0 && root != h && ownerPID(root) == pid {
			w := h.listed(order)
			w.Owner = uint32(root)
			out = slices.DeleteFunc(out, func(o Window) bool { return o.ID == w.ID })
			out = append(out, w)
		}
	}
	return out, nil
}

// listed is the window as agents are told of it.
func (h hwnd) listed(order int) Window {
	f := h.frame()
	if h.iconic() { // the frame of a minimized window is a stub far off screen
		f = h.restored()
	}
	return Window{ID: uint32(h), Title: h.title(), X: float64(f.Left), Y: float64(f.Top),
		W: float64(f.Right - f.Left), H: float64(f.Bottom - f.Top),
		Onscreen: !h.iconic() && !h.cloaked(), Alpha: 1, Order: order}
}

// Launched is whether an app is through with starting, which Windows does not tell.
func Launched(pid int) bool { return false }

// OpenWindows lists the windows every app has open, by pid: on any desktop, minimized ones
// and dialogs too, but none a program keeps hidden. Only the system is asked, no program.
func OpenWindows() (map[int][]Window, error) {
	out := map[int][]Window{}
	for order, h := range enumWindows() {
		pid := 0
		if openWindow(h) {
			pid = ownerPID(h)
		} else if owner := ownerPID(h.rootOwner()); ownedDialog(h, owner) && !browserBubble(h) {
			pid = owner
		}
		if pid != 0 {
			out[pid] = append(out[pid], h.listed(order))
		}
	}
	return out, nil
}

// quietPopups are the small windows over those of an app that is read in pictures only, such
// as its menus: their content is not among the elements of the window they belong to, as it
// is in other apps, and an agent saw WeChat's menu nowhere (2026-12-12). They are listed
// behind the app's windows: an agent that names no window means one of those.
func quietPopups(pid int) []Window {
	var found []Window
	wins := appWindows(pid)
	for order, h := range enumWindows() {
		if h.pid() != pid || !h.visible() || h.cloaked() || h.exStyle()&wsExTransparent != 0 ||
			appWindow(h) || ownedDialog(h, pid) || slices.ContainsFunc(wins, func(w hwnd) bool { return shadowOf(h.rect(), w.frame()) }) {
			continue
		}
		title, r := h.title(), h.frame()
		if title == "" {
			title = "pop-up" // one without a title is not named to the agent
		}
		found = append(found, Window{ID: uint32(h), Title: title, X: float64(r.Left), Y: float64(r.Top),
			W: float64(r.Right - r.Left), H: float64(r.Bottom - r.Top), Onscreen: true, Alpha: 1, Order: order + behindAll})
	}
	return found
}

// shadowOf reports whether r is a frame around f, as apps that draw their own window's
// shadow put it in a window.
func shadowOf(r, f rect) bool {
	const widest = 80
	in := func(d int32) bool { return d >= 0 && d <= widest }
	return in(f.Left-r.Left) && in(f.Top-r.Top) && in(r.Right-f.Right) && in(r.Bottom-f.Bottom)
}

// browserBubble reports whether a window is one Chromium shows over its own without giving
// it the keyboard, as "Save password?" after a login. It is in front, but an agent that
// names no window means the page; it stays listed (2026-12-12).
func browserBubble(h hwnd) bool {
	if !h.chromium() || !h.owner().enabled() {
		return false
	}
	_, tid := h.pidTID()
	gi, ok := threadInfo(tid)
	return ok && gi.hwndActive != 0 && gi.hwndActive != h
}

const behindAll = 1 << 20 // added to a window's place in the front-to-back order

// BrowserScale is how many screen pixels one unit of a browser's window coordinates
// (chrome.windows) is: Chromium counts a monitor's pixels over its scale.
func BrowserScale(wid uint32) float64 { return monitorScale(hwnd(wid)) }

// openFlyout reports whether a window is what a program in the notification area shows
// when its icon is pressed: its menu, a pop-up window in front, or one kept above other
// windows that takes clicks. Pressed through UI Automation, the icon's program may not
// bring it forward: UCU's own panel stayed behind the terminal (2026-12-12).
func openFlyout(h hwnd) bool {
	if !h.visible() || h.cloaked() || appWindow(h) {
		return false
	}
	if r := h.rect(); r.Right-r.Left <= 2 || r.Bottom-r.Top <= 2 {
		return false
	}
	switch h.class() {
	case "#32768":
		return true
	case "Shell_TrayWnd", "Shell_SecondaryTrayWnd": // taskbars, read as the desktop
		return false
	}
	if shellPrograms[strings.ToLower(filepath.Base(processPath(h.pid())))] {
		return true
	}
	ex := h.exStyle()
	return h == foregroundWindow() || h.style()&wsPopup != 0 && h.owner() == 0 &&
		ex&wsExTopmost != 0 && ex&wsExToolWindow != 0 && ex&(wsExTransparent|wsExNoActivate) == 0
}

// shellPrograms show the notifications, the notification center, the quick settings, the
// Start menu and the search in windows that have no taskbar button and are not always in
// front. Closed, those are cloaked.
var shellPrograms = map[string]bool{"shellexperiencehost.exe": true, "shellhost.exe": true,
	"startmenuexperiencehost.exe": true, "searchhost.exe": true}

// monitorInfo is MONITORINFO.
type monitorInfo struct {
	size    uint32
	monitor rect
	work    rect
	flags   uint32
}

var (
	monitorsMu  sync.Mutex
	monitorsOut []uintptr
	monitorsCB  = syscall.NewCallback(func(mon, _, _, _ uintptr) uintptr {
		monitorsOut = append(monitorsOut, mon)
		return 1
	})
)

// Screens lists the displays, the primary first.
func Screens() ([]Screen, error) {
	monitorsMu.Lock()
	monitorsOut = nil
	procEnumDisplayMonitors.Call(0, 0, monitorsCB, 0)
	mons := monitorsOut
	monitorsMu.Unlock()
	var out []Screen
	for _, mon := range mons {
		mi := monitorInfo{size: uint32(unsafe.Sizeof(monitorInfo{}))}
		procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi)))
		var dx, dy uint32 = 96, 96
		procGetDpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy)))
		s := Screen{X: float64(mi.monitor.Left), Y: float64(mi.monitor.Top),
			W: float64(mi.monitor.Right - mi.monitor.Left), H: float64(mi.monitor.Bottom - mi.monitor.Top), Scale: float64(dx) / 96}
		if mi.flags&1 != 0 { // MONITORINFOF_PRIMARY
			out = append([]Screen{s}, out...)
		} else {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no displays")
	}
	return out, nil
}

// FrontmostPID returns the pid of the app in front.
func FrontmostPID() int {
	if h := foregroundWindow(); h != 0 {
		return ownerPID(h)
	}
	return 0
}

// FrontWindow is the process and title of the window in front, that of a dialog's owner for a
// dialog; 0 while there is none.
func FrontWindow() (pid int, title string) {
	h := foregroundWindow()
	if h == 0 {
		return 0, ""
	}
	h = h.rootOwner()
	return h.pid(), h.title()
}

// UserIdleSeconds is the time since the last keyboard or mouse input.
func UserIdleSeconds() float64 {
	info := struct{ size, time uint32 }{size: 8}
	procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&info)))
	now, _, _ := procGetTickCount.Call()
	return float64(uint32(now)-info.time) / 1000
}

// Chromium reports whether a running app is built on Chromium or Electron.
func Chromium(pid int) bool {
	for _, h := range appWindows(pid) {
		if h.chromium() {
			return true
		}
	}
	return false
}

var selfActivating = map[string]bool{"chrome.exe": true, "msedge.exe": true, "brave.exe": true, "explorer.exe": true}

// SelfActivates reports whether an app brings itself forward when launched, or opened a
// document in.
func SelfActivates(target string) bool {
	if info, ok := FindApp(target); ok {
		return info.Document != "" || selfActivating[strings.ToLower(filepath.Base(info.Path))]
	}
	return false
}
