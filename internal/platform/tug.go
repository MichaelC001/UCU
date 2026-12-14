package platform

import (
	"sync"
	"time"
)

// An app that comes forward after a background action has brought itself forward, or the
// user or another tool wants it there; the system does not say which. Codex's own computer
// use, at work in the same window, brought it forward again 10 to 80 ms after UCU had sent
// it back, and it went back and forth 32 times in 30 s (Windows, 2026-12-12).

// SendBacks is how often an app may be sent back within tugMemory. Apps do come forward
// twice by themselves: WeChat's picture window, 0.35 s apart (2026-12-12).
const SendBacks = 2

const (
	tugMemory = 10 * time.Second
	// tugAnswer: back in front this soon after it went, an app was brought there by someone
	// who saw it go.
	tugAnswer = 150 * time.Millisecond
	// goingTakes is how long an app sent back may still be named as the one in front.
	goingTakes = 400 * time.Millisecond
)

// tug is what happened lately between UCU, which sends an app back, and whoever brings it
// forward.
type tug struct {
	backs []time.Time // when it was sent back, the last tugMemory of them
	gone  time.Time   // when it was first seen behind after the last of these
	left  time.Time   // when it was last seen in front and left there
}

// seen takes a look at whether the app is in front, and tells whether to send it back now:
// no more than most times in tugMemory, and not once someone holds it in front, until
// tugMemory after they were last seen to.
func (t *tug) seen(now time.Time, inFront bool, most int) bool {
	for len(t.backs) > 0 && now.Sub(t.backs[0]) >= tugMemory {
		t.backs = t.backs[1:]
	}
	n := len(t.backs)
	if !inFront {
		if n > 0 && t.gone.IsZero() {
			t.gone = now
		}
		return false
	}
	held := !t.left.IsZero() && now.Sub(t.left) < tugMemory || n >= most
	if n > 0 && !held {
		since := now.Sub(t.backs[n-1])
		if t.gone.IsZero() {
			if since < goingTakes {
				return false
			}
			held = since < 2*goingTakes // looked at all along: it never went
		} else {
			held = now.Sub(t.gone) < tugAnswer
		}
	}
	if held {
		t.left = now
		return false
	}
	t.backs, t.gone = append(t.backs, now), time.Time{}
	return true
}

type tugKey struct {
	pid    int
	window uint32
}

var tugs struct {
	sync.Mutex
	of map[tugKey]*tug
}

// SendBack takes a look at whether an app is in front (one window of it, when the user is
// in another of the same app) and tells whether the user's window is to be put back now.
func SendBack(pid int, window uint32, inFront bool, most int) bool {
	tugs.Lock()
	defer tugs.Unlock()
	if tugs.of == nil {
		tugs.of = map[tugKey]*tug{}
	}
	k := tugKey{pid, window}
	if tugs.of[k] == nil {
		if !inFront {
			return false
		}
		tugs.of[k] = &tug{}
	}
	return tugs.of[k].seen(time.Now(), inFront, most)
}

// BacksExplained forgets how often an app was sent back: what brought it forward is known,
// and was no one at work in it.
func BacksExplained(pid int) {
	tugs.Lock()
	defer tugs.Unlock()
	for k := range tugs.of {
		if k.pid == pid {
			delete(tugs.of, k)
		}
	}
}
