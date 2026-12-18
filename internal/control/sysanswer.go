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
	d, rule := s.dialog, Rule{s.path, dialogText(s.dialog)}
	c.mu.Unlock()
	outcome, sent := fillAccepted, true
	if act.Password {
		outcome, sent = c.fillDialog(d, act.press, a.Password)
	} else if !c.pressed(d, act.press) {
		outcome, sent = fillUnknown, false
	}
	var now platform.SysDialog
	stillThere := false
	if outcome == fillRejected {
		now = c.currentDialog(d) // reads it again, so not under c.mu
	} else if outcome == fillUnknown && sent {
		if d.Hosted {
			if cur, st := rereadHostedDialog(c, d); st == hostedShown {
				now, stillThere = cur, true
			}
		} else if cur, there := findSystemDialog(d); there {
			cur.Unread = false
			now, stillThere = cur, true
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	sr.busy = false
	if !sent {
		r.answered = ""
		return AnswerResult{}, ErrDialogGone
	}
	switch outcome {
	case fillAccepted:
		s.claimed = time.Now()
		// Only persist to the keychain when a non-hosted dialog with fewer than two prior
		// rejections disappeared after buttons greyed out during verification.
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
	case fillCancelled, fillUnknown:
		// Never save or delete rules when verification was not confirmed.
		res := AnswerResult{Action: r.answered}
		if a.Action == "always" {
			saveErr := errors.New("password acceptance could not be confirmed, so it was not saved")
			if outcome == fillCancelled {
				saveErr = errors.New("dialog closed without verification, so password was not saved")
			}
			r.answered, r.saveErr = "password", saveErr
			res = AnswerResult{Action: "password", SaveError: saveErr.Error()}
		}
		if outcome == fillUnknown && stillThere {
			r.answered, r.saveErr = "", nil
			s.dialog = now
			if !r.ended {
				c.refreshCard(r, false)
			}
			return res, nil
		}
		s.claimed = time.Now()
		return res, nil
	case fillRejected: // not retried here: filling wrong again could lock the account
		r.answered = ""
		sr.rejects++
		s.dialog = now
		if !r.ended {
			c.refreshCard(r, true)
		}
		return AnswerResult{Action: a.Action}, nil
	}
	r.answered = ""
	return AnswerResult{}, ErrDialogGone
}

// ErrDialogGone says the dialog could not take the answer.
var ErrDialogGone = errors.New("dialog_gone")

// The four password verification outcomes shared across interactive answers and auto-fill:
// only fillAccepted may persist a password/rule; only fillRejected may delete rules.
const (
	fillAccepted  = iota // confirmed accepted: buttons disabled during verification, then dialog closed
	fillRejected         // confirmed rejected: dialog remained open and readable after check
	fillCancelled        // dialog closed without verification (e.g. user cancelled)
	fillUnknown          // read timeout, unresponsive, hosted dialog without check signal, or deadline expired
)

var (
	findSystemDialog  = findDialog
	fillSystemInput   = platform.FillSystemDialog
	pressSystemButton = platform.PressSystemDialog
	fillWaitDeadline  = 15 * time.Second
	fillStartTimeout  = 2 * time.Second
)

// pressed presses a button, on the dialog as it is now. A dialog that closes at once can
// fail the press while doing what it was asked, so one that is gone counts as pressed.
func (c *Controller) pressed(d platform.SysDialog, title string) bool {
	if d.Hosted {
		now, st := c.rereadHosted(d)
		return st == hostedShown && c.pressHosted(now, title)
	}
	done, gone := carryOut(d, func() error { return pressSystemButton(d, title) })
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

// fillDialog writes the password, presses the button and classifies the outcome into one of
// the four verification states. sent is false when the dialog could not be filled or pressed.
func (c *Controller) fillDialog(d platform.SysDialog, press, password string) (outcome int, sent bool) {
	if d.Hosted {
		return c.fillHosted(d, press, password)
	}
	if passwordLabel.MatchString(press) {
		if !c.pressed(d, press) {
			return fillUnknown, false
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
			return fillUnknown, false
		}
	}
	grey := map[string]bool{} // buttons greyed out before: they say nothing about the check
	for _, b := range d.Buttons {
		if b.Title != press { // the submit button may start disabled only because the field is empty
			grey[b.Title] = !b.Enabled
		}
	}
	if filled, _ := carryOut(d, func() error { return fillSystemInput(d, password) }); !filled {
		return fillUnknown, false
	}
	pressed, gone := carryOut(d, func() error { return pressSystemButton(d, press) })
	if !pressed {
		if gone {
			return fillCancelled, true
		}
		return fillUnknown, false
	}
	// Its buttons grey out while the system checks the password: gone after that means
	// accepted; gone after only a read timeout is unknown; gone with neither is cancelled.
	deadline, since := time.Now().Add(fillWaitDeadline), time.Now()
	for sawBusy, sawUnread := false, false; time.Now().Before(deadline); {
		now, there := findSystemDialog(d)
		if !there {
			switch {
			case sawBusy:
				return fillAccepted, true
			case sawUnread:
				return fillUnknown, true
			default:
				return fillCancelled, true
			}
		}
		busy := slices.ContainsFunc(now.Buttons, func(b platform.SysButton) bool { return !b.Enabled && !grey[b.Title] })
		switch {
		case now.Unread:
			// Keep waiting without marking sawBusy: a transient read timeout is neither
			// proof of verification nor a reason to reject immediately once readable again.
			sawUnread = true
			since = time.Now()
		case busy:
			sawBusy = true
		case sawBusy:
			return fillRejected, true
		case time.Since(since) > fillStartTimeout:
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
