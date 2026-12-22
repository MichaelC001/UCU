package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"ucu/internal/engine"
	"ucu/internal/fileutil"
	"ucu/internal/version"
)

// Client talks to the daemon over one connection, starting or replacing the daemon as
// needed. Calls from several goroutines share the connection and run side by side in
// the daemon; each response finds its call by the request's number.
type Client struct {
	// Holds: this client carries its sessions for their whole life (an MCP server), so the
	// daemon ends them when the connection closes.
	Holds bool
	// ImageFormats: set by callers that inspect returned image bytes (PNG vs JPEG) instead
	// of assuming every screenshot is PNG.
	ImageFormats bool

	mu     sync.Mutex // guards link, seq, closed and the link's pending calls
	link   *link
	seq    uint64
	closed bool
}

// link is one connection and the calls waiting for an answer on it.
type link struct {
	conn    net.Conn
	enc     *json.Encoder
	pending map[uint64]chan Response
}

// handshake bounds the exchanges that a frozen daemon could otherwise hold up forever.
const handshake = 5 * time.Second

// Call runs a tool in the daemon for a session of a client. When ctx ends first, the
// daemon hears that the agent stopped waiting: what the call asks the user is taken back.
func (c *Client) Call(ctx context.Context, session, client, tool string, args json.RawMessage) (engine.Result, error) {
	answer, seq, err := c.send(Request{Session: session, Client: client, Tool: tool, Args: args, Holds: c.Holds, ImageFormats: c.ImageFormats})
	if err != nil {
		return engine.Result{}, err
	}
	select {
	case resp, ok := <-answer:
		if !ok {
			return engine.Result{}, errStopped
		}
		if resp.Result == nil {
			return engine.Result{}, errors.New("daemon returned no result")
		}
		return *resp.Result, nil
	case <-ctx.Done():
		c.cancel(seq)
		return engine.Result{}, ctx.Err()
	}
}

var errStopped = errors.New("the daemon stopped before answering (it was stopped or crashed); the call may or may not have run, so check the app's state before retrying")

// Do sends one request and waits for its response.
func (c *Client) Do(req Request) (Response, error) {
	answer, _, err := c.send(req)
	if err != nil {
		return Response{}, err
	}
	resp, ok := <-answer
	if !ok {
		return Response{}, errStopped
	}
	return resp, nil
}

// cancel tells the daemon the agent stopped waiting for call seq. Its response, if one
// still comes, goes nowhere.
func (c *Client) cancel(seq uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.link != nil {
		delete(c.link.pending, seq)
		_ = c.link.enc.Encode(Request{Op: "cancel", Seq: seq})
	}
}

// send writes a request and returns where its response will arrive. A connection whose
// daemon went away (it exits when idle) is replaced once, but only when the request could
// not be sent: a request the daemon may have started is never sent twice, since that
// could repeat an action.
func (c *Client) send(req Request) (chan Response, uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, 0, errors.New("the connection to the daemon is closed")
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if c.link == nil {
			conn, dec, enc, err := connect()
			if err != nil {
				return nil, 0, err
			}
			c.link = &link{conn: conn, enc: enc, pending: map[uint64]chan Response{}}
			go c.read(c.link, dec)
		}
		c.seq++
		req.Seq = c.seq
		answer := make(chan Response, 1)
		c.link.pending[req.Seq] = answer
		if err := c.link.enc.Encode(req); err != nil {
			delete(c.link.pending, req.Seq)
			lastErr = err
			c.dropLocked()
			continue
		}
		return answer, req.Seq, nil
	}
	return nil, 0, fmt.Errorf("daemon connection failed: %w", lastErr)
}

// read hands each response to its call; when the connection ends, the calls still
// waiting on it fail.
func (c *Client) read(l *link, dec *json.Decoder) {
	for {
		var resp Response
		err := dec.Decode(&resp)
		c.mu.Lock()
		if err != nil {
			if c.link == l {
				c.link = nil
			}
			for _, answer := range l.pending {
				close(answer)
			}
			l.pending = nil
			c.mu.Unlock()
			_ = l.conn.Close()
			return
		}
		answer := l.pending[resp.Seq]
		delete(l.pending, resp.Seq)
		c.mu.Unlock()
		if answer != nil {
			answer <- resp
		}
	}
}

// Subscribe turns a connection of its own into a stream of events, handed to f as JSON
// lines until the daemon goes away. It starts the daemon when none runs: whether it may
// (the user may have quit UCU) is the caller's to check.
func (c *Client) Subscribe(env []string, f func(line []byte) error) error {
	conn, dec, enc, err := connect()
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := enc.Encode(Request{Op: "requests.subscribe", OriginEnv: env}); err != nil {
		return err
	}
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		if err := f(raw); err != nil {
			return err
		}
	}
}

// Stop shuts the daemon down and waits until its socket and lock are both released.
func (c *Client) Stop() error {
	conn, err := net.DialTimeout("unix", SocketPath(), time.Second)
	if err != nil {
		if !waitGone() {
			return errors.New("daemon is still running")
		}
		return nil
	}
	_ = conn.SetDeadline(time.Now().Add(handshake))
	var resp Response
	if json.NewEncoder(conn).Encode(Request{Op: "shutdown"}) == nil {
		_ = json.NewDecoder(conn).Decode(&resp)
	}
	_ = conn.Close()
	if !waitGone() {
		return errors.New("daemon did not stop in time")
	}
	return nil
}

// Close drops the connection at once; calls still waiting on it fail, and later ones are
// refused.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.dropLocked()
}

func (c *Client) dropLocked() {
	if c.link != nil {
		_ = c.link.conn.Close() // its reader fails the calls still waiting
		c.link = nil
	}
}

// connect reaches a daemon running this exact binary, starting one if needed.
func connect() (net.Conn, *json.Decoder, *json.Encoder, error) {
	resident := false
	conn, err := net.DialTimeout("unix", SocketPath(), time.Second)
	if err == nil {
		dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
		_ = conn.SetDeadline(time.Now().Add(handshake))
		var hello Response
		if enc.Encode(Request{Op: "hello"}) == nil && dec.Decode(&hello) == nil {
			if hello.Version == version.Identity() || replaced() {
				_ = conn.SetDeadline(time.Time{})
				return conn, dec, enc, nil
			}
			// A daemon from another build is replaced, unless this client is the older one
			// (UCU updated itself under it); the replacement stays in the menu bar if the
			// old one did.
			resident = hello.Resident
			_ = enc.Encode(Request{Op: "shutdown"})
			_ = dec.Decode(&hello)
			waitGone()
		}
		_ = conn.Close()
	}
	if barred(err) && locked() {
		return nil, nil, nil, unreachable(err)
	}
	// While the Windows installer is replacing files, wait for it instead of respawning the
	// old daemon mid-install. If the new daemon starts first, use it right away.
	if conn, dec, enc, err := waitForInstall(); err != nil {
		return nil, nil, nil, err
	} else if conn != nil {
		return conn, dec, enc, nil
	}
	if err := spawn(resident); err != nil {
		return nil, nil, nil, err
	}
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if conn, err = net.DialTimeout("unix", SocketPath(), time.Second); err == nil {
			return conn, json.NewDecoder(conn), json.NewEncoder(conn), nil
		}
	}
	if barred(err) || locked() {
		return nil, nil, nil, unreachable(err)
	}
	return nil, nil, nil, fmt.Errorf("UCU's background process did not start; see %s", filepath.Join(Dir(), "daemon.log"))
}

// unreachable is what the agent is told when UCU runs and err keeps this program from it. It
// was told that UCU had not started, though it had (Codex's app on Windows, 2026-12-12).
func unreachable(err error) error {
	return fmt.Errorf("the system does not let this program connect to UCU, so starting UCU again does not help; the program it was started from is probably confined (a sandbox, a packaged app): %w", err)
}

// locked reports whether a daemon is running, reachable or not: it holds the lock.
func locked() bool {
	f, err := os.OpenFile(filepath.Join(Dir(), lockName), os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	if !tryLock(f) {
		return true
	}
	unlock(f)
	return false
}

// Answers reports whether a daemon is at the socket.
func Answers() bool {
	conn, err := net.DialTimeout("unix", SocketPath(), time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// Packaged reports whether this process is part of a packaged app, where the daemon must not
// run (startDetached).
func Packaged() bool { return packageName() != "" }

// started is this program's file as it started. An update puts a new UCU.app in place of
// the one a running client (an agent's MCP server) came from; that client then uses the new
// daemon it finds rather than replacing it with its own older version.
var started = func() os.FileInfo {
	exe, err := fileutil.Executable()
	if err != nil {
		return nil
	}
	info, err := os.Stat(exe)
	if err == nil {
		os.SameFile(info, info) // on Windows Go reads which file it is only when first asked, by its path
	}
	return info
}()

// replaced says the file this program started from has been replaced since.
func replaced() bool {
	exe, err := fileutil.Executable()
	if err != nil || started == nil {
		return false
	}
	now, err := os.Stat(exe)
	return err == nil && !os.SameFile(started, now)
}

var stopWait = 5 * time.Second

func waitGone() bool {
	for deadline := time.Now().Add(stopWait); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if locked() {
			continue
		}
		if conn, err := net.DialTimeout("unix", SocketPath(), 200*time.Millisecond); err != nil {
			return true
		} else {
			conn.Close()
		}
	}
	if locked() {
		return false
	}
	if conn, err := net.DialTimeout("unix", SocketPath(), 200*time.Millisecond); err == nil {
		conn.Close()
		return false
	}
	return true
}

// WaitForInstall pauses while an in-place installer is replacing UCU's files so launching
// UCU from the Start menu mid-update does not start the old daemon or remove backups.
func WaitForInstall() error {
	conn, _, _, err := waitForInstall()
	if conn != nil {
		_ = conn.Close()
	}
	return err
}

// installMarkerAge caps how long a stale .updating marker (left by a killed installer) is honored.
const installMarkerAge = 2 * time.Minute

// installMarkerPath locates the Windows installer's .updating marker from exe's directory
// without requiring UCU.exe or bin\ucu.exe to be present (they may be moved aside mid-install).
func installMarkerPath() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	exe, err := fileutil.Executable()
	if err != nil {
		return ""
	}
	return installMarkerForExe(exe)
}

func installMarkerForExe(exe string) string {
	dir := filepath.Dir(exe)
	if strings.EqualFold(filepath.Base(dir), "bin") {
		dir = filepath.Dir(dir)
	}
	return filepath.Join(dir, ".updating")
}

func installInProgress(marker string) bool {
	if marker == "" {
		return false
	}
	info, err := os.Stat(marker)
	return err == nil && time.Since(info.ModTime()) < installMarkerAge
}

// waitForInstall waits briefly while an in-place installer replaces UCU's files, returning a
// connection immediately if the newly installed daemon starts answering, or an error if the
// install is still active past the wait window so clients never respawn the old daemon.
func waitForInstall() (net.Conn, *json.Decoder, *json.Encoder, error) {
	marker := installMarkerPath()
	if !installInProgress(marker) {
		return nil, nil, nil, nil
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if !installInProgress(marker) {
			break
		}
		if conn, err := net.DialTimeout("unix", SocketPath(), 200*time.Millisecond); err == nil {
			return conn, json.NewDecoder(conn), json.NewEncoder(conn), nil
		}
	}
	if conn, err := net.DialTimeout("unix", SocketPath(), 200*time.Millisecond); err == nil {
		return conn, json.NewDecoder(conn), json.NewEncoder(conn), nil
	}
	if installInProgress(marker) {
		return nil, nil, nil, errors.New("UCU is updating; retry in a moment")
	}
	return nil, nil, nil, nil
}

// spawn starts a detached daemon, which stays after agents leave if resident.
func spawn(resident bool) error {
	exe, err := fileutil.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return err
	}
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "UCU_") || strings.HasPrefix(k, "GORACE") {
			env[k] = v
		}
	}
	delete(env, "UCU_RESIDENT")
	if resident {
		env["UCU_RESIDENT"] = "1"
	}
	return launch(exe, env)
}

// startChild starts the daemon as a child of this process that outlives it.
func startChild(program string, env map[string]string) error {
	cmd := exec.Command(program, "daemon")
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); k != "UCU_RESIDENT" {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	if env["UCU_RESIDENT"] != "" {
		cmd.Env = append(cmd.Env, "UCU_RESIDENT=1")
	}
	if err := startDetached(cmd); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }() // reap it when it exits, so no zombie stays behind
	return nil
}
