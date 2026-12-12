package platform

import (
	"sync"
	"time"
)

// switching notes when the user last did what brings another app forward: a mouse button
// or the keys that switch apps, and Return, which opens what is chosen in a launcher or
// follows a link. Windows keeps a time only for input of any kind, by which a user who was
// typing while Chrome came forward seemed to have switched to it themselves (2026-12-12).
// The keys are looked at only while an action is being watched.
var switching struct {
	sync.Mutex
	last, returned, until time.Time
	running               bool
}

// returnOpens is how long after Return an app that comes forward is taken for opened by
// it. People press Return all the time while they type, so it counts for no longer.
const returnOpens = time.Second

// WatchSwitching watches for the span and returns whether the user may have brought the
// app now in front forward themselves since this call.
func WatchSwitching(span time.Duration) (switched func() bool) {
	start, s := time.Now(), &switching
	s.Lock()
	defer s.Unlock()
	if end := start.Add(span); end.After(s.until) {
		s.until = end
	}
	if !s.running {
		s.running = true
		switchInput() // presses of before
		go watchSwitching()
	}
	return func() bool {
		lookForSwitch() // a click a moment ago may already have brought the app forward
		s.Lock()
		defer s.Unlock()
		return s.last.After(start) || s.returned.After(start) && time.Since(s.returned) < returnOpens
	}
}

func watchSwitching() {
	s := &switching
	for {
		time.Sleep(15 * time.Millisecond)
		lookForSwitch()
		s.Lock()
		if time.Now().After(s.until) {
			s.running = false
			s.Unlock()
			return
		}
		s.Unlock()
	}
}

// lookForSwitch notes what is pressed now, or was since the last look.
func lookForSwitch() {
	s := &switching
	s.Lock()
	defer s.Unlock()
	switches, returns := switchInput()
	now := time.Now()
	if switches {
		s.last = now
	}
	if returns {
		s.returned = now
	}
}
