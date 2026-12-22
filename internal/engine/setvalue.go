package engine

import (
	"fmt"
	"strings"
	"time"

	"ucu/internal/platform"
)

type setValueArgs struct {
	appArgs
	Element flexInt `json:"element"`
	Target  string  `json:"target"`
	Value   string  `json:"value"`
}

func (e *Engine) setValue(session string, a setValueArgs) Result {
	t, err := e.inputTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	n, err := elementFor(t, a.Element, a.Target, "")
	if err == nil && n == nil {
		err = fmt.Errorf("pass element (an id from get_app_state) or target (its label)")
	}
	if err == nil && disabled(t, n) {
		err = fmt.Errorf("%s is disabled, so nothing was written", describeTarget(n, t))
	}
	if err == nil && secret(n) && (e.prog == nil || !platform.AXTakesWhole(t.app.PID, t.win.ID, n.ID)) {
		if e.inProgram() {
			err = fmt.Errorf("a password field accepts a value written directly and may stay empty, so nothing was written; use type(text, target)")
		} else {
			err = fmt.Errorf("a password field accepts a value written directly and may stay empty, so nothing was written; use type_text")
		}
	}
	if err != nil {
		return errorResult("%v", err)
	}
	if err := t.yield(n); err != nil {
		return errorResult("%v", err)
	}
	if err := e.confirmPayment(session, t, n); err != nil {
		return errorResult("%v", err)
	}
	t.presses = e.guardPresses(session, t, nil)
	if pick, ok := (pickKeys{t}).pick(n, a.Value); ok {
		return e.setByKeys(session, t, n, a, pick)
	}
	if e.prog != nil && e.prog.chooseOption && !n.Web {
		return e.setByKeys(session, t, n, a, func() error {
			return t.inputFor(n).AXChoose(n.ID, a.Value)
		})
	}
	if ownList(n) {
		return e.setByKeys(session, t, n, a, func() error { return chooseOwn(t, n, a.Value) })
	}
	t.others = notNamed(t, n)
	opt := a.optsFor(session, true)
	e.begin(t, 0, 0, false, &opt)
	e.moveCursor(session, n.X+n.W/2, n.Y+n.H/2, t.win.ID)
	noteEdit(t.app.PID)

	editRes := setSingleLineByEdit(t, n, a.Value)
	if editRes.err != nil {
		e.cursorFail(session)
		return errorResult("%v", editRes.err)
	}
	var docNote string
	var docMismatch bool
	if editRes.status == editNotAttempted {
		if err := checkUserTakeover(t); err != nil {
			e.cursorFail(session)
			return errorResult("%v; nothing was written", err)
		}
		pt := t.inputFor(n)
		prevBefore := pt.Before
		pt.Before = func() error {
			if err := checkUserTakeover(t); err != nil {
				return err
			}
			if prevBefore != nil {
				return prevBefore()
			}
			return nil
		}
		if err := pt.AXSetValue(n.ID, a.Value); err != nil {
			e.cursorFail(session)
			return errorResult("%v", err)
		}
		docNote, docMismatch = markDocumentEdited(t, n)
	}
	if editRes.status == editCommitted {
		// setSingleLineByEdit already verified the committed value and focus change.
		opt.actedAt = time.Now()
		if !opt.quiet {
			opt.retry = settleTime
		}
	} else {
		settleDirect(&opt)
	}
	note, partial := fmt.Sprintf("Set the value of %s.", describe(n, t, 0, 0)), ""
	switch editRes.status {
	case editCommitted:
		note = fmt.Sprintf("Set and committed the value of %s.", describe(n, t, 0, 0))
	case editUncertain:
		note = strings.TrimSpace(editRes.note)
		partial = note
		opt.verdict = "Result: not confirmed: " + note
	}
	if editRes.status != editCommitted && editRes.status != editUncertain && (e.prog == nil || !n.TextInput && !opt.quiet) { // of a text a program reads back what it wrote itself
		other, err := wroteValue(t, n, a.Value)
		if err != nil {
			e.cursorFail(session)
			return errorResult("%v", err)
		}
		note += other
		if other != "" && (n.Role == "AXPopUpButton" || !n.TextInput && strings.Contains(other, notRead)) {
			partial = note
			opt.verdict = "Result: not confirmed:" + other
		}
	}
	if docNote != "" {
		note += docNote
		if docMismatch && partial == "" {
			partial = strings.TrimSpace(docNote)
			opt.verdict = "Result: not confirmed:" + docNote
		}
	}
	if n.TextInput && editRes.status == editNotAttempted {
		note += " A direct value write may be ignored by " + platform.TypedInto + "; use type_text if the app does not react."
	}
	r := e.state(t, note, opt)
	r.Partial = strings.TrimSuffix(partial, ".")
	return r
}

const notRead = "could not be read back"

// wroteValue reads a control back after a value was written to it. One that holds what it
// held before, or another number, took nothing, though it may have answered that it did and
// the window changed elsewhere: a slider of a .NET window stayed at 0, "confirmed"
// (2026-12-13). A field may write what it took its own way, which other tells.
func wroteValue(t target, n *platform.Node, want string) (other string, err error) {
	for deadline := time.Now().Add(time.Second); ; time.Sleep(60 * time.Millisecond) {
		if t.ended != nil {
			if err := t.ended(); err != nil {
				return "", err
			}
		}
		now, err := seeNode(t, n.ID)
		if err != nil || now.Value == nil {
			if time.Now().Before(deadline) {
				continue
			}
			return " It " + notRead + ": see below whether it took the value before writing it again.", nil
		}
		if tookValue(*n, rawText(now.Value), want) {
			return "", nil
		}
		if time.Now().Before(deadline) {
			continue
		}
		shown := clip(asShown(now.Value), 60)
		if asShown(now.Value) != asShown(n.Value) && !numberRoles[n.Role] {
			return fmt.Sprintf(" It now shows %q.", shown), nil
		}
		if n.Web && asShown(now.Value) == asShown(n.Value) {
			// A covered window may tell of the write seconds late (Chrome, 2026-12-19): the
			// page held the value while its accessibility still read the old one.
			return " The page does not show it yet: read it before writing again.", nil
		}
		how := byHand(n)
		if n.TextInput {
			how = "type_text may do it."
		}
		return "", fmt.Errorf("%s did not take the written value: it was set to %q and holds %q. %s", describe(n, t, 0, 0), clip(want, 60), shown, how)
	}
}
