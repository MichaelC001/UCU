package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"ucu/internal/control"
	"ucu/internal/daemon"
)

var errUnavailable = errors.New("unavailable")

// requests tells another program what waits for the user: events to stdout, one JSON object per line, and
// commands from stdin. It exits when the daemon goes away, or when stdin closes; run it
// again to get a new snapshot.
func requests(args []string) int {
	var env []string
	for i := 0; i < len(args); i += 2 {
		if args[i] != "--env" || i+1 == len(args) || args[i+1] == "" { // a name left out must not widen it to every origin
			fmt.Fprintln(os.Stderr, "usage: ucu requests [--env NAME]…")
			return 2
		}
		env = append(env, args[i+1])
	}
	var out sync.Mutex
	write := func(line []byte) error {
		out.Lock()
		defer out.Unlock()
		_, err := os.Stdout.Write(append(line, '\n'))
		return err
	}
	go func() {
		var c daemon.Client
		defer c.Close()
		in := bufio.NewScanner(os.Stdin)
		in.Buffer(make([]byte, 1<<16), 1<<22)
		for in.Scan() {
			var cmd struct {
				ID         json.RawMessage `json:"id"`
				Answer     *control.Answer `json:"answer"`
				Screenshot string          `json:"screenshot"`
			}
			reply := map[string]any{"type": "reply"}
			if err := json.Unmarshal(in.Bytes(), &cmd); err != nil {
				reply["error"] = "invalid"
			} else {
				reply["id"] = cmd.ID
				req := daemon.Request{Op: "requests.answer", Answer: cmd.Answer}
				if cmd.Screenshot != "" {
					req = daemon.Request{Op: "requests.screenshot", ID: cmd.Screenshot}
				}
				var resp daemon.Response
				err := errUnavailable
				if !daemon.QuitByUser() { // answering must not start a UCU the user quit
					resp, err = c.Do(req)
				}
				switch {
				case err != nil:
					reply["error"] = "unavailable"
				case resp.Error != "":
					reply["error"] = resp.Error
				default:
					reply["ok"] = true
					if resp.Action != "" {
						reply["action"] = resp.Action
					}
					if resp.SaveError != "" {
						reply["saveError"] = resp.SaveError
					}
					if resp.Notice != "" {
						reply["notice"] = resp.Notice
					}
					if resp.PNG != nil {
						reply["png"] = resp.PNG
					}
				}
			}
			b, _ := json.Marshal(reply)
			if write(b) != nil {
				return
			}
		}
		os.Exit(0) // the relay closed stdin: it is done
	}()
	for daemon.QuitByUser() { // the user quit UCU: wait until they open it
		time.Sleep(5 * time.Second)
	}
	var c daemon.Client
	defer c.Close()
	err := c.Subscribe(env, write)
	fmt.Fprintln(os.Stderr, "ucu:", err)
	return 1
}
