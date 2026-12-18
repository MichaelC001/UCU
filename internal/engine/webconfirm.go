package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"time"

	"ucu/internal/browser"
	"ucu/internal/control"
	"ucu/internal/l10n"
	"ucu/internal/platform"
)

func textDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// webAgreed is what the user was asked about one action: whether at all, and the label of what
// is hard to undo, "" for none.
type webAgreed struct {
	asked bool
	label string
}

// webConfirm asks the user before a click or typing in a tab, as before one in an app
// (gate.go): a click on an element whose name says it is hard to undo (delete, send, buy),
// Return in a field whose form such a button sends, and any click or typing on a page that
// looks like checkout or payment. What was judged goes with the command (At.Expect). Should
// the page have made another thing of the element by then, it is judged anew (again), unless
// the user was asked: their answer is for the element as they saw it, in its row, on that page.
func (e *Engine) webConfirm(session string, at *browser.At, tab browser.TabNow, element int, kind webAction, detail string) (agreed webAgreed, err error) {
	is, err := e.web(session).Subject(*at, element)
	if err != nil {
		return agreed, err
	}
	name := ""
	switch kind {
	case actClick:
		name = is.Name
	case actSubmit:
		name = is.Submit
	}
	about := ""
	if is.About != nil {
		about = *is.About
	}
	// A go-ahead given while the user was away lets one retry of just this through.
	what := fmt.Sprintf("click %q, element %d of tab %d, on %s", clip(name, 40), element, at.TabID, is.URL)
	if about != "" {
		what += fmt.Sprintf(" in %q", clip(about, 120))
	}
	scopeKey := fmt.Sprintf("tab:%d\x00%d\x00%d\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s",
		at.TabID, element, kind, at.DocumentID, name, is.URL, about, is.To, is.SubmitTo, detail)
	addresses := append([]string{tab.URL, is.URL}, at.FrameURLs...)
	agreed, err = e.webAskVerb(session, *at, "click", name, what, scopeKey, addresses...)
	if !agreed.asked {
		is.About = nil
	}
	at.Expect = &is
	return agreed, err
}

func webSubjects(at browser.At) []string {
	var out []string
	add := func(raw string) {
		if s, ok := siteOf(raw); ok {
			id := control.SitePrefix + s.origin
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	add(at.ExpectOrigin)
	for _, site := range at.Sites {
		add(site)
	}
	return out
}

// webConfirmDrag confirms both the dragged element and, when given, the drop target.
// at.Expect binds from and at.ExpectTo binds to, so the extension rejects stale/renamed targets.
func (e *Engine) webConfirmDrag(session string, at *browser.At, tab browser.TabNow, from, to int, detail string) (agreed webAgreed, err error) {
	fromSub, err := e.web(session).Subject(*at, from)
	if err != nil {
		return agreed, err
	}
	fromAbout := ""
	if fromSub.About != nil {
		fromAbout = *fromSub.About
	}
	what := fmt.Sprintf("drag %q, element %d of tab %d, on %s", clip(fromSub.Name, 40), from, at.TabID, fromSub.URL)
	if fromAbout != "" {
		what += fmt.Sprintf(" in %q", clip(fromAbout, 120))
	}
	fromKey := fmt.Sprintf("drag:%d\x00%d\x00%d\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s",
		at.TabID, from, to, at.DocumentID, fromSub.Name, fromSub.URL, fromAbout, fromSub.To, fromSub.SubmitTo, detail)
	addresses := append([]string{tab.URL, fromSub.URL}, at.FrameURLs...)
	agreed, err = e.webAskVerb(session, *at, "drag", fromSub.Name, what, fromKey, addresses...)
	if !agreed.asked {
		fromSub.About = nil
	}
	at.Expect = &fromSub
	at.ExpectTo = nil
	if err != nil || to == 0 {
		return agreed, err
	}
	toSub, err := e.web(session).Subject(*at, to)
	if err != nil {
		return agreed, err
	}
	toAbout := ""
	if toSub.About != nil {
		toAbout = *toSub.About
	}
	toWhat := fmt.Sprintf("drag to %q, element %d of tab %d, on %s", clip(toSub.Name, 40), to, at.TabID, toSub.URL)
	if toAbout != "" {
		toWhat += fmt.Sprintf(" in %q", clip(toAbout, 120))
	}
	toKey := fmt.Sprintf("dragto:%d\x00%d\x00%d\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s",
		at.TabID, from, to, at.DocumentID, toSub.Name, toSub.URL, toAbout, toSub.To, toSub.SubmitTo, detail)
	toAgreed, err := e.webAskVerb(session, *at, "drag to", toSub.Name, toWhat, toKey, toSub.URL)
	if !toAgreed.asked {
		toSub.About = nil
	}
	at.ExpectTo = &toSub
	agreed = mergeAgreed(agreed, toAgreed)
	return agreed, err
}

// webConfirmDrop confirms the actual element lying under the resolved drop point (for drags
// with dx/dy offsets, or where another element sits at the drop coordinates).
func (e *Engine) webConfirmDrop(session string, at browser.At, tab browser.TabNow, drop *browser.Subject, detail string) (webAgreed, error) {
	if drop == nil {
		return webAgreed{}, nil
	}
	dropAbout := ""
	if drop.About != nil {
		dropAbout = *drop.About
	}
	what := fmt.Sprintf("drag to %q on %s", clip(drop.Name, 40), drop.URL)
	if dropAbout != "" {
		what += fmt.Sprintf(" in %q", clip(dropAbout, 120))
	}
	dropKey := fmt.Sprintf("drop:%d\x00%d\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s",
		at.TabID, drop.DropID, at.DocumentID, drop.Name, drop.URL, dropAbout, drop.To, drop.SubmitTo, detail)
	return e.webAskVerb(session, at, "drag to", drop.Name, what, dropKey, drop.URL)
}

func mergeAgreed(a, b webAgreed) webAgreed {
	if !b.asked {
		return a
	}
	a.asked = true
	if b.label != "" {
		if a.label != "" {
			a.label += " " + b.label
		} else {
			a.label = b.label
		}
	}
	return a
}

// again is whether an action that failed as its element had turned into something else is
// judged anew: not often, not once the user was asked, and not with a password that may show in
// what its field has become.
func (a webAgreed) again(err error, is *browser.Subject, try int) bool {
	return browser.Code(err) == browser.Changed && !a.asked && try < 3 && (is == nil || is.Kind != "password")
}

var (
	askRisky        = (*control.Controller).ConfirmRisky    // a variable for tests
	invalidateRisky = (*control.Controller).InvalidateRisky // a variable for tests
)

// webAsk asks for what is known: the name of what is to be clicked, "" for none, what that is
// in the agent's words, and the addresses of the tab and of the document that is in.
func (e *Engine) webAsk(session string, at browser.At, name, what, scopeKey string, addresses ...string) (agreed webAgreed, err error) {
	return e.webAskVerb(session, at, "click", name, what, scopeKey, addresses...)
}

func (e *Engine) webAskVerb(session string, at browser.At, verb, name, what, scopeKey string, addresses ...string) (agreed webAgreed, err error) {
	if e.ctl == nil {
		return agreed, nil
	}
	s, _ := siteOf(at.ExpectOrigin)
	subjects := webSubjects(at)
	bapp := browserAppOf(e, at.TabID)
	client, badge := e.clientOf(session), bapp.Path
	if label, _ := webRisk(name, ""); label != "" {
		agreed = webAgreed{true, name}
		var title string
		switch verb {
		case "drag":
			title = l10n.F("About to drag “%[2]s” in %[1]s", s.name(), label)
		case "drag to":
			title = l10n.F("About to drag to “%[2]s” in %[1]s", s.name(), label)
		default:
			title = l10n.F("About to click “%[2]s” in %[1]s", s.name(), label)
		}
		scope := control.RiskyScope{Subjects: subjects, Key: scopeKey, Places: nonEmpty(tabPlace(at.TabID), desktopOf(bapp))}
		if err := e.heard(time.Now(), askRisky(e.ctl, e.ctx, session, client, title, what, badge, scope, nil)); err != nil {
			return agreed, err
		}
	}
	seen := map[string]bool{}
	for _, address := range addresses {
		if _, page := webRisk("", address); page != "" && !seen[page] {
			seen[page] = true
			agreed.asked = true
			if err := e.heard(time.Now(), e.ctl.ConfirmPayment(e.ctx, session, client, page, badge, subjects, nil)); err != nil {
				return agreed, err
			}
		}
	}
	return agreed, nil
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

var browserAppOf = (*Engine).browserApp // a variable for tests

// browserApp resolves the browser application owning tab, or zero App when unknown.
func (e *Engine) browserApp(tab int) platform.App {
	pid := e.Browser.PIDOf(tab)
	if pid == 0 {
		return platform.App{}
	}
	app, err := resolveApp(strconv.Itoa(pid))
	if err != nil {
		return platform.App{}
	}
	return app
}

// invalidateTab invalidates risky approvals for tab and any desktop risky approvals in the
// browser hosting tab, so alternating web and desktop mutations cannot reuse stale grants.
func (e *Engine) invalidateTab(tab int) {
	if e.ctl == nil {
		return
	}
	invalidateRisky(e.ctl, tabPlace(tab), webOf(browserAppOf(e, tab)))
}
