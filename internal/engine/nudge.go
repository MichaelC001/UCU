package engine

import (
	"sync"
	"time"
)

// Consecutive single-step action tracker: when an agent chains individual action tools
// back-to-back, append a brief, non-rigid hint suggesting run_script or batch.
// Read-only queries neither increment nor break the streak; batch/run_script reset it;
// idle gaps over 60 s reset it; calls inside batch or run_script never count.

const (
	nudgeWindow   = 60 * time.Second
	nudgeFirstAt  = 2
	nudgeRepeatBy = 3
)

type stepKind int

const (
	stepNeutral stepKind = iota
	stepDesktop
	stepWeb
	stepCompound
)

func classifyStep(tool string) stepKind {
	switch tool {
	case scriptTool, "batch":
		return stepCompound
	case "click", "type_text", "press_key", "scroll", "set_value", "perform_action", "invoke_menu", "drag":
		return stepDesktop
	case "browser_click", "browser_type", "browser_scroll", "browser_key", "browser_drag":
		return stepWeb
	default:
		return stepNeutral
	}
}

type stepStreak struct {
	count int
	last  time.Time
}

type nudgeTracker struct {
	mu      sync.Mutex
	streaks map[string]*stepStreak
	now     func() time.Time
}

func newNudgeTracker() *nudgeTracker {
	return &nudgeTracker{streaks: map[string]*stepStreak{}, now: time.Now}
}

// note records a completed top-level tool call and returns a brief hint when appropriate.
func (n *nudgeTracker) note(session, tool string, failed bool) string {
	if n == nil || session == "" {
		return ""
	}
	kind := classifyStep(tool)
	if kind == stepNeutral {
		return ""
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if kind == stepCompound {
		delete(n.streaks, session)
		return ""
	}
	if failed {
		return ""
	}
	now := n.now()
	s := n.streaks[session]
	if s == nil || now.Sub(s.last) > nudgeWindow {
		s = &stepStreak{}
		n.streaks[session] = s
	}
	s.count++
	s.last = now
	if s.count == nudgeFirstAt || (s.count > nudgeFirstAt && (s.count-nudgeFirstAt)%nudgeRepeatBy == 0) {
		if tool == "browser_scroll" {
			return "\nTip: For scrolling through a list to collect or filter rows, one run_script loop (t.rows() + t.scroll(\"down\", 10) until !moved) finishes in a single turn."
		}
		if kind == stepWeb {
			return "\nTip: If you have several clear steps left on this page, run_script with tab(...) or batch can run them together in one call."
		}
		return "\nTip: If you have several clear steps left in this app, run_script or batch can run them together in one call."
	}
	return ""
}

func (n *nudgeTracker) drop(session string) {
	if n == nil {
		return
	}
	n.mu.Lock()
	delete(n.streaks, session)
	n.mu.Unlock()
}
