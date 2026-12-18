package control

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"ucu/internal/l10n"
	"ucu/internal/platform"
)

const (
	connectedTimeout = 24 * time.Hour // how long a request stays open while a program that can answer is connected
	rejoinWait       = 5 * time.Second
	awayAfter        = 2 * time.Minute // no input for this long: the user is not at the Mac
)

// callWait: a call returns before the agent's own limit on a tool call, which was one
// minute for Codex and is five since (0.177.0, 2026-12-12).
// UCU_CALL_WAIT (a duration) shortens it in tests.
var callWait = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("UCU_CALL_WAIT")); err == nil && d > 0 {
		return d
	}
	return 45 * time.Second
}()

// Proc is one process in the chain behind a request.
type Proc struct {
	PID  int    `json:"pid"`
	Path string `json:"path"`
}

// Origin says who a request came from. Env holds the variables the subscriber asked for,
// taken from the nearest process that has them, so it can tell its own agents apart.
type Origin struct {
	PID   int               `json:"pid,omitempty"`
	Chain []Proc            `json:"chain,omitempty"`
	Env   map[string]string `json:"env,omitempty"`
}

// Action is a button the connected program may press.
type Action struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Style    string `json:"style,omitempty"`    // primary, destructive
	Password bool   `json:"password,omitempty"` // answering it takes the password
}

// Waiting is one thing waiting for the user, as subscribers see it. How to tell the user
// is the subscriber's business.
type Waiting struct {
	ID               string    `json:"id"`
	CreatedAt        time.Time `json:"createdAt"`
	ExpiresAt        time.Time `json:"expiresAt"`
	Source           string    `json:"source"` // ucu, system
	Kind             string    `json:"kind"`   // app_access, dangerous_action, payment, ask_user, system_password, system_biometric, system_privacy
	Title            string    `json:"title"`
	Body             string    `json:"body,omitempty"`
	Actions          []Action  `json:"actions"`
	PasswordRejected bool      `json:"passwordRejected,omitempty"` // the dialog did not take the last password
	Screenshot       bool      `json:"hasScreenshot,omitempty"`
	Origin           Origin    `json:"origin"`
}

// Event goes to subscribers: snapshot first, then what opens and closes.
type Event struct {
	Type     string     `json:"type"`               // snapshot, request.opened, request.updated, request.closed, request.auto
	Requests *[]Waiting `json:"requests,omitempty"` // in a snapshot, also when empty
	Request  *Waiting   `json:"request,omitempty"`
	ID       string     `json:"id,omitempty"`
	Reason    string `json:"reason,omitempty"`    // answered, answered_on_mac, dismissed, expired
	Action    string `json:"action,omitempty"`    // the button that took effect
	SaveError string `json:"saveError,omitempty"` // why an "always" choice could not be saved

	// CallWaiting says a call is still waiting for this answer. When false the agent has
	// moved on, and only a message from the subscriber brings it back.
	CallWaiting *bool `json:"callWaiting,omitempty"`

	// request.auto: a rule the user made answered a dialog without asking.
	Title string  `json:"title,omitempty"`
	Rule  string  `json:"rule,omitempty"`
	At    string  `json:"at,omitempty"`
	From  *Origin `json:"origin,omitempty"`
}

// Subscription receives events until it is closed. A subscriber too slow to keep up is
// dropped; it connects again and starts from a new snapshot.
type Subscription struct {
	C   chan Event
	env []string
}

// button is one choice of a prompt; a local one is not offered to subscribers (Done on a
// step the user does at the Mac). An extra one waits behind "more" on the Mac.
type button struct {
	id, label, style string
	local, extra     bool
}

// promptSpec lays out a prompt's buttons for the Mac: the default first (in the given order
// during a countdown, where Cancel leads), extras behind "more" with the destructive last.
func promptSpec(title, message, icon, badge, tint string, buttons []button, def int, countdown float64) platform.PromptSpec {
	spec := platform.PromptSpec{Title: title, Message: message, Default: def, Countdown: countdown, Icon: icon, Badge: badge, Tint: tint}
	var extras, risky []int
	if countdown == 0 && def >= 0 && def < len(buttons) && !buttons[def].extra {
		spec.Row = append(spec.Row, def)
	}
	for i, b := range buttons {
		spec.Buttons = append(spec.Buttons, b.label)
		switch {
		case b.extra && b.style == "destructive":
			risky = append(risky, i)
			spec.Danger = append(spec.Danger, i)
		case b.extra:
			extras = append(extras, i)
		case countdown > 0 || i != def:
			spec.Row = append(spec.Row, i)
		}
	}
	spec.More = append(extras, risky...)
	return spec
}

type pending struct {
	req         Waiting
	env         map[string]string
	buttons     []button
	token       string
	apply       func(choice int) (int, error) // with c.mu held, when it ends; -1 when nobody answered
	waiters     int                           // calls waiting for the answer; c.mu guards it
	done        chan struct{}
	choice      int // the effective button, or -1 when nobody answered; set before done closes
	saveErr     error
	ended       bool
	alone       time.Time   // when it ends if no subscriber can answer it; zero when it ends with its prompt
	sys         *sysRequest // set when it is a dialog of the system's, not a prompt of ours
	answered    string      // the button pressed from outside, for a dialog of the system's
	subject     string      // the app or site an approval is about: a rule the user makes may answer it
	subjectName string      // human-readable name for save-failure notices
	session     string      // the session that opened the prompt
	subjects    []string    // apps or sites that must stay allowed for non-approval prompts
	places      []string    // window, tab, or cross-channel scopes of a dangerous_action prompt
	mutated     bool        // withdrawn because a matching window or tab mutated while waiting
}

// prompt is a question for the user, on the Mac and to subscribers.
type prompt struct {
	kind, title, message, icon, session string
	subject, subjectName                string   // an approval's app or site
	subjects                            []string // apps or sites that must stay allowed for non-approval prompts
	places                              []string // window, tab, or cross-channel scopes of a dangerous_action prompt
	badge, tint                         string  // the Mac's banner: the icon's corner, and a color for a warning
	remoteBody                          string  // what subscribers read when it differs from the Mac's message
	origin                              *Origin // who asked, when already known
	env                                 map[string]string
	outlives                            bool // while a subscriber can answer, it stays after the call returns
	buttons                             []button
	def                                 int
	timeout                             time.Duration
	apply                               func(choice int) (int, error)
}

func randomText(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// connected reports whether anything is subscribed. c.mu is held.
func (c *Controller) connected() bool { return len(c.subs) > 0 }

// covered reports whether a subscriber takes requests from this origin: it named a variable
// the origin has, or named none and takes all. An agent nobody connected looks after keeps
// waiting at the Mac, where someone can answer it. c.mu is held.
func (c *Controller) covered(env map[string]string) bool {
	for s := range c.subs {
		if len(s.env) == 0 {
			return true
		}
		for _, n := range s.env {
			if _, ok := env[n]; ok {
				return true
			}
		}
	}
	return false
}

// open shows a prompt on the Mac and offers it to subscribers, with one call waiting for
// it. c.mu is held.
func (c *Controller) open(p prompt) *pending {
	lifetime := p.timeout
	if p.outlives {
		lifetime = connectedTimeout
	}
	id := randomText(12)
	spec := promptSpec(p.title, p.message, p.icon, p.badge, p.tint, p.buttons, p.def, 0)
	spec.Token = id
	b, shows := c.banners.add(spec)
	now := time.Now().UTC().Truncate(time.Second)
	expires := now.Add(lifetime)
	if !shows { // its time runs from when it shows
		expires = now.Add(connectedTimeout)
	}
	r := &pending{buttons: p.buttons, token: id, apply: p.apply, waiters: 1, done: make(chan struct{}), choice: -1,
		subject: p.subject, subjectName: p.subjectName, session: p.session, subjects: slices.Clone(p.subjects), places: slices.Clone(p.places)}
	body := p.remoteBody
	if body == "" {
		body = p.message
	}
	r.req = Waiting{ID: id, CreatedAt: now, ExpiresAt: expires, Source: "ucu", Kind: p.kind, Title: p.title, Body: body}
	for _, b := range p.buttons {
		if !b.local {
			r.req.Actions = append(r.req.Actions, Action{ID: b.id, Label: b.label, Style: b.style})
		}
	}
	if p.origin != nil {
		r.req.Origin, r.env = *p.origin, p.env
	} else {
		r.req.Origin, r.env = originOf(c.callers[p.session])
	}
	c.waiting[id] = r
	c.publish(func(s *Subscription) Event {
		req := r.req.forSub(r.env, s.env)
		return Event{Type: "request.opened", Request: &req}
	})
	go func() {
		choice := c.banners.show(b, lifetime.Seconds(), func() { c.showing(r, p, lifetime, !shows) })
		reason := "answered_on_mac"
		if choice < 0 {
			reason = "dismissed" // paused; when it ran out or was answered from outside, this is ignored or says so
			if time.Now().After(r.req.ExpiresAt) {
				reason = "expired"
			}
		}
		c.finish(r, choice, reason)
	}()
	return r
}

// showing starts the time of a request whose banner now shows; waited says others filled
// the screen before.
func (c *Controller) showing(r *pending, p prompt, lifetime time.Duration, waited bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r.ended {
		return
	}
	if waited {
		r.req.ExpiresAt = time.Now().UTC().Truncate(time.Second).Add(lifetime)
		c.publish(func(s *Subscription) Event {
			req := r.req.forSub(r.env, s.env)
			return Event{Type: "request.updated", Request: &req}
		})
	}
	if p.outlives { // with nobody looking after it, it ends when the Mac's prompt always did
		r.alone = time.Now().Add(p.timeout)
		time.AfterFunc(p.timeout, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.expireUnwatched()
		})
	}
}

// expireUnwatched ends the requests kept past their own time only because a subscriber
// could answer them, once none can: calls waiting for them return. c.mu is held.
func (c *Controller) expireUnwatched() {
	for _, r := range c.waiting {
		if !r.alone.IsZero() && time.Now().After(r.alone) && !c.covered(r.env) {
			go func() {
				if c.finish(r, -1, "expired") {
					c.banners.dismiss(r.token)
				}
			}()
		}
	}
}

// finish settles a request once, whichever side answers first, and reports whether this
// answer was the one.
func (c *Controller) finish(r *pending, choice int, reason string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.end(r, choice, reason)
}

// end is finish with c.mu held.
func (c *Controller) end(r *pending, choice int, reason string) bool {
	if r.ended {
		return false
	}
	r.ended, r.choice = true, choice
	delete(c.waiting, r.req.ID)
	if r.apply != nil {
		choice, r.saveErr = r.apply(choice)
		r.choice = choice
	}
	action := r.answered
	if choice >= 0 {
		action = r.buttons[choice].id
	}
	saveErr := ""
	if r.saveErr != nil {
		saveErr = r.saveErr.Error()
		if reason == "answered_on_mac" {
			go c.notifySaveError(r.subjectName, action, r.saveErr)
		}
	}
	waiting := r.waiters > 0
	c.publish(func(*Subscription) Event {
		return Event{Type: "request.closed", ID: r.req.ID, Reason: reason, Action: action, SaveError: saveErr, CallWaiting: &waiting}
	})
	close(r.done)
	return true
}

func (c *Controller) notifySaveError(subject, action string, err error) {
	if subject == "" {
		subject = l10n.T("this item")
	}
	msg := l10n.F("Your choice for %s applies to this session only (%v).", subject, err)
	if action == "deny" {
		msg = l10n.F("Your refusal for %s lasts 10 minutes only (%v).", subject, err)
	}
	spec := promptSpec(
		l10n.T("Could not save setting"),
		msg,
		"exclamationmark.triangle.fill", "ucu", "yellow",
		[]button{{id: "ok", label: l10n.T("OK"), style: "primary"}}, 0, 0,
	)
	spec.Token = randomText(12)
	b, _ := c.banners.add(spec)
	c.banners.show(b, 10, func() {})
}

// await waits for the answer to a request this call counted itself in on. While a program
// looks after it, the call returns first and the request stays open, so the agent's next
// call finds the answer. ctx ends when the agent stops waiting: the call leaves the
// request, and nothing it asked for happens, even when the answer came at that moment.
func (c *Controller) await(ctx context.Context, r *pending, rejoined bool, what string) error {
	wait := callWait
	if rejoined {
		wait = rejoinWait
	}
	start := time.Now()
	for {
		select {
		case <-r.done:
			if ctx.Err() != nil {
				c.leave(r)
				return errGone(what)
			}
			return nil
		case <-ctx.Done():
			c.leave(r)
			return errGone(what)
		case <-time.After(time.Second):
		}
		c.mu.Lock()
		c.reload() // a rule written into the file by hand may answer it (settle)
		leave := !r.ended && time.Since(start) >= wait && c.covered(r.env)
		if leave {
			r.waiters--
		}
		c.mu.Unlock()
		if leave {
			return fmt.Errorf("waiting for the user to answer: %s. Do not keep calling: work on something else or end your turn, and call again after they answer", what)
		}
	}
}

// leave takes a call that stopped waiting off its request. The last one to go takes the
// request back: its banner closes, and an answer that comes later does nothing.
func (c *Controller) leave(r *pending) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r.waiters--
	if r.waiters == 0 && c.end(r, -1, "withdrawn") {
		c.banners.dismiss(r.token)
	}
}

// errGone says a call ended before the user answered, so what it asked for was not done.
func errGone(what string) error {
	return fmt.Errorf("the call ended before the user answered on %s, so nothing was done", what)
}

// Answer is the reply of a subscriber to a request.
type Answer struct {
	ID       string `json:"id"`
	Action   string `json:"action"`
	Password string `json:"password,omitempty"`
}

// Answer errors, as codes the subscriber can tell apart.
var (
	ErrExpired = errors.New("expired")
	ErrInvalid = errors.New("invalid")
	ErrBusy    = errors.New("busy")
)

// AnswerResult is what took effect for an answer: Action may differ from the requested
// action when an "always" choice could not be saved and fell back to this session only.
// Notice carries an advisory message when the dialog's outcome could not be verified.
type AnswerResult struct {
	Action    string
	SaveError string
	Notice    string
}

// Respond applies a subscriber's answer.
func (c *Controller) Respond(a Answer) error {
	_, err := c.RespondDetail(a)
	return err
}

// RespondDetail applies a subscriber's answer and reports what took effect and whether
// saving a permanent rule failed.
func (c *Controller) RespondDetail(a Answer) (AnswerResult, error) {
	c.mu.Lock()
	c.reload() // a rule written to the file may have denied or revoked a confirmation's app
	r := c.waiting[a.ID]
	if r == nil || time.Now().After(r.req.ExpiresAt) {
		c.mu.Unlock()
		return AnswerResult{}, ErrExpired
	}
	if r.sys != nil {
		c.mu.Unlock()
		return c.answerSystem(r, a)
	}
	if r.req.Kind != "app_access" && len(r.subjects) > 0 && !c.subjectsAllowed(r.session, r.subjects) {
		token := r.token
		ended := c.end(r, -1, "withdrawn")
		c.mu.Unlock()
		if ended {
			c.banners.dismiss(token)
		}
		return AnswerResult{}, ErrExpired
	}
	choice := -1
	for i, b := range r.buttons {
		if b.id == a.Action && !b.local {
			choice = i
		}
	}
	if choice < 0 {
		c.mu.Unlock()
		return AnswerResult{}, ErrInvalid
	}
	token := r.token
	ended := c.end(r, choice, "answered")
	var out AnswerResult
	if ended {
		if r.choice >= 0 {
			out.Action = r.buttons[r.choice].id
		}
		if r.saveErr != nil {
			out.SaveError = r.saveErr.Error()
		}
	}
	c.mu.Unlock()
	if !ended {
		return AnswerResult{}, ErrExpired // answered by someone else first
	}
	c.banners.dismiss(token)
	return out, nil
}

// Subscribe starts receiving events, beginning with what is waiting now. env names the
// variables to report from each request's origin.
func (c *Controller) Subscribe(env []string) *Subscription {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := &Subscription{C: make(chan Event, 64), env: env}
	reqs := []Waiting{}
	for _, r := range c.waiting {
		reqs = append(reqs, r.req.forSub(r.env, env))
	}
	s.C <- Event{Type: "snapshot", Requests: &reqs}
	c.subs[s] = struct{}{}
	c.startWatching()
	return s
}

// Unsubscribe ends a subscription; closing twice is fine.
func (c *Controller) Unsubscribe(s *Subscription) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.subs[s]; ok {
		delete(c.subs, s)
		close(s.C)
		c.expireUnwatched()
	}
}

// publish sends an event to every subscriber. c.mu is held.
func (c *Controller) publish(ev func(*Subscription) Event) {
	dropped := false
	for s := range c.subs {
		select {
		case s.C <- ev(s):
		default:
			delete(c.subs, s)
			close(s.C)
			dropped = true
		}
	}
	if dropped {
		c.expireUnwatched()
	}
}

// ErrNoScreenshot says no window could be shown to be the dialog's: better none than
// another dialog's picture.
var ErrNoScreenshot = errors.New("no_screenshot")

// RequestScreenshot is a picture of a system dialog as it is now. A request that could not
// be pictured stops saying it has a picture, and one that now can says so again.
func (c *Controller) RequestScreenshot(id string) ([]byte, error) {
	c.mu.Lock()
	r := c.waiting[id]
	if r == nil || r.sys == nil {
		c.mu.Unlock()
		return nil, ErrExpired
	}
	s, title := r.sys.seen, r.req.Title
	d := s.dialog // as last read: a Touch ID face turns into a taller password one
	c.mu.Unlock()
	png, err := dialogPicture(d, title)
	c.setPicture(s, err == nil)
	return png, err
}

// dialogPicture is a picture of a dialog. A window other than the dialog's own counts only
// when its text shows the dialog's title.
func dialogPicture(d platform.SysDialog, title string) ([]byte, error) {
	// The window that shows it may appear after the one that answers for it was found.
	if !d.Hosted {
		d.Shots = platform.SystemDialogShots(d.Window)
	}
	for _, shot := range d.Shots {
		pic := drawnPicture(shot)
		if pic != nil && (shot.Window == d.Window || d.Hosted || showsTitle(pic, title)) {
			return pic, nil
		}
	}
	return nil, ErrNoScreenshot
}

// drawnPicture is a window's picture, or nil when it shows nothing even after a moment:
// one that has just appeared may not be drawn yet.
func drawnPicture(shot platform.SysShot) []byte {
	for try := 0; try < 6; try++ {
		if try > 0 {
			time.Sleep(200 * time.Millisecond)
		}
		pic, err := platform.CaptureWindow(shot.Window, int(shot.W*2), int(shot.H*2))
		if err != nil {
			return nil
		}
		if !blank(pic) {
			return pic
		}
	}
	return nil
}

// blank reports whether a picture shows nothing: every pixel alike, as in a window not
// drawn yet or one kept hidden. Such a picture compresses to a few kilobytes, not always
// under a size that could tell it.
func blank(b []byte) bool {
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return true
	}
	r := img.Bounds()
	r0, g0, b0, a0 := img.At(r.Min.X, r.Min.Y).RGBA()
	for y := r.Min.Y; y < r.Max.Y; y += 2 {
		for x := r.Min.X; x < r.Max.X; x += 2 {
			if r1, g1, b1, a1 := img.At(x, y).RGBA(); r1 != r0 || g1 != g0 || b1 != b0 || a1 != a0 {
				return false
			}
		}
	}
	return true
}

// showsTitle reports whether a picture's text holds the start of a title, read past line
// breaks, spaces and quotation marks.
func showsTitle(png []byte, title string) bool {
	plain := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) || unicode.IsPunct(r) {
				return -1
			}
			return r
		}, s)
	}
	want := []rune(plain(title))
	if len(want) == 0 {
		return false
	}
	if len(want) > 8 {
		want = want[:8]
	}
	boxes, err := platform.OCR(png)
	if err != nil {
		return false
	}
	var text strings.Builder
	for _, b := range boxes {
		text.WriteString(b.Text)
	}
	return strings.Contains(plain(text.String()), string(want))
}

// NoteCaller remembers which process a session's calls came from, for the origin of
// what it asks.
func (c *Controller) NoteCaller(session string, pid int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if pid > 0 {
		c.callers[session] = pid
	}
}

// originFor is who a session's calls come from. It reads the process chain, so c.mu is
// not held.
func (c *Controller) originFor(session string) (Origin, map[string]string) {
	c.mu.Lock()
	pid := c.callers[session]
	c.mu.Unlock()
	return originOf(pid)
}

func originOf(pid int) (Origin, map[string]string) {
	if pid <= 0 {
		return Origin{}, nil
	}
	o, env := Origin{PID: pid}, map[string]string{}
	for _, p := range platform.ProcessChain(pid) {
		o.Chain = append(o.Chain, Proc{p.PID, p.Path})
		for k, v := range p.Env {
			if _, seen := env[k]; !seen {
				env[k] = v
			}
		}
	}
	return o, env
}

// forSub is the request with only the variables this subscriber asked for.
func (w Waiting) forSub(env map[string]string, names []string) Waiting {
	w.Origin.Env = map[string]string{}
	for _, n := range names {
		if v, ok := env[n]; ok {
			w.Origin.Env[n] = v
		}
	}
	return w
}
