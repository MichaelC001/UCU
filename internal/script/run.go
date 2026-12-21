package script

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"time"
)

// Program is the ucu program, to start as the worker.
type Program struct {
	Path string
	Args []string
}

// Run runs a program. serve answers its requests, one at a time; a Reply with Stop ends the
// program. The program is ended at once, between two requests, when ctx ends or over says
// why it has to stop. store is what the last program of this connection left.
func Run(ctx context.Context, p Program, source string, store json.RawMessage, serve func(Request) Reply, over func() string) (Outcome, error) {
	if line, msg := checkSource(source); msg != "" {
		return Outcome{Error: msg, Line: line}, nil
	}
	cmd := exec.Command(p.Path, p.Args...)
	cmd.Env = []string{} // a program cannot read them; nothing else needs them
	hide(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return Outcome{}, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Outcome{}, err
	}
	var fault bytes.Buffer
	cmd.Stderr = &fault
	if err := cmd.Start(); err != nil {
		return Outcome{}, fmt.Errorf("the program's process did not start: %w", err)
	}
	if err := tie(cmd); err != nil { // it has not been given its program yet
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return Outcome{}, fmt.Errorf("the program's process could not be tied to UCU: %w", err)
	}
	messages := make(chan message)
	done := make(chan struct{})
	defer func() {
		close(done)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if fault.Len() > 0 {
			log.Printf("program's process: %s", Clip(fault.String(), 4000))
		}
	}()
	w := newWire(out, in)
	go func() {
		defer close(messages)
		for {
			var m message
			if w.dec.Decode(&m) != nil {
				return
			}
			select {
			case messages <- m:
			case <-done:
				return
			}
		}
	}()
	if err := w.enc.Encode(start{source, store}); err != nil {
		return Outcome{}, err
	}
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	stopped := ""
	for {
		select {
		case <-ctx.Done():
			return Outcome{Error: over()}, nil
		case <-tick.C:
			if why := over(); why != "" && stopped == "" {
				return Outcome{Error: why}, nil
			}
		case m, ok := <-messages:
			switch {
			case !ok:
				return Outcome{}, errors.New("the program's process ended: it used too much memory, or hit a fault of the JavaScript engine")
			case m.Outcome != nil:
				if stopped != "" {
					m.Outcome.Error = stopped
				}
				return *m.Outcome, nil
			case m.Request == nil:
				return Outcome{}, errors.New("the program's process sent nothing of use")
			}
			r := serve(*m.Request)
			if r.Stop != "" {
				r.Halt, stopped = true, r.Stop
			}
			if err := w.enc.Encode(r); err != nil {
				return Outcome{}, fmt.Errorf("the program's process ended: %w", err)
			}
		}
	}
}
