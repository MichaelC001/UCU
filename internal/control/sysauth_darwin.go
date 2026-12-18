//go:build darwin

package control

import (
	"bufio"
	"bytes"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

type authOutcome int

const (
	authUnknown authOutcome = iota
	authAccepted
	authDenied
	authCancelled
)

// Patterns from macOS authd, coreauthd/coreautha, and SoftwareUpdateSettingsExtension
// unified logs (verified on macOS 27.2, 2026-11-29).
var (
	authDeniedPat = regexp.MustCompile(`Evaluate denied|PasscodeRejected`)
	authCancelPat = regexp.MustCompile(`(?i)Failed to authorize|errAuthorizationCanceled|-60006|LAErrorUserCancel|UserCancel|user canceled|canceled by user|err = -2\b`)
	authAcceptPat = regexp.MustCompile(`Succeeded authorizing|authenticationSuccessful`)
)

func authLineFor(line, requesterPath string) bool {
	if requesterPath == "" {
		return true
	}
	// authd's "Succeeded authorizing" and "Failed to authorize" lines name the client and creator
	// paths in single quotes. Ignore lines belonging to unrelated background processes (such as
	// mdmclient) while still matching lines that carry no path (like coreauthd or Evaluate denied).
	if !strings.Contains(line, "by client '") && !strings.Contains(line, "created by '") {
		return true
	}
	return strings.Contains(line, "'"+requesterPath+"'")
}

func parseAuthLog(out, requesterPath string) authOutcome {
	var sawDenied, sawCancelled, sawAccepted bool
	for _, line := range strings.Split(out, "\n") {
		if !authLineFor(line, requesterPath) {
			continue
		}
		if authDeniedPat.MatchString(line) {
			sawDenied = true
		}
		if authCancelPat.MatchString(line) {
			sawCancelled = true
		}
		if authAcceptPat.MatchString(line) {
			sawAccepted = true
		}
	}
	switch {
	case sawDenied:
		return authDenied
	case sawCancelled:
		return authCancelled
	case sawAccepted:
		return authAccepted
	}
	return authUnknown
}

func authPredicate(owner string) string {
	switch owner {
	case "SecurityAgent":
		return `process == "authd"`
	case "coreautha":
		return `process == "coreauthd" OR process == "coreautha"`
	case "系统设置", "System Settings":
		return `process == "authd" OR process == "coreauthd" OR process == "coreautha" OR process == "SoftwareUpdateSettingsExtension"`
	}
	return ""
}

// startAuthWatch streams live macOS authentication logs for real system dialog owners
// while UCU submits a password, so user cancellation or auth rejection is distinguished
// from genuine acceptance. requesterPath filters authd client/creator lines to the dialog's requester.
func startAuthWatch(owner, requesterPath string) (finish func() authOutcome, closeFn func()) {
	pred := authPredicate(owner)
	if pred == "" {
		return func() authOutcome { return authUnknown }, func() {}
	}
	cmd := exec.Command("/usr/bin/log", "stream", "--style", "compact", "--predicate", pred)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return func() authOutcome { return authUnknown }, func() {}
	}
	if err := cmd.Start(); err != nil {
		return func() authOutcome { return authUnknown }, func() {}
	}
	var mu sync.Mutex
	var buf bytes.Buffer
	ready := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		signaled := false
		for sc.Scan() {
			line := sc.Text()
			if !signaled && strings.HasPrefix(line, "Filtering ") {
				signaled = true
				close(ready)
			}
			mu.Lock()
			buf.WriteString(line)
			buf.WriteByte('\n')
			mu.Unlock()
		}
		if !signaled {
			close(ready)
		}
		_ = cmd.Wait()
	}()
	select {
	case <-ready:
	case <-time.After(500 * time.Millisecond):
	}
	var once sync.Once
	stop := func(wait bool) authOutcome {
		once.Do(func() {
			if wait {
				time.Sleep(250 * time.Millisecond)
			}
			if cmd.Process != nil {
				_ = cmd.Process.Signal(syscall.SIGINT)
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				if cmd.Process != nil {
					_ = cmd.Process.Kill()
				}
				<-done
			}
		})
		mu.Lock()
		out := buf.String()
		mu.Unlock()
		return parseAuthLog(out, requesterPath)
	}
	return func() authOutcome { return stop(true) }, func() { _ = stop(false) }
}
