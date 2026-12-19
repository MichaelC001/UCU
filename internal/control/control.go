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

	"ucu/internal/agents"
	"ucu/internal/l10n"
	"ucu/internal/platform"
)

// Subject is what an agent wants to see or operate: an app, the whole screen,
// the titles of all windows, or a web site.
type Subject struct {
	ID   string // platform.Identity, "desktop", "window_titles" or a site's
	Name string
	Icon string // app bundle path, or an SF Symbol name

	// Folder is where an app is when another one of the same name runs, and "" otherwise.
	// It looks at the running apps, so only a banner asks for it.
	Folder func() string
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
var ErrPaused = errors.New("paused by the user: agents wait until they resume from the ucu icon in the " +
	platform.StatusArea + ". " +
	"Tell the user what you were about to do and call again after they resume")

// RiskyScope binds a one-time risky confirmation to the app or site that must stay allowed,
// the exact action target it covers, and the window, tab, or cross-channel places whose
// mutations invalidate it.
type RiskyScope struct {
	Subjects []string // apps or sites that must stay allowed
	Key      string   // unclipped identity of the exact button, window/tab, title/URL or menu path
	Places   []string // window, tab, or cross-channel keys: mutating any invalidates pending or unused grants
}

// grant is a time-limited approval kept for a session (one-time risky action or payment page).
type grant struct {
	at       time.Time
	session  string
	subjects []string
	places   []string
}

var userIdle = platform.UserIdleSeconds // a variable for tests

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
	payments    map[string]grant     // session|page the user allowed
	asking      map[string]*pending  // what is being asked, by what it is about
	waiting     map[string]*pending  // the same, by request id
	once        map[string]grant     // a dangerous action the user allowed from afar
	placeSeq    map[string]uint64    // per-place mutation counter so local countdowns notice mutations too
	handed      map[string]handed    // hand-offs the user answered between two calls
	names       map[string]string    // subject's id -> app name, for the menu
	subs        map[*Subscription]struct{}
	callers     map[string]int // session -> the process its calls came from
	watching    bool           // the system dialog watcher runs
	dialogs     map[uint32]*sysSeen
	autoDialogs map[uint32]*sysAuto // per-window auto-fill/busy state kept across reconnects until the window closes
	rules       []Rule
	rulesLoaded bool
	hosted      map[uint32]*hostedRead // what hosted dialogs' pictures said
	banners     bannerQueue            // has its own lock

	activity          map[string]activity // session -> what it last did
	extensionOutdated bool
	extensionView     platform.ExtensionView
	manualUpdate      string
	update            string // a newer version ready to install (macOS) or available to download (Windows)
	updateState       string // "", "downloading", "installing"
	updateError       string // "", "download", "verify", "install"
	onPause           []func()
	hooks             Hooks
}

// Hooks are what the controller calls out to. The daemon gives them, once.
type Hooks struct {
	// RealInput clicks the points of a dialog that takes nothing else, typing the password
	// after the first: the engine's, which owns the real keyboard and mouse. beforeSend runs
	// once foreground input is acquired, right before the first click is sent.
	RealInput      func(d platform.SysDialog, points [][2]float64, password string, beforeSend func()) error
	Quit           func()       // the user quit UCU
	Opened         func()       // the user opened UCU.app
	ExtensionSetup func(string) // an action from the extension status row
	UpdateNow      func(string) // the user asked for the update now (selected version on Windows)
}

// New loads the settings. Nothing shows until Start.
func New() *Controller {
	c := &Controller{
		session: map[string]bool{}, declined: map[string]time.Time{},
		payments: map[string]grant{}, asking: map[string]*pending{}, waiting: map[string]*pending{},
		once: map[string]grant{}, placeSeq: map[string]uint64{}, handed: map[string]handed{}, names: map[string]string{}, subs: map[*Subscription]struct{}{}, callers: map[string]int{},
		dialogs: map[uint32]*sysSeen{}, autoDialogs: map[uint32]*sysAuto{}, hosted: map[uint32]*hostedRead{}, activity: map[string]activity{},
	}
	c.reload()
	return c
}

// Start shows the menu bar item and takes its choices, and installs the pause shortcut.
func (c *Controller) Start(h Hooks) {
	c.hooks = h
	agents.Dir = Home()
	c.startCodexIntegration()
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
	return DesktopReady()
}

// DesktopReady reports whether local input is available independent of the agent pause switch.
func DesktopReady() error {
	if platform.ScreenLocked() {
		return errors.New(platform.LockedOut())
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
		c.banners.dismissAll(func(*banner) bool { return true })
		for _, f := range hooks {
			f()
		}
	}
	c.push()
}

// Approve asks the user before an agent first sees or operates an app, a site or the
// whole screen. "Always" answers hold for every agent; the others for this session.
func (c *Controller) Approve(ctx context.Context, session, client string, s Subject) error {
	s.ID = canonicalID(s.ID)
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
			return fmt.Errorf("the user did not answer the request to operate %s; leave that app alone rather than reading it another way, ask them in the conversation, then call again", s.Name)
		}
		rejoined = false // the answer may not cover this session: look again
	}
}

// withoutIt tells an agent how to go on after a refusal.
func withoutIt(s Subject) string {
	if s.ID == WindowTitles.ID { // refused once, or it asks for every app in turn
		return "do not ask again or go through the apps one by one; list_apps gives how many windows each has open. If it may be a web page, there are still the tab the user is looking at (browser_tabs with active=true asks for its site only), a site you can name (site=...) and an address you know (browser_open); or ask the user where it is"
	}
	return "do not ask again or read it another way, work without it"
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
	r.apply = func(choice int) (int, error) {
		delete(c.asking, key)
		if then != nil {
			return then(choice)
		}
		return choice, nil
	}
	return r, false
}

// openApproval puts the question about an app or site to the user. c.mu is held.
func (c *Controller) openApproval(session, client string, s Subject, key string) *pending {
	who := Display(client)
	title := l10n.F("%[1]s wants to use %[2]s", who, s.Name)
	message := l10n.F("If you allow it, it can view the windows of %s and click and type in the background.", s.Name)
	if s.Folder != nil {
		if folder := []rune(s.Folder()); len(folder) > 0 {
			if n := len(folder) - 60; n > 0 { // its end tells two folders apart
				folder = append([]rune("…"), folder[n:]...)
			}
			message += "\n" + l10n.F("Location: %s", string(folder))
		}
	}
	switch {
	case s.ID == Desktop.ID:
		title = l10n.F("%s wants to use the entire screen", who)
		message = platform.ScreenApproval()
	case s.ID == WindowTitles.ID:
		title = l10n.F("%s wants to view the titles of all windows", who)
		message = l10n.T("If you allow it, it can see which windows each app has open, but not what is in them.")
	case strings.HasPrefix(s.ID, SitePrefix):
		title = l10n.F("%[1]s wants to access %[2]s", who, s.Name)
		message = l10n.T("If you allow it, it can read this site’s tabs through the browser extension and click and type in them.")
	}
	return c.open(prompt{
		kind: "app_access", session: session, subject: s.ID, subjectName: s.Name, icon: s.Icon, badge: "ucu", def: 2, timeout: 2 * time.Minute, outlives: true,
		title: title, message: message,
		buttons: []button{{id: "deny_always", label: l10n.T("Always Deny"), style: "destructive", extra: true}, {id: "deny", label: l10n.T("Don’t Allow")},
			{id: "allow_session", label: l10n.T("Allow for This Session"), style: "primary"}, {id: "allow_always", label: l10n.T("Always Allow"), extra: true}},
		apply: func(choice int) (int, error) {
			c.reload()
			ruled := choice == 0 && c.cfg.denied(s.ID) || choice == 3 && c.cfg.allowed(s.ID) // a rule the user made answered it (settle)
			var saveErr error
			if (choice == 0 || choice == 3) && !ruled {
				next := c.cfg.clone()
				next.decide(s.ID, choice == 3)
				if err := c.saveConfig(next); err != nil { // then it holds for this session
					log.Printf("saving approvals: %v", err)
					saveErr = err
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
			return choice, saveErr
		},
	})
}

// allowedLocked reports whether session may use id under current rules. c.mu is held.
func (c *Controller) allowedLocked(session, id string) bool {
	id = canonicalID(id)
	return c.cfg.allowed(id) || (c.session[session+"|"+id] && !c.cfg.denied(id))
}

// subjectsAllowed reports whether session may use every subject listed. c.mu is held.
func (c *Controller) subjectsAllowed(session string, subjects []string) bool {
	for _, id := range subjects {
		if id != "" && !c.allowedLocked(session, id) {
			return false
		}
	}
	return true
}

// deniedErr explains that a subject was denied or had its approval revoked. c.mu is held.
func (c *Controller) deniedErr(subjects []string) error {
	for _, id := range subjects {
		if name := c.names[id]; name != "" {
			return fmt.Errorf("the user no longer lets agents use %s", name)
		}
	}
	return errors.New("the user no longer lets agents use this app or site")
}

// settle answers the approvals still waiting that the settings now decide, as when the
// user allows every website or a whole domain, or allows or denies an app, while its
// banner is open: the banner closes and the calls go on or are refused. Denying or revoking
// an app or site also withdraws its open confirmation cards and drops stored grants.
// c.mu is held.
func (c *Controller) settle() {
	// Denying an app or site drops session grants for it, so removing the deny rule later
	// never revives an earlier session allowance.
	maps.DeleteFunc(c.session, func(k string, _ bool) bool {
		_, id, ok := strings.Cut(k, "|")
		return ok && c.cfg.denied(id)
	})
	maps.DeleteFunc(c.once, func(_ string, g grant) bool {
		return len(g.subjects) > 0 && !c.subjectsAllowed(g.session, g.subjects)
	})
	maps.DeleteFunc(c.payments, func(_ string, g grant) bool {
		return len(g.subjects) > 0 && !c.subjectsAllowed(g.session, g.subjects)
	})
	for _, r := range c.waiting {
		if r.req.Kind != "app_access" {
			if len(r.subjects) > 0 && !c.subjectsAllowed(r.session, r.subjects) {
				if c.end(r, -1, "withdrawn") {
					c.banners.dismiss(r.token)
				}
			}
			continue
		}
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
			c.banners.dismiss(r.token)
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
	maps.DeleteFunc(c.declined, func(k string, _ time.Time) bool { return mine(k) })
	maps.DeleteFunc(c.payments, func(k string, g grant) bool { return g.session == session || mine(k) })
	maps.DeleteFunc(c.once, func(k string, g grant) bool { return g.session == session || mine(k) })
	maps.DeleteFunc(c.session, func(k string, _ bool) bool { return mine(k) })
	maps.DeleteFunc(c.handed, func(k string, _ handed) bool { return mine(k) })
	for k, r := range c.asking { // a hand-off or away confirmation no call waits for at this moment: none will again
		if (strings.HasPrefix(k, handOffKey(session)) || r.session == session && (r.req.Kind == "dangerous_action" || r.req.Kind == "payment")) && r.waiters == 0 && c.end(r, -1, "withdrawn") {
			c.banners.dismiss(r.token)
		}
	}
	delete(c.callers, session)
	delete(c.activity, session)
}

// Allowed reports an approval the user already gave, for good or for this session,
// without asking. It decides which browser tabs an agent gets to see at all.
func (c *Controller) Allowed(session, id string) bool {
	id = canonicalID(id)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reload()
	return c.allowedLocked(session, id)
}

// Denied reports whether the user lets no agent use an app, whatever else they allowed.
func (c *Controller) Denied(id string) bool {
	id = canonicalID(id)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reload()
	return c.cfg.denied(id)
}

// Refused reports whether the user keeps a session out of an app: for good, or with the no
// they just gave it.
func (c *Controller) Refused(session, id string) bool {
	id = canonicalID(id)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reload()
	return c.cfg.denied(id) || !c.cfg.allowed(id) && time.Since(c.declined[session+"|"+id]) < 10*time.Minute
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

func placesOverlap(a, b []string) bool {
	for _, p := range a {
		if p != "" && slices.Contains(b, p) {
			return true
		}
	}
	return false
}

// placeSnapshot records current mutation counters for places. c.mu is held.
func (c *Controller) placeSnapshot(places []string) map[string]uint64 {
	if len(places) == 0 {
		return nil
	}
	snap := make(map[string]uint64, len(places))
	for _, p := range places {
		if p != "" {
			snap[p] = c.placeSeq[p]
		}
	}
	return snap
}

// placeChanged reports whether any place in snap mutated since the snapshot. c.mu is held.
func (c *Controller) placeChanged(snap map[string]uint64) bool {
	for p, seq := range snap {
		if c.placeSeq[p] != seq {
			return true
		}
	}
	return false
}

// InvalidateRisky drops unused one-time risky approvals and withdraws any open risky card
// (waiting or dangling, across every session) for a window, tab, or cross-channel place
// once any mutating action runs there: an approval asked or given before the window or tab
// changed must not apply to what is there now.
func (c *Controller) InvalidateRisky(places ...string) {
	if len(places) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.placeSeq == nil {
		c.placeSeq = map[string]uint64{}
	}
	for _, p := range places {
		if p != "" {
			c.placeSeq[p]++
		}
	}
	maps.DeleteFunc(c.once, func(_ string, g grant) bool {
		return placesOverlap(g.places, places)
	})
	maps.DeleteFunc(c.payments, func(_ string, g grant) bool {
		return len(g.places) > 0 && placesOverlap(g.places, places)
	})
	for _, r := range c.waiting {
		if (r.req.Kind == "dangerous_action" || (r.req.Kind == "payment" && len(r.places) > 0)) && placesOverlap(r.places, places) {
			r.mutated = true
			if c.end(r, -1, "withdrawn") {
				c.banners.dismiss(r.token)
			}
		}
	}
}

// ConfirmRisky shows what is about to happen (title, in the user's words; what, in the
// agent's) with a 2-second countdown the user can cancel; the action goes ahead when the
// countdown ends. Someone who has left cannot cancel in 2 seconds, so while they are away
// and a subscriber may reach them it waits for an answer. A go-ahead lets the same action
// of the same session in the same app target through once, also when it came after the call
// returned, unless the app/site was denied or the window/tab mutated meanwhile.
func (c *Controller) ConfirmRisky(ctx context.Context, session, client, title, what, appPath string, scope RiskyScope, aside Aside) error {
	scopeKey := scope.Key
	if scopeKey == "" {
		scopeKey = what
	}
	key := "risky|" + session + "|" + appPath + "|" + scopeKey
	subjects := slices.Clone(scope.Subjects)
	c.mu.Lock()
	c.reload()
	if len(subjects) > 0 && !c.subjectsAllowed(session, subjects) {
		delete(c.once, key)
		err := c.deniedErr(subjects)
		c.mu.Unlock()
		return err
	}
	on := c.cfg.confirmRisky()
	g, had := c.once[key]
	allowed := had && time.Since(g.at) < 10*time.Minute
	delete(c.once, key)
	c.mu.Unlock()
	if !on || allowed {
		return nil
	}
	// Away takes no input for a while, and a subscriber for this agent: the first is cheap
	// to know, the second needs the process chain.
	var origin Origin
	var env map[string]string
	idle := userIdle() > awayAfter.Seconds()
	if idle {
		origin, env = c.originFor(session)
	}
	c.mu.Lock()
	c.reload()
	if len(subjects) > 0 && !c.subjectsAllowed(session, subjects) {
		err := c.deniedErr(subjects)
		c.mu.Unlock()
		return err
	}
	away := idle && c.covered(env)
	places := slices.Clone(scope.Places)
	startSeq := c.placeSnapshot(places)
	var r *pending
	rejoined := false
	if away {
		r, rejoined = c.ask(key, func() *pending {
			return c.open(prompt{
				kind: "dangerous_action", session: session, subjects: subjects, places: places,
				origin: &origin, env: env,
				icon: "exclamationmark.triangle.fill", tint: "yellow", badge: appPath,
				def: 1, timeout: 2 * time.Minute, outlives: true,
				title: title, message: l10n.F("%s started this and is waiting for you.", Display(client)),
				buttons: []button{{id: "cancel", label: l10n.T("Cancel")}, {id: "run", label: l10n.T("Go Ahead"), style: "destructive"}},
				apply: func(choice int) (int, error) {
					if choice == 1 && (len(subjects) == 0 || c.subjectsAllowed(session, subjects)) {
						c.once[key] = grant{at: time.Now(), session: session, subjects: subjects, places: places}
					}
					return choice, nil
				},
			})
		})
	}
	c.mu.Unlock()
	cancelled := fmt.Errorf("the user cancelled: %s. Do not retry it; ask them in the conversation what to do instead", what)
	if away {
		unchanged, err := c.waitAside(ctx, r, rejoined, what, aside)
		if err != nil {
			if ctx.Err() != nil {
				c.mu.Lock()
				if r.ended && r.choice == 1 && r.waiters <= 0 {
					delete(c.once, key)
				}
				c.mu.Unlock()
			}
			return err
		}
		if r.choice == 1 {
			// One go-ahead lets one action through: calls of one agent run side by side and
			// may wait on the same question. If the app changed meanwhile, drop the approval
			// too so a later action cannot silently consume it.
			c.mu.Lock()
			c.reload()
			_, left := c.once[key]
			delete(c.once, key)
			stillOK := len(subjects) == 0 || c.subjectsAllowed(session, subjects)
			var derr error
			if !stillOK {
				derr = c.deniedErr(subjects)
			}
			c.mu.Unlock()
			if !stillOK {
				return derr
			}
			if !left || !unchanged {
				return errChanged(what)
			}
			return nil
		}
		c.mu.Lock()
		c.reload()
		mutated := r.mutated
		if len(subjects) > 0 && !c.subjectsAllowed(session, subjects) {
			err := c.deniedErr(subjects)
			c.mu.Unlock()
			return err
		}
		c.mu.Unlock()
		if mutated {
			return errChanged(what)
		}
	} else if c.countdown(promptSpec(title, l10n.F("%s started this. It goes ahead unless you cancel.", Display(client)),
		"exclamationmark.triangle.fill", appPath, "yellow", []button{{label: l10n.T("Cancel")}, {label: l10n.T("Go Ahead Now")}}, 1, 2)) == 1 {
		if ctx.Err() != nil {
			return errGone(what)
		}
		c.mu.Lock()
		c.reload()
		changed := c.placeChanged(startSeq)
		if len(subjects) > 0 && !c.subjectsAllowed(session, subjects) {
			err := c.deniedErr(subjects)
			c.mu.Unlock()
			return err
		}
		c.mu.Unlock()
		if changed {
			return errChanged(what)
		}
		return nil
	}
	if c.Paused() {
		return ErrPaused
	}
	return cancelled
}

// countdown shows a banner that chooses its default button when its countdown ends.
func (c *Controller) countdown(spec platform.PromptSpec) int {
	spec.Token = randomText(12)
	b, _ := c.banners.add(spec)
	return c.banners.show(b, 30, func() {})
}

// ConfirmPayment asks before acting on a checkout or payment page. It does not go ahead
// by itself; an allowed page stays allowed for this session in the same app/site scope for
// 10 minutes unless its app or site is denied or revoked.
func (c *Controller) ConfirmPayment(ctx context.Context, session, client, page, appPath string, subjects []string, aside Aside) error {
	return c.confirmPayment(ctx, session, client, page, appPath, subjects, "", nil, aside)
}

// ConfirmPaymentScoped is ConfirmPayment bound to a specific operation scope and mutation
// places (used by cross-window and cross-app drag): mutating either endpoint withdraws an
// open card and invalidates any stored approval, and approvals do not carry across different
// source/destination items or share the 10-minute plain-payment cache.
func (c *Controller) ConfirmPaymentScoped(ctx context.Context, session, client, page, appPath string, scope RiskyScope, aside Aside) error {
	return c.confirmPayment(ctx, session, client, page, appPath, scope.Subjects, scope.Key, scope.Places, aside)
}

func (c *Controller) confirmPayment(ctx context.Context, session, client, page, appPath string, subjects []string, scopeKey string, scopePlaces []string, aside Aside) error {
	subs := slices.Clone(subjects)
	sorted := slices.Clone(subs)
	slices.Sort(sorted)
	places := slices.Clone(scopePlaces)
	scoped := scopeKey != "" || len(places) > 0
	key := client + "|" + session + "|" + appPath + "|" + strings.Join(sorted, ",") + "|" + page
	if scoped {
		key = "scoped|" + key + "|" + scopeKey
	}
	c.mu.Lock()
	c.reload()
	if len(subs) > 0 && !c.subjectsAllowed(session, subs) {
		delete(c.payments, key)
		err := c.deniedErr(subs)
		c.mu.Unlock()
		return err
	}
	g, had := c.payments[key]
	allowed := had && time.Since(g.at) < 10*time.Minute
	if scoped {
		// One scoped payment approval lets a single cross-window drag proceed (including a
		// late approval arriving while no caller waited); claim it atomically under the lock.
		delete(c.payments, key)
	}
	if !c.cfg.confirmRisky() || allowed {
		c.mu.Unlock()
		return nil
	}
	startSeq := c.placeSnapshot(places)
	msg := page + "\n" + l10n.T("If you allow it, it can keep clicking and typing on this page for 10 minutes.")
	if scoped {
		msg = page + "\n" + l10n.T("Allowing lets this drag onto the payment page go ahead once while neither side changes.")
	}
	r, rejoined := c.ask(key, func() *pending {
		return c.open(prompt{
			kind: "payment", session: session, subjects: subs, places: places, icon: "creditcard.fill", tint: "yellow", badge: appPath,
			def: 1, timeout: 2 * time.Minute, outlives: true,
			title:   l10n.F("%s is on a payment page", Display(client)),
			message: msg,
			buttons: []button{{id: "block", label: l10n.T("Block")}, {id: "allow", label: l10n.T("Allow"), style: "primary"}},
			apply: func(choice int) (int, error) {
				if choice == 1 && (len(subs) == 0 || c.subjectsAllowed(session, subs)) && (!scoped || !c.placeChanged(startSeq)) {
					c.payments[key] = grant{at: time.Now(), session: session, subjects: subs, places: places}
				}
				return choice, nil
			},
		})
	})
	c.mu.Unlock()
	what := "acting on the payment page " + page
	unchanged, err := c.waitAside(ctx, r, rejoined, what, aside)
	if err != nil {
		if scoped && ctx.Err() != nil {
			c.mu.Lock()
			if r.ended && r.choice == 1 && r.waiters <= 0 {
				delete(c.payments, key)
			}
			c.mu.Unlock()
		}
		return err
	}
	if r.choice == 1 {
		c.mu.Lock()
		c.reload()
		if len(subs) > 0 && !c.subjectsAllowed(session, subs) {
			delete(c.payments, key)
			err := c.deniedErr(subs)
			c.mu.Unlock()
			return err
		}
		left := true
		if scoped {
			_, left = c.payments[key]
			delete(c.payments, key)
		}
		mutated := scoped && (r.mutated || c.placeChanged(startSeq))
		if mutated || !unchanged || !left {
			if scoped {
				delete(c.payments, key)
			}
			c.mu.Unlock()
			return errChanged(what)
		}
		c.mu.Unlock()
		return nil
	}
	c.mu.Lock()
	c.reload()
	if len(subs) > 0 && !c.subjectsAllowed(session, subs) {
		err := c.deniedErr(subs)
		c.mu.Unlock()
		return err
	}
	mutated := r.mutated
	c.mu.Unlock()
	if c.Paused() {
		return ErrPaused
	}
	if mutated {
		return errChanged(what)
	}
	if r.choice < 0 {
		return fmt.Errorf("the user did not answer the request to act on the payment page %s; ask them in the conversation, then call again", page)
	}
	return fmt.Errorf("the user did not allow actions on the payment page %s; let them finish it, or ask in the conversation", page)
}

// handOffWait: a hand-off returns before the agent's own limit on a call, and the next call
// waits on. Codex (0.177.0, 2026-12-12) gives up on a tool after five minutes, which took
// the panel away under the user's hands. A variable for tests.
var handOffWait = 4 * time.Minute

// ReplayClient is the client name of a replayed recording: no agent's limit stands behind
// it, and it runs the next step once a call returns.
const ReplayClient = "replay"

// handed is an answer to a hand-off that came while no call waited for it.
type handed struct {
	done bool
	at   time.Time
}

// HandOff shows the agent's request to the user and waits until they press Done (true)
// or Cancel (false), for up to 10 minutes. Done is for the Mac: the step happens there.
// The call may return first, the panel staying: the same request made again waits on, or
// finds what the user pressed meanwhile.
func (c *Controller) HandOff(ctx context.Context, session, client, app, appPath, message string) (bool, error) {
	title, icon := l10n.F("%s needs you to take over", Display(client)), "hand.raised"
	if app != "" {
		title = l10n.F("%[1]s needs you in %[2]s", Display(client), app)
	}
	if appPath != "" {
		icon = appPath
	}
	const lifetime = 10 * time.Minute
	key := handOffKey(session) + appPath + "|" + message
	c.mu.Lock()
	if h, ok := c.handed[key]; ok {
		delete(c.handed, key)
		if time.Since(h.at) < lifetime {
			c.mu.Unlock()
			return h.done, nil
		}
	}
	var r *pending
	r, _ = c.ask(key, func() *pending {
		return c.open(prompt{
			kind: "ask_user", session: session, icon: icon, badge: "ucu", def: 1, timeout: lifetime,
			title: title, message: message + "\n" + l10n.T("Click Done when you’re finished."),
			remoteBody: message + "\n" + platform.DoneHere(),
			buttons:    []button{{id: "cancel", label: l10n.T("Cancel")}, {id: "done", label: l10n.T("Done"), style: "primary", local: true}},
			apply: func(choice int) (int, error) {
				if choice >= 0 && r.waiters == 0 {
					c.handed[key] = handed{done: choice == 1, at: time.Now()}
				}
				return choice, nil
			},
		})
	})
	c.mu.Unlock()
	var limit <-chan time.Time
	if client != ReplayClient {
		limit = time.After(handOffWait)
	}
	select {
	case <-r.done:
	case <-ctx.Done():
		c.leave(r)
		return false, errGone("the hand-off")
	case <-limit:
		c.mu.Lock()
		open := !r.ended
		if open {
			r.waiters--
		}
		c.mu.Unlock()
		if open {
			return false, errors.New("the user has not finished yet, and their panel stays open. Call ask_user again with the same app and message to go on waiting: " +
				"it shows no second panel, and returns at once if they finished meanwhile")
		}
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

// handOffKey begins the keys of a session's hand-offs.
func handOffKey(session string) string { return "hand|" + session + "|" }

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
