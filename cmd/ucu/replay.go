package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ucu/internal/control"
	"ucu/internal/daemon"
	"ucu/internal/engine"
)

// record starts or stops saving agents' actions (ucu record start [name] | stop).
func record(args []string) int {
	if len(args) == 0 || (args[0] != "start" && args[0] != "stop") {
		fmt.Fprintln(os.Stderr, "usage: ucu record start [name] | ucu record stop")
		fmt.Fprintln(os.Stderr, "Records these tools' calls: "+strings.Join(engine.RecordedTools(), ", ")+
			". Reading state and the browser_ tools are not recorded: tab and element numbers do not hold on replay.")
		return 2
	}
	req := daemon.Request{Op: "record_" + args[0]}
	if len(args) > 1 {
		req.Name = args[1]
	}
	var c daemon.Client
	defer c.Close()
	resp, err := c.Do(req)
	if err == nil && resp.Error != "" {
		err = errors.New(resp.Error)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ucu:", err)
		return 1
	}
	if args[0] == "start" {
		fmt.Println("recording actions to", resp.Info)
	} else {
		fmt.Println("saved", resp.Info)
	}
	return 0
}

// findRecording accepts a folder, or the name of a recording (the latest one wins). A
// recording's folder is <name>-<date>-<time> or <name>-<date>-<time>-<n> when two start in
// the same second, so "a" does not find "ab-...".
func findRecording(arg string) (string, error) {
	if info, err := os.Stat(arg); err == nil && info.IsDir() {
		return arg, nil
	}
	dir := filepath.Join(control.Home(), "recordings")
	entries, _ := os.ReadDir(dir)
	named := regexp.MustCompile(`^` + regexp.QuoteMeta(arg) + `-([0-9]{8}-[0-9]{6})(?:-([1-9][0-9]*))?$`)
	var bestName, bestStamp string
	bestSeq := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		m := named.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		seq := 1
		if m[2] != "" {
			n, err := strconv.Atoi(m[2])
			if err != nil {
				continue
			}
			seq = n
		}
		if bestName == "" || m[1] > bestStamp || (m[1] == bestStamp && seq > bestSeq) {
			bestName, bestStamp, bestSeq = e.Name(), m[1], seq
		}
	}
	if bestName == "" {
		return "", fmt.Errorf("no recording named %q in %s", arg, dir)
	}
	return filepath.Join(dir, bestName), nil
}

// replay runs a recording's steps again, finding each element anew by role and label.
// Usage: ucu replay <name|folder> [--from N] [--dry-run]
func replay(args []string) int {
	from, dry, ok := replayOptions(args)
	if !ok {
		fmt.Fprintln(os.Stderr, "usage: ucu replay <name|folder> [--from N] [--dry-run]")
		return 2
	}
	dir, err := findRecording(args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "ucu:", err)
		return 1
	}
	// The daemon takes old keys out as it starts: read before that, the steps have them still.
	var c daemon.Client
	defer c.Close()
	if _, err := c.Do(daemon.Request{Op: "hello"}); err != nil {
		fmt.Fprintln(os.Stderr, "ucu:", err)
		return 1
	}
	steps, err := readSteps(filepath.Join(dir, "steps.jsonl"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "ucu:", err)
		return 1
	}
	gone := 0
	for _, s := range steps {
		var a map[string]any
		if s.N < from || json.Unmarshal(s.Args, &a) != nil {
			continue
		}
		if _, without := engine.KeysGone(a); without {
			gone++
		}
	}
	if gone > 0 {
		fmt.Printf("%d of these steps pressed keys this recording no longer has, as they may have been a password. They cannot be replayed: each is handed to you.\n", gone)
	}
	for _, s := range steps {
		if s.N < from {
			continue
		}
		switch s.Outcome {
		case "unsent":
			fmt.Printf("%3d %-14s skipped (never sent)\n", s.N, s.Tool)
			continue
		case "uncertain":
			fmt.Printf("%3d %-14s uncertain when recorded. Check and complete it manually before resuming with: ucu replay %s --from %d\n", s.N, s.Tool, args[0], s.N+1)
			return 1
		}
		tool, a, err := planStep(&c, s)
		if err != nil {
			fmt.Printf("%3d %-14s could not find its target: %v\nresume with: ucu replay %s --from %d\n", s.N, s.Tool, err, args[0], s.N)
			return 1
		}
		b, _ := json.Marshal(a)
		if dry {
			fmt.Printf("%3d %-14s %s\n", s.N, tool, b)
			continue
		}
		r, err := c.Call(context.Background(), "replay", control.ReplayClient, tool, b)
		if err != nil {
			r = engine.Result{Text: err.Error(), IsError: true}
		}
		fmt.Printf("%3d %-14s %s\n", s.N, tool, engine.Gist(r.Text, false))
		if r.IsError || r.Partial != "" {
			if r.Partial != "" {
				fmt.Println(r.Partial)
			}
			fmt.Printf("stopped; resume with: ucu replay %s --from %d\n", args[0], s.N)
			return 1
		}
		time.Sleep(300 * time.Millisecond)
	}
	return 0
}

// replayOptions reads replay's arguments; anything it does not know is an error, so a
// misspelt --dry-run never runs the steps for real.
func replayOptions(args []string) (from int, dry, ok bool) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return 0, false, false
	}
	from = 1
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--dry-run":
			dry = true
		case "--from":
			if i+1 == len(args) {
				return 0, false, false
			}
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n < 1 {
				return 0, false, false
			}
			from = n
			i++
		default:
			return 0, false, false
		}
	}
	return from, dry, true
}

// planStep turns a recorded step into a call on the app as it is now. Window and element
// ids from the recording no longer hold, so the target is located again.
func planStep(c *daemon.Client, s engine.Step) (string, map[string]any, error) {
	var a map[string]any
	if err := json.Unmarshal(s.Args, &a); err != nil {
		return "", nil, err
	}
	for k, v := range a {
		switch lower := strings.ToLower(k); lower {
		case "from_element", "to_element", "element", "x", "y":
			delete(a, k)
			a[lower] = v
		}
	}
	if s.Mark == nil {
		if a["element"] != nil || a["from_element"] != nil || a["to_element"] != nil {
			return "", nil, errors.New("the element was not recorded; record the step again")
		}
		tool, a := engine.Unplaced(s.Tool, a)
		return tool, a, nil
	}
	resp, err := c.Do(daemon.Request{Op: "locate", Mark: s.Mark})
	if err != nil {
		return "", nil, err
	}
	if resp.Error != "" {
		return "", nil, errors.New(resp.Error)
	}
	for _, key := range []string{"element", "from_element", "to_element"} {
		if a[key] != nil && resp.Found[key] == nil {
			return "", nil, fmt.Errorf("the recorded %s could not be located; check the window or record this step again", key)
		}
	}
	tool, a := engine.Replanned(s.Tool, *s.Mark, a, resp.Found)
	return tool, a, nil
}

func readSteps(path string) ([]engine.Step, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var steps []engine.Step
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	line := 0
	for sc.Scan() {
		line++
		raw := strings.TrimSpace(sc.Text())
		if raw == "" {
			return nil, fmt.Errorf("%s:%d: blank or truncated step line", path, line)
		}
		var s engine.Step
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			return nil, fmt.Errorf("%s:%d: invalid step record: %w", path, line, err)
		}
		if s.N != line {
			return nil, fmt.Errorf("%s:%d: step number %d out of sequence (expected %d)", path, line, s.N, line)
		}
		if s.Tool == "" {
			return nil, fmt.Errorf("%s:%d: step %d has no tool name", path, line, s.N)
		}
		var stepArgs map[string]any
		if err := json.Unmarshal(s.Args, &stepArgs); err != nil || stepArgs == nil {
			return nil, fmt.Errorf("%s:%d: step %d has invalid args (expected JSON object)", path, line, s.N)
		}
		steps = append(steps, s)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return steps, nil
}
