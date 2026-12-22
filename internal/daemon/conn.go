package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"runtime/debug"
	"sync"
	"time"

	"ucu/internal/browser"
	"ucu/internal/engine"
	"ucu/internal/platform"
	"ucu/internal/version"
)

// connection is one client's connection to the daemon.
type connection struct {
	d       *daemon
	conn    net.Conn
	dec     *json.Decoder
	writing sync.Mutex // one message at a time
	enc     *json.Encoder
	agent   bool            // it has called a tool
	held    map[string]bool // sessions that end with it

	// gone ends ctx when the client goes: the calls it leaves running stop waiting for the
	// user. A call it cancels stops the same way.
	ctx   context.Context
	gone  context.CancelFunc
	mu    sync.Mutex                    // guards calls
	calls map[uint64]context.CancelFunc // the calls running, by request number
}

// serve reads a connection's requests as they come. Tool calls run side by side (a call
// waiting for the user holds up no other call of the session), so the connection's end is
// seen at once, even while calls run. A subscription or the extension's link takes the
// connection over for good.
func (d *daemon) serve(conn net.Conn) {
	defer func() {
		if p := recover(); p != nil { // one connection's failure does not end every session
			log.Printf("connection: %v\n%s", p, debug.Stack())
		}
	}()
	defer conn.Close()
	c := &connection{d: d, conn: conn, dec: json.NewDecoder(conn), enc: json.NewEncoder(conn), held: map[string]bool{},
		calls: map[uint64]context.CancelFunc{}}
	c.ctx, c.gone = context.WithCancel(context.Background())
	defer c.end()
	for {
		var req Request
		if c.dec.Decode(&req) != nil {
			return
		}
		d.touch()
		switch req.Op {
		case "":
			c.call(req)
		case "cancel": // the agent stopped waiting for call Seq; nothing answers this
			c.mu.Lock()
			if stop := c.calls[req.Seq]; stop != nil {
				stop()
			}
			c.mu.Unlock()
		case "requests.subscribe":
			c.subscribe(req)
			return
		case browser.LinkOp: // the extension's native messaging host
			d.eng.Browser.Serve(c.dec, conn, req.PID)
			return
		case "shutdown":
			_ = c.write(Response{Version: version.Identity(), Seq: req.Seq})
			d.stop()
			return
		default:
			if c.write(d.answer(req, conn)) != nil {
				return
			}
		}
	}
}

func (c *connection) write(v any) error {
	c.writing.Lock()
	defer c.writing.Unlock()
	return c.enc.Encode(v)
}

// call runs a tool call beside the connection's others and answers it when it is done.
func (c *connection) call(req Request) {
	if !c.agent {
		c.agent = true
		c.d.agents.Add(1)
	}
	if req.Holds {
		c.held[req.Session] = true
	}
	c.d.ctl.NoteCaller(req.Session, peerPID(c.conn))
	c.d.calls.Add(1)
	ctx, stop := context.WithCancel(c.ctx)
	c.mu.Lock()
	c.calls[req.Seq] = stop
	c.mu.Unlock()
	go func() {
		r := runTool(ctx, c.d.eng, req)
		c.mu.Lock()
		delete(c.calls, req.Seq)
		c.mu.Unlock()
		stop()
		c.d.calls.Add(-1)
		c.d.lastCall.Store(time.Now().UnixNano())
		c.d.touch()
		_ = c.write(Response{Version: version.Identity(), Seq: req.Seq, Result: &r}) // fails only when the client is gone
	}()
}

// end: the client has gone. The sessions it carried end with it.
func (c *connection) end() {
	c.gone()
	if c.agent {
		c.d.agents.Add(-1)
		c.d.touch() // idle from when the last agent left
	}
	for session := range c.held {
		go c.d.eng.EndSession(session)
	}
}

// subscribe sends what waits for the user, as it opens and closes, until either side
// goes.
func (c *connection) subscribe(req Request) {
	d := c.d
	d.subscribers.Add(1)
	defer func() {
		d.subscribers.Add(-1)
		d.touch()
	}()
	sub := d.ctl.Subscribe(req.OriginEnv)
	go func() {
		var ignored Request
		for c.dec.Decode(&ignored) == nil {
		}
		d.ctl.Unsubscribe(sub)
	}()
	for ev := range sub.C {
		if c.write(ev) != nil {
			d.ctl.Unsubscribe(sub)
		}
	}
}

// answer handles a request that is not a tool call; a failure is in its Error.
func (d *daemon) answer(req Request, conn net.Conn) Response {
	resp := Response{Version: version.Identity(), Seq: req.Seq}
	fail := func(err error) {
		if err != nil {
			resp.Error = err.Error()
		}
	}
	switch req.Op {
	case "hello":
		resp.Resident = d.resident.Load()
	case "doctor":
		stays := fmt.Sprintf("no (started for an agent; exits after %d idle minutes with no agent connected)", int(idleExit.Minutes()))
		if d.resident.Load() {
			stays = "yes"
		}
		resp.Info = Doctor() + "Stays in the " + platform.StatusArea + ": " + stays + "\n" + fmt.Sprintf("Version: %s\nBuild: %s, process %d\n%s\n", version.Version, version.Build, os.Getpid(), d.updateStatus())
	case "pause", "resume":
		d.ctl.SetPaused(req.Op == "pause")
	case "setup":
		setup()
	case "show": // the user opened UCU.app: it stays in the menu bar from now on
		d.resident.Store(true)
		platform.ShowMainWindow(false)
	case "record_start":
		d.updateMu.Lock()
		if d.updating.Load() {
			d.updateMu.Unlock()
			resp.Error = "an update is being installed; start the recording again once it finishes"
			break
		}
		var err error
		resp.Info, err = d.eng.StartRecording(recordings(), req.Name)
		d.updateMu.Unlock()
		fail(err)
	case "record_stop":
		var err error
		resp.Info, err = d.eng.StopRecording()
		fail(err)
	case "locate":
		if req.Mark == nil {
			resp.Error = "no mark"
			break
		}
		var err error
		resp.Found, err = d.eng.Locate(*req.Mark)
		fail(err)
	case "requests.answer":
		if req.Answer == nil {
			resp.Error = "invalid"
			break
		}
		// Who answered what, never the password: an answer nobody gave has to be traceable.
		a := *req.Answer
		log.Printf("answer to %s: %s, password %v, from pid %d", a.ID, a.Action, a.Password != "", peerPID(conn))
		out, err := d.ctl.RespondDetail(a)
		resp.Action, resp.SaveError, resp.Notice = out.Action, out.SaveError, out.Notice
		fail(err)
	case "requests.screenshot":
		var err error
		resp.PNG, err = d.ctl.RequestScreenshot(req.ID)
		fail(err)
	default:
		resp.Error = fmt.Sprintf("unknown request %q", req.Op)
	}
	return resp
}

// runTool runs a tool; a fault in it fails that call instead of the daemon.
func runTool(ctx context.Context, eng *engine.Engine, req Request) (r engine.Result) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("%s: %v\n%s", req.Tool, p, debug.Stack())
			r = engine.Result{Text: fmt.Sprintf("UCU failed inside %s (%v); the call may have partly run, so check the app's state before retrying.", req.Tool, p), IsError: true}
		}
	}()
	return eng.For(ctx, req.Holds).WithImageFormats(req.ImageFormats).Call(req.Session, req.Client, req.Tool, req.Args)
}

// peerPID is the process at the other end of a unix socket.
func peerPID(conn net.Conn) int {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return 0
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0
	}
	pid := 0
	_ = raw.Control(func(fd uintptr) { pid = socketPeerPID(fd) })
	return pid
}
