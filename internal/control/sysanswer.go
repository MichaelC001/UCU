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
	c.mu.Unlock()
	result := fillGone
	if act.Password {
		result = c.fillDialog(d, act.press, a.Password)
	} else if !c.pressed(d, act.press) {
		result = fillFailed
	}
	var now platform.SysDialog
	if result == fillRejected {
		now = c.currentDialog(d) // reads it again, so not under c.mu
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	sr.busy = false
	switch result {
	case fillGone: // pressed, or it took the password; the request closes when the dialog is gone
		s.claimed = time.Now()
		if a.Action == "always" && rule.Path != "" {
			c.addRule(rule, a.Password)
		}
		return nil
	case fillRejected: // not retried here: filling wrong again could lock the account
		r.answered = ""
		s.dialog = now
		if !r.ended {
			c.refreshCard(r, true)
		}
		return nil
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
)

// pressed presses a button, on the dialog as it is now. A dialog that closes at once can
// fail the press while doing what it was asked, so one that is gone counts as pressed.
func (c *Controller) pressed(d platform.SysDialog, title string) bool {
	if d.Hosted {
		now, st := c.rereadHosted(d)
		return st == hostedShown && c.pressHosted(now, title)
	}
	done, gone := carryOut(d, func() error { return platform.PressSystemDialog(d, title) })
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
	for _, now := range platform.SystemDialogs([]string{d.Owner}) {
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

func (c *Controller) currentDialog(d platform.SysDialog) platform.SysDialog {
	if d.Hosted {
		if now, st := c.rereadHosted(d); st == hostedShown {
			return now
		}
		return d
	}
	now, _ := findDialog(d)
	now.Unread = false
	return now
}

// fillDialog writes the password, presses the button and sees how it ends. A dialog with
// "Use Password" shows its field only after that button.
func (c *Controller) fillDialog(d platform.SysDialog, press, password string) int {
	if d.Hosted {
		return c.fillHosted(d, press, password)
	}
	if passwordLabel.MatchString(press) {
		if !c.pressed(d, press) {
			return fillFailed
		}
		press = ""
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			d = c.currentDialog(d)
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
	if filled, _ := carryOut(d, func() error { return platform.FillSystemDialog(d, password) }); !filled || !c.pressed(d, press) {
		return fillFailed
	}
	// Its buttons grey out while the system checks the password: gone means accepted, and
	// back as it was means refused. One that cannot be read says nothing yet.
	deadline, since := time.Now().Add(15*time.Second), time.Now()
	for sawBusy := false; time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		now, there := findDialog(d)
		if !there {
			return fillGone
		}
		busy := slices.ContainsFunc(now.Buttons, func(b platform.SysButton) bool { return !b.Enabled && !grey[b.Title] })
		switch {
		case now.Unread:
			since = time.Now()
		case busy:
			sawBusy = true
		case sawBusy || time.Since(since) > 2*time.Second:
			return fillRejected
		}
	}
	return fillRejected
}
