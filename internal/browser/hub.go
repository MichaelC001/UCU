// Package browser connects the daemon to the UCU Chrome extension.
//
// Chrome starts `ucu` as a native messaging host for the extension; the host relays
// between Chrome and the daemon's socket (host.go). On the daemon's side a Hub holds
// those links and sends the extension tab commands (commands.go):
//
//	daemon → extension: {"id":"q7k2-1","command":"snapshot","args":{...}}
//	extension → daemon: {"id":"q7k2-1","ok":true,"result":{...}}  or  {"id":"q7k2-1","ok":false,"code":"...","error":"..."}
package browser

import (
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"strconv"
	"sync"
	"time"

	"ucu/internal/identity"
)

var (
	// HostName is the native messaging host the extension connects to.
	HostName = identity.BrowserHost
	// ExtensionID follows from the extension's key.
	ExtensionID = identity.ExtensionID
)

// callTimeout bounds a whole call: waiting to send, sending and the reply.
var callTimeout = 45 * time.Second

// linkWait is how long an extension may take to link after the daemon or the browser has
// started, or the link before has ended: the host needs up to 1.5 s to find a new daemon.
var linkWait = 3 * time.Second

// Error is a failure reported by the extension, or the lack of one to ask.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// Code returns the extension's error code of err, or "".
func Code(err error) string {
	if be, ok := err.(*Error); ok {
		return be.Code
	}
	return ""
}

// errNoExtension tells an agent how to install the extension, with the folder itself: one
// was told of a command that prints it, which its sandbox stopped, as it writes files too,
// and then turned Developer mode off again after each install, which stops the extension
// (Codex on Windows, 2026-12-12).
func (h *Hub) errNoExtension() *Error {
	return &Error{Code: "no_extension", Message: fmt.Sprintf("the UCU browser extension is not connected: "+
		"%s must be running with it installed. If the user wants it, you can install it with these tools: open %s "+
		"(open_url with app and new_tab=true), turn on %s, click Load unpacked and give the folder %s "+
		"in the chooser. Leave Developer mode on: the extension stops without it", browsers, extensionsPage, developerMode, h.Folder)}
}

type request struct {
	ID      string `json:"id"`
	Command string `json:"command"`
	Args    any    `json:"args"`
}

type reply struct {
	ID     string          `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Code   string          `json:"code"`
	Error  string          `json:"error"`
}

type link struct {
	pid     int    // the browser process, 0 when the host did not say
	token   string // starts the ids of the link's commands: a late reply to another link's command matches none
	wmu     sync.Mutex
	w       io.Writer
	mu      sync.Mutex
	next    int
	pending map[string]chan reply
	closed  bool // the link ended; nothing more is sent on it
}

// send writes one command, giving up at deadline. A link that did not take the whole
// line is closed, since what came after it would not parse.
func (l *link) send(line []byte, deadline time.Time) error {
	l.wmu.Lock()
	defer l.wmu.Unlock()
	if d, ok := l.w.(interface{ SetWriteDeadline(time.Time) error }); ok {
		_ = d.SetWriteDeadline(deadline)
	}
	_, err := l.w.Write(line)
	if c, ok := l.w.(io.Closer); ok && err != nil {
		_ = c.Close()
	}
	return err
}

func (l *link) forget(id string) {
	l.mu.Lock()
	delete(l.pending, id)
	l.mu.Unlock()
}

// Hub holds the extension links. Each Chrome profile with the extension connects once;
// the first one is used and the others take over when it goes away.
type Hub struct {
	Folder string // where Chrome loads the extension from, set before the hub is used

	mu      sync.Mutex
	links   []*link
	arrived chan struct{} // closed when a link attaches, then replaced
	due     time.Time     // until when a call waits for one; later there is no extension
}

func NewHub() *Hub { return &Hub{arrived: make(chan struct{}), due: time.Now().Add(linkWait)} }

// Expect has calls wait for a link again: a browser has just been opened.
func (h *Hub) Expect() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.due = time.Now().Add(linkWait)
}

// Connected reports whether an extension is linked.
func (h *Hub) Connected() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.links) > 0
}

// Serve runs one extension link of browser process pid: replies are read from dec,
// commands written to w. It returns when the connection ends.
func (h *Hub) Serve(dec *json.Decoder, w io.Writer, pid int) {
	l := &link{pid: pid, token: strconv.FormatUint(rand.Uint64(), 36), w: w, pending: map[string]chan reply{}}
	h.mu.Lock()
	h.links = append(h.links, l)
	close(h.arrived)
	h.arrived = make(chan struct{})
	h.mu.Unlock()

	for {
		var r reply
		if err := dec.Decode(&r); err != nil {
			break
		}
		l.mu.Lock()
		ch := l.pending[r.ID]
		delete(l.pending, r.ID)
		l.mu.Unlock()
		if ch != nil {
			ch <- r
		}
	}

	h.mu.Lock()
	for i, other := range h.links {
		if other == l {
			h.links = append(h.links[:i], h.links[i+1:]...)
			break
		}
	}
	h.due = time.Now().Add(linkWait)
	h.mu.Unlock()
	l.mu.Lock()
	l.closed = true
	for id, ch := range l.pending {
		ch <- reply{ID: id, Code: "no_extension", Error: "the browser extension disconnected"}
	}
	l.pending = nil
	l.mu.Unlock()
}

// PID is the browser process of the link in use, 0 when none is linked or it is unknown.
func (h *Hub) PID() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.links) == 0 {
		return 0
	}
	return h.links[0].pid
}

// current returns the link in use, waiting for one that is due, or nil.
func (h *Hub) current() *link {
	for {
		h.mu.Lock()
		if len(h.links) > 0 {
			l := h.links[0]
			h.mu.Unlock()
			return l
		}
		arrived, wait := h.arrived, time.Until(h.due)
		h.mu.Unlock()
		if wait <= 0 {
			return nil
		}
		select {
		case <-arrived:
		case <-time.After(wait):
		}
	}
}

// call sends a command to the extension, waits for its reply and decodes the reply's
// result into result, which is nil for a command that returns nothing to use.
func (h *Hub) call(command string, args, result any) error {
	deadline := time.Now().Add(callTimeout)
	l := h.current()
	if l == nil {
		return h.errNoExtension()
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return &Error{Code: "no_extension", Message: "the browser extension disconnected"}
	}
	l.next++
	id := l.token + "-" + strconv.Itoa(l.next)
	ch := make(chan reply, 1)
	l.pending[id] = ch
	l.mu.Unlock()

	line, err := json.Marshal(request{ID: id, Command: command, Args: args})
	if err == nil {
		err = l.send(append(line, '\n'), deadline)
	}
	if err != nil {
		l.forget(id)
		return &Error{Code: "no_extension", Message: "sending to the browser extension failed: " + err.Error()}
	}

	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case r := <-ch:
		if !r.OK {
			if r.Error == "" {
				r.Error = "the browser extension failed"
			}
			return &Error{Code: r.Code, Message: r.Error}
		}
		if result == nil || len(r.Result) == 0 {
			return nil
		}
		if err := json.Unmarshal(r.Result, result); err != nil {
			return fmt.Errorf("the browser extension's answer to %s does not read: %w", command, err)
		}
		return nil
	case <-timer.C:
		l.forget(id)
		return &Error{Code: "timeout", Message: fmt.Sprintf("the browser extension did not answer %s in %s", command, callTimeout)}
	}
}
