package platform

import (
	"strings"
	"sync"
	"time"
)

// fileKeyWatch tracks an active or lingering KeepBackgroundFileKeys watch so a
// foreground activation (StandDownFileKeys) stops it synchronously instead of
// being pushed back to the background during the 350 ms post-key linger window.
type fileKeyWatch struct {
	mu    sync.Mutex
	timer *time.Timer
	stop  func()
	done  bool
}

func (w *fileKeyWatch) cancel() {
	w.mu.Lock()
	if w.done {
		w.mu.Unlock()
		return
	}
	w.done = true
	t := w.timer
	w.timer = nil
	w.mu.Unlock()
	if t != nil {
		t.Stop()
	}
	if w.stop != nil {
		w.stop()
	}
}

func (w *fileKeyWatch) linger(d time.Duration, onDone func()) {
	w.mu.Lock()
	if w.done {
		w.mu.Unlock()
		return
	}
	w.timer = time.AfterFunc(d, func() {
		w.cancel()
		if onDone != nil {
			onDone()
		}
	})
	w.mu.Unlock()
}

type fileKeyWatchRegistry struct {
	mu    sync.Mutex
	byPID map[int]map[*fileKeyWatch]struct{}
}

func (r *fileKeyWatchRegistry) add(pid int, stop func()) *fileKeyWatch {
	w := &fileKeyWatch{stop: stop}
	r.mu.Lock()
	if r.byPID == nil {
		r.byPID = map[int]map[*fileKeyWatch]struct{}{}
	}
	if r.byPID[pid] == nil {
		r.byPID[pid] = map[*fileKeyWatch]struct{}{}
	}
	r.byPID[pid][w] = struct{}{}
	r.mu.Unlock()
	return w
}

func (r *fileKeyWatchRegistry) remove(pid int, w *fileKeyWatch) {
	r.mu.Lock()
	if set := r.byPID[pid]; set != nil {
		delete(set, w)
		if len(set) == 0 {
			delete(r.byPID, pid)
		}
	}
	r.mu.Unlock()
}

func (r *fileKeyWatchRegistry) standDown(pid int) {
	r.mu.Lock()
	set := r.byPID[pid]
	delete(r.byPID, pid)
	r.mu.Unlock()
	for w := range set {
		w.cancel()
	}
}

var fileKeyWatches fileKeyWatchRegistry

// StandDownFileKeys immediately stops any active or lingering File Explorer
// background foreground-protection watch for pid so a subsequent foreground
// activation is not pushed back behind the previous window.
func StandDownFileKeys(pid int) {
	fileKeyWatches.standDown(pid)
}

// explorerKeyOps supplies the window-system lookups explorerKeys needs so its
// routing logic can be tested without live Win32 windows.
type explorerKeyOps struct {
	rootClass     string
	baseClass     string
	barActive     bool
	axTextFocused func() bool
	listOf        func() uintptr
	holdsFocus    func(uintptr) bool
	takeListFocus func(uintptr) error
	currentFocus  func() uintptr
	isIsland      func(uintptr) bool
	markBar       func()
}

// resolveExplorerKeyTarget decides which Explorer child window receives a posted
// background key. File commands (Ctrl+X, F2, Delete, Ctrl+L) belong to the file
// list; text input inside an edit box or WinUI address/search island stays there.
func resolveExplorerKeyTarget(h uintptr, ops explorerKeyOps) uintptr {
	if ops.rootClass != "CabinetWClass" {
		return h
	}
	if ops.barActive {
		return h
	}
	if !strings.HasPrefix(ops.baseClass, "edit") {
		if !ops.axTextFocused() {
			if list := ops.listOf(); list != 0 {
				if !ops.holdsFocus(list) {
					if err := ops.takeListFocus(list); err != nil {
						// Activating Explorer inside its thread to focus the file list can
						// wake WinUI's saved focus in the address/search island. Route this
						// key to the control that actually holds focus instead of dropping
						// it into the file list.
						if cur := ops.currentFocus(); cur != 0 {
							if ops.isIsland(cur) && ops.axTextFocused() {
								ops.markBar()
							}
							return cur
						}
					}
				}
				h = list
			}
		} else if ops.isIsland(h) {
			ops.markBar()
		}
	}
	return h
}
