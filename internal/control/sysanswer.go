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
	d, rule := s.dialog, Rule{s.path, dialogText(s.dialog)}
	if c.autoDialogs == nil {
		c.autoDialogs = map[uint32]*sysAuto{}
	}
	auto := c.autoDialogs[d.Window]
	if auto == nil || auto.pid != d.PID {
		auto = &sysAuto{pid: d.PID}
		c.autoDialogs[d.Window] = auto
	}
	auto.filling = true
	c.mu.Unlock()
	result := fillGone
	if act.Password {
		result = c.fillDialog(d, act.press, a.Password, rule.Path, a.Action == "always")
	} else if !c.pressed(d, act.press) {
		result = fillFailed
	}
	var now platform.SysDialog
	stillThere := true
	if result == fillRejected {
		now, stillThere = c.currentDialog(d) // reads it again, so not under c.mu
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	sr.busy = false
	if cur := c.autoDialogs[d.Window]; cur != nil && cur.pid == d.PID {
		cur.filling = false
		switch result {
		case fillGone:
			cur.tried = true
			cur.claimed = time.Now()
		case fillRejected:
			cur.tried = true
			cur.rejected = true
		case fillCancelled:
			cur.tried = true
		}
	}
	switch result {
	case fillGone: // pressed, or it took the password; the request closes when the dialog is gone
		s.claimed = time.Now()
		if a.Action == "always" && rule.Path != "" {
			c.addRule(rule, a.Password)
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
	}
	r.answered = ""
	return ErrDialogGone
}

// ErrDialogGone says the dialog could not take the answer.
var ErrDialogGone = errors.New("dialog_gone")

const (
	fillGone = iota
	fillRejected
	fillFailed
	fillCancelled
)

// Variables for tests.
var (
	sysDialogs       = platform.SystemDialogs
	watchDialogInput = platform.WatchDialogInput
	watchDialogAuth  = startAuthWatch
)

// verifyDialogGone decides whether a dialog that vanished after submit actually accepted the
// password, was rejected, or was cancelled by the user or closed without acceptance.
func verifyDialogGone(d platform.SysDialog, strict, touched bool, auth authOutcome) int {
	switch auth {
	case authDenied:
		return fillRejected
	case authCancelled:
		return fillCancelled
	}
	if touched {
		return fillCancelled
	}
	// For SecurityAgent dialogs with Always Allow, sysorigin already proved authd owns the
	// dialog: require positive authd confirmation before saving the password.
	if strict && d.Owner == "SecurityAgent" && auth != authAccepted {
		return fillCancelled
	}
	return fillGone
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
// where a wrong password must never be saved if the user cancels the dialog.
func (c *Controller) fillDialog(d platform.SysDialog, press, password, requesterPath string, strict bool) int {
	if d.Hosted {
		return c.fillHosted(d, press, password, requesterPath, strict)
	}
	if passwordLabel.MatchString(press) {
		if !c.pressed(d, press) {
			return fillFailed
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
			return fillFailed
		}
	}
	grey := map[string]bool{} // buttons greyed out before: they say nothing about the check
	for _, b := range d.Buttons {
		grey[b.Title] = !b.Enabled
	}
	touched, stopInput := watchDialogInput(d.PID, d.Window)
	defer stopInput()
	finishAuth, closeAuth := watchDialogAuth(d.Owner, requesterPath)
	defer closeAuth()
	if filled, _ := carryOut(d, func() error { return fillSysDialog(d, password) }); !filled {
		return fillFailed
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
		return fillFailed
	}
	// Its buttons grey out while the system checks the password: gone means accepted (unless
	// user input or system logs say it was rejected or cancelled), and back as it was or a
	// cleared password field means refused. One that cannot be read says nothing yet.
	deadline, since := time.Now().Add(15*time.Second), time.Now()
	for sawBusy := false; time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		now, there := findDialog(d)
		if !there {
			return verifyDialogGone(d, strict, touched(), finishAuth())
		}
		busy := slices.ContainsFunc(now.Buttons, func(b platform.SysButton) bool { return !b.Enabled && !grey[b.Title] })
		switch {
		case now.Unread:
			since = time.Now()
		case busy:
			sawBusy = true
		case sawBusy || (filledVisible && now.SecureEmpty) || time.Since(since) > 2*time.Second:
			return fillRejected
		}
	}
	return fillRejected
}
