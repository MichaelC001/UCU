// Package engine implements the computer-use tools on top of the macos package.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ucu/internal/browser"
	"ucu/internal/control"
	"ucu/internal/journal"
	"ucu/internal/platform"
)

// KeyStroke is a key code plus modifiers that types one character.
type KeyStroke = platform.KeyStroke

// Result is a tool result: text for the agent plus optional PNG screenshots.
type Result struct {
	Text    string   `json:"text"`
	Images  [][]byte `json:"images,omitempty"`
	IsError bool     `json:"is_error,omitempty"`

	unsent  bool
	secure  bool   // a password field took input during the call
	changed *bool  // whether the call visibly did something, when it tells
	opened  []int  // windows opened during the call
	Partial string `json:"partial,omitempty"` // what was not done, or is not known to be; a program or batch ends there
	log     string // what the action log keeps of it, when not its gist
}

func errorResult(format string, a ...any) Result {
	return Result{Text: fmt.Sprintf(format, a...), IsError: true}
}

func writeSummary(tool string, r Result) string {
	if r.IsError {
		return tool + " failed"
	}
	if r.Partial != "" {
		return tool + " incomplete"
	}
	return tool + " completed"
}

// Gist is a result in one line: its first line, which says what the call did, then the
// verdict on whether that visibly worked and, with windows, the windows the call opened
// or closed. The action log, a batch's steps and replay each show it.
func Gist(text string, windows bool) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	out := lines[0]
	for _, l := range lines[1:] {
		if strings.HasPrefix(l, "Result:") || windows && (strings.HasPrefix(l, "Opened window") || strings.HasPrefix(l, "Closed window")) {
			out += " " + l
		}
	}
	return out
}

// Engine runs tool calls. Calls on one app take turns, so their events never
// interleave; calls on different apps run in parallel.
type Engine struct {
	*core
	// ctx is the call's (For): it ends when the agent stops waiting for the call, which
	// takes back what the call asks the user.
	ctx context.Context
	// prog is the program whose step the call is (program.go), nil for a call of the agent.
	prog *program
	// inBatch is set for steps invoked inside batch so single-step nudges do not fire.
	inBatch    bool
	batchProbe *batchProbeCache // reuses the just-observed window listing across consecutive batch steps
	// lasting is set when the session ends with the agent's connection. The command line's
	// does not: all its calls share one, from any terminal.
	lasting bool
	// pngOnly keeps all returned screenshots lossless PNG for older clients that do not
	// declare multi-format image detection.
	pngOnly bool
	// userExtensionPage is set only for a direct click on Open Extensions in UCU.
	userExtensionPage bool
	// using is the app the call has been let into, or a program's last call.
	using   atomic.Pointer[appUse]
	inFront atomic.Bool
	acted   atomic.Bool
}

type appUse struct{ session, id, name string }

// core is what every call shares.
type core struct {
	cursor  bool
	seenMu  sync.Mutex
	seen    map[string]sessionListings // last reported elements per window, by session
	menus   menuWatch                  // closes menus agents leave open
	ctl     *control.Controller        // the user's approvals, pause and confirmations; nil in tests
	apps    sync.Map                   // lock key -> *appTurn, one per app
	fg      chan struct{}              // holds one thing while a call has the real keyboard and mouse (lockFront)
	clients sync.Map                   // session -> client

	// Journal records every call; set by the daemon.
	Journal *journal.Journal
	// Browser holds the links to the Chrome extension; the daemon attaches them.
	Browser *browser.Hub
	recMu   sync.Mutex               // serializes StartRecording and StopRecording
	rec     atomic.Pointer[recorder] // non-nil while recording
	hinted  sync.Map                 // session|app -> shown the app's usage note
	stores      sync.Map                 // session -> json.RawMessage, what its last program kept for the next
	nudges      *nudgeTracker            // tracks consecutive single-step calls per session
	webReadMu   sync.Mutex
	webReadTabs map[string]map[int]bool // tabs read/opened per session, to disambiguate duplicate tab titles
	hoverMu sync.Mutex
	hovered map[string]hoverRef      // session -> window holding an AXShowAlternateUI expansion
}

type hoverRef struct {
	pid int
	wid uint32
}

// QuietApps watch for automation and act against it (WeChat logs out and blocks screen
// capture): UCU never reaches them through accessibility, only with screenshots and events
// sent to them alone (platform.SetQuietApps; docs/apps.md). Their helpers count too: on
// macOS by their bundle ids, on Windows each program file is named.
var QuietApps = []string{"com.tencent.xinWeChat",
	"weixin.exe", "wechat.exe", "wechatappex.exe"} // WeChat 4, WeChat 3, its mini programs

// New creates an engine. The agent cursor is on unless UCU_CURSOR=0.
func New(ctl *control.Controller) *Engine {
	e := &Engine{core: &core{fg: make(chan struct{}, 1), cursor: os.Getenv("UCU_CURSOR") != "0", ctl: ctl, Browser: browser.NewHub(), nudges: newNudgeTracker()}, ctx: context.Background(), lasting: true}
	e.Browser.Name = func(pid int) string { app, _ := platform.AppByPID(pid); return app.Name }
	e.Browser.DataDir = platform.BrowserDataDir
	if ctl != nil {
		ctl.OnPause(e.menus.closeAll)
	}
	return e
}

// For is the engine for one call, whose agent waits for it until ctx ends; lasting says
// that its session ends with its connection.
func (e *Engine) For(ctx context.Context, lasting bool) *Engine {
	return &Engine{core: e.core, ctx: ctx, lasting: lasting, pngOnly: e.pngOnly}
}

// WithImageFormats controls whether returned screenshots may be encoded in non-PNG
// formats such as JPEG. When false, output images stay lossless PNG.
func (e *Engine) WithImageFormats(supported bool) *Engine {
	return &Engine{
		core:              e.core,
		ctx:               e.ctx,
		prog:              e.prog,
		inBatch:           e.inBatch,
		batchProbe:        e.batchProbe,
		lasting:           e.lasting,
		pngOnly:           !supported,
		userExtensionPage: e.userExtensionPage,
	}
}

// forBatch returns a per-step engine view sharing core while marking calls as part of a batch.
func (e *Engine) forBatch() *Engine {
	return &Engine{core: e.core, ctx: e.ctx, lasting: e.lasting, pngOnly: e.pngOnly, inBatch: true, batchProbe: &batchProbeCache{}}
}

type batchProbeCache struct {
	mu    sync.Mutex
	key   string
	nodes listing
	at    time.Time
}

func (c *batchProbeCache) put(key string, snap *platform.Snapshot) {
	if c == nil || snap == nil || snap.Truncated || len(snap.Nodes) > maxNodes {
		return
	}
	c.mu.Lock()
	c.key, c.nodes, c.at = key, listingOf(snap.Nodes), time.Now()
	c.mu.Unlock()
}

func (c *batchProbeCache) get(key string) listing {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key == key && time.Since(c.at) <= 250*time.Millisecond {
		return c.nodes
	}
	return nil
}

// ended tells why a call has to stop where it is: its agent gave it up, the user paused or
// shut agents out of the app, or the program it is a step of has run out of time.
func (e *Engine) ended() error {
	if e.prog != nil {
		if why := e.prog.over(); why != "" {
			return errors.New(why)
		}
		return nil
	}
	if e.ctx.Err() != nil {
		return errors.New("the call was cancelled")
	}
	return e.stillLet()
}

// stillLet is whether the user still lets the call go on: agents are not paused, and may use
// the app it is in.
func (e *Engine) stillLet() error {
	if e.userExtensionPage {
		return control.DesktopReady()
	}
	if e.ctl == nil {
		return nil
	}
	if err := e.ctl.Ready(); err != nil {
		return err
	}
	if u := e.using.Load(); u != nil {
		return e.stillAllowed(u.session, u.id, u.name)
	}
	return nil
}

// CursorEnabled reports whether the overlay is used.
func (e *Engine) CursorEnabled() bool { return e.cursor }

// Call runs one tool for a session (the session picks the cursor) of a client (the
// program the user approves apps for).
func (e *Engine) Call(session, client, tool string, args json.RawMessage) (r Result) {
	spec, ok := toolsByName[tool]
	if s, own := programTools[tool]; own && e.prog != nil {
		spec, ok = s, true
	}
	if !ok {
		return errorResult("unknown tool %q", tool)
	}
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	start := time.Now()
	defer func() {
		if spec.writes == "text" || spec.writes == "value" {
			r.log = writeSummary(tool, r)
		}
		gist := r.log
		if gist == "" {
			gist = Gist(r.Text, false)
		}
		e.Journal.Add(journal.Entry{Time: start, Session: session, Client: client, Tool: tool,
			Args: journal.Redact(args), OK: !r.IsError, Summary: journal.Summarize(gist),
			Millis: time.Since(start).Milliseconds()})
	}()
	e.clients.Store(session, client)
	key, run, err := e.admit(session, client, spec, args)
	if err != nil {
		return errorResult("%v", err)
	}
	if key != "" && !spec.waits {
		unlock, err := e.lockApp(key, session)
		if err != nil {
			return errorResult("%v", err)
		}
		defer unlock()
	}
	if rec := e.rec.Load(); rec != nil && spec.record {
		e.acted.Store(false)
		var m *Mark
		if !spec.waits { // an action, about to aim in the app's turn; a hand-off aims at nothing
			m = markFor(args)
		}
		defer func() {
			r.unsent = r.IsError && beginsToAct[tool] && !e.acted.Load()
			rec.save(tool, args, m, r)
		}()
	}
	if err := e.shownKept(session, key); err != nil {
		return errorResult("%v", err)
	}
	r = spec.run(e, session, run)
	if err := e.shownKept(session, key); err != nil { // it has just loaded
		r = errorResult("What the window shows is not passed on: %v", err)
	}
	if e.prog == nil && !e.inBatch && e.nudges != nil {
		if tip := e.nudges.note(session, tool, r.IsError); tip != "" {
			r.Text += tip
		}
	}
	if e.ctx.Err() != nil { // the agent gave the call up, and may not come back to what it opened
		e.menus.closeOf(session)
	}
	return r
}

// appTurn is one app's turn: calls on the app take it one at a time.
type appTurn struct {
	turn   chan struct{} // holds one thing while a call has the turn
	mu     sync.Mutex    // guards holder and taken
	holder string        // the session whose call has the turn
	taken  uint64        // how often the turn was taken
}

// take waits for the turn, and reports false when ctx ended first.
func (t *appTurn) take(ctx context.Context, session string) bool {
	select {
	case t.turn <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	t.mu.Lock()
	t.holder = session
	t.taken++
	t.mu.Unlock()
	return true
}

func (t *appTurn) give() {
	t.mu.Lock()
	t.holder = ""
	t.mu.Unlock()
	<-t.turn
}

func (e *Engine) turnOf(key string) *appTurn {
	t, _ := e.apps.LoadOrStore(key, &appTurn{turn: make(chan struct{}, 1)})
	return t.(*appTurn)
}

// lockApp takes the turn of one app (appKey, or "desktop") for a call of a session. Other
// calls may have had it for long, so whether this one is still wanted, and the user still
// lets agents use the app, is looked at again; the user is asked nothing.
func (e *Engine) lockApp(key, session string) (give func(), err error) {
	t := e.turnOf(key)
	got := t.take(e.ctx, session)
	if err = e.ended(); err == nil && !got { // a program's own time may have run out unnoticed
		err = errors.New("the call was cancelled")
	}
	if err == nil {
		err = e.stillAllowed(session, key, "this app")
	}
	if err != nil && got {
		t.give()
	}
	return t.give, err
}

func (e *Engine) clientOf(session string) string {
	c, _ := e.clients.Load(session)
	s, _ := c.(string)
	return s
}

// yieldToUser waits while the user is typing or clicking in the target app itself.
// Apps the user is not using are never blocked: their input is not shared with ours. An app
// the system keeps UCU from operating is refused here, before every action.
func yieldToUser(pid int, name string) error {
	if err := platform.Reachable(pid); err != nil {
		return err
	}
	if platform.FrontmostPID() != pid {
		return nil
	}
	deadline := time.Now().Add(3 * time.Second)
	for platform.UserIdleSeconds() < 1.0 {
		if time.Now().After(deadline) {
			return fmt.Errorf("the user is working in %s right now; retry when they pause", name)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return wordFinished(pid, deadline)
}

// wordFinished waits until the user's field holds no word their input method still composes:
// a key or a change of focus would end up in it, or cut it off.
func wordFinished(pid int, deadline time.Time) error {
	for composing(pid) {
		if time.Now().After(deadline) {
			return errors.New("the user is in the middle of a word with their input method, so nothing was sent; retry when they have finished it")
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

var composing = platform.Composing // a variable for tests

// moveCursor glides the session's cursor to a global point, stacked right above window
// wid, asynchronously so actions proceed immediately while the cursor animates.
func (e *Engine) moveCursor(session string, gx, gy float64, wid uint32) {
	if e.cursor {
		platform.OverlayMove(session, gx, gy, 0, wid)
	}
}

func (e *Engine) cursorClick(session string) {
	if e.cursor {
		platform.OverlayClick(session)
	}
}

// cursorPress has the cursor follow a press from where it is.
func (e *Engine) cursorPress(session string, p press) {
	if e.cursor {
		platform.OverlayPress(session, p.pts, p.up)
	}
}

func (e *Engine) cursorFail(session string) {
	if e.cursor {
		platform.OverlayFail(session)
	}
}

// acting notes that a call begins to act: an error after this may have left a part done.
func (e *Engine) acting() {
	e.acted.Store(true)
	if e.prog != nil {
		e.prog.acted = true
	}
}

// stillAllowed is asked before an app, given by its identity, is read or worked again after a
// while: the user may have shut it out meanwhile. That ends a program.
func (e *Engine) stillAllowed(session, id, name string) error {
	if e.ctl == nil || e.ctl.Allowed(session, id) {
		return nil
	}
	err := fmt.Errorf("the user no longer lets agents use %s", name)
	if e.prog != nil {
		e.prog.stop = err.Error()
	}
	return err
}

// begin prepares an action on t: it keeps a menu the agent opened from closing under it
// and records the window so the result can say whether the action did anything.
func (e *Engine) begin(t target, gx, gy float64, point bool, opt *stateOpts) {
	e.acting()
	if e.ctl != nil {
		e.ctl.InvalidateRisky(windowPlace(t), appPlace(t.app), desktopOf(t.app))
	}
	e.menus.touch(t.app.PID)
	platform.KeysFor(t.app.PID, t.win.ID)
	if !opt.takesFocus && !opt.keepsFront {
		guardFocus(t)
	}
	if opt.shot == shotIfUnchanged && e.rec.Load() != nil {
		opt.shot = shotAlways // a recording keeps a picture of every step
	}
	if platform.Quiet(t.app.PID) {
		opt.blind = true // no elements to show what happened: the picture has to
	}
	// The picture before the action is needed to compare pixels: when the picture after it
	// is sent anyway, when the action goes to bare coordinates the elements cannot confirm,
	// or when a known no-change reason (such as Godot's PressNeedsPointer) needs pixel proof.
	compare := opt.shot == shotAlways || opt.shot == shotIfUnchanged && opt.blind || opt.blind && opt.ignored != ""
	user := userFront(t.app.PID)
	if opt.quiet = e.prog != nil && e.prog.quiet && e.rec.Load() == nil; opt.quiet {
		opt.probe = &probe{pid: t.app.PID, windows: appWindows(t.app.PID, windowsBefore)}
	} else {
		if e.prog != nil && e.prog.early {
			e.prog.settled() // what the last action still changes is not this one's doing
		}
		read := e.prog.justRead(t)
		if read == nil {
			read = e.batchProbe.get(t.key())
		}
		opt.probe = e.takeProbe(t, gx, gy, point, compare, read)
	}
	opt.probe.user = user
	opt.putBacks = platform.PutBacks(t.app.PID)
	forgetWindows()
}
