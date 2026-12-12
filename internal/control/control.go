package control

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"ucu/internal/l10n"
	"ucu/internal/platform"
)

// Subject is what an agent wants to see or operate: an app by bundle id, the whole screen,
// the titles of all windows, or a web site.
type Subject struct {
	ID   string // bundle id, "desktop", "window_titles" or a site's
	Name string
	Icon string // app bundle path, or an SF Symbol name
}

// Desktop is the whole screen (get_desktop_state, menu bar and Dock items).
var Desktop = Subject{ID: "desktop", Name: l10n.T("Entire Screen"), Icon: "display"}

// WindowTitles is the titles of every app's windows (list_windows without an app), and
// nothing more of them: seeing or operating an app still takes that app's own approval.
var WindowTitles = Subject{ID: "window_titles", Name: l10n.T("Titles of All Windows"), Icon: "macwindow.on.rectangle"}

// SitePrefix starts the id of a web site reached through the browser extension:
// "site:https://github.com". Sites are approved like apps: for a session, or for good
// and for every agent (see Config).
const SitePrefix = "site:"

// ErrPaused is returned for every call while the user has paused agents.
var ErrPaused = errors.New("paused by the user: agents wait until they resume from the ucu icon in the menu bar. " +
	"Tell the user what you were about to do and call again after they resume")

// Controller applies the user's decisions to tool calls.
type Controller struct {
	mu          sync.Mutex
	pushMu      sync.Mutex // one push at a time
	cfg         Config
	cfgErr      error // the settings file does not parse; cfg is the last that did
	cfgStamp    stamp // the file cfg was read from
	cfgRead     bool
	paused      bool
	session     map[string]bool      // session|id allowed for that session
	declined    map[string]time.Time // session|id the user turned down
	payments    map[string]time.Time // session|page the user allowed
	asking      map[string]*pending  // what is being asked, by what it is about
	waiting     map[string]*pending  // the same, by request id
	once        map[string]time.Time // a dangerous action the user allowed from afar
	names       map[string]string    // bundle id -> app name, for the menu
	subs        map[*Subscription]struct{}
	callers     map[string]int // session -> the process its calls came from
	watching    bool           // the system dialog watcher runs
	dialogs     map[uint32]*sysSeen
	rules       []Rule
	rulesLoaded bool
	hosted      map[uint32]*hostedRead // what hosted dialogs' pictures said

	activity map[string]activity // session -> what it last did
	update   string              // a newer version, downloaded and checked
	onPause  []func()
	hooks    Hooks
}

// Hooks are what the controller calls out to. The daemon gives them, once.
type Hooks struct {
	// RealInput clicks the points of a dialog that takes nothing else, typing the password
	// after the first: the engine's, which owns the real keyboard and mouse.
	RealInput func(d platform.SysDialog, points [][2]float64, password string) error
	Quit      func() // the user quit UCU
	Opened    func() // the user opened UCU.app
	UpdateNow func() // the user asked for the downloaded update now
}

// New loads the settings. Nothing shows until Start.
func New() *Controller {
	c := &Controller{
		session: map[string]bool{}, declined: map[string]time.Time{},
		payments: map[string]time.Time{}, asking: map[string]*pending{}, waiting: map[string]*pending{},
		once: map[string]time.Time{}, names: map[string]string{}, subs: map[*Subscription]struct{}{}, callers: map[string]int{},
		dialogs: map[uint32]*sysSeen{}, hosted: map[uint32]*hostedRead{}, activity: map[string]activity{},
	}
	c.reload()
	return c
}

// Start shows the menu bar item and takes its choices, and installs the pause shortcut.
func (c *Controller) Start(h Hooks) {
	c.hooks = h
	platform.OnStatusAction(c.statusAction)
	platform.OnSiteInput(c.siteInput)
	platform.OnPauseShortcut(func() { c.SetPaused(true) })
	c.installShortcut()
	c.push()
}

// installShortcut watches for the pause shortcut once Input Monitoring is granted. It
// never asks by itself: the menu bar item offers to, when the user wants the shortcut.
func (c *Controller) installShortcut() bool {
	if !platform.InputMonitoringGranted() {
		return false
	}
	c.mu.Lock()
	shortcut := c.cfg.PauseShortcut
	c.mu.Unlock()
	platform.SetPauseShortcut(shortcut)
	return true
}

// OnPause registers work to do when the user pauses agents (closing menus left open).
func (c *Controller) OnPause(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onPause = append(c.onPause, f)
}

// Ready refuses calls while agents are paused or the screen cannot be used.
func (c *Controller) Ready() error {
	if c.Paused() {
		return ErrPaused
	}
	if platform.ScreenLocked() {
		return errors.New("the screen is locked; ucu cannot see or operate apps until the user unlocks it")
	}
	if platform.DisplayAsleep() {
		return errors.New("the display is asleep; ucu cannot see or operate apps until it wakes")
	}
	return nil
}

// Paused reports whether the user paused all agents.
func (c *Controller) Paused() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.paused
}

// SetPaused pauses or resumes all agents. Pausing also closes open prompts as declined.
func (c *Controller) SetPaused(p bool) {
	c.mu.Lock()
	changed := c.paused != p
	c.paused = p
	hooks := append([]func(){}, c.onPause...)
	c.mu.Unlock()
	if !changed {
		return
	}
	log.Printf("agents paused: %v", p)
	if p {
		platform.DismissPrompts()
		for _, f := range hooks {
			f()
		}
	}
	c.push()
}

// Approve asks the user before an agent first sees or operates an app, a site or the
// whole screen. "Always" answers hold for every agent; the others for this session.
func (c *Controller) Approve(ctx context.Context, session, client string, s Subject) error {
	key := session + "|" + s.ID
	rejoined := false
	for {
		c.mu.Lock()
		c.reload() // the file may have been edited by hand
		c.names[s.ID] = s.Name
		switch {
		case c.cfg.denied(s.ID):
			c.mu.Unlock()
			return fmt.Errorf("the user does not let agents use %s; %s", s.Name, withoutIt(s))
		case c.cfg.allowed(s.ID) || c.session[key]:
			c.mu.Unlock()
			return nil
		case time.Since(c.declined[key]) < 10*time.Minute:
			c.mu.Unlock()
			return fmt.Errorf("the user declined access to %s for this session; %s", s.Name, withoutIt(s))
		}
		var r *pending
		r, rejoined = c.ask(s.ID, func() *pending { return c.openApproval(session, client, s, key) })
		c.mu.Unlock()
		if err := c.await(ctx, r, rejoined, "access to "+s.Name); err != nil {
			return err
		}
		if r.choice < 0 {
			if c.Paused() {
				return ErrPaused
			}
			return fmt.Errorf("the user did not answer the request to operate %s; ask them in the conversation, then call again", s.Name)
		}
		rejoined = false // the answer may not cover this session: look again
	}
}

// withoutIt tells an agent how to go on after a refusal.
func withoutIt(s Subject) string {
	if s.ID == WindowTitles.ID { // refused once, or it asks for every app in turn
		return "do not ask again or go through the apps one by one; list_apps gives how many windows each has open"
	}
	return "do not ask again, work without it"
}

// ask opens the question about key, or joins the one already open: one question per thing
// asked, however many calls wait for it. It is asked again once answered. c.mu is held.
func (c *Controller) ask(key string, open func() *pending) (r *pending, rejoined bool) {
	if r = c.asking[key]; r != nil {
		r.waiters++
		return r, true
	}
	r = open()
	c.asking[key] = r
	then := r.apply
	r.apply = func(choice int) {
		delete(c.asking, key)
		if then != nil {
			then(choice)
		}
	}
	return r, false
}

// openApproval puts the question about an app or site to the user. c.mu is held.
func (c *Controller) openApproval(session, client string, s Subject, key string) *pending {
	who := Display(client)
	title := l10n.F("%[1]s wants to use %[2]s", who, s.Name)
	message := l10n.F("If you allow it, it can view the windows of %s and click and type in the background.", s.Name)
	switch {
	case s.ID == Desktop.ID:
		title = l10n.F("%s wants to use the entire screen", who)
		message = l10n.T("If you allow it, it can view the entire screen and click the menu bar and Dock.")
	case s.ID == WindowTitles.ID:
		title = l10n.F("%s wants to view the titles of all windows", who)
		message = l10n.T("If you allow it, it can see which windows each app has open, but not what is in them.")
	case strings.HasPrefix(s.ID, SitePrefix):
		title = l10n.F("%[1]s wants to access %[2]s", who, s.Name)
		message = l10n.T("If you allow it, it can read this site’s tabs through the browser extension and click and type in them.")
	}
	return c.open(prompt{
		kind: "app_access", session: session, subject: s.ID, icon: s.Icon, badge: "ucu", def: 2, timeout: 2 * time.Minute, outlives: true,
		title: title, message: message,
		buttons: []button{{id: "deny_always", label: l10n.T("Always Deny"), style: "destructive", extra: true}, {id: "deny", label: l10n.T("Don’t Allow")},
			{id: "allow_session", label: l10n.T("Allow for This Session"), style: "primary"}, {id: "allow_always", label: l10n.T("Always Allow"), extra: true}},
		apply: func(choice int) {
			c.reload()
			ruled := choice == 0 && c.cfg.denied(s.ID) || choice == 3 && c.cfg.allowed(s.ID) // a rule the user made answered it (settle)
			if (choice == 0 || choice == 3) && !ruled {
				next := c.cfg.clone()
				next.decide(s.ID, choice == 3)
				if err := c.saveConfig(next); err != nil { // then it holds for this session
					log.Printf("saving approvals: %v", err)
					choice = map[int]int{0: 1, 3: 2}[choice]
				}
				go c.push()
			}
			switch choice {
			case 2:
				c.session[key] = true
			case 1:
				c.declined[key] = time.Now()
			}
		},
	})
}

// settle answers the approvals still waiting that the settings now decide, as when the
// user allows every website or a whole domain, or allows or denies an app, while its
// banner is open: the banner closes and the calls go on or are refused. c.mu is held.
func (c *Controller) settle() {
	for _, r := range c.waiting {
		var answer string
		switch {
		case r.subject == "":
			continue
		case c.cfg.denied(r.subject):
			answer = "deny_always"
		case c.cfg.allowed(r.subject):
			answer = "allow_always"
		default:
			continue
		}
		i := slices.IndexFunc(r.buttons, func(b button) bool { return b.id == answer })
		if c.end(r, i, "answered_on_mac") {
			hidePrompt(r.token)
		}
	}
}

// EndSession forgets what the user decided for a session whose connection ended: what it
// was allowed and refused, its payment pages, where its calls came from.
func (c *Controller) EndSession(session string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	mine := func(key string) bool {
		parts := strings.Split(key, "|")
		return slices.Contains(parts, session)
	}
	for _, m := range []map[string]time.Time{c.declined, c.payments, c.once} {
		maps.DeleteFunc(m, func(k string, _ time.Time) bool { return mine(k) })
	}
	maps.DeleteFunc(c.session, func(k string, _ bool) bool { return mine(k) })
	delete(c.callers, session)
	delete(c.activity, session)
}

// Allowed reports an approval the user already gave, for good or for this session,
// without asking. It decides which browser tabs an agent gets to see at all.
func (c *Controller) Allowed(session, id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reload()
	return c.cfg.allowed(id) || (c.session[session+"|"+id] && !c.cfg.denied(id))
}

// Denied reports whether the user lets no agent use an app, whatever else they allowed.
func (c *Controller) Denied(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reload()
	return c.cfg.denied(id)
}

// Aside lets other calls have the app while a call waits for the user. The function it
// returns takes the app back, and reports whether no other call had it meanwhile: the
// window the action was aimed at may have changed under it otherwise. A call that holds
// no app passes nil.
type Aside func() (back func() bool)

// errChanged says an action the user allowed did not go ahead: the app changed meanwhile.
func errChanged(what string) error {
	return fmt.Errorf("another call used the app while the user was deciding on %s, so it did not go ahead; read the window again and retry if it still applies", what)
}

// waitAside waits for the answer to r with the app set aside, and reports whether the
// app stayed as it was.
func (c *Controller) waitAside(ctx context.Context, r *pending, rejoined bool, what string, aside Aside) (unchanged bool, err error) {
	if aside == nil {
		return true, c.await(ctx, r, rejoined, what)
	}
	back := aside()
	err = c.await(ctx, r, rejoined, what)
	return back(), err
}

// ConfirmRisky shows what is about to happen (title, in the user's words; what, in the
// agent's) with a 2-second countdown the user can cancel; the action goes ahead when the
// countdown ends. Someone who has left cannot cancel in 2 seconds, so while they are away
// and a subscriber may reach them it waits for an answer. A go-ahead lets the same action
// of the same session in the same app through once, also when it came after the call
// returned.
func (c *Controller) ConfirmRisky(ctx context.Context, session, client, title, what, appPath string, aside Aside) error {
	key := "risky|" + session + "|" + appPath + "|" + what
	c.mu.Lock()
	c.reload()
	on := c.cfg.confirmRisky()
	allowed := time.Since(c.once[key]) < 10*time.Minute
	delete(c.once, key)
	c.mu.Unlock()
	if !on || allowed {
		return nil
	}
	// Away takes no input for a while, and a subscriber for this agent: the first is cheap
	// to know, the second needs the process chain.
	var origin Origin
	var env map[string]string
	idle := platform.UserIdleSeconds() > awayAfter.Seconds()
	if idle {
		origin, env = c.originFor(session)
	}
	c.mu.Lock()
	away := idle && c.covered(env)
	var r *pending
	rejoined := false
	if away {
		r, rejoined = c.ask(key, func() *pending {
			return c.open(prompt{
				kind: "dangerous_action", session: session, origin: &origin, env: env,
				icon: "exclamationmark.triangle.fill", tint: "yellow", badge: appPath,
				def: 1, timeout: 2 * time.Minute, outlives: true,
				title: title, message: l10n.F("%s started this and is waiting for you.", Display(client)),
				buttons: []button{{id: "cancel", label: l10n.T("Cancel")}, {id: "run", label: l10n.T("Go Ahead"), style: "destructive"}},
				apply: func(choice int) {
					if choice == 1 {
						c.once[key] = time.Now()
					}
				},
			})
		})
	}
	c.mu.Unlock()
	cancelled := fmt.Errorf("the user cancelled: %s. Do not retry it; ask them in the conversation what to do instead", what)
	if away {
		unchanged, err := c.waitAside(ctx, r, rejoined, what, aside)
		if err != nil {
			return err
		}
		if r.choice == 1 {
			// One go-ahead lets one action through: calls of one agent run side by side and
			// may wait on the same question. A call whose app changed leaves it to its retry.
			c.mu.Lock()
			_, left := c.once[key]
			if left && unchanged {
				delete(c.once, key)
			}
			c.mu.Unlock()
			if !left || !unchanged {
				return errChanged(what)
			}
			return nil
		}
	} else if showPrompt(promptSpec(title, l10n.F("%s started this. It goes ahead unless you cancel.", Display(client)),
		"exclamationmark.triangle.fill", appPath, "yellow", []button{{label: l10n.T("Cancel")}, {label: l10n.T("Go Ahead Now")}}, 1, 2), 30) == 1 {
		if ctx.Err() != nil {
			return errGone(what)
		}
		return nil
	}
	if c.Paused() {
		return ErrPaused
	}
	return cancelled
}

// ConfirmPayment asks before acting on a checkout or payment page. It does not go ahead
// by itself; an allowed page stays allowed for this session for 10 minutes.
func (c *Controller) ConfirmPayment(ctx context.Context, session, client, page, appPath string, aside Aside) error {
	key := client + "|" + session + "|" + page
	c.mu.Lock()
	c.reload()
	if !c.cfg.confirmRisky() || time.Since(c.payments[key]) < 10*time.Minute {
		c.mu.Unlock()
		return nil
	}
	r, rejoined := c.ask(key, func() *pending {
		return c.open(prompt{
			kind: "payment", session: session, icon: "creditcard.fill", tint: "yellow", badge: appPath,
			def: 1, timeout: 2 * time.Minute, outlives: true,
			title:   l10n.F("%s is on a payment page", Display(client)),
			message: page + "\n" + l10n.T("If you allow it, it can keep clicking and typing on this page for 10 minutes."),
			buttons: []button{{id: "block", label: l10n.T("Block")}, {id: "allow", label: l10n.T("Allow"), style: "primary"}},
			apply: func(choice int) {
				if choice == 1 {
					c.payments[key] = time.Now()
				}
			},
		})
	})
	c.mu.Unlock()
	what := "acting on the payment page " + page
	unchanged, err := c.waitAside(ctx, r, rejoined, what, aside)
	if err != nil {
		return err
	}
	if r.choice == 1 {
		if !unchanged { // the page stays allowed: the retry goes ahead
			return errChanged(what)
		}
		return nil
	}
	if c.Paused() {
		return ErrPaused
	}
	return fmt.Errorf("the user did not allow actions on the payment page %s; let them finish it, or ask in the conversation", page)
}

// HandOff shows the agent's request to the user and waits until they press Done (true)
// or Cancel (false), for up to 10 minutes. Done is for the Mac: the step happens there.
func (c *Controller) HandOff(ctx context.Context, session, client, app, appPath, message string) (bool, error) {
	title, icon := l10n.F("%s needs you to take over", Display(client)), "hand.raised"
	if app != "" {
		title = l10n.F("%[1]s needs you in %[2]s", Display(client), app)
	}
	if appPath != "" {
		icon = appPath
	}
	c.mu.Lock()
	r := c.open(prompt{
		kind: "ask_user", session: session, icon: icon, badge: "ucu", def: 1, timeout: 10 * time.Minute,
		title: title, message: message + "\n" + l10n.T("Click Done when you’re finished."),
		remoteBody: message + "\n" + l10n.T("This step has to be done on the Mac."),
		buttons:    []button{{id: "cancel", label: l10n.T("Cancel")}, {id: "done", label: l10n.T("Done"), style: "primary", local: true}},
	})
	c.mu.Unlock()
	select {
	case <-r.done:
	case <-ctx.Done():
		c.leave(r)
		return false, errGone("the hand-off")
	}
	switch r.choice {
	case 1:
		return true, nil
	case 0:
		return false, nil
	}
	if c.Paused() {
		return false, ErrPaused
	}
	return false, errors.New("the user did not answer in time")
}

// Display turns an MCP client name into the product name users know.
func Display(client string) string {
	switch strings.ToLower(client) {
	case "claude-code":
		return "Claude Code"
	case "codex-mcp-client", "codex":
		return "Codex"
	case "antigravity-client":
		return "Antigravity"
	case "cursor-vscode", "cursor":
		return "Cursor"
	case "pi":
		return "Pi"
	case "", "cli":
		return l10n.T("Command Line")
	}
	return client
}
