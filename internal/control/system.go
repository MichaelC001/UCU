package control

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"ucu/internal/l10n"
	"ucu/internal/platform"
)

const sysLifetime = 24 * time.Hour

// Variables for tests.
var (
	fillSysDialog  = platform.FillSystemDialog
	pressSysDialog = platform.PressSystemDialog
	sysOriginOf    = originOf
	dialogPic      = dialogPicture
	windowExists   = platform.WindowOf
)

// The system processes whose dialogs subscribers hear about. UCU_SYSTEM_DIALOG_OWNERS replaces
// them in tests, which use a stand-in that takes a known password.
func sysOwners() []string {
	if o := os.Getenv("UCU_SYSTEM_DIALOG_OWNERS"); o != "" {
		return strings.Split(o, ",")
	}
	return platform.SystemDialogOwners
}

// UserNotificationCenter also shows notices ("X quit unexpectedly", with Ignore and Report).
// Questions about access are told by their buttons: their wording changes with macOS.
var accessChoice = regexp.MustCompile(`^(允许|不允许|Allow|Don.t Allow)`)

func asksForAccess(d platform.SysDialog) bool {
	for _, b := range d.Buttons {
		if accessChoice.MatchString(b.Title) {
			return true
		}
	}
	return false
}

var (
	cancelLabel   = regexp.MustCompile(`^(取消|拒绝|不允许|Cancel|Deny|Don.t Allow)`)
	passwordLabel = regexp.MustCompile(`^(使用密码|Use Password)`)
)

// Interpreters run whatever they are given, so a rule for one covers any script.
var interpreters = []string{"osascript", "sudo", "python", "python3", "node", "ruby", "perl", "bash", "sh", "zsh", "swift", "osacompile"}

// sysAuto tracks password fills per dialog window id across subscriber reconnects and
// transient scan misses, until the window actually disappears, so an invalidated or
// already-tried password is never auto-filled twice on the same dialog.
type sysAuto struct {
	pid         int
	hosted      bool
	filling     bool
	tried       bool
	rejected    bool
	claimed     time.Time
	misses      int
	absentSince time.Time
}

// sysSeen is a dialog the watcher found. c.mu guards its fields, and those of its
// sysRequest. Its request is offered, expired and offered anew by its own follow; the scan
// only updates what it shows and notices it gone; an answer from afar marks it busy while
// carried out and claimed once done (answering).
type sysSeen struct {
	first   time.Time // when it was found: the system logs who asked just before
	dialog  platform.SysDialog
	origin  Origin
	env     map[string]string
	path    string
	req     *pending
	gone    bool      // the scan no longer finds it
	claimed time.Time // when an answer from here was carried out on it
	tried   bool      // a rule was tried on it
	shot    bool      // a picture of it could be taken when last tried
	shotAt  time.Time // when that was tried
}

// A dialog that goes away this soon after an answer from here was answered by it. One still
// there after that did not take it (a press that only showed details), and is offered as it
// is now.
const claimWindow = 10 * time.Second

// answering reports whether an answer from here is on its way or just carried out. c.mu is held.
func (s *sysSeen) answering() bool {
	return (s.req != nil && s.req.sys.busy) || (!s.claimed.IsZero() && time.Since(s.claimed) < claimWindow)
}

// sysRequest ties a request to the dialog on screen.
type sysRequest struct {
	busy    bool // an answer is being carried out
	rejects int  // rejected password attempts on this dialog
	dialog  platform.SysDialog
	seen    *sysSeen
	acts    []sysAction
}

type sysAction struct {
	Action
	press string // the dialog's button
}

// startWatching runs the watcher while something is subscribed. c.mu is held.
func (c *Controller) startWatching() {
	if c.watching {
		return
	}
	c.watching = true
	go func() {
		for {
			time.Sleep(time.Second)
			c.mu.Lock()
			if !c.connected() {
				c.watching = false
				c.forgetDialogs()
				c.mu.Unlock()
				return
			}
			c.mu.Unlock()
			c.scanDialogs()
		}
	}()
}

// forgetDialogs ends what the watcher knew, once nobody listens: a dialog still there is
// offered anew to whoever subscribes next. c.mu is held.
func (c *Controller) forgetDialogs() {
	for _, s := range c.dialogs {
		s.gone = true
		if r := s.req; r != nil && !r.ended {
			go c.finish(r, -1, "dismissed")
		}
	}
	clear(c.dialogs)
	clear(c.hosted)
}

// scanDialogs finds the dialogs on screen and notices the ones that went away; what takes
// time for one dialog is done by its own follow. One too busy to be read is still there, as
// it was last read: taken for gone, it was found as a new one later and its rule filled the
// refused password again.
func (c *Controller) scanDialogs() {
	found := map[uint32]platform.SysDialog{}
	unread := map[uint32]bool{}
	listed := map[uint32]int{}
	for _, d := range sysDialogs(sysOwners()) {
		listed[d.Window] = d.PID
		if d.Unread {
			unread[d.Window] = true
			continue
		}
		if d.Hosted {
			var ok bool
			if d, ok = c.readHosted(d); !ok {
				continue
			}
		}
		if d.Owner == "UserNotificationCenter" && !asksForAccess(d) {
			continue
		}
		found[d.Window] = d
	}
	type absentAuto struct {
		id     uint32
		pid    int
		hosted bool
	}
	var toCheck []absentAuto
	c.mu.Lock()
	for id, a := range c.autoDialogs {
		if pid, ok := listed[id]; ok {
			if pid == a.pid {
				a.misses = 0
				a.absentSince = time.Time{}
			} else if !a.filling {
				delete(c.autoDialogs, id)
			}
			continue
		}
		if !a.filling {
			toCheck = append(toCheck, absentAuto{id: id, pid: a.pid, hosted: a.hosted})
		}
	}
	c.mu.Unlock()
	alive := map[uint32]bool{}
	for _, w := range toCheck {
		alive[w.id] = windowExists(w.pid, w.id)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range c.hosted {
		if _, ok := listed[id]; !ok {
			delete(c.hosted, id)
		}
	}
	for _, w := range toCheck {
		a := c.autoDialogs[w.id]
		if a == nil || a.pid != w.pid || a.filling {
			continue
		}
		if alive[w.id] {
			a.misses = 0
			if a.hosted {
				// System Settings keeps closed hosted windows hidden in WindowServer.
				if a.absentSince.IsZero() {
					a.absentSince = time.Now()
				} else if time.Since(a.absentSince) >= 15*time.Second {
					delete(c.autoDialogs, w.id)
				}
			}
			continue
		}
		a.misses++
		if a.misses >= 2 {
			delete(c.autoDialogs, w.id)
		}
	}
	for id, s := range c.dialogs {
		if _, on := found[id]; on || unread[id] {
			continue
		}
		delete(c.dialogs, id)
		s.gone = true
		if r := s.req; r != nil && !r.ended {
			reason := "answered_on_mac"
			if s.answering() {
				reason = "answered"
			}
			go c.finish(r, -1, reason)
		}
	}
	for id, d := range found {
		s := c.dialogs[id]
		if s == nil {
			s = &sysSeen{first: time.Now(), dialog: d}
			c.dialogs[id] = s
			go c.follow(s)
			continue
		}
		s.dialog = d
		if r := s.req; r != nil && !r.ended && !s.answering() && !sameDialog(r.sys.dialog, d) {
			c.refreshCard(r, r.req.PasswordRejected)
		}
	}
}

// follow does the slow work for one dialog until it is gone: who asked, whether it can be
// pictured, its rule, offering it, and offering it again when its request runs out. Who
// asked for a dialog of the system's own is in the system log, which can take half a
// minute to read: one no rule can answer is offered first, and its card says who asked
// once that is known.
func (c *Controller) follow(s *sysSeen) {
	c.mu.Lock()
	c.loadRules()
	traced := !logged(s.dialog) || (needsPassword(s.dialog) && len(c.rules) > 0)
	c.mu.Unlock()
	if traced {
		c.traceRequester(s)
		c.mu.Lock()
		if r := s.req; r != nil && !r.ended && !s.answering() && s.path != "" {
			c.refreshCard(r, r.req.PasswordRejected)
		}
		c.mu.Unlock()
	}
	c.checkPicture(s)
	for {
		c.mu.Lock()
		if s.gone {
			c.mu.Unlock()
			return
		}
		var auto, picture bool
		var expired *pending
		r := s.req
		a := c.autoDialogs[s.dialog.Window]
		if a != nil && a.pid != s.dialog.PID {
			a = nil
		}
		switch {
		case r == nil && (s.answering() || (a != nil && (a.filling || (!a.claimed.IsZero() && time.Since(a.claimed) < claimWindow)))):
			// Its rule is filling it or has just filled it, and the scan has yet to see it
			// go: wait rather than double-filling or asking about a dialog about to close.
		case r == nil:
			alreadyTried := s.tried || (a != nil && a.tried)
			if !alreadyTried && s.path != "" && c.ruleFor(s) != nil {
				s.tried, auto = true, true
				if c.autoDialogs == nil {
					c.autoDialogs = map[uint32]*sysAuto{}
				}
				c.autoDialogs[s.dialog.Window] = &sysAuto{pid: s.dialog.PID, hosted: s.dialog.Hosted, filling: true, tried: true}
			} else {
				s.tried = true
				c.openSystem(s, a != nil && a.rejected)
			}
		case r.ended:
		case time.Now().After(r.req.ExpiresAt):
			expired = r
		case !r.sys.busy && !s.claimed.IsZero() && time.Since(s.claimed) >= claimWindow:
			s.claimed, r.answered = time.Time{}, "" // still there: that answer did not end it
			if !sameDialog(r.sys.dialog, s.dialog) {
				c.refreshCard(r, r.req.PasswordRejected)
			}
		case !r.req.Screenshot && time.Since(s.shotAt) >= hostedRecheck:
			picture = true
		}
		c.mu.Unlock()
		switch {
		case auto:
			c.autoFill(s)
		case expired != nil:
			c.finish(expired, -1, "expired")
			c.mu.Lock()
			if s.req == expired {
				s.req = nil // offered anew next round
			}
			c.mu.Unlock()
		case !traced:
			traced = true
			c.traceRequester(s)
			c.mu.Lock()
			if r := s.req; r != nil && !r.ended && !s.answering() && s.path != "" {
				c.refreshCard(r, r.req.PasswordRejected)
			}
			c.mu.Unlock()
			continue
		case picture:
			c.checkPicture(s)
		}
		time.Sleep(time.Second)
	}
}

func dialogKind(d platform.SysDialog) string {
	switch {
	case d.Owner == "coreautha" || slices.ContainsFunc(d.Buttons, func(b platform.SysButton) bool { return passwordLabel.MatchString(b.Title) }):
		return "system_biometric" // System Settings' Touch ID face offers "Use Password" too
	case d.Secure:
		return "system_password"
	}
	return "system_privacy"
}

// dialogText is what identifies the question, without the program's own wording changing it.
func dialogText(d platform.SysDialog) string { return strings.Join(d.Texts, "\n") }

// needsPassword reports whether answering takes the password.
func needsPassword(d platform.SysDialog) bool {
	if d.Secure {
		return true
	}
	for _, b := range d.Buttons {
		if passwordLabel.MatchString(b.Title) {
			return true
		}
	}
	return false
}

// submitButton is the one that goes ahead: the last that is not a refusal ("允许" after
// the keychain's own "始终允许").
func submitButton(d platform.SysDialog) string {
	press := ""
	for _, b := range d.Buttons {
		if !cancelLabel.MatchString(b.Title) && !detailsLabel.MatchString(b.Title) {
			press = b.Title
		}
	}
	return press
}

// openSystem offers a dialog to subscribers. c.mu is held.
func (c *Controller) openSystem(s *sysSeen, rejected bool) {
	if s.gone {
		return
	}
	// The program that asked is still blocked on the dialog, so it goes on by itself once
	// answered: that counts as a call waiting, and nothing needs to wake the agent.
	r := &pending{done: make(chan struct{}), choice: -1, token: randomText(12), waiters: 1}
	rejects := 0
	if rejected {
		rejects = 1
	}
	r.sys = &sysRequest{dialog: s.dialog, seen: s, rejects: rejects}
	s.req = r
	now := time.Now().UTC().Truncate(time.Second)
	r.req = Waiting{ID: r.token, CreatedAt: now, ExpiresAt: now.Add(sysLifetime), Source: "system",
		Screenshot: s.shot, Origin: s.origin}
	r.env = s.env
	c.describeDialog(r, rejected)
	c.waiting[r.token] = r
	c.publish(func(sub *Subscription) Event {
		req := r.req.forSub(r.env, sub.env)
		return Event{Type: "request.opened", Request: &req}
	})
}

// refreshCard describes the dialog anew after it changed. c.mu is held.
func (c *Controller) refreshCard(r *pending, rejected bool) {
	r.sys.dialog = r.sys.seen.dialog
	c.describeDialog(r, rejected)
	c.publishUpdate(r)
}

// publishUpdate sends the request as it is now. c.mu is held.
func (c *Controller) publishUpdate(r *pending) {
	c.publish(func(sub *Subscription) Event {
		req := r.req.forSub(r.env, sub.env)
		return Event{Type: "request.updated", Request: &req}
	})
}

// checkPicture finds out whether a dialog can be pictured now: a dialog that changes is
// drawn anew.
func (c *Controller) checkPicture(s *sysSeen) {
	c.mu.Lock()
	d := s.dialog
	c.mu.Unlock()
	_, err := dialogPic(d, dialogTitle(d))
	c.setPicture(s, err == nil)
}

// setPicture records whether the dialog could be pictured, and tells subscribers when its
// request said otherwise.
func (c *Controller) setPicture(s *sysSeen, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s.shot, s.shotAt = ok, time.Now()
	if r := s.req; r != nil && !r.ended && r.req.Screenshot != ok {
		r.req.Screenshot = ok
		c.publishUpdate(r)
	}
}

func dialogTitle(d platform.SysDialog) string {
	if len(d.Texts) > 0 {
		return d.Texts[0]
	}
	return d.Owner
}

// detailsLabel names buttons that only show more of the dialog.
var detailsLabel = regexp.MustCompile(`详细信息|[Dd]etails`)

// describeDialog writes the request's kind, text and buttons for the dialog as it is now.
// c.mu is held.
func (c *Controller) describeDialog(r *pending, rejected bool) {
	sr := r.sys
	d := sr.dialog
	secret := needsPassword(d)
	submit := submitButton(d)
	sr.acts = nil
	// An action's id says what it does, not where its button is: the dialog changes under
	// an answer on its way (a Touch ID face turns into a password one after 60 s), and the
	// second button of the old face must not become the second of the new.
	for _, b := range d.Buttons {
		a := sysAction{Action: Action{ID: b.Title, Label: b.Title}, press: b.Title}
		switch {
		case cancelLabel.MatchString(b.Title):
			a.ID, a.Style = "cancel", "destructive"
		case passwordLabel.MatchString(b.Title):
			a.ID, a.Label, a.Password, a.Style = "password", l10n.T("Enter Password"), true, "primary"
		case secret && b.Title == submit:
			a.ID, a.Password, a.Style = "password", true, "primary"
		case secret && !detailsLabel.MatchString(b.Title): // the keychain's "始终允许" takes it too
			a.Password = true
		}
		if slices.ContainsFunc(sr.acts, func(x sysAction) bool { return x.ID == a.ID }) {
			a.ID = b.Title
		}
		sr.acts = append(sr.acts, a)
	}
	// Hosted dialogs expose no verifiable button state, and after two failed attempts the
	// next wrong password may close the dialog on retry limit; omit "always" in both cases.
	if secret && !d.Hosted && sr.rejects < 2 && sr.seen.path != "" && submit != "" { // the only way a rule can recognize it next time
		name := filepath.Base(sr.seen.path)
		label := l10n.F("Always Allow %s", name)
		if slices.Contains(interpreters, name) {
			label = l10n.F("Always Allow %s (including any script it runs)", name)
		}
		sr.acts = append(sr.acts, sysAction{Action: Action{ID: "always", Label: label, Password: true}, press: submit})
	}
	r.req.Kind = dialogKind(d)
	r.req.Title, r.req.Body = dialogTitle(d), ""
	if len(d.Texts) > 1 {
		r.req.Body = strings.Join(d.Texts[1:], "\n")
	}
	if sr.seen.path != "" {
		r.req.Body = strings.TrimSpace(r.req.Body + "\n" + l10n.F("Requested by: %s", sr.seen.path))
	}
	r.req.PasswordRejected = rejected
	r.req.Actions = nil
	for _, a := range sr.acts {
		r.req.Actions = append(r.req.Actions, a.Action)
	}
}
