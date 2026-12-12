package engine

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"ucu/internal/control"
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
			return control.Subject{ID: info.BundleID, Name: info.Name, Icon: info.Path}, "", true, nil
		}
		return control.Subject{ID: "browser", Name: l10n.T("Default Browser"), Icon: "globe"}, "", true, nil
	case spec == "" && how == byAppOrTitles:
		return control.WindowTitles, "", true, nil
	case spec == "": // pausing and the locked screen still apply; a tool that needs an app says so
		return s, "", false, nil
	}
	app, rerr := resolveApp(spec)
	if rerr == nil {
		pin = app.BundleID
		if _, numeric := strconv.Atoi(spec); numeric == nil || pin == "" {
			pin = strconv.Itoa(app.PID)
		}
		return control.Subject{ID: appKey(app), Name: app.Name, Icon: app.Path}, pin, true, nil
	}
	if info, found := platform.FindApp(spec); found { // before it runs: open_app, wait_for
		pin = info.BundleID
		if pin == "" {
			pin = info.Path
		}
		return control.Subject{ID: info.BundleID, Name: info.Name, Icon: info.Path}, pin, true, nil
	}
	return s, "", false, rerr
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
	switch verb {
	case "click":
		title = l10n.F("About to click “%[2]s” in %[1]s", t.app.Name, label)
	case "press":
		title = l10n.F("About to press “%[2]s” in %[1]s", t.app.Name, label)
	case "perform":
		title = l10n.F("About to perform “%[2]s” in %[1]s", t.app.Name, label)
	case "choose":
		title = l10n.F("About to choose “%[2]s” in %[1]s", t.app.Name, label)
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
