package control

import (
	"errors"
	"slices"
	"time"

	"ucu/internal/platform"
)

// Carrying out an answer on a system dialog: pressing its buttons, filling its password
// and seeing whether it took it.

// answerSystem carries out what a subscriber answered, on the dialog.
func (c *Controller) answerSystem(r *pending, a Answer) (AnswerResult, error) {
	c.mu.Lock()
	sr, s := r.sys, r.sys.seen
	if r.ended || s.gone {
		c.mu.Unlock()
		return AnswerResult{}, ErrExpired
	}
	var act *sysAction
	for i := range sr.acts {
		if sr.acts[i].ID == a.Action {
			act = &sr.acts[i]
		}
	}
	if act == nil || (act.Password && a.Password == "") {
		c.mu.Unlock()
		return AnswerResult{}, ErrInvalid
	}
	if s.answering() { // one answer at a time: real keys of two would run together
		c.mu.Unlock()
		return AnswerResult{}, ErrBusy
	}
	sr.busy, r.answered, r.saveErr = true, a.Action, nil
	d, rule, requesterPID := s.dialog, Rule{s.path, dialogText(s.dialog)}, s.origin.PID
	if c.autoDialogs == nil {
		c.autoDialogs = map[uint32]*sysAuto{}
	}
	auto := c.autoDialogs[d.Window]
	if auto == nil || auto.pid != d.PID {
		auto = &sysAuto{pid: d.PID, hosted: d.Hosted}
		c.autoDialogs[d.Window] = auto
	}
	auto.filling = true
	c.mu.Unlock()
	outcome, sent := fillAccepted, true
	if act.Password {
		outcome, sent = c.fillDialog(d, act.press, a.Password, rule.Path, requesterPID, a.Action == "always")
	} else if !c.pressed(d, act.press) {
		outcome, sent = fillUnknown, false
	}
	var now platform.SysDialog
	stillThere := false
	if sent && (outcome == fillRejected || outcome == fillUnknown) {
		now, stillThere = c.currentDialog(d) // reads it again, so not under c.mu
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	sr.busy = false
	if cur := c.autoDialogs[d.Window]; cur != nil && cur.pid == d.PID {
		cur.filling = false
		if sent {
			cur.tried = true
			switch outcome {
			case fillAccepted:
				cur.claimed = time.Now()
			case fillRejected:
				cur.rejected = true
			case fillUnknown:
				if !stillThere {
					cur.claimed = time.Now()
				}
			}
		}
	}
	if !sent {
		r.answered = ""
		return AnswerResult{}, ErrDialogGone
	}
	switch outcome {
	case fillAccepted: // pressed, or the system confirmed it took the password
		s.claimed = time.Now()
		if a.Action == "always" {
			var saveErr error
			if !d.Hosted && sr.rejects < 2 && rule.Path != "" {
				saveErr = c.addRule(rule, a.Password)
			} else {
				saveErr = errors.New("password could not be saved for this dialog")
			}
			if saveErr != nil {
				r.answered, r.saveErr = "password", saveErr
				return AnswerResult{Action: "password", SaveError: saveErr.Error()}, nil
			}
		}
		return AnswerResult{Action: r.answered}, nil
	case fillRejected: // not retried here: filling wrong again could lock the account
		r.answered = ""
		if !stillThere {
			return AnswerResult{}, ErrDialogGone
		}
		sr.rejects++
		s.dialog = now
		if !r.ended {
			c.refreshCard(r, true)
		}
		if a.Action == "always" {
			return AnswerResult{
				Action:    "password",
				SaveError: "password was rejected by the dialog, so it was not saved",
			}, nil
		}
		return AnswerResult{Action: a.Action}, nil
	case fillCancelled: // user cancelled or interacted with the dialog: never save or delete rules
		r.answered = ""
		return AnswerResult{}, ErrDialogGone
	case fillUnknown: // outcome unconfirmed: never save or delete rules, and remind caller to check the dialog
		res := AnswerResult{Action: r.answered, Notice: unknownOutcomeNotice}
		if a.Action == "always" {
			saveErr := errors.New("password acceptance could not be confirmed, so it was not saved; please check the dialog on your Mac")
			res.Action, res.SaveError = "password", saveErr.Error()
			if !stillThere {
				r.answered, r.saveErr = "password", saveErr
			}
		}
		if stillThere {
			r.answered, r.saveErr = "", nil
			s.dialog = now
			if !r.ended {
				c.refreshCard(r, false)
			}
			return res, nil
		}
		s.claimed = time.Now()
		return res, nil
	}
	r.answered = ""
	return AnswerResult{}, ErrDialogGone
}

// ErrDialogGone says the dialog could not take the answer.
var ErrDialogGone = errors.New("dialog_gone")

const unknownOutcomeNotice = "The password was submitted, but UCU could not confirm whether the dialog accepted it. Please check the dialog on your Mac."

// fillOutcome classifies password verification across interactive answers and auto-fill:
// only fillAccepted may save a password/rule; only fillRejected may delete existing rules.
type fillOutcome int

const (
	fillAccepted  fillOutcome = iota // confirmed accepted; only this may save Always Allow
	fillRejected                     // confirmed rejected; only this may drop shared rules
	fillCancelled                    // user cancelled or interacted with the dialog
	fillUnknown                      // outcome unconfirmed; never saves and never drops rules
)

// Variables for tests.
var (
	sysDialogs       = platform.SystemDialogs
	findSystemDialog = findDialog
	watchDialogInput = platform.WatchDialogInput
	watchDialogAuth  = startAuthWatch
	fillWaitDeadline = 15 * time.Second
	fillStartTimeout = 2 * time.Second
)

func isRealSystemDialog(owner string) bool {
	return slices.Contains(platform.SystemDialogOwners, owner)
}

// ambiguousSystemDialog reports whether more than one dialog of the same owner (or for the
// same requester process) is currently open, which would make auth logs ambiguous.
func (c *Controller) ambiguousSystemDialog(d platform.SysDialog, requesterPID int) bool {
	c.mu.Lock()
	for wid, s := range c.dialogs {
		if wid == d.Window || s.gone {
			continue
		}
		if s.dialog.Owner == d.Owner || (requesterPID > 0 && s.origin.PID == requesterPID) {
			c.mu.Unlock()
			return true
		}
	}
	c.mu.Unlock()
	for _, now := range sysDialogs([]string{d.Owner}) {
		if now.Window != d.Window {
			return true
		}
	}
	return false
}

// verifyDialogGone classifies a dialog that vanished after submit into the four outcomes:
// only confirmed acceptance returns fillAccepted, only confirmed attributed rejection returns
// fillRejected, user intervention or cancellation returns fillCancelled, and anything
// unconfirmed (including missing input/auth watches or concurrent dialogs) returns fillUnknown.
func verifyDialogGone(d platform.SysDialog, strict, touched, watchOK, authOK, ambiguous bool, auth authOutcome) fillOutcome {
	if auth == authDenied && !ambiguous {
		return fillRejected
	}
	if auth == authCancelled || touched {
		return fillCancelled
	}
	// Hosted System Settings dialogs expose no accessibility elements and run auth in separate
	// extensions without reliable dialog-level attribution: never confirm acceptance to save.
	if d.Hosted {
		return fillUnknown
	}
	if isRealSystemDialog(d.Owner) {
		if !watchOK || !authOK || ambiguous || auth != authAccepted {
			return fillUnknown
		}
		return fillAccepted
	}
	// Non-system stand-in dialog used in tests (UCU_SYSTEM_DIALOG_OWNERS): no macOS auth logs
	// exist for it; require an active input watch with no intervention when saving.
	if strict && !watchOK {
		return fillUnknown
	}
	return fillAccepted
}

// pressed presses a button, on the dialog as it is now. A dialog that closes at once can
// fail the press while doing what it was asked, so one that is gone counts as pressed.
func (c *Controller) pressed(d platform.SysDialog, title string) bool {
	if d.Hosted {
		now, st := rereadHostedDialog(c, d)
		return st == hostedShown && c.pressHosted(now, title)
	}
	done, gone := carryOut(d, func() error { return pressSysDialog(d, title) })
	return done || gone
}

// carryOut does something to a dialog, again while the dialog is too busy to be read: it did
// not reach it then.
func carryOut(d platform.SysDialog, do func() error) (done, gone bool) {
	again := true
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if do() == nil {
			return true, false
		}
		time.Sleep(300 * time.Millisecond)
		now, there := findSystemDialog(d)
		if !there {
			return false, true
		}
		if !now.Unread {
			if !again {
				return false, false
			}
			again = false
		}
	}
	return false, false
}

// findDialog is a dialog as the system lists it now, found by its window; one too busy to be
// read is as it was, and Unread.
func findDialog(d platform.SysDialog) (platform.SysDialog, bool) {
	for _, now := range sysDialogs([]string{d.Owner}) {
		if now.Window == d.Window {
			if now.Unread {
				d.Unread = true
				return d, true
			}
			return now, true
		}
	}
	return d, false
}

// sameDialog reports whether a dialog still says and offers the same.
func sameDialog(a, b platform.SysDialog) bool {
	if !slices.Equal(a.Texts, b.Texts) || len(a.Buttons) != len(b.Buttons) {
		return false
	}
	for i := range a.Buttons {
		if a.Buttons[i].Title != b.Buttons[i].Title {
			return false
		}
	}
	return true
}

func (c *Controller) currentDialog(d platform.SysDialog) (platform.SysDialog, bool) {
	if d.Hosted {
		if now, st := rereadHostedDialog(c, d); st == hostedShown {
			return now, true
		}
		return d, false
	}
	now, there := findSystemDialog(d)
	now.Unread = false
	return now, there
}

// fillDialog writes the password, presses the button and classifies the outcome into one of
// the four verification states. A dialog with "Use Password" shows its field only after that
// button. strict is set for "Always Allow", where a password is saved only on confirmed
// acceptance. sent is false when the dialog could not be filled or pressed.
func (c *Controller) fillDialog(d platform.SysDialog, press, password, requesterPath string, requesterPID int, strict bool) (fillOutcome, bool) {
	if d.Hosted {
		return c.fillHosted(d, press, password, requesterPath, requesterPID, strict)
	}
	if passwordLabel.MatchString(press) {
		if !c.pressed(d, press) {
			return fillUnknown, false
		}
		press = ""
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if now, ok := c.currentDialog(d); ok {
				d = now
			}
			if d.Secure {
				for _, b := range d.Buttons {
					if !cancelLabel.MatchString(b.Title) && !passwordLabel.MatchString(b.Title) {
						press = b.Title
					}
				}
				break
			}
		}
		if press == "" {
			return fillUnknown, false
		}
	}
	grey := map[string]bool{} // buttons greyed out before: they say nothing about the check
	for _, b := range d.Buttons {
		if b.Title != press { // the submit button may start disabled only because the field is empty
			grey[b.Title] = !b.Enabled
		}
	}
	ambiguous := c.ambiguousSystemDialog(d, requesterPID)
	touched, watchOK, stopInput := watchDialogInput(d.PID, d.Window)
	defer stopInput()
	finishAuth, authOK, closeAuth := watchDialogAuth(d.Owner, requesterPath, requesterPID)
	defer closeAuth()
	if filled, _ := carryOut(d, func() error { return fillSysDialog(d, password) }); !filled {
		return fillUnknown, false
	}
	// Only treat SecureEmpty after submit as rejection if the field actually reported non-empty
	// right after filling; a hardened dialog that always reports empty must not false-reject.
	filledVisible := false
	if password != "" {
		if afterFill, ok := findSystemDialog(d); ok && !afterFill.Unread && afterFill.Secure && !afterFill.SecureEmpty {
			filledVisible = true
		}
	}
	// Unlike a plain button press, submitting a password must actually succeed: a dialog
	// that vanished before PressSystemDialog succeeded was cancelled, not accepted.
	if pressed, gone := carryOut(d, func() error { return pressSysDialog(d, press) }); !pressed {
		if gone {
			return fillCancelled, true
		}
		return fillUnknown, false
	}
	// Poll until the dialog either disappears (classified via verifyDialogGone using input
	// and attributed auth watches, never by sawBusy alone) or shows explicit rejection
	// (password field cleared after being non-empty, or buttons re-enabled after greying out).
	// Merely staying readable past fillStartTimeout or hitting fillWaitDeadline returns
	// fillUnknown unless attributed auth logs confirm denial.
	deadline, since := time.Now().Add(fillWaitDeadline), time.Now()
	for sawBusy := false; time.Now().Before(deadline); {
		now, there := findSystemDialog(d)
		if !there {
			if !ambiguous {
				ambiguous = c.ambiguousSystemDialog(d, requesterPID)
			}
			return verifyDialogGone(d, strict, touched(), watchOK, authOK, ambiguous, finishAuth(strict)), true
		}
		busy := slices.ContainsFunc(now.Buttons, func(b platform.SysButton) bool { return !b.Enabled && !grey[b.Title] })
		switch {
		case now.Unread:
			// Keep waiting without marking sawBusy: a transient read timeout is neither
			// proof of verification nor a reason to reject immediately once readable again.
			since = time.Now()
		case filledVisible && now.SecureEmpty:
			// Check cleared password field before busy: when a dialog rejects a wrong password,
			// clearing the field also disables the submit button because it is now empty.
			return fillRejected, true
		case busy:
			sawBusy = true
		case sawBusy:
			return fillRejected, true
		case time.Since(since) > fillStartTimeout:
			if !ambiguous {
				ambiguous = c.ambiguousSystemDialog(d, requesterPID)
			}
			if !ambiguous && finishAuth(strict) == authDenied {
				return fillRejected, true
			}
			return fillUnknown, true
		}
		step := 200 * time.Millisecond
		if !sawBusy && time.Since(since) < time.Second {
			step = 50 * time.Millisecond
		}
		time.Sleep(step)
	}
	return fillUnknown, true
}
