package engine

import (
	"fmt"
	"sync"
	"time"

	"ucu/internal/platform"
)

// A window the engine has read keeps an element registry in the platform package and, per
// session, the listing last sent. Both are dropped once the window is gone: closed, or
// its app quit. The system still lists a window on another desktop, minimized or hidden,
// and that one is kept.

const sweepEvery = 30 * time.Second

var readWindows = struct {
	sync.Mutex
	byApp map[int]map[uint32]bool // pid -> window ids
	swept time.Time
}{byApp: map[int]map[uint32]bool{}}

// windowKey names one window of one process.
func windowKey(pid int, wid uint32) string { return fmt.Sprintf("%d:%d", pid, wid) }

// noteRead remembers a window the engine resolved, so what is kept of it can be dropped
// once it is gone.
func noteRead(t target) {
	readWindows.Lock()
	defer readWindows.Unlock()
	if readWindows.byApp[t.app.PID] == nil {
		readWindows.byApp[t.app.PID] = map[uint32]bool{}
	}
	readWindows.byApp[t.app.PID][t.win.ID] = true
}

// forgetClosed looks, at most every 30 s and in the background, for windows read before
// that are gone, and drops their element registries and listings.
func (e *Engine) forgetClosed() {
	readWindows.Lock()
	due := time.Since(readWindows.swept) >= sweepEvery
	read := map[int][]uint32{}
	if due {
		readWindows.swept = time.Now()
		for pid, wins := range readWindows.byApp {
			for wid := range wins {
				read[pid] = append(read[pid], wid)
			}
		}
	}
	readWindows.Unlock()
	if due {
		go e.forget(read)
	}
}

// listedWindows are the ids of the windows the system lists for an app: on any desktop,
// minimized or hidden too; none once it quit.
func listedWindows(pid int) (map[uint32]bool, error) {
	wins, err := platform.Windows(pid)
	if err != nil {
		return nil, err
	}
	out := make(map[uint32]bool, len(wins))
	for _, w := range wins {
		out[w.ID] = true
	}
	return out, nil
}

func (e *Engine) forget(read map[int][]uint32) {
	for pid, wids := range read {
		open, err := listedWindows(pid)
		if err != nil {
			continue
		}
		for _, wid := range wids {
			if open[wid] {
				continue
			}
			platform.AXForget(pid, wid)
			e.seenMu.Lock()
			delete(e.seen, windowKey(pid, wid))
			e.seenMu.Unlock()
			readWindows.Lock()
			delete(readWindows.byApp[pid], wid)
			if len(readWindows.byApp[pid]) == 0 {
				delete(readWindows.byApp, pid)
			}
			readWindows.Unlock()
		}
	}
}
