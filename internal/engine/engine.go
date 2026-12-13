// Package engine implements the computer-use tools on top of the macos package.
package engine

import (
	"context"
	"encoding/json"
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
}

func errorResult(format string, a ...any) Result {
	return Result{Text: fmt.Sprintf(format, a...), IsError: true}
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
}

// core is what every call shares.
type core struct {
	cursor  bool
	seenMu  sync.Mutex
	seen    map[string]sessionListings // last reported elements per window, by session
	menus   menuWatch                  // closes menus agents leave open
	ctl     *control.Controller        // the user's approvals, pause and confirmations; nil in tests
	apps    sync.Map                   // lock key -> *appTurn, one per app
	fg      sync.Mutex                 // foreground mode takes the real keyboard and mouse
	clients sync.Map                   // session -> client

	// Journal records every call; set by the daemon.
	Journal *journal.Journal
	// Browser holds the links to the Chrome extension; the daemon attaches them.
	Browser *browser.Hub
	rec     atomic.Pointer[recorder] // non-nil while recording
	hinted  sync.Map                 // session|app -> shown the app's usage note
}

// QuietApps watch for automation and act against it (WeChat logs out and blocks screen
// capture): UCU never reaches them through accessibility, only with screenshots and events
// sent to them alone (platform.SetQuietApps; docs/apps.md). Their helpers count too.
var QuietApps = []string{"com.tencent.xinWeChat"}

// New creates an engine. The agent cursor is on unless UCU_CURSOR=0.
func New(ctl *control.Controller) *Engine {
	e := &Engine{core: &core{cursor: os.Getenv("UCU_CURSOR") != "0", ctl: ctl, Browser: browser.NewHub()}, ctx: context.Background()}
	if ctl != nil {
		ctl.OnPause(e.menus.closeAll)
	}
	return e
}

// For is the engine for one call, whose agent waits for it until ctx ends.
func (e *Engine) For(ctx context.Context) *Engine { return &Engine{core: e.core, ctx: ctx} }

// CursorEnabled reports whether the overlay is used.
func (e *Engine) CursorEnabled() bool { return e.cursor }

// Call runs one tool for a session (the session picks the cursor) of a client (the
// program the user approves apps for).
func (e *Engine) Call(session, client, tool string, args json.RawMessage) (r Result) {
	spec, ok := toolsByName[tool]
	if !ok {
		return errorResult("unknown tool %q", tool)
	}
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	start := time.Now()
	defer func() {
		e.Journal.Add(journal.Entry{Time: start, Session: session, Client: client, Tool: tool,
			Args: journal.Redact(args), OK: !r.IsError, Summary: journal.Summarize(Gist(r.Text, false)),
			Millis: time.Since(start).Milliseconds()})
	}()
	e.clients.Store(session, client)
	key, run, err := e.admit(session, client, spec, args)
	if err != nil {
		return errorResult("%v", err)
	}
	if key != "" && !spec.waits {
		unlock := e.lockApp(key, session)
		defer unlock()
		if e.ctl != nil { // paused while it waited for the app's turn
			if err := e.ctl.Ready(); err != nil {
				return errorResult("%v", err)
			}
		}
	}
	if rec := e.rec.Load(); rec != nil && spec.record {
		var m *Mark
		if !spec.waits { // an action, about to aim in the app's turn; a hand-off aims at nothing
			m = markFor(args)
		}
		defer func() { rec.save(tool, args, m, r) }()
	}
	r = spec.run(e, session, run)
	if e.ctx.Err() != nil { // the agent gave the call up, and may not come back to what it opened
		e.menus.closeOf(session)
	}
	return r
}

// appTurn is one app's turn: calls on the app take it one at a time.
type appTurn struct {
	sync.Mutex            // the turn
	mu         sync.Mutex // guards holder and taken
	holder     string     // the session whose call has the turn
	taken      uint64     // how often the turn was taken
}

func (t *appTurn) take(session string) {
	t.Lock()
	t.mu.Lock()
	t.holder = session
	t.taken++
	t.mu.Unlock()
}

func (t *appTurn) give() {
	t.mu.Lock()
	t.holder = ""
	t.mu.Unlock()
	t.Unlock()
}

func (e *Engine) turnOf(key string) *appTurn {
	t, _ := e.apps.LoadOrStore(key, &appTurn{})
	return t.(*appTurn)
}

// lockApp takes the turn of one app (appKey, or "desktop") for a call of a session.
func (e *Engine) lockApp(key, session string) func() {
	t := e.turnOf(key)
	t.take(session)
	return t.give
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
	return nil
}

// moveCursor glides the session's cursor to a global point, stacked right above window
// wid, and waits for it to land.
func (e *Engine) moveCursor(session string, gx, gy float64, wid uint32) {
	if e.cursor {
		platform.OverlayMove(session, gx, gy, 900, wid)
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

// begin prepares an action on t: it keeps a menu the agent opened from closing under it
// and records the window so the result can say whether the action did anything.
func (e *Engine) begin(t target, gx, gy float64, point bool, opt *stateOpts) {
	e.menus.touch(t.app.PID)
	platform.KeysFor(t.app.PID, t.win.ID)
	if !opt.takesFocus {
		guardFocus(t)
	}
	if opt.shot == shotIfUnchanged && e.rec.Load() != nil {
		opt.shot = shotAlways // a recording keeps a picture of every step
	}
	if platform.Quiet(t.app.PID) {
		opt.blind = true // no elements to show what happened: the picture has to
	}
	// The picture before the action is needed to compare pixels: when the picture after it
	// is sent anyway, or when the action goes to bare coordinates the elements cannot confirm.
	compare := opt.shot == shotAlways || opt.shot == shotIfUnchanged && opt.blind
	user := userFront(t.app.PID)
	opt.probe = e.takeProbe(t, gx, gy, point, compare)
	opt.probe.user = user
	opt.putBacks = platform.PutBacks(t.app.PID)
}
