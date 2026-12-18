package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"ucu/internal/control"
	"ucu/internal/fileutil"
	"ucu/internal/l10n"
	"ucu/internal/platform"
)

var subjectFor = subjectOf // a variable for tests

var errFileBrowser = errors.New("to view a file: URL, specify a browser such as Chrome in app")

// subjectOf resolves which app (or the screen, or all window titles) a call will see or operate, and pins
// the app the call then operates: by bundle id, or by pid when that is what the agent
// passed or the app has none. The tool resolves only that, so a looser match at run time
// (a prefix, another app that started meanwhile) cannot land on an app nobody approved.
// ok is false for calls that touch no app's content; err says an app cannot be told.
func subjectOf(how admission, args json.RawMessage) (s control.Subject, pin string, ok bool, err error) {
	var a struct {
		App string `json:"app"`
		URL string `json:"url"`
	}
	_ = json.Unmarshal(args, &a)
	spec := strings.TrimSpace(a.App)
	file := how == byAppOrBrowser && localFileURL(a.URL)
	switch {
	case file && spec == "":
		return s, "", false, errFileBrowser
	case how == byScreen || how == byAppOrDesktop && isDesktop(spec): // for any other tool it is an app's name like another
		return control.Desktop, "", true, nil
	case spec == "" && how == byAppOrBrowser && browserPage(a.URL):
		return s, "", true, fmt.Errorf("%s is a page of the browser itself: name the browser in app to show it there", a.URL)
	case spec == "" && how == byAppOrBrowser:
		address := withScheme(a.URL)
		if info, found := platform.URLHandler(address); found {
			return subject(info), "", true, nil
		}
		if scheme, _, _ := strings.Cut(address, ":"); !strings.EqualFold(scheme, "http") && !strings.EqualFold(scheme, "https") {
			return s, "", false, fmt.Errorf("no registered handler found for %s links", scheme)
		}
		return control.Subject{ID: "browser", Name: l10n.T("Default Browser"), Icon: "globe"}, "", true, nil
	case spec == "" && how == byAppOrTitles:
		return control.WindowTitles, "", true, nil
	case spec == "": // pausing and the locked screen still apply; a tool that needs an app says so
		return s, "", false, nil
	}
	app, rerr := resolveApp(spec)
	itself := errors.New("ucu does not operate itself; the user opens its window from its icon in the " + platform.StatusArea)
	if rerr == nil {
		if ownApp(app.Path) { // named by its pid: it is not among the running apps
			return s, "", false, itself
		}
		if file && !slices.Contains(browserIDs, strings.ToLower(app.BundleID)) {
			return s, "", false, errFileBrowser
		}
		pin = app.BundleID
		if _, numeric := strconv.Atoi(spec); file || numeric == nil || pin == "" || !platform.AppIDUnique {
			pin = strconv.Itoa(app.PID)
		}
		return subject(platform.AppInfo{BundleID: app.BundleID, Name: app.Name, Path: app.Path}), pin, true, nil
	}
	if several := severalError(""); errors.As(rerr, &several) && how != byAppToOpen {
		return s, "", false, rerr // the user is not asked about a call that cannot run
	}
	if info, found := platform.FindApp(spec); found { // before it runs: open_app, wait_for
		if ownApp(info.Path) { // runs already, as this daemon, which is why it is not listed
			return s, "", false, itself
		}
		if file {
			if info.Document != "" || info.Path == "" || !slices.Contains(browserIDs, strings.ToLower(info.BundleID)) {
				return s, "", false, errFileBrowser
			}
			return subject(info), info.Path, true, nil
		}
		// The bundle id, where it finds the same app again; on Windows, where it is the
		// program's file name, it may find none or another one.
		pin = info.BundleID
		if again, ok := platform.FindApp(pin); pin == "" || !ok || again.Path != info.Path {
			pin = info.Path
		}
		if info.Document != "" { // a folder or document to open in the app
			pin = info.Document
		}
		return subject(info), pin, true, nil
	}
	if why := platform.NoAppFor(spec); why != "" {
		return s, "", false, errors.New(why)
	}
	if _, err := strconv.Atoi(spec); err != nil { // "not running; open_app starts it" would send open_app round
		apps, _ := platform.Apps()
		rerr = fmt.Errorf("no app named %q is running or installed. %s", spec, runningNow(apps))
	}
	return s, "", false, rerr
}

// byWindowTitle has a call that names a window as its app name that window's app, as the user
// speaks of either. An app of that name comes first, running or not. A part of a title will do
// only for a look, whose answer says which window it was. named is that title, "" for a call that
// stays as it was.
func (e *Engine) byWindowTitle(session string, args json.RawMessage, byPart bool) (found json.RawMessage, named string) {
	var a struct{ App, Window string }
	if _ = json.Unmarshal(args, &a); strings.TrimSpace(a.App) == "" {
		return args, ""
	}
	var several severalError
	if _, err := resolveApp(a.App); err == nil || errors.As(err, &several) {
		return args, ""
	}
	if _, err := strconv.Atoi(strings.TrimSpace(a.App)); err == nil {
		return args, ""
	}
	if _, installed := platform.FindApp(a.App); installed {
		return args, ""
	}
	pid, window := windowCalled(a.App, byPart, func(app platform.App) bool { return !e.ctl.Refused(session, appKey(app)) })
	if pid == 0 {
		return args, ""
	}
	args = withArg(args, "app", strconv.Itoa(pid))
	if a.Window == "" {
		args = withArg(args, "window", strconv.Itoa(int(window)))
	}
	return args, a.App
}

// windowCalled is the window of that title, or the only one with it as a part; 0 when none or
// several apps have one. Of one app's windows it is the front one.
func windowCalled(title string, byPart bool, allowed func(platform.App) bool) (pid int, window uint32) {
	apps, err := titleApps()
	if err != nil {
		return 0, 0
	}
	all := map[int][]platform.Window{}
	for _, app := range apps {
		if allowed(app) {
			if wins, err := windowsOf(app.PID); err == nil {
				all[app.PID] = wins
			}
		}
	}
	title = strings.ToLower(strings.TrimSpace(title))
	for _, fits := range []func(string) bool{
		func(s string) bool { return s == title },
		func(s string) bool { return byPart && len([]rune(title)) > 1 && strings.Contains(s, title) },
	} {
		apps := 0
		for of, wins := range all {
			for _, w := range wins {
				if usableWindow(w) && fits(strings.ToLower(w.Title)) {
					apps++
					pid, window = of, w.ID
					break
				}
			}
		}
		if apps > 0 {
			if apps > 1 {
				return 0, 0
			}
			return pid, window
		}
	}
	return 0, 0
}

var titleApps = platform.Apps // a variable for tests

// subject is an app as the user is asked about it.
func subject(a platform.AppInfo) control.Subject {
	s := control.Subject{ID: platform.Identity(a.BundleID, a.Path), Name: platform.UserName(a.Path, a.Name), Icon: a.Path}
	s.Folder = func() string {
		apps, _ := platform.Apps()
		for _, o := range apps {
			if o.Path != a.Path && platform.UserName(o.Path, o.Name) == s.Name && platform.Identity(o.BundleID, o.Path) != s.ID {
				return filepath.Dir(a.Path)
			}
		}
		return ""
	}
	return s
}

// admitOpened asks about the app a launch led to when it is not the one the user was asked
// about: a program can start another, and one may have been running under the same name.
func (e *Engine) admitOpened(session string, a platform.App) error {
	if e.ctl == nil {
		return nil
	}
	return e.heard(time.Now(), e.ctl.Approve(e.ctx, session, e.clientOf(session), subject(platform.AppInfo{BundleID: a.BundleID, Name: a.Name, Path: a.Path})))
}

// ownApp reports whether path is UCU's own program or app.
func ownApp(path string) bool {
	exe, err := fileutil.Executable()
	if err != nil {
		return false
	}
	dir, inApp := fileutil.AppBundle(exe)
	return path == exe || inApp && (path == dir || strings.EqualFold(filepath.Dir(path), dir))
}

// withApp is the arguments with the app the call was approved for.
func withApp(args json.RawMessage, app string) json.RawMessage {
	if app == "" {
		return args
	}
	return withArg(args, "app", app)
}

func withArg(args json.RawMessage, name, value string) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(args, &m) != nil {
		return args
	}
	m[name], _ = json.Marshal(value)
	b, err := json.Marshal(m)
	if err != nil {
		return args
	}
	return b
}

// admit applies the user's controls before a call: pausing, a locked screen, and the
// approval of the app for this client. It runs before the app's turn is taken, so a
// prompt waiting for the user holds up nothing. It returns the lock key of the app the
// call touches ("" for calls that touch none) and the arguments to run the call with.
func (e *Engine) admit(session, client string, tool ToolSpec, args json.RawMessage) (string, json.RawMessage, error) {
	if tool.admitBy == bySelf {
		return "", args, nil
	}
	if tool.admitBy == byAppOrBrowser {
		var a urlArgs
		if json.Unmarshal(args, &a) == nil {
			if err := checkURLScheme(a.URL); err != nil {
				return "", args, err
			}
			if localFileURL(a.URL) {
				a.URL = strings.TrimSpace(a.URL)
				a.Through = false
				args, _ = json.Marshal(a)
			} else if applicationLink(a.URL) {
				args, _ = json.Marshal(map[string]string{"url": a.URL})
			} else if e.throughExtension(a) {
				args, err := json.Marshal(map[string]any{"app": a.App, "url": a.URL, "new_tab": a.NewTab, "through_extension": true})
				return "", args, err
			}
		}
	}
	title := ""
	if tool.admitBy == byApp && e.ctl != nil {
		args, title = e.byWindowTitle(session, args, tool.Name == "get_app_state")
	}
	s, pin, ok, err := subjectFor(tool.admitBy, args)
	if err != nil && tool.admitBy == byAppOrBrowser {
		return "", args, err
	}
	if e.ctl == nil {
		return s.ID, args, nil
	}
	if rerr := e.ctl.Ready(); rerr != nil {
		return "", args, rerr
	}
	if err != nil || !ok {
		return "", args, err
	}
	asked := time.Now()
	err = e.ctl.Approve(e.ctx, session, client, s)
	if err != nil && title != "" && !errors.Is(err, control.ErrPaused) && e.ctx.Err() == nil {
		// Which app has a window of that title is the user's to tell, and they have not.
		err = fmt.Errorf("no app named %q is running or installed, and the user has not let you look for a window of that name; ask them in the conversation which app it is", clip(title, 60))
	}
	if err := e.heard(asked, err); err != nil {
		return s.ID, args, err
	}
	e.using.Store(&appUse{session, s.ID, s.Name})
	e.ctl.Working(session, client, s, tool.Name)
	return s.ID, withApp(args, pin), nil
}

// aside lets other calls have an app while this one waits for the user, and gives a way
// back that takes the app again and reports whether any call had it meanwhile. nil when
// this call does not hold the app's turn.
func (e *Engine) aside(session string, t target) control.Aside {
	// Reacquiring the app while holding the foreground would invert the lock order.
	if e.inFront.Load() {
		return nil
	}
	turn := e.turnOf(appKey(t.app))
	turn.mu.Lock()
	held := turn.holder == session
	turn.mu.Unlock()
	if !held {
		return nil
	}
	return func() func() bool {
		turn.mu.Lock()
		taken := turn.taken
		turn.mu.Unlock()
		turn.give()
		return func() bool {
			turn.take(context.Background(), session) // its call gives it back in any case
			turn.mu.Lock()
			defer turn.mu.Unlock()
			return turn.taken == taken+1
		}
	}
}

var (
	webURLOf         = platform.AXWebURL                           // a variable for tests
	webURLsOf        = platform.AXWebURLs                          // a variable for tests
	askPaymentScoped = (*control.Controller).ConfirmPaymentScoped // a variable for tests
)

func appPlace(app platform.App) string {
	if id := appKey(app); id != "" {
		return "app:" + id
	}
	return ""
}

func desktopOf(app platform.App) string {
	if id := appKey(app); id != "" {
		return "desktop:" + id
	}
	return ""
}

func webOf(app platform.App) string {
	if id := appKey(app); id != "" {
		return "web:" + id
	}
	return ""
}

func nonEmpty(items ...string) []string {
	var out []string
	for _, s := range items {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func windowPlace(t target) string {
	if id := appKey(t.app); id != "" {
		if t.win.ID != 0 {
			return fmt.Sprintf("app:%s:%d", id, t.win.ID)
		}
		return "app:" + id
	}
	return ""
}

func tabPlace(tabID int) string {
	return fmt.Sprintf("tab:%d", tabID)
}

func webURLsFor(pid int, wid uint32, id int) []string {
	urls := webURLsOf(pid, wid, id)
	if len(urls) == 0 {
		if u := webURLOf(pid, wid, id); u != "" {
			urls = []string{u}
		}
	}
	return urls
}

func riskyScope(t target, verb, label string, node *platform.Node, detail string) (string, control.RiskyScope) {
	var subjects []string
	if id := appKey(t.app); id != "" {
		subjects = []string{id}
	}
	shown := clip(label, 40)
	if verb == "choose" && detail != "" {
		shown = clip(detail, 80)
	}
	what := fmt.Sprintf("%s %q", verb, shown)
	if node != nil && node.ID != 0 {
		what += fmt.Sprintf(", element %d", node.ID)
	}
	if t.win.ID != 0 {
		what += fmt.Sprintf(" of window %d", t.win.ID)
		if t.win.Title != "" {
			what += fmt.Sprintf(" %q", clip(t.win.Title, 60))
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\x00%s\x00%s\x00%d\x00%s", verb, label, detail, t.win.ID, t.win.Title)
	if node != nil {
		page := ""
		if node.Web {
			page = strings.Join(webURLsFor(t.app.PID, t.win.ID, node.ID), "|")
		}
		fmt.Fprintf(&b, "\x00%d\x00%d\x00%s\x00%s\x00%s", node.ID, node.Window, node.Role, node.Sub, page)
	}
	return what, control.RiskyScope{Subjects: subjects, Key: b.String(), Places: nonEmpty(windowPlace(t), webOf(t.app))}
}

// confirmRisky asks before a click, action or menu command whose label names something
// hard to undo (delete, send, buy); the user has 2 seconds to cancel.
// verb is "click", "press", "perform", "choose", "drag", "drag to" or "drop".
func (e *Engine) confirmRisky(session string, t target, verb, label string, node *platform.Node, detail string) error {
	return e.confirmRiskyWith(session, t, verb, label, node, detail, nil, nil)
}

// confirmRiskyWith is confirmRisky with additional subjects and mutation places bound to the
// same confirmation (used by cross-window and cross-app drag so mutating or denying either
// endpoint withdraws the card and invalidates stored approvals).
func (e *Engine) confirmRiskyWith(session string, t target, verb, label string, node *platform.Node, detail string, extraSubjects, extraPlaces []string) error {
	if e.ctl == nil || !control.Risky(label) {
		return nil
	}
	rawLabel := label
	label = clip(label, 40)
	var title string
	app := platform.UserName(t.app.Path, t.app.Name)
	switch verb {
	case "click":
		title = l10n.F("About to click “%[2]s” in %[1]s", app, label)
	case "press":
		title = l10n.F("About to press “%[2]s” in %[1]s", app, label)
	case "perform":
		title = l10n.F("About to perform “%[2]s” in %[1]s", app, label)
	case "choose":
		title = l10n.F("About to choose “%[2]s” in %[1]s", app, label)
	case "drag":
		title = l10n.F("About to drag “%[2]s” in %[1]s", app, label)
	case "drag to":
		title = l10n.F("About to drag to “%[2]s” in %[1]s", app, label)
	case "drop":
		title = l10n.F("About to drop onto “%[2]s” in %[1]s", app, label)
	}
	what, scope := riskyScope(t, verb, rawLabel, node, detail)
	scope.Subjects = nonEmpty(append(scope.Subjects, extraSubjects...)...)
	scope.Places = nonEmpty(append(scope.Places, extraPlaces...)...)
	return e.goAhead(session, t, time.Now(), askRisky(e.ctl, e.ctx, session, e.clientOf(session), title, what, t.app.Path, scope, e.aside(session, t)))
}

// goAhead is heard for an action that had set its app aside for the answer, and has it again.
func (e *Engine) goAhead(session string, t target, start time.Time, answer error) error {
	if err := e.heard(start, answer); err != nil {
		return err
	}
	return e.stillAllowed(session, appKey(t.app), t.app.Name)
}

// confirmPayment asks before acting inside a web page (or any ancestor page in its frame
// chain) that looks like checkout or payment.
func (e *Engine) confirmPayment(session string, t target, n *platform.Node) error {
	return e.confirmPaymentWith(session, t, n, nil, nil, "", false)
}

// confirmPaymentWith checks every web page URL in n's ancestor chain (and, when allPages is
// true, every AXWebArea in t's window), binding the confirmation to t and extraSubjects. When
// places or scopeKey is provided (cross-window drag), uses ConfirmPaymentScoped so mutating
// either endpoint withdraws open cards and invalidates stored approvals.
func (e *Engine) confirmPaymentWith(session string, t target, n *platform.Node, extraSubjects, places []string, scopeKey string, allPages bool) error {
	if e.ctl == nil {
		return nil
	}
	var urls []string
	addURLs := func(list []string) {
		for _, u := range list {
			if u != "" && !slices.Contains(urls, u) {
				urls = append(urls, u)
			}
		}
	}
	if n != nil && n.Web {
		addURLs(webURLsFor(t.app.PID, t.win.ID, n.ID))
	}
	if allPages {
		for _, p := range pagesOf(t) {
			addURLs(webURLsFor(t.app.PID, t.win.ID, p.ID))
		}
	}
	if len(urls) == 0 {
		return nil
	}
	subjects := nonEmpty(append([]string{appKey(t.app)}, extraSubjects...)...)
	scopedPlaces := nonEmpty(places...)
	seen := map[string]bool{}
	for _, addr := range urls {
		if !control.PaymentPage(addr) {
			continue
		}
		page := addr
		if u, err := url.Parse(addr); err == nil {
			page = u.Host + u.Path
		}
		if seen[page] {
			continue
		}
		seen[page] = true
		var err error
		if len(scopedPlaces) > 0 || scopeKey != "" {
			err = askPaymentScoped(e.ctl, e.ctx, session, e.clientOf(session), page, t.app.Path,
				control.RiskyScope{Subjects: subjects, Key: scopeKey, Places: scopedPlaces}, e.aside(session, t))
		} else {
			err = e.ctl.ConfirmPayment(e.ctx, session, e.clientOf(session), page, t.app.Path, subjects, e.aside(session, t))
		}
		if err := e.goAhead(session, t, time.Now(), err); err != nil {
			return err
		}
	}
	return nil
}
