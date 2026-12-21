package platform

import (
	"fmt"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Unowned tooltip windows on Windows (such as Win32 tooltips_class32 and custom hover
// bubbles) live as separate top-level windows on the target window's UI thread and are
// often absent from the window's own UI Automation tree. Reading their text via
// SendMessageTimeoutW (100 ms cap) surfaces hover tooltips alongside the window's nodes.

const (
	tooltipTimeoutMS = 100
	tooltipMaxChars  = 2048
)

// isTooltipClass reports whether a top-level window's class or real base class identifies
// a hover tooltip window, excluding non-text shadow helper windows.
func isTooltipClass(class, baseClass string) bool {
	c := strings.ToLower(class)
	b := strings.ToLower(baseClass)
	if strings.Contains(c, "shadow") || strings.Contains(b, "shadow") {
		return false
	}
	if b == "tooltips_class32" || c == "tooltips_class32" {
		return true
	}
	return strings.Contains(c, "tooltip") || strings.Contains(b, "tooltip")
}

// readWindowTextTimeout reads a window's text via SendMessageTimeoutW with a strict
// timeout so a hung thread never stalls snapshot capture.
func readWindowTextTimeout(h hwnd, timeoutMS uint32) (string, bool) {
	var length uintptr
	r, _, _ := procSendMessageTimeoutW.Call(
		uintptr(h), wmGetTextLength, 0, 0,
		smtoAbortIfHung|smtoBlock, uintptr(timeoutMS),
		uintptr(unsafe.Pointer(&length)),
	)
	if r == 0 || length == 0 {
		return "", r != 0
	}
	n := int(length)
	if n > tooltipMaxChars {
		n = tooltipMaxChars
	}
	buf := make([]uint16, n+1)
	var copied uintptr
	r, _, _ = procSendMessageTimeoutW.Call(
		uintptr(h), wmGetText, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])),
		smtoAbortIfHung|smtoBlock, uintptr(timeoutMS),
		uintptr(unsafe.Pointer(&copied)),
	)
	if r == 0 || copied == 0 {
		return "", false
	}
	if int(copied) > len(buf) {
		copied = uintptr(len(buf))
	}
	return strings.TrimSpace(windows.UTF16ToString(buf[:copied])), true
}

// unownedTooltips returns read-only AXHelpTag nodes for visible tooltip windows belonging
// to the same UI thread as owner.
func unownedTooltips(owner hwnd) []Node {
	return unownedTooltipsOnThread(owner, true)
}

func unownedTooltipsOnThread(owner hwnd, skipSelf bool) []Node {
	_, targetTID := owner.pidTID()
	if targetTID == 0 {
		return nil
	}
	self := os.Getpid()
	var out []Node
	for _, h := range enumWindows() {
		if h == owner || !h.visible() || h.cloaked() || (skipSelf && h.pid() == self) {
			continue
		}
		if _, tid := h.pidTID(); tid != targetTID {
			continue
		}
		if !isTooltipClass(h.class(), h.baseClass()) {
			continue
		}
		r := h.rect()
		if r.Right <= r.Left || r.Bottom <= r.Top {
			continue
		}
		text, ok := readWindowTextTimeout(h, tooltipTimeoutMS)
		if !ok || text == "" {
			continue
		}
		out = append(out, Node{
			Role:   "AXHelpTag",
			Label:  text,
			X:      float64(r.Left),
			Y:      float64(r.Top),
			W:      float64(r.Right - r.Left),
			H:      float64(r.Bottom - r.Top),
			Depth:  0,
			Window: uint32(h),
		})
	}
	return out
}

// appendUnownedTooltips merges visible unowned tooltips on owner's UI thread into w.nodes,
// deduplicating against tooltips already present in the UI Automation snapshot.
func appendUnownedTooltips(owner hwnd, w *walk) {
	tips := unownedTooltips(owner)
	if len(tips) == 0 {
		return
	}
	seenText := map[string]bool{}
	seenWin := map[uint32]bool{}
	for _, n := range w.nodes {
		if n.Role == "AXHelpTag" {
			if n.Label != "" {
				seenText[strings.TrimSpace(n.Label)] = true
			}
			if s, ok := n.Value.(string); ok && s != "" {
				seenText[strings.TrimSpace(s)] = true
			}
			if n.Window != 0 {
				seenWin[n.Window] = true
			}
		}
	}
	for _, tip := range tips {
		if seenWin[tip.Window] || seenText[tip.Label] {
			continue
		}
		seenWin[tip.Window] = true
		seenText[tip.Label] = true
		key := fmt.Sprintf("tooltip:%x", tip.Window)
		id, ok := w.reg.ids[key]
		if !ok {
			id = int(w.reg.next.Add(1))
			w.reg.ids[key] = id
		}
		tip.ID = id
		w.nodes = append(w.nodes, tip)
	}
}
