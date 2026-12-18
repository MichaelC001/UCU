package control

import (
	"context"
	"log"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"time"

	"ucu/internal/platform"
)

// Who asked for a system dialog, from what the system logged.

var (
	authdPID    = regexp.MustCompile(`process: PID (\d+) `)
	coreauthPID = regexp.MustCompile(`Determined path for PID (\d+):`)
)

// traceRequester finds who asked for a dialog, from what the system logged just before it
// was found. Only hard evidence counts: a dialog with none, or with several programs asking
// at the time, has an empty origin, and so no rule and no Always Allow.
func (c *Controller) traceRequester(s *sysSeen) {
	c.mu.Lock()
	d, first := s.dialog, s.first
	c.mu.Unlock()
	var process string
	var pattern *regexp.Regexp
	switch d.Owner {
	case "SecurityAgent":
		process, pattern = "authd", authdPID
	case "coreautha":
		process, pattern = "coreauthd", coreauthPID
	default:
		if d.Hosted || os.Getenv("UCU_SYSTEM_DIALOG_OWNERS") != "" { // it asks for itself
			c.setRequester(s, d.PID)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/log", "show", "--start", first.Add(-20*time.Second).Format("2006-01-02 15:04:05"),
		"--style", "compact", "--predicate", "process == \""+process+"\"").Output()
	if err != nil {
		log.Printf("reading the system log: %v", err)
		return
	}
	if pid, several := soleRequester(string(out), pattern); pid != 0 {
		c.setRequester(s, pid)
	} else if several {
		log.Printf("several programs asked %s when a dialog appeared; who asked is left unknown", process)
	}
}

// soleRequester is the one process a log names, or 0 when it names none or several.
func soleRequester(logged string, pattern *regexp.Regexp) (pid int, several bool) {
	for _, m := range pattern.FindAllStringSubmatch(logged, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil || n == pid {
			continue
		}
		if pid != 0 {
			return 0, true
		}
		pid = n
	}
	return pid, false
}

// logged reports whether who asked for a dialog is found in the system log.
func logged(d platform.SysDialog) bool { return d.Owner == "SecurityAgent" || d.Owner == "coreautha" }

func (c *Controller) setRequester(s *sysSeen, pid int) {
	origin, env := sysOriginOf(pid)
	c.mu.Lock()
	defer c.mu.Unlock()
	s.env = env
	s.origin = origin
	if len(origin.Chain) > 0 {
		s.path = origin.Chain[0].Path
	}
	if s.req != nil {
		s.req.req.Origin, s.req.env = origin, env
	}
}
