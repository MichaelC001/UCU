package engine

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"ucu/internal/platform"
)

// Finding the app and the window of it a call means: by name, bundle id or pid, and by
// window id or title, else the window an agent means by default.

// What an observation sees; variables for tests.
var (
	appsOf          = platform.Apps
	windowsOf       = platform.Windows
	popupHostWindow = platform.PopupHostWindow
	treeOf          = platform.AXSnapshot
	appRuns         = func(pid int) bool { _, ok := platform.AppByPID(pid); return ok }
)

// windowsBefore is windowsOf for what comes ahead of an action, where the same question is asked
// several times in a row and takes 6 ms each (macOS 27.2, 2026-12-14). After one it would miss
// a window that has just closed: Escape in a save panel was not seen to close anything.
// An action about to go out ends what is kept (forgetWindows).
var windowsBefore, forgetWindows = keptBriefly(func(pid int) ([]platform.Window, error) { return windowsOf(pid) })

// keptBriefly answers the same question asked again within 20 ms.
func keptBriefly(list func(int) ([]platform.Window, error)) (ask func(int) ([]platform.Window, error), forget func()) {
	var mu sync.Mutex
	var pid int
	var at time.Time
	var kept []platform.Window
	ask = func(of int) ([]platform.Window, error) {
		mu.Lock()
		defer mu.Unlock()
		if of == pid && time.Since(at) < 20*time.Millisecond {
			return slices.Clone(kept), nil
		}
		wins, err := list(of)
		if err == nil {
			pid, at, kept = of, time.Now(), slices.Clone(wins)
		}
		return wins, err
	}
	forget = func() {
		mu.Lock()
		defer mu.Unlock()
		at = time.Time{}
	}
	return ask, forget
}

// target is a resolved app window.
type target struct {
	app           platform.App
	win           platform.Window
	view          View
	ended         func() error
	beforeFront   func() error // checked while acquiring foreground and once arrived before input begins (RealInputToDialog)
	whileArriving func() error // optional check during post-activate arrival wait (tolerates space-slide animation)
	beforeRelease func() error // checked right before mouse-up on a drag
	userActive    *bool        // set by inForeground when user took over or acted during settle
	presses       *pressGuard
	field         *platform.Node  // the intended recipient of keys, when specified
	others        map[uint32]bool // the app's other windows as the call began, which its keys are not for
	stays         func() error    // extra evidence for a protected field
	chunkedStays  bool            // non-password stays guard (e.g. single-line commit): check before each chunk, not every char
	spots         []*spot         // the elements a press is for, while it is made (spot.go)
}

func (t target) key() string { return windowKey(t.app.PID, t.win.ID) }

func (t target) input() platform.Target { return t.inputFor(nil) }
func (t target) inputFor(n *platform.Node) platform.Target {
	pt := platform.Target{
		PID:     t.app.PID,
		Window:  t.win.ID,
		OriginX: t.win.X,
		OriginY: t.win.Y,
		Before:  func() error { return t.beforeAction(n) },
	}
	if t.beforeRelease != nil {
		pt.BeforeRelease = func() error {
			if err := t.beforeAction(n); err != nil {
				return err
			}
			return t.beforeRelease()
		}
	}
	return pt
}

// resolveTarget finds the app and the window of it to act on, and unlike targetNoReopen
// asks a running app without a window for one first, as a click on its Dock icon would.
// That includes an app whose window was closed and kept for later: the window is still
// listed, off screen, but the app has no accessibility element for it.
func resolveTarget(appSpec, windowSpec string) (target, error) {
	return resolveTargetMode(appSpec, windowSpec, false)
}

// resolveReadTarget resolves a window for read-only inspection, allowing an unowned popup
// window id to borrow its host main window so the popup and host state can be read.
func resolveReadTarget(appSpec, windowSpec string) (target, error) {
	return resolveTargetMode(appSpec, windowSpec, true)
}

func resolveTargetMode(appSpec, windowSpec string, allowPopupHost bool) (target, error) {
	t, err := targetNoReopenMode(appSpec, windowSpec, allowPopupHost)
	var none noWindowError
	switch {
	case errors.As(err, &none):
		if reopen(none.app) {
			return targetNoReopenMode(appSpec, windowSpec, allowPopupHost)
		}
	case err == nil && windowSpec == "" && !t.win.Onscreen && !platform.AXWindowPresent(t.app.PID, t.win.ID):
		if reopen(t.app) {
			return targetNoReopenMode(appSpec, windowSpec, allowPopupHost)
		}
	}
	if err == nil {
		platform.KeyTouch(t.win.ID)
	}
	return t, err
}

// targetNoReopen finds the app and its window as they are, never asking the app for a
// window: for polling, recording, and reading an app back after starting it.
func targetNoReopen(appSpec, windowSpec string) (target, error) {
	return targetNoReopenMode(appSpec, windowSpec, false)
}

// readTargetNoReopen is targetNoReopen for read-only polling that may borrow a popup's
// host main window.
func readTargetNoReopen(appSpec, windowSpec string) (target, error) {
	return targetNoReopenMode(appSpec, windowSpec, true)
}

func targetNoReopenMode(appSpec, windowSpec string, allowPopupHost bool) (target, error) {
	app, err := resolveApp(appSpec)
	if err != nil {
		return target{}, err
	}
	win, err := windowIn(app, windowSpec, windowsBefore, allowPopupHost)
	if err != nil {
		return target{}, err
	}
	t := target{app: app, win: win, view: NewView(win.X, win.Y, win.W, win.H)}
	noteRead(t)
	return t, nil
}

var reopened = struct {
	sync.Mutex
	at map[int]time.Time
}{at: map[int]time.Time{}}

// noWindowError is a running app with no window to act on.
type noWindowError struct{ app platform.App }

func (e noWindowError) Error() string {
	return fmt.Sprintf("%s has no window (it may be hidden; open_app or a menu command can show one)", e.app.Name)
}

// reopen asks a running app for a window without bringing it forward, and reports
// whether one came. Chromium and Electron apps bring themselves forward when asked, so
// they are left to open_app, which waits for the user to pause; an app that takes the
// keyboard anyway is sent back behind the user's.
func reopen(app platform.App) bool {
	if app.Path == "" || !platform.LaunchAsksRunning || platform.SelfActivates(app.Path) {
		return false
	}
	// An app that gave no window when asked is not asked again for 30 s: each asking
	// waits up to two seconds. Calls turned away do not prolong that.
	reopened.Lock()
	recent := time.Since(reopened.at[app.PID]) < 30*time.Second
	if !recent {
		reopened.at[app.PID] = time.Now()
	}
	reopened.Unlock()
	if recent {
		return false
	}
	prev := frontNow()
	if _, _, err := platform.LaunchApp(app.Path); err != nil {
		return false
	}
	giveBack := func() {
		if prev.pid != 0 && prev.pid != app.PID && platform.KeyboardPID() == app.PID {
			prev.restore()
		}
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		giveBack()
		if w, err := resolveWindow(app, ""); err == nil && w.Onscreen {
			time.Sleep(150 * time.Millisecond) // the window settles, and a late activation shows
			giveBack()
			return true
		}
	}
	return false
}

// runningNow names the running apps where a call named none, or one that is not among them:
// an agent whose user said "计算器" looked for an app Windows shows as Calculator in a
// terminal, not with list_apps (Codex, 2026-12-12).
func runningNow(apps []platform.App) string {
	names := make([]string, len(apps))
	for i, a := range apps {
		names[i] = a.Name
	}
	sort.Strings(names)
	names = slices.Compact(names)
	if more := len(names) - 30; more > 0 {
		names = append(names[:30], fmt.Sprintf("%d more", more))
	}
	return "Running now: " + strings.Join(names, ", ")
}

func resolveApp(spec string) (platform.App, error) {
	spec = strings.TrimSpace(spec)
	apps, err := appsOf()
	if err != nil {
		return platform.App{}, err
	}
	if spec == "" {
		return platform.App{}, errors.New("app is required (name, " + platform.AppID + ", or pid). " + runningNow(apps))
	}
	if pid, err := strconv.Atoi(spec); err == nil {
		for _, a := range apps {
			if a.PID == pid {
				return a, nil
			}
		}
		if a, ok := platform.AppByPID(pid); ok { // launched a moment ago
			return a, nil
		}
		return platform.App{}, fmt.Errorf("no running app has pid %d", pid)
	}
	want := strings.ToLower(spec)
	match := func(pred func(platform.App) bool) []platform.App {
		var out []platform.App
		for _, a := range apps {
			if pred(a) {
				out = append(out, a)
			}
		}
		return out
	}
	// Localized names differ from the bundle's file name ("计算器" is Calculator.app);
	// accept either. On Windows the file is the program (notepad.exe).
	fileName := func(a platform.App) string {
		base := filepath.Base(a.Path)
		return strings.ToLower(strings.TrimSuffix(base, filepath.Ext(base)))
	}
	called, known := platform.CalledAs(spec)
	preds := []func(platform.App) bool{
		func(a platform.App) bool {
			return strings.ToLower(a.Name) == want || strings.ToLower(a.BundleID) == want || fileName(a) == want || strings.ToLower(a.Path) == want
		},
		func(a platform.App) bool { return called(platform.NamesOf(a)) },
	}
	if !known {
		preds = append(preds,
			func(a platform.App) bool {
				return strings.HasPrefix(strings.ToLower(a.Name), want) || strings.HasPrefix(fileName(a), want)
			},
			func(a platform.App) bool { return strings.Contains(strings.ToLower(a.Name), want) })
	}
	for _, pred := range preds {
		found := match(pred)
		if len(found) == 1 {
			return found[0], nil
		}
		if len(found) > 1 {
			var names []string
			for _, a := range found {
				var ids []string
				wins, _ := windowsOf(a.PID)
				for _, w := range wins {
					if usableWindow(w) && !w.Popup {
						ids = append(ids, strconv.FormatUint(uint64(w.ID), 10))
					}
				}
				detail := "no listed window"
				if len(ids) > 0 {
					detail = "windows " + strings.Join(ids, ", ")
				}
				names = append(names, fmt.Sprintf("%s (pid %d; %s)", a.Name, a.PID, detail))
			}
			return platform.App{}, severalError(fmt.Sprintf("%q matches several apps: %s; pass the pid", spec, strings.Join(names, ", ")))
		}
	}
	if info, ok := platform.FindApp(spec); ok { // an agent read TextEdit before it ran, three times of three (2026-12-14)
		return platform.App{}, fmt.Errorf("%s %s. open_app(%q) starts it in the background and reads its window as get_app_state does; for a task that is clear go on with run_script right away, beginning with const a = open(%q)", info.Name, platform.NotListed, spec, spec)
	}
	return platform.App{}, fmt.Errorf("app %q %s; open_app starts it. get_app_state takes a window's title too. %s", spec, platform.NotListed, runningNow(apps))
}

// severalError is a name more than one running app goes by.
type severalError string

func (e severalError) Error() string { return string(e) }

// minWindowEdge is the size below which a window is a tooltip or a helper of its app.
const minWindowEdge = 40

// usableWindow reports a window one can work in: not a tooltip, a one-pixel helper or
// an invisible window.
func usableWindow(w platform.Window) bool {
	return w.W >= minWindowEdge && w.H >= minWindowEdge && w.Alpha > 0
}

// toolbarStrip reports a full-screen app's detached toolbar: in full screen, Chrome and
// others put the tab strip and toolbar in untitled windows as wide as the content
// window and in front of it. The content window is the one an agent means.
func toolbarStrip(w platform.Window, all []platform.Window) bool {
	if w.Title != "" || w.H >= 150 || w.W < 8*w.H {
		return false
	}
	for _, o := range all {
		if o.ID != w.ID && o.Onscreen && o.Title != "" && o.H > w.H && math.Abs(o.W-w.W) <= 2 {
			return true
		}
	}
	return false
}

// hostedAlert finds the window showing an app's alert on macOS 27: on screen, around a
// smaller window of the app that is listed off screen, on the same centre (see
// ucu_hosted_window). The alert holds the app until answered, so it is the window meant,
// though the app may list it behind its others.
func hostedAlert(all []platform.Window) (platform.Window, bool) {
	for _, outer := range all {
		if !outer.Onscreen || !usableWindow(outer) {
			continue
		}
		for _, in := range all {
			if in.Onscreen || in.W < minWindowEdge || in.H < minWindowEdge || in.W >= outer.W || in.H >= outer.H ||
				in.X < outer.X || in.Y < outer.Y || in.X+in.W > outer.X+outer.W || in.Y+in.H > outer.Y+outer.H ||
				math.Abs(in.X+in.W/2-outer.X-outer.W/2) > 2 || math.Abs(in.Y+in.H/2-outer.Y-outer.H/2) > 2 {
				continue
			}
			return outer, true
		}
	}
	return platform.Window{}, false
}

func resolveWindow(app platform.App, spec string) (platform.Window, error) {
	return windowIn(app, spec, windowsOf, false)
}

func windowIn(app platform.App, spec string, list func(pid int) ([]platform.Window, error), allowPopupHost bool) (platform.Window, error) {
	all, err := list(app.PID)
	if err != nil {
		return platform.Window{}, err
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Order < all[j].Order })
	if spec = strings.TrimSpace(spec); spec != "" {
		if id, err := strconv.ParseUint(spec, 10, 32); err == nil && id > 0 {
			if w, ok := windowByID(all, uint32(id)); ok {
				return w, nil
			}
			if host := popupHostWindow(app.PID, uint32(id)); host != 0 {
				if !allowPopupHost {
					return platform.Window{}, fmt.Errorf("window %d is a popup belonging to main window %d; refusing to redirect this action to main window %d (use get_app_state with window=%d to read it, or act on the popup's own controls / pass window=%d to act on the main window)", id, host, host, id, host)
				}
				if w, ok := windowByID(all, host); ok {
					w.PopupOf = uint32(id)
					return w, nil
				}
			}
		}
		if w, ok := windowNamed(all, spec); ok {
			return w, nil
		}
		return platform.Window{}, fmt.Errorf("%s has no window matching %q; use list_windows", app.Name, spec)
	}
	if w, ok := hostedAlert(all); ok {
		return w, nil
	}
	var offscreen []platform.Window // minimized or on another Space; the state says which
	for _, w := range all {
		if !usableWindow(w) || w.Popup {
			continue
		}
		if w.Onscreen && !toolbarStrip(w, all) {
			return w, nil
		}
		offscreen = append(offscreen, w)
	}
	return offscreenWindow(app, offscreen)
}

// offscreenWindow picks among an app's windows when none is on this desktop. Their order
// in the list is the one they had when last shown, so a panel opened on another desktop
// over its window (System Settings' open panel, measured) can be listed behind it: the
// window the app has focus in comes first, else the frontmost with a title.
func offscreenWindow(app platform.App, wins []platform.Window) (platform.Window, error) {
	var titled []platform.Window
	for _, w := range wins {
		if w.Title != "" {
			titled = append(titled, w)
		}
	}
	if len(titled) == 0 {
		return platform.Window{}, noWindowError{app}
	}
	if len(wins) > 1 {
		if id := platform.AXFocusedWindow(app.PID); id != 0 {
			for _, w := range wins {
				if w.ID == id {
					return w, nil
				}
			}
		}
	}
	return titled[0], nil
}

func windowByID(all []platform.Window, id uint32) (platform.Window, bool) {
	for _, w := range all {
		if usableWindow(w) && w.ID == id {
			return w, true
		}
	}
	return platform.Window{}, false
}

// windowNamed finds the window a spec names: the one with that id, else the first whose
// title contains it. The id comes first, though a window in front may have the number in
// its title.
func windowNamed(all []platform.Window, spec string) (platform.Window, bool) {
	for _, w := range all {
		if usableWindow(w) && strconv.Itoa(int(w.ID)) == spec {
			return w, true
		}
	}
	spec = strings.ToLower(spec)
	for _, w := range all {
		if usableWindow(w) && strings.Contains(strings.ToLower(w.Title), spec) {
			return w, true
		}
	}
	return platform.Window{}, false
}

// appKey identifies an app for locking and approvals.
func appKey(a platform.App) string { return platform.Identity(a.BundleID, a.Path) }
