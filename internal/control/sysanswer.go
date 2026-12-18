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
func (c *Controller) answerSystem(r *pending, a Answer) error {
	c.mu.Lock()
	sr, s := r.sys, r.sys.seen
	if r.ended || s.gone {
		c.mu.Unlock()
		return ErrExpired
	}
	var act *sysAction
	for i := range sr.acts {
		if sr.acts[i].ID == a.Action {
			act = &sr.acts[i]
		}
	}
	if act == nil || (act.Password && a.Password == "") {
		c.mu.Unlock()
		return ErrInvalid
	}
	if s.answering() { // one answer at a time: real keys of two would run together
		c.mu.Unlock()
		return ErrBusy
	}
	sr.busy, r.answered = true, a.Action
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
	stillThere := true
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
		return ErrDialogGone
	}
	switch outcome {
	case fillAccepted: // pressed, or the system confirmed it took the password
		s.claimed = time.Now()
		if a.Action == "always" && rule.Path != "" {
			if err := c.addRule(rule, a.Password); err != nil {
				r.answered = "password"
				return ErrNotSaved
			}
		}
		return nil
	case fillRejected: // not retried here: filling wrong again could lock the account
		r.answered = ""
		if !stillThere {
			return ErrDialogGone
		}
		s.dialog = now
		if !r.ended {
			c.refreshCard(r, true)
		}
		return nil
	case fillCancelled: // the user cancelled or closed the dialog: never save the password
		r.answered = ""
		return ErrDialogGone
	case fillUnknown: // dialog ended or timed out without confirmed acceptance: never save
		if stillThere {
			r.answered = ""
			s.dialog = now
			if !r.ended {
				c.refreshCard(r, false)
			}
			if a.Action == "always" {
				return ErrNotSaved
			}
			return nil
		}
		s.claimed = time.Now()
		if a.Action == "always" {
			r.answered = "password"
			return ErrNotSaved
		}
		return nil
	}
	r.answered = ""
	return ErrDialogGone
}

// ErrDialogGone says the dialog could not take the answer.
var ErrDialogGone = errors.New("dialog_gone")

// ErrNotSaved says a password was not saved for "Always Allow" because acceptance could not
// be confirmed or the keychain rejected the write.
var ErrNotSaved = errors.New("not_saved")

type fillOutcome int

const (
	fillAccepted fillOutcome = iota // confirmed accepted; only this may save Always Allow
	fillRejected                    // confirmed rejected; only this may drop shared rules
	fillCancelled                   // user cancelled or interacted with the dialog
	fillUnknown                     // outcome unconfirmed; never saves and never drops rules
)

// Variables for tests.
var (
	sysDialogs       = platform.SystemDialogs
	watchDialogInput = platform.WatchDialogInput
	watchDialogAuth  = startAuthWatch
	nativeWaitLimit  = 2 * time.Second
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
		now, st := c.rereadHosted(d)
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
		now, there := findDialog(d)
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
		if now, st := c.rereadHosted(d); st == hostedShown {
			return now, true
		}
		return d, false
	}
	now, there := findDialog(d)
	now.Unread = false
	return now, there
}

// fillDialog writes the password, presses the button and sees how it ends. A dialog with
// "Use Password" shows its field only after that button. strict is set for "Always Allow",
// where a password is saved only on confirmed acceptance.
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
		grey[b.Title] = !b.Enabled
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
		if afterFill, ok := findDialog(d); ok && !afterFill.Unread && afterFill.Secure && !afterFill.SecureEmpty {
			filledVisible = true
		}
	}
	// Unlike a plain button press, submitting a password must actually succeed: a dialog
	// that vanished before PressSystemDialog succeeded was cancelled, not accepted.
	if pressed, _ := carryOut(d, func() error { return pressSysDialog(d, press) }); !pressed {
		return fillUnknown, false
	}
	// Its buttons grey out while the system checks the password: gone is verified against
	// user input and system logs, and back-after-busy or a cleared password field means refused.
	// Merely staying readable past 2 s without explicit rejection evidence returns fillUnknown
	// so slow verification never deletes shared rules.
	deadline, since := time.Now().Add(15*time.Second), time.Now()
	for sawBusy := false; time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		now, there := findDialog(d)
		if !there {
			if !ambiguous {
				ambiguous = c.ambiguousSystemDialog(d, requesterPID)
			}
			return verifyDialogGone(d, strict, touched(), watchOK, authOK, ambiguous, finishAuth(strict)), true
		}
		busy := slices.ContainsFunc(now.Buttons, func(b platform.SysButton) bool { return !b.Enabled && !grey[b.Title] })
		switch {
		case now.Unread:
			since = time.Now()
		case busy:
			sawBusy = true
		case sawBusy || (filledVisible && now.SecureEmpty):
			return fillRejected, true
		case time.Since(since) > nativeWaitLimit:
			if !ambiguous {
				ambiguous = c.ambiguousSystemDialog(d, requesterPID)
			}
			if !ambiguous && finishAuth(strict) == authDenied {
				return fillRejected, true
			}
			return fillUnknown, true
		}
	}
	return fillUnknown, true
}
