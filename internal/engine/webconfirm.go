package engine

import (
	"fmt"
	"net/url"
	"strconv"

	"ucu/internal/browser"
	"ucu/internal/control"
	"ucu/internal/l10n"
)

// webConfirm asks the user before a click or typing in a tab, as before one in an app
// (gate.go): a click on an element whose name says it is hard to undo (delete, send,
// buy), and any click or typing on a page that looks like checkout or payment. address
// is the tab's; the element's name is read from the page.
func (e *Engine) webConfirm(session string, at browser.At, address string, element int, click bool) error {
	if e.ctl == nil {
		return nil
	}
	name := ""
	if click {
		var err error
		if name, err = e.Browser.Name(at, element); err != nil {
			return err
		}
	}
	label, page := webRisk(name, address)
	if label == "" && page == "" {
		return nil
	}
	s, _ := siteOf(at.ExpectOrigin)
	client, badge := e.clientOf(session), e.browserPath()
	if label != "" {
		title := l10n.F("About to click “%[2]s” in %[1]s", s.name(), label)
		if err := e.ctl.ConfirmRisky(e.ctx, session, client, title, fmt.Sprintf("click %q", label), badge, nil); err != nil {
			return err
		}
	}
	if page != "" {
		return e.ctl.ConfirmPayment(e.ctx, session, client, page, badge, nil)
	}
	return nil
}

// webRisk is what an action in a tab needs confirmed: the label of a click on an element
// named for something hard to undo, and the page (host and path) when its address looks
// like checkout or payment. name is "" for typing.
func webRisk(name, address string) (label, page string) {
	if control.Risky(name) {
		label = clip(name, 40)
	}
	if control.PaymentPage(address) {
		page = address
		if u, err := url.Parse(address); err == nil {
			page = u.Host + u.Path
		}
	}
	return label, page
}

// browserPath is the browser's app, shown in the corner of a confirmation; "" when unknown.
func (e *Engine) browserPath() string {
	pid := e.Browser.PID()
	if pid == 0 {
		return ""
	}
	app, err := resolveApp(strconv.Itoa(pid))
	if err != nil {
		return ""
	}
	return app.Path
}
