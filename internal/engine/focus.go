package engine

import (
	"errors"
	"log"
	"sync"
	"time"

	"ucu/internal/platform"
)

// Roles whose press opens a menu. While a menu is open the menu holds keyboard focus
// system-wide, so the user's typing would go into it.
var menuRoles = map[string]bool{"AXPopUpButton": true, "AXMenuButton": true, "AXMenuBarItem": true}

func opensMenu(n *platform.Node) bool { return n != nil && menuRoles[n.Role] }

const menuAutoClose = 20 * time.Second

// focusGate checks an action that takes keyboard focus: it needs explicit permission and
// waits until the user pauses typing or moving the mouse.
func (e *Engine) focusGate(allowed bool, what string) error {
	if !allowed {
		if e.inProgram() {
			return errors.New(what + " takes keyboard focus while it is open; pass {allow_focus_change: true} to proceed")
		}
		return errors.New(what + " takes keyboard focus while it is open; pass allow_focus_change=true to proceed")
	}
	return e.waitUserIdle()
}

// menuWatch closes menus an agent opened but left open, so focus returns to the user.
type menuWatch struct {
	mu   sync.Mutex
	open map[int]*openMenu // by app
}

// openMenu is a menu an agent's session opened, and the timer that closes it.
type openMenu struct {
	session string
	timer   *time.Timer
}

// arm closes the app's menus in 20 s. Once that is done the timer is gone: a menu open
// later may be the user's.
func (w *menuWatch) arm(pid int, session string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.open == nil {
		w.open = map[int]*openMenu{}
	}
	if old := w.open[pid]; old != nil {
		old.timer.Stop()
	}
	m := &openMenu{session: session}
	m.timer = time.AfterFunc(menuAutoClose, func() {
		w.mu.Lock()
		mine := w.open[pid] == m // not replaced by a newer menu, nor closed already
		if mine {
			delete(w.open, pid)
		}
		w.mu.Unlock()
		if mine {
			platform.AXCloseMenus(pid)
		}
	})
	w.open[pid] = m
}

// touch postpones the auto-close while the agent keeps working in the app, unless it is
// already under way.
func (w *menuWatch) touch(pid int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if m := w.open[pid]; m != nil && m.timer.Stop() {
		m.timer.Reset(menuAutoClose)
	}
}

// closeAll closes every menu an agent left open now (the user paused agents).
func (w *menuWatch) closeAll() { w.closeWhere(func(string) bool { return true }) }

// closeOf closes the menus of one session now: its agent has gone, or given up the call.
func (w *menuWatch) closeOf(session string) {
	w.closeWhere(func(s string) bool { return s == session })
}

// closeWhere closes the menus of some sessions, after the table is let go: each closing
// asks another process.
func (w *menuWatch) closeWhere(which func(session string) bool) {
	w.mu.Lock()
	var pids []int
	for pid, m := range w.open {
		if which(m.session) {
			m.timer.Stop()
			delete(w.open, pid)
			pids = append(pids, pid)
		}
	}
	w.mu.Unlock()
	for _, pid := range pids {
		platform.AXCloseMenus(pid)
	}
}

// guardFocus watches the seconds after a background action: apps sometimes bring
// themselves forward in response (a save sheet, a new Finder window). The keyboard goes
// straight back to the user's app, unless the user clicked since the action began, or just
// pressed Return, in which case the switch may be theirs (platform.WatchSwitching). Moving
// the mouse or typing does not switch apps, so it does not count (it did, and a Finder window kept the focus it took).
func guardFocus(t target) {
	guardFocusFrom(t.app.PID, t.win.ID, userFront(t.app.PID), 3*time.Second, platform.SendBacks)
}

// focusGuards counts, per app, the foreground actions that brought it forward on purpose:
// a watch started before the latest of them stands down.
var focusGuards = struct {
	sync.Mutex
	round map[int]int
}{round: map[int]int{}}

// guardFocusFrom gives the keyboard back to prev when the app comes forward within the span,
// at most as often as platform.SendBack allows, unless the user may have brought it there, a
// foreground action took the app meanwhile, or the window to go back to has closed. When the
// user is in another window of the same app, where windows are told apart, only the window
// worked in counts: any other may be one they just opened.
func guardFocusFrom(pid int, window uint32, prev front, span time.Duration, most int) {
	same := prev.pid == pid
	if prev.pid == 0 || same && (prev.window == 0 || window == 0 || platform.SameWindow(prev.window, window)) {
		return
	}
	start, switched := time.Now(), platform.WatchSwitching(span+time.Second)
	var one uint32 // the window that counts, when it is not the whole app
	if same {
		one = window
	}
	forward := func() bool {
		return inFront(pid) && (!same || platform.SameWindow(platform.KeyboardWindow(), window))
	}
	focusGuards.Lock()
	round := focusGuards.round[pid]
	focusGuards.Unlock()
	go func() {
		for time.Since(start) < span {
			time.Sleep(platform.FrontPoll)
			if forward() && (switched() || prev.window != 0 && !platform.AXWindowPresent(prev.pid, prev.window)) {
				return
			}
			// Held while switching, so a foreground action cannot take the app in between, nor
			// another watch on it look before it has gone.
			focusGuards.Lock()
			mine := focusGuards.round[pid] == round
			if mine && platform.SendBack(pid, one, forward(), most) {
				prev.restore()
				platform.NotePutBack(pid)
				log.Printf("pid %d brought itself forward after an action; gave the keyboard back to pid %d", pid, prev.pid)
			}
			focusGuards.Unlock()
			if !mine {
				return
			}
		}
	}()
}

var standDownFileKeys = platform.StandDownFileKeys // a variable for tests

// standDown stops the watches on an app: a foreground action is bringing it forward.
func standDown(pid int) {
	focusGuards.Lock()
	focusGuards.round[pid]++
	focusGuards.Unlock()
	standDownFileKeys(pid)
}

// inFront reports whether the app has the keyboard and is in front: where the system goes by
// apps, a menu an agent opened in one behind the user's has the keyboard too.
func inFront(pid int) bool {
	return platform.KeyboardPID() == pid && (platform.KeyboardWindow() != 0 || platform.FrontmostPID() == pid)
}
