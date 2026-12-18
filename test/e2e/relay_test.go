//go:build e2e

package e2e

import (
	"encoding/json"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// relayWait is how long a test waits for the next event or reply: a dialog is reported
// within seconds, the system's own ones too.
const relayWait = 30 * time.Second

// relay is a program following what waits for the user, as an app that tells the user would.
type relay struct {
	events <-chan relayEvent // closed when the stream ends
	queue  []relayEvent      // events that arrived while waiting for a reply
	stdin  io.WriteCloser
}

func newRelay(t *testing.T) *relay {
	t.Helper()
	cmd := exec.Command(ucuBin, "requests", "--env", "UCU_TEST_TAG")
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	events := make(chan relayEvent, 64)
	go func() {
		defer close(events)
		dec := json.NewDecoder(stdout)
		for {
			var ev relayEvent
			if dec.Decode(&ev) != nil {
				return
			}
			events <- ev
		}
	}()
	t.Cleanup(func() {
		_ = stdin.Close() // it exits when its input closes; what it still sends is read away
		drained := make(chan struct{})
		go func() {
			for range events {
			}
			close(drained)
		}()
		select {
		case <-drained:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-drained
		}
		_ = cmd.Wait()
	})
	return &relay{events: events, stdin: stdin}
}

type relayAction struct {
	ID, Label string
	Password  bool
}

type relayRequest struct {
	ID               string
	Kind             string
	Title, Body      string
	Actions          []relayAction
	PasswordRejected bool
	Screenshot       bool `json:"hasScreenshot"`
	Origin           struct {
		Env map[string]string `json:"env"`
	} `json:"origin"`
}

// action is id, once the request is seen to offer it. Buttons are named by what they do
// ("cancel", "password", "always"), not by their label, which is in the system's language.
func (r relayRequest) action(t *testing.T, id string) string {
	t.Helper()
	for _, a := range r.Actions {
		if a.ID == id {
			return id
		}
	}
	t.Fatalf("no action %q: %+v", id, r)
	return ""
}

// passwordAction is the button that takes the password, whatever the system calls it.
func (r relayRequest) passwordAction(t *testing.T) string {
	t.Helper()
	for _, a := range r.Actions {
		if a.Password && a.ID != "always" {
			return a.ID
		}
	}
	t.Fatalf("no password button: %+v", r)
	return ""
}

type relayEvent struct {
	Type        string        `json:"type"`
	Request     *relayRequest `json:"request"`
	ID          string        `json:"id"`
	Reason      string        `json:"reason"`
	Action      string        `json:"action"`
	SaveError   string        `json:"saveError"`
	Notice      string        `json:"notice"`
	CallWaiting *bool         `json:"callWaiting"`
	PNG         []byte        `json:"png"`
	Rule        string        `json:"rule"`
	OK          bool          `json:"ok"`
	Error       string        `json:"error"`
}

// receive is the next event from the stream. It gives up when stop closes first (nil
// never does), and fails the test when the stream ends or nothing comes in time.
func (p *relay) receive(t *testing.T, stop <-chan struct{}) (relayEvent, bool) {
	t.Helper()
	select {
	case ev, ok := <-p.events:
		if !ok {
			t.Fatal("the event stream ended")
		}
		return ev, true
	case <-stop:
		return relayEvent{}, false
	case <-time.After(relayWait):
		t.Fatalf("no event for %v", relayWait)
	}
	return relayEvent{}, false
}

func (p *relay) next(t *testing.T) relayEvent {
	t.Helper()
	if len(p.queue) > 0 {
		ev := p.queue[0]
		p.queue = p.queue[1:]
		return ev
	}
	ev, _ := p.receive(t, nil)
	return ev
}

// nextOf skips events until one of the given types.
func (p *relay) nextOf(t *testing.T, types ...string) relayEvent {
	t.Helper()
	for {
		if ev := p.next(t); slices.Contains(types, ev.Type) {
			return ev
		}
	}
}

// nextRequest waits for a request this test opened, as opened or as updated (who asked for
// a dialog of the system's own may be told only by an update), passing over others (a
// dialog the user left open on the Mac).
func (p *relay) nextRequest(t *testing.T, ours func(*relayRequest) bool) *relayRequest {
	t.Helper()
	for {
		ev := p.nextOf(t, "request.opened", "request.updated")
		if ours(ev.Request) {
			return ev.Request
		}
		if ev.Type == "request.opened" {
			t.Logf("passing over a request, for now: %s", ev.Request.Title)
		}
	}
}

// refused is the update that says the dialog did not take the password.
func (p *relay) refused(t *testing.T) *relayRequest {
	t.Helper()
	for {
		if up := p.nextOf(t, "request.updated").Request; up.PasswordRejected {
			return up
		}
	}
}

// dialogOpened waits for the stand-in dialog's request. It reports false when the dialog
// ended without one because this Mac has no other desktop to move to (exit status 3).
func (p *relay) dialogOpened(t *testing.T, d *standIn) (*relayRequest, bool) {
	t.Helper()
	for len(p.queue) > 0 {
		if ev := p.next(t); ev.Type == "request.opened" {
			return ev.Request, true
		}
	}
	for {
		ev, ok := p.receive(t, d.exited)
		if !ok {
			if d.cmd.ProcessState.ExitCode() == 3 {
				return nil, false
			}
			t.Fatal("the dialog ended before it was reported")
		}
		if ev.Type == "request.opened" {
			return ev.Request, true
		}
	}
}

// send writes a command and returns its reply; other events wait in the queue.
func (p *relay) send(t *testing.T, cmd map[string]any) relayEvent {
	t.Helper()
	cmd["id"] = "1"
	line, _ := json.Marshal(cmd)
	if _, err := p.stdin.Write(append(line, '\n')); err != nil {
		t.Fatal(err)
	}
	for {
		ev, _ := p.receive(t, nil)
		if ev.Type == "reply" {
			return ev
		}
		p.queue = append(p.queue, ev)
	}
}

func (p *relay) answer(t *testing.T, id, action, password string) relayEvent {
	t.Helper()
	a := map[string]any{"id": id, "action": action}
	if password != "" {
		a["password"] = password
	}
	return p.send(t, map[string]any{"answer": a})
}

// hasText reports whether s holds text as UCU shows it, in English or a translation.
func hasText(s, text string) bool {
	for _, v := range uiTexts(text) {
		if prefix, _, _ := strings.Cut(v, "%"); strings.Contains(s, prefix) {
			return true
		}
	}
	return false
}
