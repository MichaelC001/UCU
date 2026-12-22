package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"ucu/internal/browser"
	"ucu/internal/control"
	"ucu/internal/platform"
)

// Dialogs of web pages: alert, confirm and prompt, and the question whether to leave a page.
//
// Chrome shows them outside the page, in a small window of its own, and stops the page's
// script until they are answered: the extension gets no reply meanwhile and can neither see
// nor answer them without the debugger and its bar. So while a command waits for a page, its
// window is looked at (stalled), and an answer is the press of the dialog's button, from the
// background like a click in any window. What was measured, Chrome 154 on macOS, 2026-12-14:
//
//   - In the tab its window shows, alert, confirm and prompt open a window titled with the
//     page's host, and Chrome brings itself to the front for it (guardBrowser). They open and
//     can be answered while the window is minimized, too.
//   - In any other tab, in a window that was not the browser's last active one, and in a page
//     embedded from another site, they are not shown and are answered at once as if dismissed
//     (integrations/chrome/dialogs.js).
//   - The question before leaving shows for every tab, has no host in it, and the window
//     turns to the tab it is about; only a page the user has typed or clicked in asks it.
//
// On Windows the first three are drawn inside the browser's window (platform.DialogsInside).
// Finding and reading them is in webdialogfind.go.
//
// A dialog's text is the page's, and only reported.

// pageDialog is a dialog a page has open.
type pageDialog struct {
	kind    string // alert, confirm, prompt or leave
	text    string
	value   string // what a prompt's field holds
	buttons []string
	window  platform.Window // the one its elements are in: its own, or the browser's
	key     string          // which one it is inside the browser's window, "" for one with a window
	accept  platform.Node
	dismiss platform.Node // the same button, for an alert
	field   *platform.Node
}

func (d pageDialog) String() string {
	s := d.kind
	if d.kind == "leave" {
		s = "whether to leave the page"
	}
	s += fmt.Sprintf(" %q", clip(d.text, 500))
	if d.kind == "prompt" {
		s += fmt.Sprintf(", its field holding %q", clip(d.value, 100))
	}
	return s + fmt.Sprintf(" (buttons %s)", quoted(d.buttons))
}

// same is whether two readings are of one dialog.
func (d pageDialog) same(o pageDialog) bool {
	return d.window.ID == o.window.ID && d.key == o.key && d.text == o.text
}

func quoted(list []string) string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = fmt.Sprintf("%q", s)
	}
	return strings.Join(out, ", ")
}

// dialogError is a page that waits for the answer to its dialog.
type dialogError struct {
	tab    int
	dialog pageDialog
	// elsewhere is set when the page is on another site than the call was let into, one this
	// client may not use: the dialog is not told of then.
	elsewhere bool
	session   string
}

const howToAnswer = "Answer it with browser_dialog: accept or dismiss, with text for a prompt."

func (e *Engine) howToAnswer() string {
	if e.inProgram() {
		return "Answer it with t.accept() (or t.accept(\"text\") for a prompt) or t.dismiss()."
	}
	return howToAnswer
}

func (d *dialogError) errorFor(inProg bool) string {
	if d.elsewhere {
		if inProg {
			return fmt.Sprintf("tab %d is on another site now, whose page has a dialog open and waits. t.dialog() asks the user for that site, then tells what it says", d.tab)
		}
		return fmt.Sprintf("tab %d is on another site now, whose page has a dialog open and waits. browser_dialog asks the user for that site, then tells what it says", d.tab)
	}
	how := howToAnswer
	if inProg {
		how = "Answer it with t.accept() (or t.accept(\"text\") for a prompt) or t.dismiss()."
	}
	return fmt.Sprintf("the page of tab %d has a dialog open and waits: %s. %s", d.tab, d.dialog, how)
}

func (d *dialogError) Error() string { return d.errorFor(false) }

// heldDialog is a dialog an agent was told of, with the command it holds up.
type heldDialog struct {
	dialog pageDialog
	held   *browser.Held   // the action that led to it and waits for its answer, nil for none
	before browser.TabNow  // the tab before that action
	seen   time.Time       // when it was first looked at
	told   map[string]bool // the sessions it was described to
	asked  string          // the session that had the user agree to that action
	agreed string          // what they agreed to then: the label clicked
	step   webStep         // that action, when it was one of webAct
}

var webDialogs sync.Map // tab id -> *heldDialog

// webDialogsMu guards what is in the entries of webDialogs.
var webDialogsMu sync.Mutex

// rememberDialog keeps a dialog a session is told of. One that is there already stays with
// what it holds up.
func rememberDialog(d *dialogError) {
	webDialogsMu.Lock()
	defer webDialogsMu.Unlock()
	h := &heldDialog{dialog: d.dialog, seen: time.Now(), told: map[string]bool{}}
	if v, ok := webDialogs.Load(d.tab); ok {
		was := v.(*heldDialog)
		if was.dialog.same(d.dialog) {
			h.told, h.seen, h.asked, h.agreed = was.told, was.seen, was.asked, was.agreed
		}
		h.held, h.before, h.step = was.held, was.before, was.step
	}
	if !d.elsewhere {
		h.told[d.session] = true
	}
	webDialogs.Store(d.tab, h)
}

// hold keeps what err says is held up by a dialog, nil when err is something else. agreed is
// what the user agreed to of the action that led to it. That goes no further once they pause
// agents or shut them out of the site, even if they answer the dialog themselves.
func (e *Engine) hold(session string, err error, at browser.At, before browser.TabNow, agreed webAgreed) *heldDialog {
	var open *dialogError
	if !errors.As(err, &open) {
		return nil
	}
	h := &heldDialog{dialog: open.dialog, before: before, seen: time.Now(), told: map[string]bool{}}
	if !open.elsewhere {
		h.told[session] = true
		if agreed.asked {
			h.asked, h.agreed = session, agreed.label
		}
	}
	var held *browser.Held
	if errors.As(err, &held) {
		h.held = held
		held.ForgetWhen(func() bool {
			return e.ctl != nil && e.ctl.Paused() || at.ExpectOrigin != "" && !e.siteAllowed(session, at.ExpectOrigin)
		})
	}
	webDialogs.Store(at.TabID, h)
	return h
}

// dialogResult tells the agent of a dialog its action led to: what went before, then what
// the page asks.
func (e *Engine) dialogResult(session string, h *heldDialog, before string) Result {
	if !h.told[session] {
		if e.prog != nil {
			e.prog.web.did(webDone{})
		}
		if e.inProgram() {
			return errorResult("%s went to another site, which has a dialog open and waits. t.dialog() asks the user for that site, then tells what it says.", before)
		}
		return errorResult("%s went to another site, which has a dialog open and waits. browser_dialog asks the user for that site, then tells what it says.", before)
	}
	if e.prog != nil {
		e.prog.web.did(webDone{})
		e.prog.web.dialog = &h.dialog
	}
	return Result{Text: fmt.Sprintf("%s opened a dialog and waits for the answer: %s.\n%s", before, h.dialog, e.howToAnswer())}
}

// unseenNote tells of the dialogs Chrome answered by itself.
func unseenNote(dialogs []browser.Unseen, showing bool) string {
	var b strings.Builder
	for _, d := range dialogs {
		fmt.Fprintf(&b, "\nThe page opened a dialog that Chrome did not show: %s %q.", d.Kind, clip(d.Text, 300))
		if d.Kind != "alert" {
			b.WriteString(" Chrome answered it as if it had been dismissed, so what it asked about has probably not been done.")
		}
		if d.Kind == "alert" {
			continue
		}
		if showing {
			b.WriteString(" It shows none from a page embedded from another site, nor from a window other than the one the browser had in front last.")
		} else {
			b.WriteString(" It shows them only in the tab its window shows: to answer it yourself, show the tab with browser_show and do this step again.")
		}
	}
	return b.String()
}

// guardBrowser has the user's app back in front should a dialog bring the browser forward
// after an action in tab. What it returns is called once there is a dialog: when the user
// was in another window of the browser itself, that one is put back. before are the browser's
// windows now.
func (e *Engine) guardBrowser(tab browser.TabNow) (letBe func(pageDialog), before *browserWindows) {
	pid := e.Browser.PIDOf(tab.ID)
	if pid == 0 {
		return func(pageDialog) {}, nil
	}
	if wins, err := platform.DialogWindows(pid); err == nil {
		before = &browserWindows{map[uint32]bool{}}
		for _, w := range wins {
			before.ids[w.ID] = true
		}
	}
	v := browserWindow(pid, tab.Window)
	guardFocus(target{app: platform.App{PID: pid}, win: v.win})
	if !inFront(pid) {
		return func(pageDialog) {}, before
	}
	front := frontWindow(pid)
	return func(d pageDialog) {
		if front != 0 && front != v.win.ID && front != d.window.ID && frontWindow(pid) == d.window.ID {
			_ = platform.Activate(pid, front)
		}
	}, before
}

// frontWindow is the frontmost window of an app, 0 for none.
func frontWindow(pid int) uint32 {
	wins, _ := platform.DialogWindows(pid)
	wins = slices.DeleteFunc(wins, func(w platform.Window) bool { return !w.Onscreen || !usableWindow(w) })
	if len(wins) == 0 {
		return 0
	}
	return slices.MinFunc(wins, func(a, b platform.Window) int { return a.Order - b.Order }).ID
}

type webDialogArgs struct {
	TabID  flexInt `json:"tab_id"`
	Tab    flexTab `json:"tab"`
	Action string  `json:"action"`
	Text   *string `json:"text"`
}

// webDialog answers the dialog a tab's page has open, as the agent chose: the one it was
// told of, in the window that still shows the tab, on a site it may use.
func (e *Engine) webDialog(session string, a webDialogArgs) Result {
	if err := e.webReady(); err != nil {
		return errorResult("%v", err)
	}
	id := int(a.TabID)
	if id == 0 && strings.TrimSpace(string(a.Tab)) != "" {
		resolved, err := e.resolveTabName(session, a.Tab, strings.TrimSpace(a.Action) != "")
		if err != nil {
			return errorResult("%v", err)
		}
		id = resolved
	}
	tab, err := e.web(session).Tab(id)
	if err != nil {
		return errorResult("%v", err)
	}
	origin, err := e.approveFound(session, tab.Origin)
	if err != nil {
		return errorResult("%v", err)
	}
	at := browser.At{TabID: id, ExpectOrigin: origin}
	pid := e.Browser.PIDOf(id)
	v, found := webDialogs.Load(id)
	var d *pageDialog
	if tab.Active && (found || e.heldUp(at)) {
		d, _ = e.findDialog(session, tab, nil)
		if d == nil && e.heldUp(at) {
			return errorResult("The page of tab %d waits for something, and it cannot be told whether a dialog the browser shows is its own: nothing was pressed. Ask the user to answer it.", id)
		}
	}
	if d == nil {
		webDialogs.Delete(id)
		if e.inProgram() {
			return errorResult("No dialog is open in tab %d now; t.read() shows its page.", id)
		}
		return errorResult("No dialog is open in tab %d now; browser_read shows its page.", id)
	}
	if e.prog != nil {
		e.prog.web.dialog = d
	}
	h, _ := v.(*heldDialog)
	told := h != nil && h.told[session] && h.dialog.same(*d)
	if !told {
		rememberDialog(&dialogError{tab: id, dialog: *d, session: session})
		if a.Action != "" {
			return errorResult("Nothing was pressed: this dialog is not one you have seen. It is %s. %s", d, e.howToAnswer())
		}
	}
	button := d.dismiss
	switch strings.ToLower(strings.TrimSpace(a.Action)) {
	case "": // to look only
		return Result{Text: fmt.Sprintf("Tab %d has a dialog open: %s.\n%s", id, d, e.howToAnswer())}
	case "accept":
		button = d.accept
		// What the click was agreed to for is not asked again; anything else it leads to is.
		if h.asked != session || control.RiskyBeyond(h.agreed, d.text) {
			textKey := ""
			if a.Text != nil {
				textKey = textDigest(*a.Text)
			}
			scopeKey := fmt.Sprintf("dialog:%d\x00%d\x00%s\x00%s\x00%s", id, d.window.ID, tab.URL, d.text, textKey)
			if _, err := e.webAsk(session, at, d.text, fmt.Sprintf("accept %s in tab %d", d, id), scopeKey, tab.URL); err != nil {
				return errorResult("%v", err)
			}
		}
	case "dismiss":
	default:
		return errorResult("action must be accept or dismiss")
	}

	e.invalidateTab(id)
	in := platform.Target{PID: pid, Window: d.window.ID, Before: func() error { return e.dialogStands(session, id, origin, d) }}
	letBe, before := e.guardBrowser(tab)
	if a.Text != nil && d.field != nil && button.ID == d.accept.ID {
		if err := in.AXSetValue(d.field.ID, *a.Text); err != nil {
			return errorResult("The text could not be written, and nothing was pressed: %v", err)
		}
		if now, _ := e.findDialog(session, tab, nil); now == nil || now.value != strings.TrimSpace(*a.Text) {
			return errorResult("The dialog's field did not take the text, and nothing was pressed. Its window can be worked with the app tools: window %d of the browser.", d.window.ID)
		}
	}
	time.Sleep(time.Until(h.seen.Add(dialogTakes)))
	// A press that came too early for Chrome is passed over, and the dialog stands there as
	// before, with the page still held up; only then is it pressed once more. While the browser
	// is busy with the first, the dialog does not read.
	open := func() bool { return e.dialogOpen(session, at, tab, d) }
	for try := 1; ; try++ {
		if err := in.AXPerform(button.ID, "AXPress"); err != nil && open() {
			return errorResult("The button %q was not pressed: %v", button.Label, err)
		}
		if goes(open, dialogTakes+100*time.Millisecond) {
			break
		}
		if now, _ := e.findDialog(session, tab, nil); try == 1 && now != nil && now.same(*d) && enabled(now, button.ID) && e.heldUp(at) && open() {
			continue
		}
		if goes(open, 2*time.Second) {
			break
		}
		if e.inProgram() {
			return errorResult("%q was pressed, and the dialog still shows: whether the page has the answer is not known. Look again with t.dialog().", button.Label)
		}
		return errorResult("%q was pressed, and the dialog still shows: whether the page has the answer is not known. Look again with browser_dialog.", button.Label)
	}
	platform.BacksExplained(pid) // the dialog had Chrome come forward; the next one will again
	webDialogs.Delete(id)
	if e.prog != nil {
		e.prog.web.dialog = nil
	}
	return e.dialogAnswered(session, at, tab, h, d, button.ID == d.accept.ID, letBe, before, fmt.Sprintf("Pressed %q.", button.Label))
}

// dialogTakes is how long after it shows a dialog takes a press: Chrome passes over one
// within half a second of showing it, or of the press before (Chrome 154, 2026-12-14).
const dialogTakes = 600 * time.Millisecond

func enabled(d *pageDialog, button int) bool {
	return d.accept.ID == button && !d.accept.Disabled || d.dismiss.ID == button && !d.dismiss.Disabled
}

// heldUp is whether the page does not answer, as while it has a dialog open.
func (e *Engine) heldUp(at browser.At) bool {
	ctx, cancel := context.WithTimeout(e.ctx, 700*time.Millisecond)
	defer cancel()
	err := e.Browser.For(ctx, nil, nil).Probe(at)
	return err != nil && ctx.Err() != nil
}

// dialogStands is asked right before a button of a dialog is pressed: the tab still shows,
// on the site agreed to, in the window under the dialog, and the call may go on.
func (e *Engine) dialogStands(session string, tabID int, origin string, d *pageDialog) error {
	if err := e.ended(); err != nil {
		return err
	}
	if !e.siteAllowed(session, origin) {
		return errors.New("the user no longer lets agents use this site")
	}
	tab, err := e.web(session).Tab(tabID)
	if err != nil {
		return err
	}
	if !tab.Active || tab.Origin != origin {
		return errors.New("the tab no longer shows the page that asked")
	}
	now, _ := e.findDialog(session, tab, nil)
	if now == nil || !now.same(*d) {
		return errors.New("the dialog is not the one it was")
	}
	return nil
}

// dialogOpen is whether a dialog still waits. Its window may go out of sight without it
// having been answered, as with its desktop: then the page tells.
func (e *Engine) dialogOpen(session string, at browser.At, tab browser.TabNow, d *pageDialog) bool {
	if d.key != "" {
		inside, err := dialogsInside(e.Browser.PIDOf(at.TabID), d.window.ID)
		if err != nil {
			return e.heldUp(at)
		}
		return slices.ContainsFunc(inside, func(in insideDialog) bool { return in.key == d.key })
	}
	wins, err := platform.DialogWindows(e.Browser.PIDOf(at.TabID))
	if err != nil {
		return true
	}
	i := slices.IndexFunc(wins, func(w platform.Window) bool { return w.ID == d.window.ID })
	if i < 0 {
		return false
	}
	if wins[i].Onscreen {
		return true
	}
	if next, _ := e.findDialog(session, tab, nil); next != nil && next.window.ID != d.window.ID {
		return false
	}
	return e.heldUp(at)
}

// goes tells whether what is open is gone within d.
func goes(open func() bool, d time.Duration) bool {
	for end := time.Now().Add(d); ; time.Sleep(25 * time.Millisecond) {
		if !open() {
			return true
		}
		if !time.Now().Before(end) {
			return false
		}
	}
}

// dialogAnswered goes on with what the dialog held up, and reports the page.
func (e *Engine) dialogAnswered(session string, at browser.At, tab browser.TabNow, h *heldDialog, d *pageDialog, accepted bool, letBe func(pageDialog), before *browserWindows, note string) (result Result) {
	writes := h.step.kind == actType || h.step.kind == actSubmit
	if writes {
		defer func() { result.log = writeSummary("browser_dialog", result) }()
	}
	done := webDone{note: note, in: at}
	var went browser.Went
	// lost reports the answer as given, and the step as not known to be done.
	lost := func(why string) Result {
		if e.prog != nil {
			e.prog.web.did(done)
		}
		return errorResult("%s The step that led to the dialog %s: whether it was done is not known. Look at the page before doing it again.", note, why)
	}
	if h.held != nil && (d.kind != "leave" || accepted) {
		for end := time.Now().Add(20 * time.Second); ; {
			var r browser.Answer
			finished, err := h.held.Wait(250*time.Millisecond, &r)
			if finished {
				gone := browser.Code(err) == "stale_element" || browser.Code(err) == "no_result"
				switch {
				case err != nil && (writes || !gone): // a click is done once its page has gone on
					return lost("ended with: " + err.Error())
				case err == nil && writes:
					done = e.typed(int(h.step.element), r.Typed, h.step.kind == actSubmit)
					done.note, done.in = note+" "+done.note, at
				case err == nil:
					done.Acted, went = r.Acted, r.Went
				}
				break
			}
			if next := e.stalled(session, at, before); next != nil { // one dialog after another
				again := e.hold(session, next, at, h.before, webAgreed{})
				again.held, again.step = h.held, h.step
				letBe(again.dialog)
				return e.dialogResult(session, again, note+" Then the page")
			}
			if err := e.ended(); err != nil {
				h.held.Forget()
				return lost("was stopped, as " + err.Error())
			}
			if time.Now().After(end) {
				h.held.Forget()
				return lost("did not end in 20 seconds")
			}
		}
	} else if h.held != nil {
		h.held.Forget()
	}
	web := e.web(session)
	if d.kind == "leave" {
		_ = web.Settle(at)
		if h.before.ID == at.TabID && !h.before.Active && h.before.Shown != 0 {
			_ = web.ShowBack([]int{at.TabID}, h.before.Shown)
		}
	}
	now, err := web.Tab(at.TabID)
	switch {
	case browser.Code(err) == "no_tab":
		return Result{Text: note + fmt.Sprintf(" Tab %d is closed.", at.TabID)}
	case err != nil:
		return errorResult("%s What the page did then is not known: %v", note, err)
	case now.Origin == "":
		return Result{Text: note + fmt.Sprintf(" Tab %d shows no web page now.", at.TabID)}
	}
	if h.step.goes != "" && accepted {
		went.URL = now.URL // it may have gone on while the question stood
		if why := notThere(went, h.before.URL, h.step.goes); why != "" {
			return errorResult("%s %s", note, why)
		}
	}
	if at, _, err = e.tabAt(session, at.TabID); err != nil {
		return errorResult("%s %v", note, err)
	}
	return e.webAfter(session, at, now, done, letBe)
}
