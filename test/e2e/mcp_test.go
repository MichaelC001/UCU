//go:build e2e

package e2e

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"testing"
	"time"
)

// mcpClient is `ucu mcp` serving a client of the given name; it ends with the test.
type mcpClient struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	replies <-chan map[string]any // closed when it exits
	nextID  int
	end     func()
}

func startMCP(t *testing.T, name string) *mcpClient {
	t.Helper()
	cmd := exec.Command(ucuBin, "mcp")
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	replies := make(chan map[string]any, 16)
	go func() {
		defer close(replies)
		r := bufio.NewReaderSize(stdout, 1<<24)
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				return
			}
			var m map[string]any
			if json.Unmarshal(line, &m) == nil {
				replies <- m
			}
		}
	}()
	c := &mcpClient{cmd: cmd, stdin: stdin, replies: replies, nextID: 1}
	// end closes its input, which ends the session, and waits for it to exit.
	c.end = sync.OnceFunc(func() {
		_ = stdin.Close()
		drained := make(chan struct{})
		go func() {
			for range replies {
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
	t.Cleanup(c.end)
	c.request(t, "initialize", map[string]any{"protocolVersion": "2025-06-18", "clientInfo": map[string]any{"name": name}})
	fmt.Fprintln(stdin, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return c
}

// request sends a request and returns its reply's result.
func (c *mcpClient) request(t *testing.T, method string, params map[string]any) map[string]any {
	t.Helper()
	id := c.nextID
	c.nextID++
	line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if _, err := c.stdin.Write(append(line, '\n')); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(relayWait)
	for {
		select {
		case m, ok := <-c.replies:
			if !ok {
				t.Fatalf("ucu mcp exited before replying to %s", method)
			}
			if fmt.Sprint(m["id"]) == fmt.Sprint(id) {
				result, _ := m["result"].(map[string]any)
				if result == nil {
					t.Fatalf("%s: %v", method, m)
				}
				return result
			}
		case <-timeout:
			t.Fatalf("no reply to %s for %v", method, relayWait)
		}
	}
}

// call runs a tool and returns its result.
func (c *mcpClient) call(t *testing.T, tool string, args map[string]any) map[string]any {
	t.Helper()
	return c.request(t, "tools/call", map[string]any{"name": tool, "arguments": args})
}

// text calls a tool and returns the text of its result; an error result is fatal.
func (c *mcpClient) text(t *testing.T, tool string, args map[string]any) string {
	t.Helper()
	result := c.call(t, tool, args)
	content, _ := result["content"].([]any)
	if len(content) == 0 || result["isError"] == true {
		t.Fatalf("%s %v: %v", tool, args, result)
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	return text
}
