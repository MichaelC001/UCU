package engine

import (
	"errors"
	"log"
	"sync"
	"time"

	"ucu/internal/macos"
)

// Roles whose press opens a menu. While a menu is open the menu holds keyboard focus
// system-wide, so the user's typing would go into it.
var menuRoles = map[string]bool{"AXPopUpButton": true, "AXMenuButton": true, "AXMenuBarItem": true}

func opensMenu(n *macos.Node) bool { return n != nil && menuRoles[n.Role] }

const menuAutoClose = 20 * time.Second

// focusGate checks an action that takes keyboard focus: it needs explicit permission and
// waits until the user pauses typing or moving the mouse.
func focusGate(allowed bool, what string) error {
	if !allowed {
		return errors.New(what + " takes keyboard focus while it is open; pass allow_focus_change=true to proceed")
	}
	return waitUserIdle()
}

// menuWatch closes menus an agent opened but left open, so focus returns to the user.
type menuWatch struct {
	mu     sync.Mutex
	timers map[int]*time.Timer
}

// arm closes the app's menus in 20 s. Once that is done the timer is gone: a menu open
// later may be the user's.
func (w *menuWatch) arm(pid int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.timers == nil {
		w.timers = map[int]*time.Timer{}
	}
	if old := w.timers[pid]; old != nil {
		old.Stop()
	}
	var t *time.Timer
	t = time.AfterFunc(menuAutoClose, func() {
		w.mu.Lock()
		mine := w.timers[pid] == t // not replaced by a newer menu, nor closed already
		if mine {
			delete(w.timers, pid)
		}
		w.mu.Unlock()
		if mine {
			macos.AXCloseMenus(pid)
		}
	})
	w.timers[pid] = t
}

// touch postpones the auto-close while the agent keeps working in the app, unless it is
// already under way.
func (w *menuWatch) touch(pid int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if t := w.timers[pid]; t != nil && t.Stop() {
		t.Reset(menuAutoClose)
	}
}

// closeAll closes every menu an agent left open now (the user paused agents). The menus
// are closed after the table is let go: each closing asks another process.
func (w *menuWatch) closeAll() {
	w.mu.Lock()
	var pids []int
	for pid, t := range w.timers {
		t.Stop()
		pids = append(pids, pid)
	}
	w.timers = nil
	w.mu.Unlock()
	for _, pid := range pids {
		macos.AXCloseMenus(pid)
	}
}

// guardFocus watches the seconds after a background action: apps sometimes bring
// themselves forward in response (a save sheet, a new Finder window). The keyboard goes
// straight back to the user's app, unless the user clicked since the action began, in
// which case the switch may be theirs. Moving the mouse or typing does not switch apps,
// so it does not count (it did, and a Finder window kept the focus it took).
func guardFocus(pid int) { guardFocusFrom(pid, macos.KeyboardPID(), 3*time.Second) }

// focusGuards counts, per app, the foreground actions that brought it forward on purpose:
// a watch started before the latest of them stands down.
var focusGuards = struct {
	sync.Mutex
	round map[int]int
}{round: map[int]int{}}

// guardFocusFrom gives the keyboard back to prev if the app comes forward within the
// span, unless the user clicked since, or a foreground action took the app meanwhile.
func guardFocusFrom(pid, prev int, span time.Duration) {
	if prev == 0 || prev == pid {
		return
	}
	start := time.Now()
	focusGuards.Lock()
	round := focusGuards.round[pid]
	focusGuards.Unlock()
	go func() {
		for time.Since(start) < span {
			time.Sleep(100 * time.Millisecond)
			if !inFront(pid) {
				continue
			}
			if macos.SecondsSinceClick() >= time.Since(start).Seconds() {
				// Held while switching, so a foreground action cannot take the app in between.
				focusGuards.Lock()
				if focusGuards.round[pid] == round {
					_ = macos.Activate(prev, 0)
					log.Printf("pid %d brought itself forward after an action; gave the keyboard back to pid %d", pid, prev)
				}
				focusGuards.Unlock()
			}
			return
		}
	}()
}

// standDown stops the watches on an app: a foreground action is bringing it forward.
func standDown(pid int) {
	focusGuards.Lock()
	focusGuards.round[pid]++
	focusGuards.Unlock()
}

// inFront reports whether the app has the keyboard. A Chromium app that is starting
// answers no accessibility calls, and then the app in front tells.
func inFront(pid int) bool {
	kb := macos.KeyboardPID()
	return kb == pid || (kb == 0 && macos.FrontmostPID() == pid)
}
