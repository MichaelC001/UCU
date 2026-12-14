//go:build e2e

package e2e

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// devtools does in a headless browser what its user would do by hand, such as dragging a
// tab out of a group or closing their own tabs, through Chrome's DevTools pipe
// (--remote-debugging-pipe): it runs code in the UCU extension's worker.
type devtools struct {
	in     *os.File // Chrome reads commands from it
	out    *bufio.Reader
	next   int
	worker string // the DevTools session attached to the extension's worker
	target string // that worker
}

// pipeDevtools gives cmd the pipe for --remote-debugging-pipe, as its fds 3 and 4.
func pipeDevtools(t *testing.T, cmd *exec.Cmd) *devtools {
	t.Helper()
	cmdIn, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out, cmdOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.ExtraFiles = []*os.File{cmdIn, cmdOut}
	cmd.Args = append(cmd.Args, "--remote-debugging-pipe")
	t.Cleanup(func() { _ = in.Close(); _ = out.Close() })
	return &devtools{in: in, out: bufio.NewReader(out)}
}

// started closes the browser's ends of the pipe once it has them.
func (d *devtools) started(cmd *exec.Cmd) {
	for _, f := range cmd.ExtraFiles {
		_ = f.Close()
	}
}

// send runs a DevTools command and returns its result; events in between are skipped.
func (d *devtools) send(session, method string, params any) (json.RawMessage, error) {
	d.next++
	msg := map[string]any{"id": d.next, "method": method, "params": params}
	if session != "" {
		msg["sessionId"] = session
	}
	b, _ := json.Marshal(msg)
	if _, err := d.in.Write(append(b, 0)); err != nil {
		return nil, err
	}
	for {
		line, err := d.out.ReadBytes(0)
		if err != nil {
			return nil, err
		}
		var reply struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(line[:len(line)-1], &reply) != nil || reply.ID != d.next {
			continue
		}
		if reply.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, reply.Error.Message)
		}
		return reply.Result, nil
	}
}

// eval runs a JavaScript expression in the extension's worker, awaiting a promise, and
// stores its value in into.
func (d *devtools) eval(t *testing.T, expr string, into any) {
	t.Helper()
	if d.worker == "" {
		r, err := d.send("", "Target.getTargets", map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		var targets struct {
			TargetInfos []struct {
				TargetID string `json:"targetId"`
				Type     string `json:"type"`
				URL      string `json:"url"`
			} `json:"targetInfos"`
		}
		_ = json.Unmarshal(r, &targets)
		for _, target := range targets.TargetInfos {
			if target.Type == "service_worker" && strings.HasSuffix(target.URL, "/background.js") {
				r, err := d.send("", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true})
				if err != nil {
					t.Fatal(err)
				}
				var attached struct {
					SessionID string `json:"sessionId"`
				}
				_ = json.Unmarshal(r, &attached)
				d.worker, d.target = attached.SessionID, target.TargetID
			}
		}
		if d.worker == "" {
			t.Fatalf("no extension worker among %+v", targets.TargetInfos)
		}
	}
	r, err := d.send(d.worker, "Runtime.evaluate", map[string]any{"expression": expr, "awaitPromise": true, "returnByValue": true})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	_ = json.Unmarshal(r, &result)
	if result.ExceptionDetails != nil {
		t.Fatalf("%s: %s", expr, result.ExceptionDetails.Exception.Description)
	}
	if into != nil {
		if err := json.Unmarshal(result.Result.Value, into); err != nil {
			t.Fatalf("%s returned %s: %v", expr, result.Result.Value, err)
		}
	}
}

// restartWorker ends the extension's worker, which Chrome does, too, when it has been idle or
// the extension is loaded anew, and waits until a new one, that remembers nothing, has linked.
func (d *devtools) restartWorker(t *testing.T) {
	t.Helper()
	d.eval(t, "globalThis.before = true", nil)
	if _, err := d.send("", "Target.closeTarget", map[string]any{"targetId": d.target}); err != nil {
		t.Fatal(err)
	}
	d.worker = ""
	// A tab that comes wakes it; by itself it is back with the next alarm, in half a minute.
	if _, err := d.send("", "Target.createTarget", map[string]any{"url": "about:blank"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the extension linked again", func() bool { _, ok := callMaybe(t, "browser_tabs", map[string]any{}); return ok })
	var same bool
	if d.eval(t, "!!globalThis.before", &same); same {
		t.Fatal("the worker was not ended")
	}
}
