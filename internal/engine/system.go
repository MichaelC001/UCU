package engine

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"ucu/internal/platform"
)

// appsAndWindows are the running apps by name, and the windows each has open.
func appsAndWindows() ([]platform.App, map[int][]platform.Window, error) {
	apps, err := platform.Apps()
	if err != nil {
		return nil, nil, err
	}
	sort.Slice(apps, func(i, j int) bool { return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name) })
	wins, err := platform.OpenWindows()
	if err != nil {
		return nil, nil, err
	}
	for pid, all := range wins {
		wins[pid] = countedWindows(all)
	}
	return apps, wins, nil
}

// countedWindows are those of an app's open windows a user would count: the ones with a
// title, or all when none has one. An app's toolbar in full screen and the list under an
// address field are windows of their own, without titles.
func countedWindows(open []platform.Window) []platform.Window {
	var titled, usable []platform.Window
	for _, w := range open {
		if !usableWindow(w) {
			continue
		}
		usable = append(usable, w)
		if w.Title != "" {
			titled = append(titled, w)
		}
	}
	if len(titled) > 0 {
		return titled
	}
	return usable
}

// appLine names an app in a list, with how many windows it has open.
func appLine(a platform.App, windows, front int) string {
	s := fmt.Sprintf("%s (%s, pid %d): %d windows", a.Name, a.BundleID, a.PID, windows)
	if windows == 1 {
		s = strings.TrimSuffix(s, "s")
	}
	if a.PID == front {
		s += " [user's frontmost app]"
	}
	if a.Hidden {
		s += " [hidden]"
	}
	return s
}

func (e *Engine) listApps() Result {
	apps, wins, err := appsAndWindows()
	if err != nil {
		return errorResult("%v", err)
	}
	front := platform.FrontmostPID()
	var b strings.Builder
	for _, a := range apps {
		b.WriteString(appLine(a, len(wins[a.PID]), front) + "\n")
	}
	b.WriteString("get_app_state reads an app's window and names its others.\n")
	return Result{Text: b.String()}
}

// listTitles gives the titles of every app's windows and nothing else of them, which is
// all the user is asked about (control.WindowTitles). An app the user lets no agent use
// keeps its titles to itself.
func (e *Engine) listTitles() Result {
	apps, wins, err := appsAndWindows()
	if err != nil {
		return errorResult("%v", err)
	}
	front := platform.FrontmostPID()
	var b strings.Builder
	for _, a := range apps {
		if len(wins[a.PID]) == 0 {
			continue
		}
		b.WriteString(appLine(a, len(wins[a.PID]), front))
		if e.ctl != nil && e.ctl.Denied(appKey(a)) {
			b.WriteString(", titles withheld: the user does not let agents use this app\n")
			continue
		}
		b.WriteByte('\n')
		for _, w := range wins[a.PID] {
			fmt.Fprintf(&b, "  %d %q %s\n", w.ID, w.Title, visibility(w))
		}
	}
	if b.Len() == 0 {
		return Result{Text: "No app has a window open."}
	}
	return Result{Text: b.String()}
}

func visibility(w platform.Window) string {
	if w.Onscreen {
		return "visible"
	}
	return "not on screen"
}

// listWindows lists an app's windows, or with no app named the titles of every app's.
func (e *Engine) listWindows(a appArgs) Result {
	if strings.TrimSpace(a.App) == "" {
		return e.listTitles()
	}
	app, err := resolveApp(a.App)
	if err != nil {
		return errorResult("%v", err)
	}
	wins, err := platform.Windows(app.PID)
	if err != nil {
		return errorResult("%v", err)
	}
	sort.Slice(wins, func(i, j int) bool { return wins[i].Order < wins[j].Order })
	var b strings.Builder
	if e.prog != nil {
		e.prog.listed = slices.DeleteFunc(slices.Clone(wins), func(w platform.Window) bool { return !usableWindow(w) })
	}
	fmt.Fprintf(&b, "Windows of %s (pid %d), front to back:\n", app.Name, app.PID)
	for _, w := range wins {
		if !usableWindow(w) {
			continue
		}
		fmt.Fprintf(&b, "%d %q %dx%d pt at %d,%d %s\n", w.ID, w.Title, int(w.W), int(w.H), int(w.X), int(w.Y), visibility(w))
	}
	return Result{Text: b.String()}
}

type openArgs struct {
	App string `json:"app"`
}

// openApp launches without activating, then returns the first window's state.
func (e *Engine) openApp(session string, a openArgs) Result {
	if strings.TrimSpace(a.App) == "" {
		return errorResult("app is required")
	}
	// Apps that activate themselves on launch (Chromium, Electron) start only once the
	// user pauses; any app that takes the keyboard anyway is sent back behind theirs.
	if _, err := resolveApp(a.App); err != nil && platform.SelfActivates(a.App) { // not running yet
		if err := e.waitUserIdle(); err != nil {
			return errorResult("%v", err)
		}
	}
	prev, switched := frontNow(), platform.WatchSwitching(30*time.Second)
	pid, window, err := platform.LaunchApp(a.App)
	if err != nil {
		// What it showed may have come forward all the same.
		if frontNow() != prev && !switched() {
			prev.restore()
		}
		return errorResult("%v", err)
	}
	note := ""
	giveBack := func() {
		if prev.pid != 0 && prev.pid != pid && inFront(pid) && !switched() {
			prev.restore()
			note = " It brought itself forward; your app was put back in front."
		}
	}
	if platform.Chromium(pid) {
		e.Browser.Expect()
	}
	// Cursor comes forward only once its window has loaded, after this call has returned.
	guardFocusFrom(pid, window, prev, 15*time.Second, 5)
	pidSpec, windowSpec := strconv.Itoa(pid), ""
	if window != 0 {
		windowSpec = strconv.Itoa(int(window))
	}
	started, _ := resolveApp(pidSpec)
	start, asked := time.Now(), false
	for deadline := start.Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		giveBack()
		if since := time.Since(start); !asked && (since > 1500*time.Millisecond || since > 500*time.Millisecond && platform.Launched(pid)) {
			// Started from the background, TextEdit shows nothing until asked once more, as a
			// click on its Dock icon does (macOS 27.2, 2026-12-13). One that has started and is to
			// show a window by itself has done so half a second later.
			asked = true
			if app, err := resolveApp(pidSpec); err == nil {
				reopen(app)
			}
		}
		t, err := targetNoReopen(pidSpec, windowSpec)
		if err != nil && windowSpec == "" && !platform.LaunchAsksRunning && started.BundleID != "" && time.Since(start) > time.Second {
			// On Windows the process that started may leave the window to another of the app's.
			if t, err = targetNoReopen(started.BundleID, ""); err == nil && t.app.BundleID != started.BundleID {
				continue
			}
		}
		if err == nil {
			pid = t.app.PID
			time.Sleep(300 * time.Millisecond)
			giveBack()
			if err := e.admitOpened(session, t.app); err != nil {
				return errorResult("%s opened, but the program it runs is %s: %v", a.App, t.app.Name, err)
			}
			opened := fmt.Sprintf("Opened %s in the background (pid %d).%s", t.app.Name, pid, note)
			if h := e.hintOnce(session, t.app); h != "" {
				opened += "\nTip: " + h
			}
			return e.state(t, opened, appArgs{}.optsFor(session, false))
		}
	}
	giveBack()
	return Result{Text: fmt.Sprintf("Started %s (pid %d) in the background; it has no visible window yet.%s", a.App, pid, note)}
}

type actionArgs struct {
	appArgs
	Element flexInt `json:"element"`
	Target  string  `json:"target"`
	Action  string  `json:"action"`
}

func (e *Engine) performAction(session string, a actionArgs) Result {
	if isDesktop(a.App) {
		return e.desktopPress(session, int(a.Element), a.Action, a.AllowFocusChange)
	}
	t, err := e.inputTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	n, err := elementFor(t, a.Element, a.Target, "")
	if err == nil && n == nil {
		err = fmt.Errorf("pass element (an id from get_app_state) or target (its label)")
	}
	if err != nil {
		return errorResult("%v", err)
	}
	opening := strings.EqualFold(strings.TrimPrefix(a.Action, "AX"), "ShowMenu")
	if opening {
		if err := e.focusGate(a.AllowFocusChange, "ShowMenu opens a menu, which"); err != nil {
			return errorResult("%v", err)
		}
	}
	if err := t.yield(n); err != nil {
		return errorResult("%v", err)
	}
	switch act := strings.TrimPrefix(a.Action, "AX"); act {
	case "Press", "Confirm", "Pick":
		if err := e.confirmRisky(session, t, "perform", shownName(*n), n, a.Action); err != nil {
			return errorResult("%v", err)
		}
		if err := e.confirmPayment(session, t, n); err != nil {
			return errorResult("%v", err)
		}
	default: // an action of the app's own says what it does by its name ("Delete")
		if err := e.confirmRisky(session, t, "perform", act, n, a.Action); err != nil {
			return errorResult("%v", err)
		}
	}
	opt := a.optsFor(session, true)
	e.begin(t, n.X+n.W/2, n.Y+n.H/2, true, &opt)
	e.moveCursor(session, n.X+n.W/2, n.Y+n.H/2, t.win.ID)
	if n.Web && !opening {
		platform.PageTakesKeys(t.win.ID)
	}
	took, err := performed(axPerform(t.inputFor(n), n.ID, a.Action))
	if err != nil {
		e.cursorFail(session)
		return errorResult("%v", err)
	}
	e.cursorClick(session)
	if opening {
		e.menus.arm(t.app.PID, session)
	}
	settleDirect(&opt)
	return e.state(t, fmt.Sprintf("Performed %s on %s%s.", a.Action, describe(n, t, 0, 0), took), opt)
}

type menuArgs struct {
	appArgs
	Path string `json:"path"`
}

func (e *Engine) invokeMenu(session string, a menuArgs) Result {
	t, err := e.inputTarget(a.App, a.Window)
	if err != nil {
		// The menu bar belongs to the app, so a windowless app (just launched, or with
		// its last document closed) can still be asked for "File > New".
		app, aerr := resolveApp(a.App)
		if aerr != nil || a.Window != "" {
			return errorResult("%v", err)
		}
		return e.invokeMenuWindowless(session, app, a)
	}
	path := menuPath(a.Path)
	if err := t.reached(nil); err != nil {
		return errorResult("%v", err)
	}
	if err := yieldToUser(t.app.PID, t.app.Name); err != nil {
		return errorResult("%v", err)
	}
	if len(path) > 0 {
		if err := e.confirmRisky(session, t, "choose", path[len(path)-1], nil, strings.Join(path, " > ")); err != nil {
			return errorResult("%v", err)
		}
	}
	opt := a.optsFor(session, true)
	e.begin(t, 0, 0, false, &opt)
	if a.Foreground {
		// An active app refreshes which items apply to its document and selection.
		err = e.inForeground(t, nil, func() error {
			for deadline := time.Now().Add(600 * time.Millisecond); ; time.Sleep(100 * time.Millisecond) {
				if err := t.input().AXMenu(path); err != platform.ErrMenuDisabled || time.Now().After(deadline) {
					return err
				}
			}
		})
	} else {
		// A background app applies items that act on a document or selection (Bold, Select
		// All, Close) to its key window only, and keeps them disabled while it has none.
		platform.KeyWindow(t.app.PID, t.win.ID)
		for deadline := time.Now().Add(300 * time.Millisecond); ; time.Sleep(100 * time.Millisecond) {
			if err = t.input().AXMenu(path); !errors.Is(err, platform.ErrMenuDisabled) || time.Now().After(deadline) {
				break
			}
		}
		if errors.Is(err, platform.ErrMenuDisabled) {
			if e.inProgram() {
				err = fmt.Errorf("menu item is disabled for this window (it may not apply to what is selected); {foreground: true} brings the app forward and tries again")
			} else {
				err = fmt.Errorf("menu item is disabled for this window (it may not apply to what is selected); foreground=true brings the app forward and tries again")
			}
		}
	}
	took, err := performed(err)
	if err != nil {
		e.cursorFail(session)
		return errorResult("%v", err)
	}
	settle()
	opt.retry = commandTakes
	return e.state(t, fmt.Sprintf("Chose menu %s%s.", strings.Join(path, " > "), took), opt)
}

func menuPath(spec string) []string {
	var path []string
	for _, p := range strings.Split(spec, ">") {
		if p = strings.TrimSpace(p); p != "" {
			path = append(path, p)
		}
	}
	return path
}

func (e *Engine) invokeMenuWindowless(session string, app platform.App, a menuArgs) Result {
	path := menuPath(a.Path)
	if err := yieldToUser(app.PID, app.Name); err != nil {
		return errorResult("%v", err)
	}
	if len(path) > 0 {
		if err := e.confirmRisky(session, target{app: app}, "choose", path[len(path)-1], nil, strings.Join(path, " > ")); err != nil {
			return errorResult("%v", err)
		}
	}
	if e.ctl != nil {
		e.ctl.InvalidateRisky(appPlace(app), desktopOf(app))
	}
	if !a.AllowFocusChange {
		guardFocus(target{app: app})
	}
	if err := e.bindInput(target{app: app}).input().AXMenu(path); err != nil {
		return errorResult("%v", err)
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if t, err := targetNoReopen(strconv.Itoa(app.PID), ""); err == nil {
			return e.state(t, fmt.Sprintf("Chose menu %s; it opened this window.", strings.Join(path, " > ")), a.opts(true))
		}
	}
	return Result{Text: fmt.Sprintf("Chose menu %s in %s; it has no window yet.", strings.Join(path, " > "), app.Name)}
}

type stateArgs struct {
	appArgs
	Scope    flexInt   `json:"scope"`
	Overview bool      `json:"overview"`
	OCR      *bool     `json:"ocr"`
	Annotate bool      `json:"annotate"`
	Zoom     []float64 `json:"zoom"`
}

func (e *Engine) getAppState(session string, a stateArgs) Result {
	t, err := resolveReadTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	if len(a.Zoom) > 0 {
		return e.zoom(t, a.Zoom, a.ScreenshotFormat, a.ScreenshotQuality)
	}
	opt := a.optsFor(session, false)
	opt.scope, opt.overview, opt.annotate = int(a.Scope), a.Overview, a.Annotate
	// An app that shows no elements gave nothing at all without its screenshot, and was read
	// once more for it (Codex, six tasks of 16, 2026-12-14).
	opt.ocr = ocrInstead
	if a.OCR != nil {
		opt.ocr = ocrOff
		if *a.OCR {
			opt.ocr = ocrOn
		}
	}
	note := ""
	if h := e.hintOnce(session, t.app); h != "" {
		note = "Tip: " + h
	}
	return e.state(t, note, opt)
}

type windowArgs struct {
	appArgs
	Action string  `json:"action"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// showUser brings a window to the front for the user to watch, and leaves it there.
func (e *Engine) showUser(t target) error {
	if err := platform.AdminHoldsInput(); err != nil {
		return err
	}
	letGo, err := e.lockFront()
	if err != nil {
		return err
	}
	defer letGo()
	if err := platform.AdminHoldsInput(); err != nil {
		return err
	}
	standDown(t.app.PID) // a watch from an earlier background action would send the app back
	return platform.Activate(t.app.PID, t.win.ID)
}

var axWindow = platform.AXWindow // variable for tests

// manageWindow minimizes, restores, moves, resizes, raises or closes a window in the
// background; raising reorders the app's own windows, unless the focus may change.
func (e *Engine) manageWindow(session string, a windowArgs) Result {
	t, err := e.inputTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	if t.win.PopupOf != 0 {
		return errorResult("window %d is a popup belonging to main window %d; refusing to %s main window %d instead (close the popup through its own controls, or pass window=%d to %s the main window)",
			t.win.PopupOf, t.win.ID, a.Action, t.win.ID, t.win.ID, a.Action)
	}
	if spec := strings.TrimSpace(a.Window); spec != "" {
		if reqID, perr := strconv.ParseUint(spec, 10, 32); perr == nil && reqID > 0 && uint32(reqID) != t.win.ID {
			return errorResult("requested window %d resolved to different window %d %q; refusing to %s a different window",
				reqID, t.win.ID, t.win.Title, a.Action)
		}
	}
	x, y, w, h := a.X, a.Y, a.Width, a.Height
	if a.Action == "resize" && (w <= 0 || h <= 0) {
		return errorResult("resize needs width and height in points")
	}
	if a.Action == "close" {
		if err := t.reached(nil); err != nil {
			return errorResult("%v", err)
		}
		if e.ctl != nil {
			e.ctl.InvalidateRisky(windowPlace(t), desktopOf(t.app))
		}
	}
	if !a.AllowFocusChange {
		guardFocus(t)
	}
	if err := t.beforeAction(nil); err != nil {
		return errorResult("%v", err)
	}
	if err := axWindow(t.app.PID, t.win.ID, a.Action, x, y, w, h); err != nil {
		return errorResult("%v", err)
	}
	if a.Action == "raise" {
		note := "Put the window before the app's others; the user's window is still in front (allow_focus_change=true shows this one to the user)."
		if a.AllowFocusChange {
			if err := e.showUser(t); err != nil {
				return errorResult("%v", err)
			}
			note = "Brought the window in front of everything, where it stays."
		}
		return e.state(t, note, a.optsFor(session, true))
	}
	// Apps can accept the request and ignore it (a window that cannot minimize, a
	// minimum size); read the window back before reporting success.
	var listErr error
	took := func() bool {
		switch a.Action {
		case "minimize", "unminimize":
			return platform.AXWindowMinimized(t.app.PID, t.win.ID) == (a.Action == "minimize")
		case "close":
			wins, err := windowsOf(t.app.PID)
			if err != nil {
				listErr = err
				return false
			}
			listErr = nil
			for _, w := range wins {
				if usableWindow(w) && !w.Popup && w.ID == t.win.ID {
					return false
				}
			}
			return true
		case "move", "resize":
			now, err := resolveWindow(t.app, strconv.Itoa(int(t.win.ID)))
			if err != nil {
				return false
			}
			if a.Action == "move" {
				return math.Abs(now.X-x) < 2 && math.Abs(now.Y-y) < 2
			}
			return math.Abs(now.W-w) < 2 && math.Abs(now.H-h) < 2
		}
		return true
	}
	ok := false
	wait := 1500 * time.Millisecond
	if a.Action == "close" {
		wait = 3 * time.Second // closing animates; Finder takes over 1.5 s
	}
	for deadline := time.Now().Add(wait); time.Now().Before(deadline) && !ok; time.Sleep(100 * time.Millisecond) {
		ok = took()
	}
	switch {
	case !ok && a.Action == "close" && listErr != nil:
		return errorResult("close was sent to window %d %q, but UCU could not read %s's windows to confirm (%v)", t.win.ID, t.win.Title, t.app.Name, listErr)
	case !ok && a.Action == "close":
		note := "The window did not close."
		if snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0); err == nil {
			for _, n := range snap.Nodes {
				if n.Role == "AXSheet" {
					note = "The window is still open: the app asks about unsaved changes in the sheet below."
					break
				}
			}
		}
		return e.state(t, note, a.optsFor(session, true))
	case !ok:
		return errorResult("%s was accepted but the window did not change (the app may not allow it)", a.Action)
	case a.Action == "close":
		return Result{Text: fmt.Sprintf("Closed window %d %q of %s.", t.win.ID, t.win.Title, t.app.Name)}
	}
	note := fmt.Sprintf("Window %s done.", a.Action)
	if a.Action == "unminimize" && platform.Quiet(t.app.PID) {
		note += " Click its field before typing: it may not take keys until then."
	}
	return e.state(t, note, a.optsFor(session, true))
}

type menusArgs struct {
	App  string `json:"app"`
	Path string `json:"path"`
}

// listMenus shows an app's menu bar, or one menu, without opening anything.
func (e *Engine) listMenus(session string, a menusArgs) Result {
	app, err := resolveApp(a.App)
	if err != nil {
		return errorResult("%v", err)
	}
	path := menuPath(a.Path)
	if w, err := resolveWindow(app, ""); err == nil {
		platform.KeyWindow(app.PID, w.ID) // items listed as invoke_menu finds them (see invokeMenu)
	}
	items, err := platform.AXMenus(app.PID, path)
	if err != nil {
		return errorResult("%v", err)
	}
	var b strings.Builder
	if len(path) == 0 {
		fmt.Fprintf(&b, "Menus of %s (pass path to list one):\n", app.Name)
	} else {
		fmt.Fprintf(&b, "%s menu %s (invoke_menu takes these titles joined by >):\n", app.Name, strings.Join(path, " > "))
	}
	writeMenus(&b, items, 1)
	return Result{Text: b.String()}
}

func writeMenus(b *strings.Builder, items []platform.MenuItem, depth int) {
	for _, it := range items {
		if it.Separator {
			continue
		}
		b.WriteString(strings.Repeat("  ", depth) + it.Title)
		if it.Shortcut != "" {
			b.WriteString("  " + it.Shortcut)
		}
		if it.Disabled {
			b.WriteString("  (disabled)")
		}
		if it.Count > 0 && len(it.Items) == 0 {
			fmt.Fprintf(b, "  ▸ %d", it.Count)
		}
		b.WriteString("\n")
		writeMenus(b, it.Items, depth+1)
	}
}
