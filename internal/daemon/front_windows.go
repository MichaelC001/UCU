package daemon

import (
	"time"

	"ucu/internal/browser"
	"ucu/internal/platform"
)

// tellFront keeps the linked browsers told of the window in front, which they do not know of
// themselves on Windows (used.js in the extension). A stay shorter than a look is missed.
func tellFront(h *browser.Hub) {
	for ; ; time.Sleep(250 * time.Millisecond) {
		if !h.Connected() {
			continue
		}
		if pid, title := platform.FrontWindow(); pid != 0 {
			h.Front(pid, title)
		}
	}
}
