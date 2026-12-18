//go:build darwin

package control

import (
	"bufio"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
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
	linePIDPat    = regexp.MustCompile(`(?:for PID:|PID |ContextProxy\[)(\d+)`)
)

// authState filters macOS authentication log lines incrementally in O(1) memory instead of
// buffering raw log output.
type authState struct {
	owner                string
	requesterPath        string
	requesterPID         int
	attributedAccepted   bool
	unattributedAccepted bool
	denied               bool
	cancelled            bool
	ambiguousFailure     bool
}

func (s *authState) matchesAuthdClient(line string) bool {
	switch {
	case s.requesterPath != "" && s.requesterPID > 0:
		return strings.Contains(line, fmt.Sprintf("'%s' [%d]", s.requesterPath, s.requesterPID))
	case s.requesterPath != "":
		return strings.Contains(line, "'"+s.requesterPath+"'")
	case s.requesterPID > 0:
		return strings.Contains(line, fmt.Sprintf("[%d]", s.requesterPID))
	default:
		return false
	}
}

func (s *authState) observe(line string) {
	denied := authDeniedPat.MatchString(line)
	cancelled := authCancelPat.MatchString(line)
	accepted := authAcceptPat.MatchString(line)
	if !denied && !cancelled && !accepted {
		return
	}
	// authd's "Succeeded authorizing" and "Failed to authorize" lines identify the exact client
	// and creator as "'/path' [pid]". Ignore lines belonging to any other process (e.g. mdmclient
	// or a concurrent second instance of the same executable).
	if strings.Contains(line, "by client '") || strings.Contains(line, "created by '") {
		if !s.matchesAuthdClient(line) {
			return
		}
		if denied {
			s.denied = true
		}
		if cancelled {
			s.cancelled = true
		}
		if accepted {
			s.attributedAccepted = true
		}
		return
	}
	// Lines naming a specific PID (e.g. coreauthd/coreautha "for PID:123" or "ContextProxy[123:...")
	// are attributed strictly when requesterPID is known.
	if matches := linePIDPat.FindAllStringSubmatch(line, -1); len(matches) > 0 {
		if s.requesterPID <= 0 {
			if denied || cancelled {
				s.ambiguousFailure = true
			}
			return
		}
		want := strconv.Itoa(s.requesterPID)
		mine := false
		for _, m := range matches {
			if m[1] == want {
				mine = true
				break
			}
		}
		if !mine {
			return
		}
		if denied {
			s.denied = true
		}
		if cancelled {
			s.cancelled = true
		}
		if accepted {
			s.attributedAccepted = true
		}
		return
	}
	// Unattributed lines (no path and no PID, e.g. bare Evaluate denied / PasscodeRejected or
	// SoftwareUpdateSettingsExtension authenticationSuccessful): never promote an unattributed
	// denial to authDenied (which would drop shared rules when another auth request fails), and
	// only accept unattributed acceptance for System Settings' hosted extension.
	if denied || cancelled {
		s.ambiguousFailure = true
	}
	if accepted && (s.owner == "系统设置" || s.owner == "System Settings") {
		s.unattributedAccepted = true
	}
}

func (s *authState) outcome(strict bool) authOutcome {
	switch {
	case s.denied:
		return authDenied
	case s.cancelled:
		return authCancelled
	case s.ambiguousFailure:
		// If our exact requester PID explicitly succeeded while an unrelated unattributed failure
		// appeared, do not block non-strict recognition, but stay conservative under strict Always Allow.
		if !strict && s.attributedAccepted {
			return authAccepted
		}
		return authUnknown
	case s.attributedAccepted || s.unattributedAccepted:
		return authAccepted
	default:
		return authUnknown
	}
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

// startAuthWatch streams live macOS authentication logs for real system dialog owners while
// UCU submits a password, filtering each line incrementally without buffering raw logs.
// ok reports whether the log stream actually started and became ready.
func startAuthWatch(owner, requesterPath string, requesterPID int) (finish func(strict bool) authOutcome, ok bool, closeFn func()) {
	pred := authPredicate(owner)
	if pred == "" {
		return func(bool) authOutcome { return authUnknown }, false, func() {}
	}
	cmd := exec.Command("/usr/bin/log", "stream", "--style", "compact", "--predicate", pred)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return func(bool) authOutcome { return authUnknown }, false, func() {}
	}
	if err := cmd.Start(); err != nil {
		return func(bool) authOutcome { return authUnknown }, false, func() {}
	}
	var mu sync.Mutex
	state := authState{owner: owner, requesterPath: requesterPath, requesterPID: requesterPID}
	ready := make(chan bool, 1)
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
				ready <- true
				continue
			}
			mu.Lock()
			state.observe(line)
			mu.Unlock()
		}
		if !signaled {
			ready <- false
		}
		_ = cmd.Wait()
	}()
	streamOK := false
	select {
	case streamOK = <-ready:
	case <-time.After(500 * time.Millisecond):
	}
	var once sync.Once
	stop := func(wait bool, strict bool) authOutcome {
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
		defer mu.Unlock()
		return state.outcome(strict)
	}
	if !streamOK {
		_ = stop(false, true)
		return func(bool) authOutcome { return authUnknown }, false, func() {}
	}
	return func(strict bool) authOutcome { return stop(true, strict) }, true, func() { _ = stop(false, false) }
}
