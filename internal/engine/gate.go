package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"ucu/internal/control"
	"ucu/internal/fileutil"
	"ucu/internal/l10n"
	"ucu/internal/platform"
)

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
	switch {
	case how == byScreen || isDesktop(spec):
		return control.Desktop, "", true, nil
	case spec == "" && how == byAppOrBrowser:
		if info, found := platform.URLHandler(withScheme(a.URL)); found {
			return subject(info), "", true, nil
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
		pin = app.BundleID
		if _, numeric := strconv.Atoi(spec); numeric == nil || pin == "" || !platform.AppIDUnique {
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
	return e.ctl.Approve(e.ctx, session, e.clientOf(session), subject(platform.AppInfo{BundleID: a.BundleID, Name: a.Name, Path: a.Path}))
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
	var m map[string]json.RawMessage
	if app == "" || json.Unmarshal(args, &m) != nil {
		return args
	}
	m["app"], _ = json.Marshal(app)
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
	s, pin, ok, err := subjectOf(tool.admitBy, args)
	if e.ctl == nil {
		return s.ID, args, nil
	}
	if rerr := e.ctl.Ready(); rerr != nil {
		return "", args, rerr
	}
	if err != nil || !ok {
		return "", args, err
	}
	if err := e.ctl.Approve(e.ctx, session, client, s); err != nil {
		return s.ID, args, err
	}
	e.ctl.Working(session, client, s, tool.Name)
	return s.ID, withApp(args, pin), nil
}

// aside lets other calls have an app while this one waits for the user, and gives a way
// back that takes the app again and reports whether any call had it meanwhile. nil when
// this call does not hold the app's turn.
func (e *Engine) aside(session string, t target) control.Aside {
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
			turn.take(session)
			turn.mu.Lock()
			defer turn.mu.Unlock()
			return turn.taken == taken+1
		}
	}
}

// confirmRisky asks before a click, action or menu command whose label names something
// hard to undo (delete, send, buy); the user has 2 seconds to cancel.
// verb is "click", "press", "perform" or "choose" (a menu item).
func (e *Engine) confirmRisky(session string, t target, verb, label string) error {
	if e.ctl == nil || !control.Risky(label) {
		return nil
	}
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
	}
	return e.ctl.ConfirmRisky(e.ctx, session, e.clientOf(session), title, fmt.Sprintf("%s %q", verb, label), t.app.Path, e.aside(session, t))
}

// confirmPayment asks before acting inside a web page that looks like checkout or payment.
func (e *Engine) confirmPayment(session string, t target, n *platform.Node) error {
	if e.ctl == nil || n == nil || !n.Web {
		return nil
	}
	addr := platform.AXWebURL(t.app.PID, t.win.ID, n.ID)
	if !control.PaymentPage(addr) {
		return nil
	}
	page := addr
	if u, err := url.Parse(addr); err == nil {
		page = u.Host + u.Path
	}
	return e.ctl.ConfirmPayment(e.ctx, session, e.clientOf(session), page, t.app.Path, e.aside(session, t))
}
