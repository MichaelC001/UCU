package platform

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

// What keeps the user's window in front while UCU works in another behind it.

// settledForeground is the window in front. While one window gives way to another there is
// none, and an action that began then knew of no window to go back to: it waits that out.
func settledForeground() hwnd {
	for range 20 {
		if h := foregroundWindow(); h != 0 {
			return h
		}
		time.Sleep(10 * time.Millisecond)
	}
	return 0
}

// userFront is the window in front when an action on another one, the target, began.
type userFront struct {
	front, target hwnd
	switched      func() bool // nil when the action is over too soon to ask
	locked        bool        // no program may come forward until keep
}

// holdFront is called before a press is posted. Chromium asks to come forward on every
// press in a page (HWNDMessageHandler::Activate). Windows refuses while the user is in
// another app, unless the app in front let any program forward, as installers and WeChat do
// when they start another, or the user has been away 200 seconds. Chrome then took the
// user's keyboard, and once sent back its page had lost the focus, and what was typed next
// (2026-12-12). Passing that permission on to the app in front ends it for the others; it
// is refused, and nothing changes, when no program may come forward. Measured with a test
// Chrome free to come forward: it did at every press, also with its window disabled during
// the press, and at none with the permission passed on or the foreground locked (2026-12-12).
// The lock is for a user who is away: one who is there may open a window meanwhile, which
// it would keep behind.
func holdFront(target hwnd) *userFront {
	u := &userFront{front: settledForeground(), target: target}
	if u.front == 0 || u.front.rootOwner() == target.rootOwner() {
		return u
	}
	u.switched = WatchSwitching(10 * time.Second)
	passed, _, _ := procAllowSetForegroundWindow.Call(uintptr(u.front.pid()))
	u.locked = lockWhileAway()
	debugf("press on %s behind %s: permission passed on %v, locked %v", target.class(), u.front.class(), passed != 0, u.locked)
	return u
}

// lockWhileAway lets no program come forward, until unlockFront, if the user has been away so
// long that any may. It tells whether it did. Note that Windows only lets the foreground
// process succeed with LockSetForegroundWindow, so this returns false while UCU is behind
// another app (observed at 279 s idle, Windows 11, 2026-12-18).
func lockWhileAway() bool {
	if UserIdleSeconds()*1000 <= float64(foregroundLockTimeout()) {
		return false
	}
	return lockFront()
}

// lockFront lets no program come forward until unlockFront, and tells whether it did.
func lockFront() bool {
	const lock = 1
	locked, _, _ := procLockSetForegroundWindow.Call(lock)
	return locked != 0
}

func unlockFront() {
	const unlock = 2
	procLockSetForegroundWindow.Call(unlock)
}

// keep puts the user's window back in front when handling the input brought the target, or
// a dialog/new window of its, forward, unless the user went there. It polls every 5 ms
// instead of sleeping 50 ms first so a pop-up window (WeChat's image viewer) is sent back
// right away, and keeps watching briefly after a put-back for a second activation.
// It reports whether it had to put the user's window back.
func (u *userFront) keep() (putBack bool) {
	if u.front == 0 || u.front.rootOwner() == u.target.rootOwner() {
		return false
	}
	defer func() {
		if u.locked {
			unlockFront()
			u.locked = false
		}
	}()
	theirs := u.target.pid()
	var one uint32 // a window of the app the user is in too
	if u.front.pid() == theirs {
		one = uint32(u.target.rootOwner())
	}
	deadline := time.Now().Add(50 * time.Millisecond)
	for ; ; time.Sleep(5 * time.Millisecond) {
		if u.switched != nil && u.switched() || !u.front.valid() {
			return putBack
		}
		// A window it opened counts too, when the user is in another app.
		now := foregroundWindow()
		if now != u.front && (now.rootOwner() == u.target.rootOwner() || now.pid() == theirs && u.front.pid() != theirs) {
			if !putBack && !SendBack(ownerPID(u.target), one, true, SendBacks) {
				debugf("%s came forward and stays: someone wants it there", now.class())
				return false
			}
			if u.locked {
				unlockFront()
				u.locked = false
			}
			debugf("%s came forward; putting %s back", now.class(), u.front.class())
			forceForeground(u.front)
			if !putBack {
				NotePutBack(ownerPID(u.target))
				putBack = true
			}
			// Apps like WeChat activate a newly opened viewer window twice (~30-60 ms apart);
			// stay on the 5 ms watch briefly after putting it back once.
			if extend := time.Now().Add(80 * time.Millisecond); extend.After(deadline) {
				deadline = extend
			}
		}
		if time.Now().After(deadline) {
			return putBack
		}
	}
}

// keepModifiedPagePress waits until the posted release is flushed before restoring
// the foreground. Blink clears a native list's pending change on blur. During this
// one click, its own activation is expected even after two earlier clicks activated
// the same browser (Windows 11, 2026-12-13). Real switching input still takes precedence.
func (u *userFront) keepModifiedPagePress() {
	if u.switched == nil || u.front.rootOwner() == u.target.rootOwner() {
		return
	}
	if u.locked {
		unlockFront()
	}
	target := u.target.rootOwner()
	for deadline := time.Now().Add(120 * time.Millisecond); ; time.Sleep(2 * time.Millisecond) {
		if u.switched() || !u.front.valid() {
			return
		}
		switch now := foregroundWindow().rootOwner(); now {
		case target:
			debugf("%s came forward during the modified click; putting %s back", now.class(), u.front.class())
			if forceForeground(u.front) {
				NotePutBack(ownerPID(u.target))
			}
		case 0, u.front.rootOwner():
		default:
			return // Another window took over; it is not an activation from this click.
		}
		if time.Now().After(deadline) {
			return
		}
	}
}

// KeepBackgroundFileKeys remembers the foreground before Explorer's focus and modifier
// code can attach input queues. In the 2026-12-13 recordings a shortcut left no foreground
// window, and a paste later activated the destination. Both are part of the same key action.
// The paste did so only with the user away for 200 seconds, when any program may come forward;
// putting the user's window back then left none in front for a moment (2026-12-14).
func KeepBackgroundFileKeys(wid uint32) func() {
	target := hwnd(wid).rootOwner()
	if target.class() != "CabinetWClass" {
		return nil
	}
	front := settledForeground()
	if front == 0 || front.rootOwner() == target {
		return nil
	}
	frontPID, targetPID := front.pid(), target.pid()
	procAllowSetForegroundWindow.Call(uintptr(frontPID))
	locked := lockWhileAway()
	debugf("Explorer key action: protecting foreground %x from %x, locked %v", front, target, locked)
	watch := keepBehindWhile(front, func(h hwnd) bool {
		return h.rootOwner() == target || frontPID != targetPID && h.pid() == targetPID
	}, "during an Explorer key action", func(h hwnd) bool {
		if locked && (h == 0 || h.rootOwner() != front.rootOwner()) {
			unlockFront() // or the user's window could not be put back either
			locked = false
		}
		return false
	})
	entry := fileKeyWatches.add(targetPID, watch.end)
	return func() {
		if locked {
			unlockFront()
		}
		// Keep the 5 ms watch briefly after press_key returns: Explorer finishes an async
		// Ctrl+V paste and activates the destination window 100-300 ms later (2026-12-18).
		// StandDownFileKeys stops this immediately when a foreground action activates Explorer.
		entry.linger(350*time.Millisecond, func() { fileKeyWatches.remove(targetPID, entry) })
	}
}

// launchFront puts the user's window back as soon as one of an app being opened comes
// forward, and notes which did: the window that answers for an app already open may not be
// a new one.
type launchFront struct {
	mu      sync.Mutex
	came    map[hwnd]bool
	stop    chan struct{}
	done    chan struct{}
	endOnce sync.Once
}

// keepBehind watches from now until end. theirs picks the app's windows. File Explorer came
// forward twice within 0.8 s of opening a folder (2026-12-12). Opening a second picture left
// no window in front for 0.4 s, and what the user typed meanwhile was lost (2026-12-12).
func keepBehind(front hwnd, theirs func(hwnd) bool) *launchFront {
	return keepBehindWhile(front, theirs, "during launch")
}

// storeFrontTime is how long a store app may stay in front while it opens. Sent back within
// 30 ms, before it had its window, Calculator and Settings were suspended there and never
// showed, 12 times of 12; after 84 to 276 ms they opened, 38 times of 38 (2026-12-13).
// Calculator has its window after 480 ms, longer than the user's keys may go elsewhere.
const storeFrontTime = 250 * time.Millisecond

// keepStoreAppBehind is keepBehind for a store app. While no program may come forward, it
// opens without ever being in front (6 times of 6). The user's own click or Alt ends that.
func keepStoreAppBehind(front hwnd, theirs func(hwnd) bool) (watch *launchFront, end func()) {
	const lock, unlock = 1, 2
	locked, _, _ := procLockSetForegroundWindow.Call(lock)
	debugf("a store app opens behind %s; the front locked %v", front.class(), locked != 0)
	var gone time.Time // since when the user's window is not in front
	watch = keepBehindWhile(front, func(h hwnd) bool { return theirs(h) || h.class() == coreWindow }, "while a store app opens", func(h hwnd) bool {
		if h != 0 && h.rootOwner() == front.rootOwner() {
			gone = time.Time{}
			return false
		}
		if gone.IsZero() {
			gone = time.Now()
		}
		return (h == 0 || !h.installed()) && time.Since(gone) < storeFrontTime
	})
	return watch, func() {
		watch.end()
		if locked != 0 {
			procLockSetForegroundWindow.Call(unlock)
		}
	}
}

// installed is whether a store app's frame shows with the app in it.
func (h hwnd) installed() bool {
	return h.class() == storeFrame && !h.cloaked() && slices.ContainsFunc(enumChildren(h), func(c hwnd) bool { return c.class() == coreWindow })
}

// wait, if any, is asked about the window in front, or 0, and holds the putting back off.
func keepBehindWhile(front hwnd, theirs func(hwnd) bool, during string, wait ...func(hwnd) bool) *launchFront {
	l := &launchFront{came: map[hwnd]bool{}, stop: make(chan struct{}), done: make(chan struct{})}
	switched := WatchSwitching(15 * time.Second)
	go func() {
		defer close(l.done)
		var other hwnd // in front, and not the app's
		for {
			select {
			case <-l.stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
			h := foregroundWindow()
			holdOff := len(wait) > 0 && front != 0 && wait[0](h)
			if front != 0 && h.rootOwner() == front.rootOwner() || h == 0 && holdOff {
				continue
			}
			if h == 0 {
				if front == 0 || !front.valid() || switched() {
					return
				}
				debugf("no window in front %s; putting %s back", during, front.class())
				forceForeground(front)
				continue
			}
			if h == other {
				continue
			}
			if !theirs(h) {
				other = h
				continue
			}
			l.mu.Lock()
			l.came[h] = true
			l.mu.Unlock()
			if front == 0 || !front.valid() || switched() {
				return
			}
			if holdOff {
				continue
			}
			debugf("%s came forward %s; putting %s back", h.class(), during, front.class())
			forceForeground(front)
		}
	}()
	return l
}

func (l *launchFront) took(h hwnd) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.came[h]
}

func (l *launchFront) end() {
	l.endOnce.Do(func() { close(l.stop) })
	<-l.done
}

// SameWindow reports whether two windows are one, or a window and a dialog of it.
func SameWindow(a, b uint32) bool { return hwnd(a).rootOwner() == hwnd(b).rootOwner() }

// switchInput reports whether what switches apps (a mouse button, Alt, the Windows key) or
// Return is down, or went down since the last look: a tap on a touchpad is over at once.
func switchInput() (switches, returns bool) {
	pressed := func(vks ...uintptr) (any bool) {
		for _, vk := range vks {
			r, _, _ := procGetAsyncKeyState.Call(vk)
			any = r&0x8001 != 0 || any
		}
		return any
	}
	return pressed(0x01, 0x02, 0x04, 0x12, 0x5B, 0x5C), pressed(0x0D)
}

// shielded runs an accessibility call with the target's top-level window disabled when it
// is not in front: apps that bring themselves forward while handling a call (XAML, Chromium)
// cannot, since a disabled window does not become the foreground window. The call itself
// still lands. Measured by Cua: no focus taken in 507 calls, against nine in ten without.
//
// What is disabled is the app window the target belongs to, not a dialog of it: Chrome's
// folder picker, itself disabled, opened the folder on its "Select Folder" button instead of
// choosing it (2026-12-12). A modal dialog's owner is disabled already and stays so.
//
// A Windows Forms program looks first whether the window is enabled, and refused to fill a
// field or press a button (2026-12-12): there the call is made again with it enabled.
func shielded(h hwnd, f func() error) error {
	root := h.rootOwner()
	user := userFront{front: settledForeground(), target: h}
	if root == 0 || user.front.rootOwner() == root {
		return f()
	}
	disable := root.enabled()
	var beforeDialogs []hwnd
	if disable {
		beforeDialogs = ownedModalDialogs(root)
		procEnableWindow.Call(uintptr(root), 0)
	}
	restoreHidden := guardHiddenChromium(root)
	defer restoreHidden()
	debugf("call on %s begins (disabled %v)", root.class(), disable)
	mayFlash(root)
	err := f()
	mayFlash(root)
	restoreHidden()
	if disable && !hasNewOwnedModalDialog(root, beforeDialogs) {
		procEnableWindow.Call(uintptr(root), 1)
	}
	debugf("call on %s ends: %v", root.class(), err)
	user.keep()
	if disable && errors.Is(err, errNotEnabled) {
		held := holdFront(h)
		err = f()
		held.keep()
		debugf("made again with %s enabled: %v", root.class(), err)
	}
	return err
}

func isChromiumHelperClass(cls string) bool {
	return strings.HasPrefix(cls, "Chrome_WidgetWin_") || cls == "Chrome_RenderWidgetHostHWND"
}

type hiddenWindowState struct {
	h          hwnd
	addedNoAct bool
	wasEnabled bool
}

// guardHiddenChromium temporarily disables and marks WS_EX_NOACTIVATE on hidden
// same-process Chromium helper and render windows while a UIA action runs against a
// background Chromium/Electron window. When a Chromium window is occluded, Chromium may
// host or re-parent its render widget under a hidden Chrome_WidgetWin_* helper and
// activate it on UIA invoke, bypassing the top-level window's disabled state. Visible
// sibling windows are never touched so the user's active browser window stays undisturbed.
func guardHiddenChromium(root hwnd) func() {
	if root == 0 || !root.chromium() {
		return func() {}
	}
	pid := root.pid()
	if pid == 0 {
		return func() {}
	}
	seen := map[hwnd]bool{root: true}
	var targets []hwnd
	addIfHidden := func(w hwnd) {
		if w == 0 || seen[w] || w.visible() {
			return
		}
		if !isChromiumHelperClass(w.class()) {
			return
		}
		seen[w] = true
		targets = append(targets, w)
	}
	for _, w := range enumWindows() {
		if w == root || w.pid() != pid || w.visible() {
			continue
		}
		if isChromiumHelperClass(w.class()) {
			addIfHidden(w)
			for _, child := range enumChildren(w) {
				if child.class() == "Chrome_RenderWidgetHostHWND" {
					addIfHidden(child)
				}
			}
		}
	}
	for _, child := range enumChildren(root) {
		if child.class() == "Chrome_RenderWidgetHostHWND" {
			addIfHidden(child)
		}
	}
	if len(targets) == 0 {
		return func() {}
	}
	saved := make([]hiddenWindowState, 0, len(targets))
	for _, w := range targets {
		ex := w.exStyle()
		addedNoAct := ex&wsExNoActivate == 0
		if addedNoAct {
			w.setExStyle(ex | wsExNoActivate)
		}
		wasEnabled := w.enabled()
		if wasEnabled {
			procEnableWindow.Call(uintptr(w), 0)
		}
		if addedNoAct || wasEnabled {
			saved = append(saved, hiddenWindowState{h: w, addedNoAct: addedNoAct, wasEnabled: wasEnabled})
		}
	}
	if len(saved) == 0 {
		return func() {}
	}
	debugf("guarding %d hidden Chromium helper window(s) for pid %d", len(saved), pid)
	var once sync.Once
	return func() {
		once.Do(func() {
			for i := len(saved) - 1; i >= 0; i-- {
				st := saved[i]
				if !st.h.valid() {
					continue
				}
				if st.addedNoAct {
					st.h.setExStyle(st.h.exStyle() &^ wsExNoActivate)
				}
				if st.wasEnabled {
					procEnableWindow.Call(uintptr(st.h), 1)
				}
			}
		})
	}
}

// ownedModalDialogs returns visible, enabled owned dialog windows of root (e.g. Save As).
// If f opens one while root was temporarily disabled, re-enabling root would break modality.
func ownedModalDialogs(root hwnd) []hwnd {
	var out []hwnd
	for _, w := range enumWindows() {
		if w == root || !w.visible() || !w.enabled() || w.owner() != root {
			continue
		}
		ex := w.exStyle()
		if ex&(wsExNoActivate|wsExToolWindow) != 0 {
			continue
		}
		if w.style()&wsCaption != 0 || w.class() == "#32770" {
			out = append(out, w)
		}
	}
	return out
}

func hasNewOwnedModalDialog(root hwnd, before []hwnd) bool {
	for _, w := range ownedModalDialogs(root) {
		if !slices.Contains(before, w) {
			return true
		}
	}
	return false
}
