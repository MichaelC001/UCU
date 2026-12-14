package engine

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"ucu/internal/platform"
)

// A press goes to a point, and what was there when the point was taken may have moved on by the
// time the press arrives. Finder sorts a list 0.5 s after a file in it is renamed: a double
// click on one folder opened the one that had taken its place, 19 times of 20 (macOS 27.2,
// 2026-12-14). So an element is looked at once more right before each press. That is not enough
// for a double click, which takes 0.14 s and opens what is there at the end of it: after an
// edit it waits until the list has had its time to sort.

// spot is the element a press is for and the point it goes to.
type spot struct {
	n       *platform.Node
	x, y    float64
	words   []string // of the row it is in, nil outside one
	pointer bool     // pressed at the point; a press through accessibility finds the element itself
	pressed bool     // a press has gone there
	twice   bool     // a double click
	once    bool     // only the first press is for the element, what follows moves it
}

var (
	// errMoved: nothing was pressed, or the first press of several only.
	errMoved = errors.New("it moved as it was about to be clicked")

	rowWords  = platform.AXRowWords // variables for tests
	elementAt = platform.AXHit
)

// spotOf is for an element given as such: a point on the picture is what it is.
func spotOf(t target, n *platform.Node, p pointArgs, x, y float64) *spot {
	if n == nil || p.X != nil || n.ID == 0 {
		return nil
	}
	return &spot{n: n, x: x, y: y, words: rowWords(t.app.PID, t.win.ID, n.ID)}
}

// check is asked right before a press.
func (s *spot) check(t target) error {
	if s.pressed && (s.once || s.words == nil) {
		return nil // a button may do something of its own at the first press of two
	}
	now, err := seeNode(t, s.n.ID)
	if err != nil {
		// Drawn anew since, as pages do, the same thing may be in its place.
		at, err := elementAt(t.app.PID, t.win.ID, s.x, s.y)
		if err != nil || at.Role != s.n.Role || !s.is(t, at) {
			return errMoved
		}
		now = at
	}
	if s.pointer && !holdsPoint(now, s.x, s.y) || !s.pressed && !s.is(t, now) {
		return errMoved
	}
	s.pressed = true
	return nil
}

// is whether an element is the one meant: a list may use the elements of its rows again.
func (s *spot) is(t target, n *platform.Node) bool {
	if n.Role != s.n.Role {
		return false
	}
	if s.words == nil {
		return noDigits(n.Label) == noDigits(s.n.Label)
	}
	return sameRowWords(s.words, rowWords(t.app.PID, t.win.ID, n.ID))
}

// sameRowWords is whether a row is the one it was: all it says, but for numbers that may be
// running, such as how much of a file has come; its first text, mostly its name, to the letter.
func sameRowWords(was, now []string) bool {
	if len(was) == 0 || len(now) == 0 {
		return len(was) == len(now)
	}
	return was[0] == now[0] && slices.EqualFunc(was, now, func(a, b string) bool { return noDigits(a) == noDigits(b) })
}

func noDigits(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r >= '0' && r <= '9' }), "0")
}

func holdsPoint(n *platform.Node, x, y float64) bool {
	return x >= n.X && y >= n.Y && x < n.X+n.W && y < n.Y+n.H
}

// follow waits until the element has come to rest and takes its place there. t is the window
// as it is then, which may have moved itself.
func (s *spot) follow(e *Engine, t *target) error {
	const still = 120 * time.Millisecond
	var last *platform.Node
	var since time.Time
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		if err := e.ended(); err != nil {
			return err
		}
		now, err := seeNode(*t, s.n.ID)
		if err != nil {
			now = nil
		}
		if last == nil || now == nil || now.X != last.X || now.Y != last.Y || now.W != last.W || now.H != last.H {
			since = time.Now()
		}
		last = now
		if over := time.Now().After(deadline); !over && (now == nil || time.Since(since) < still) {
			continue
		}
		break
	}
	nothing := fmt.Sprintf("so nothing was clicked for %s", brief(*s.n))
	if last == nil || !s.is(*t, last) {
		return fmt.Errorf("the list changed just then, and something else is in its place now, %s: look for it once more", nothing)
	}
	if w, err := resolveWindow(t.app, strconv.Itoa(int(t.win.ID))); err == nil {
		t.win, t.view = w, NewView(w.X, w.Y, w.W, w.H)
	}
	_, _ = seeNodes(*t) // on Windows a hit test goes by the last listing
	x, y := uncoveredPoint(*t, last, last.X+last.W/2, last.Y+last.H/2)
	if hitsOf(t.app.PID, t.win.ID, last.ID, x, y) == 0 {
		return fmt.Errorf("it moved out of view just then, %s: scroll to it", nothing)
	}
	s.n, s.x, s.y, s.pressed = last, x, y, false
	return nil
}

// sortTime is how long after an edit a list may take to sort itself.
const sortTime = 650 * time.Millisecond

var edited sync.Map // when an app was last sent keys or a value that may change what a list holds, by pid

func noteEdit(pid int) { edited.Store(pid, time.Now()) }

// edits is whether a key may change something, not only move about.
func edits(code int) bool {
	return types(code) || code == platform.KeyReturn || code == platform.KeyKeypadEnter || code == platform.NamedKeys["delete"]
}

func (e *Engine) letSort(pid int) error {
	for {
		at, ok := edited.Load(pid)
		if !ok || time.Since(at.(time.Time)) >= sortTime {
			return nil
		}
		if err := e.ended(); err != nil {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// atPoint says that the press coming goes to the point, not to the element itself.
func (t target) atPoint() {
	for _, s := range t.spots {
		s.pointer = true
	}
}

// atSpots makes a press, and once more where what it is for has moved meanwhile.
func (e *Engine) atSpots(t *target, spots []*spot, press func() error) error {
	spots = slices.DeleteFunc(spots, func(s *spot) bool { return s == nil })
	for _, s := range spots {
		if s.twice && s.words != nil {
			if err := e.letSort(t.app.PID); err != nil {
				return err
			}
		}
	}
	for again := 0; ; again++ {
		t.spots = spots
		err := press()
		t.spots = nil
		if !errors.Is(err, errMoved) || again == 3 {
			return err
		}
		for _, s := range spots {
			if err := s.follow(e, t); err != nil {
				return err
			}
		}
	}
}
