package engine

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"ucu/internal/platform"
)

//go:embed testdata/drag.html
var dragPageHTML []byte

type dragEvent struct {
	Seq    int            `json:"seq"`
	MS     int            `json:"ms"`
	Kind   string         `json:"kind"`
	Detail map[string]any `json:"detail"`
}

type dragEventLog struct {
	mu  sync.Mutex
	all []dragEvent
}

func (l *dragEventLog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/drag-event" {
		b, _ := io.ReadAll(r.Body)
		var ev dragEvent
		if json.Unmarshal(b, &ev) == nil {
			l.mu.Lock()
			l.all = append(l.all, ev)
			l.mu.Unlock()
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(dragPageHTML)
}

func (l *dragEventLog) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.all)
}

func (l *dragEventLog) since(n int) []dragEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n >= len(l.all) {
		return nil
	}
	out := make([]dragEvent, len(l.all)-n)
	copy(out, l.all[n:])
	return out
}

func (l *dragEventLog) waitKind(from int, kind string, d time.Duration) bool {
	return within(d, func() bool {
		for _, ev := range l.since(from) {
			if ev.Kind == kind {
				return true
			}
		}
		return false
	})
}

type dragChrome struct {
	pid    int
	win    uint32
	events *dragEventLog
}

func startDragChrome(t *testing.T) dragChrome {
	t.Helper()
	info, found := platform.FindApp("chrome.exe")
	if !found {
		t.Skip("Chrome is not installed")
	}
	log := &dragEventLog{}
	srv := httptest.NewServer(log)
	t.Cleanup(srv.Close)

	profile := t.TempDir()
	cmd := exec.Command(info.Path,
		"--user-data-dir="+profile,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-sync",
		"--window-position=60,60",
		"--window-size=720,660",
		srv.URL+"/drag",
	)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); time.Sleep(time.Second) })

	var pid int
	var win uint32
	if !within(20*time.Second, func() bool {
		all, _ := platform.OpenWindows()
		for owner, wins := range all {
			for _, w := range wins {
				if strings.Contains(w.Title, "ucu Drag") {
					pid, win = owner, w.ID
					return true
				}
			}
		}
		return false
	}) {
		t.Fatalf("Chrome drag fixture window did not appear")
	}
	if pid != cmd.Process.Pid {
		t.Cleanup(func() {
			_ = platform.AXWindow(pid, win, "close", 0, 0, 0, 0)
			time.Sleep(time.Second)
		})
	}
	if !within(15*time.Second, func() bool {
		snap, err := platform.AXSnapshot(pid, win, maxNodes, 0, 0)
		return err == nil && platform.HasPage(snap.Nodes)
	}) {
		t.Fatal("Chrome drag fixture page never exposed accessibility elements")
	}
	_ = log.waitKind(0, "load", 5*time.Second)
	return dragChrome{pid: pid, win: win, events: log}
}

func findPageNode(t *testing.T, pid int, win uint32, label string) platform.Node {
	t.Helper()
	snap, err := platform.AXSnapshot(pid, win, maxNodes, 0, 0)
	if err != nil {
		t.Fatalf("AXSnapshot: %v", err)
	}
	for _, n := range snap.Nodes {
		if n.Web && n.Label == label && n.W > 0 && n.H > 0 {
			return n
		}
	}
	t.Fatalf("element %q not found in drag page (%d nodes)", label, len(snap.Nodes))
	return platform.Node{}
}

// Low-level Win32 helpers for controlled drag experiments.
var (
	dragUser32                 = windows.NewLazySystemDLL("user32.dll")
	dragPostMessageW           = dragUser32.NewProc("PostMessageW")
	dragSendMessageTimeoutW    = dragUser32.NewProc("SendMessageTimeoutW")
	dragScreenToClient         = dragUser32.NewProc("ScreenToClient")
	dragClientToScreen         = dragUser32.NewProc("ClientToScreen")
	dragChildWindowFromPointEx = dragUser32.NewProc("ChildWindowFromPointEx")
	dragWindowFromPoint        = dragUser32.NewProc("WindowFromPoint")
	dragGetWindowThreadProcID  = dragUser32.NewProc("GetWindowThreadProcessId")
	dragAttachThreadInput      = dragUser32.NewProc("AttachThreadInput")
	dragGetKeyboardState       = dragUser32.NewProc("GetKeyboardState")
	dragSetKeyboardState       = dragUser32.NewProc("SetKeyboardState")
	dragSetWindowPos           = dragUser32.NewProc("SetWindowPos")
	dragGetClassNameW          = dragUser32.NewProc("GetClassNameW")
)

type dragPoint struct{ X, Y int32 }

func dragDeepestChild(root uintptr, x, y int32) uintptr {
	cur := root
	for range 16 {
		p := dragPoint{x, y}
		dragScreenToClient.Call(cur, uintptr(unsafe.Pointer(&p)))
		c, _, _ := dragChildWindowFromPointEx.Call(cur, uintptr(uint32(p.X))|uintptr(uint32(p.Y))<<32, 0x7)
		if c == 0 || c == cur {
			break
		}
		cur = c
	}
	return cur
}

func dragClientLParam(h uintptr, x, y float64) uintptr {
	var o dragPoint
	dragClientToScreen.Call(h, uintptr(unsafe.Pointer(&o)))
	cx := int16(math.Round(x - float64(o.X)))
	cy := int16(math.Round(y - float64(o.Y)))
	return uintptr(uint16(cx)) | uintptr(uint16(cy))<<16
}

func dragFlush(h uintptr, n int) {
	var res uintptr
	for range n + 1 {
		dragSendMessageTimeoutW.Call(h, 0, 0, 0, 0x3, 250, uintptr(unsafe.Pointer(&res)))
	}
}

func dragWindowClassAt(x, y float64) string {
	p := dragPoint{int32(math.Round(x)), int32(math.Round(y))}
	pt := uintptr(uint32(p.X)) | uintptr(uint32(p.Y))<<32
	h, _, _ := dragWindowFromPoint.Call(pt)
	if h == 0 {
		return "none"
	}
	buf := make([]uint16, 128)
	n, _, _ := dragGetClassNameW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	var pid uint32
	dragGetWindowThreadProcID.Call(h, uintptr(unsafe.Pointer(&pid)))
	return fmt.Sprintf("%s(pid=%d)", windows.UTF16ToString(buf[:n]), pid)
}

func setWindowTopmost(win uint32, topmost bool) {
	after := ^uintptr(1) // HWND_NOTOPMOST (-2)
	if topmost {
		after = ^uintptr(0) // HWND_TOPMOST (-1)
	}
	const swpNoMove, swpNoSize, swpNoActivate = 0x0002, 0x0001, 0x0010
	dragSetWindowPos.Call(uintptr(win), after, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

// runRawDrag sends a linear drag from (x1,y1) to (x2,y2) using one of the diagnostic strategies:
//   - "posted": initial WM_MOUSEMOVE + 40ms + WM_LBUTTONDOWN + moves + WM_LBUTTONUP (matches Press)
//   - "no_init_move": WM_LBUTTONDOWN + moves + WM_LBUTTONUP (no move before down)
//   - "lbutton_state": AttachThreadInput + SetKeyboardState(VK_LBUTTON) held during drag, cleared before up
//   - "lbutton_hold": like lbutton_state, plus 100ms hold at end before clearing VK_LBUTTON and up
func runRawDrag(root uint32, x1, y1, x2, y2 float64, mode string) {
	const (
		wmMouseMove   = 0x0200
		wmLButtonDown = 0x0201
		wmLButtonUp   = 0x0202
		mkLButton     = 0x0001
	)
	h := dragDeepestChild(uintptr(root), int32(math.Round(x1)), int32(math.Round(y1)))

	const steps = 14
	const total = 280 * time.Millisecond

	if mode == "posted" {
		dragPostMessageW.Call(h, wmMouseMove, 0, dragClientLParam(h, x1, y1))
		dragFlush(h, 1)
		time.Sleep(40 * time.Millisecond)
	}

	holdLButton := mode == "lbutton_state" || mode == "lbutton_hold"
	var restoreKeys func()
	if holdLButton {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		var pid uint32
		tid, _, _ := dragGetWindowThreadProcID.Call(h, uintptr(unsafe.Pointer(&pid)))
		self := windows.GetCurrentThreadId()
		if tid != 0 && uint32(tid) != self {
			if r, _, _ := dragAttachThreadInput.Call(uintptr(self), tid, 1); r != 0 {
				var before [256]byte
				dragGetKeyboardState.Call(uintptr(unsafe.Pointer(&before[0])))
				now := before
				now[0x01] |= 0x80 // VK_LBUTTON
				dragSetKeyboardState.Call(uintptr(unsafe.Pointer(&now[0])))
				restored := false
				restoreKeys = func() {
					if restored {
						return
					}
					restored = true
					dragSetKeyboardState.Call(uintptr(unsafe.Pointer(&before[0])))
					dragAttachThreadInput.Call(uintptr(self), tid, 0)
				}
				defer restoreKeys()
			}
		}
	}

	dragPostMessageW.Call(h, wmLButtonDown, mkLButton, dragClientLParam(h, x1, y1))
	dragFlush(h, 1)
	for i := 1; i <= steps; i++ {
		time.Sleep(total / steps)
		f := float64(i) / float64(steps)
		x := x1 + (x2-x1)*f
		y := y1 + (y2-y1)*f
		dragPostMessageW.Call(h, wmMouseMove, mkLButton, dragClientLParam(h, x, y))
	}
	if mode == "lbutton_hold" {
		dragFlush(h, 1)
		time.Sleep(100 * time.Millisecond)
	}
	if restoreKeys != nil {
		restoreKeys()
	}
	dragPostMessageW.Call(h, wmLButtonUp, 0, dragClientLParam(h, x2, y2))
	dragFlush(h, 1)
}

func cancelStuckDrag(root uint32, x, y float64) {
	const (
		wmKeyDown    = 0x0100
		wmKeyUp      = 0x0101
		wmCancelMode = 0x001F
		wmLButtonUp  = 0x0202
		vkEscape     = 0x1B
	)
	h := dragDeepestChild(uintptr(root), int32(math.Round(x)), int32(math.Round(y)))
	dragPostMessageW.Call(h, wmLButtonUp, 0, dragClientLParam(h, x, y))
	dragPostMessageW.Call(h, wmKeyDown, vkEscape, 1)
	dragPostMessageW.Call(h, wmKeyUp, vkEscape, 1|3<<30)
	dragPostMessageW.Call(uintptr(root), wmCancelMode, 0, 0)
	dragFlush(h, 1)
}

// TestChromeBackgroundDrag verifies item 1: whether UCU's background window drag
// (which waits 40 ms after the initial WM_MOUSEMOVE) moves Chrome's native range
// slider and pointer-capture handle all the way to the end instead of stopping around
// 0.1 s (value ~58). If either slider stops early, it also runs a small diagnostic
// comparison of message strategies and prints the full event timeline.
func TestChromeBackgroundDrag(t *testing.T) {
	_, call := testEngine(t)
	origX, origY := platform.MouseLocation()
	origPID, origWin := platform.FrontmostPID(), platform.KeyboardWindow()
	t.Cleanup(func() {
		platform.WarpMouse(origX, origY)
		_ = platform.Activate(origPID, origWin)
	})

	other := startForm(t)
	_ = platform.AXWindow(other.pid, other.window, "move", 820, 60, 0, 0)
	dc := startDragChrome(t)
	_ = platform.AXWindow(dc.pid, dc.win, "move", 60, 60, 0, 0)
	time.Sleep(300 * time.Millisecond)

	otherWin := windowSize(other.pid, other.window)
	platform.WarpMouse(otherWin.X+otherWin.W/2, otherWin.Y+otherWin.H/2)
	bringFront(t, other.pid, other.window)

	reset := func() {
		btn := findPageNode(t, dc.pid, dc.win, "Reset")
		n := dc.events.count()
		call("click", onWindow(dc.pid, dc.win, map[string]any{"element": btn.ID}))
		_ = dc.events.waitKind(n, "reset", 2*time.Second)
		bringFront(t, other.pid, other.window)
		platform.WarpMouse(otherWin.X+otherWin.W/2, otherWin.Y+otherWin.H/2)
	}

	win := windowSize(dc.pid, dc.win)
	view := NewView(win.X, win.Y, win.W, win.H)

	// 1. Native <input type="range"> dragged from left (0) to right (100).
	reset()
	rangeNode := findPageNode(t, dc.pid, dc.win, "Range")
	rx1, ry := view.ToPixel(rangeNode.X+8, rangeNode.Y+rangeNode.H/2)
	rx2, _ := view.ToPixel(rangeNode.X+rangeNode.W-8, rangeNode.Y+rangeNode.H/2)
	from := dc.events.count()
	fronts, stop := watchFront()
	call("drag", onWindow(dc.pid, dc.win, map[string]any{
		"from_x": rx1, "from_y": ry, "to_x": rx2, "to_y": ry,
	}))
	stop()
	time.Sleep(150 * time.Millisecond)
	rangeEvs := dc.events.since(from)
	lastRange := 0
	for _, ev := range rangeEvs {
		if ev.Kind == "range_input" || ev.Kind == "range_up" {
			if s, ok := ev.Detail["value"].(string); ok {
				if v, err := strconv.Atoi(s); err == nil {
					lastRange = v
				}
			}
		}
	}
	t.Logf("UCU drag Range: final=%d events=%s", lastRange, formatDragEvents(rangeEvs))
	neverInFront(t, *fronts, dc.win)

	// 2. Pointer-capture #handle dragged from left (0) to right (272 CSS px).
	// #track and #range share the same 300 CSS px width, so rangeNode.W scales with DPI.
	reset()
	handleNode := findPageNode(t, dc.pid, dc.win, "Handle")
	trackSpan := rangeNode.W - handleNode.W
	if trackSpan <= 0 {
		trackSpan = 260
	}
	hx1, hy := view.ToPixel(handleNode.X+handleNode.W/2, handleNode.Y+handleNode.H/2)
	hx2, _ := view.ToPixel(handleNode.X+handleNode.W/2+trackSpan, handleNode.Y+handleNode.H/2)
	from = dc.events.count()
	fronts, stop = watchFront()
	call("drag", onWindow(dc.pid, dc.win, map[string]any{
		"from_x": hx1, "from_y": hy, "to_x": hx2, "to_y": hy,
	}))
	stop()
	time.Sleep(150 * time.Millisecond)
	handleEvs := dc.events.since(from)
	lastLeft := 0
	for _, ev := range handleEvs {
		if ev.Kind == "handle_move" || ev.Kind == "handle_up" {
			if v, ok := ev.Detail["left"].(float64); ok {
				lastLeft = int(v)
			}
		}
	}
	t.Logf("UCU drag Handle: final_left=%d events=%s", lastLeft, formatDragEvents(handleEvs))
	neverInFront(t, *fronts, dc.win)

	// 3. Long press (0.7s hold on a 0.5s button).
	reset()
	longNode := findPageNode(t, dc.pid, dc.win, "Long press")
	from = dc.events.count()
	call("click", onWindow(dc.pid, dc.win, map[string]any{"element": longNode.ID, "hold": 0.7}))
	longFired := dc.events.waitKind(from, "longpress", 1500*time.Millisecond)
	t.Logf("UCU hold Long press: fired=%v events=%s", longFired, formatDragEvents(dc.events.since(from)))

	// If either slider stopped early, run raw diagnostic strategies so one Windows run
	// gives all the data needed to fix Press.
	if lastRange < 85 || lastLeft < 200 {
		t.Log("--- Slider stopped early; running diagnostic strategies ---")
		for _, mode := range []string{"posted", "no_init_move", "lbutton_state", "lbutton_hold"} {
			reset()
			bringFront(t, other.pid, other.window)
			rn := findPageNode(t, dc.pid, dc.win, "Range")
			f := dc.events.count()
			runRawDrag(dc.win, rn.X+8, rn.Y+rn.H/2, rn.X+rn.W-8, rn.Y+rn.H/2, mode)
			time.Sleep(150 * time.Millisecond)
			evs := dc.events.since(f)
			val := 0
			for _, ev := range evs {
				if ev.Kind == "range_input" || ev.Kind == "range_up" {
					if s, ok := ev.Detail["value"].(string); ok {
						if v, err := strconv.Atoi(s); err == nil {
							val = v
						}
					}
				}
			}
			t.Logf("DIAG range  mode=%-13s final=%-3d events=%s", mode, val, formatDragEvents(evs))

			reset()
			bringFront(t, other.pid, other.window)
			hn := findPageNode(t, dc.pid, dc.win, "Handle")
			f = dc.events.count()
			runRawDrag(dc.win, hn.X+hn.W/2, hn.Y+hn.H/2, hn.X+hn.W/2+trackSpan, hn.Y+hn.H/2, mode)
			time.Sleep(150 * time.Millisecond)
			evs = dc.events.since(f)
			left := 0
			for _, ev := range evs {
				if ev.Kind == "handle_move" || ev.Kind == "handle_up" {
					if v, ok := ev.Detail["left"].(float64); ok {
						left = int(v)
					}
				}
			}
			t.Logf("DIAG handle mode=%-13s final=%-3d events=%s", mode, left, formatDragEvents(evs))
		}
	}

	if lastRange < 85 {
		t.Errorf("background drag on Range reached %d, want >= 85 (100)", lastRange)
	}
	if lastLeft < 200 {
		t.Errorf("background drag on Handle reached left=%d, want >= 200 (272)", lastLeft)
	}
	if !longFired {
		t.Errorf("background long press (0.7s) did not trigger longpress")
	}
}

// TestExperimentChromeCardDrop separates the three factors from item 2 when dragging an
// HTML5 draggable card onto a drop target in Chrome:
//  1. whether Chrome's drag area is covered by another window (covered),
//  2. which window sits under the real mouse pointer (pointer),
//  3. which app is in the foreground (front),
//
// across three sending methods ("posted", "lbutton_state", "lbutton_hold").
func TestExperimentChromeCardDrop(t *testing.T) {
	origX, origY := platform.MouseLocation()
	origPID, origWin := platform.FrontmostPID(), platform.KeyboardWindow()
	other := startForm(t)
	t.Cleanup(func() {
		setWindowTopmost(other.window, false)
		platform.WarpMouse(origX, origY)
		_ = platform.Activate(origPID, origWin)
	})

	dc := startDragChrome(t)
	_ = platform.AXWindow(dc.pid, dc.win, "move", 60, 60, 0, 0)
	_ = platform.AXWindow(other.pid, other.window, "resize", 0, 0, 760, 700)
	_ = platform.AXWindow(other.pid, other.window, "move", 840, 60, 0, 0)
	time.Sleep(300 * time.Millisecond)

	card := findPageNode(t, dc.pid, dc.win, "Card")
	bin := findPageNode(t, dc.pid, dc.win, "Bin")
	blank := findPageNode(t, dc.pid, dc.win, "Blank")

	cardX, cardY := card.X+card.W/2, card.Y+card.H/2
	binX, binY := bin.X+bin.W/2, bin.Y+bin.H/2
	blankX, blankY := blank.X+blank.W/2, blank.Y+blank.H/2

	type condition struct {
		name    string
		covered bool
		front   string // "other" or "chrome"
		pointer string // "other", "chrome_blank", "chrome_bin", "over_bin_xy"
	}
	conditions := []condition{
		{"uncovered_frontOther_ptrOther", false, "other", "other"},
		{"uncovered_frontOther_ptrBlank", false, "other", "chrome_blank"},
		{"uncovered_frontOther_ptrBin", false, "other", "chrome_bin"},
		{"uncovered_frontChrome_ptrOther", false, "chrome", "other"},
		{"uncovered_frontChrome_ptrBlank", false, "chrome", "chrome_blank"},
		{"uncovered_frontChrome_ptrBin", false, "chrome", "chrome_bin"},
		{"covered_frontOther_ptrOther", true, "other", "other"},
		{"covered_frontOther_ptrOverBin", true, "other", "over_bin_xy"},
		{"covered_frontChrome_ptrOther", true, "chrome", "other"},
		{"covered_frontChrome_ptrOverBin", true, "chrome", "over_bin_xy"},
	}

	t.Log("METHOD        | COVERED | FRONT  | POINTER      | REAL_PTR_WINDOW              | START | OVER | DROP  | END   | CHROME_FG | MS")
	t.Log("--------------+---------+--------+--------------+------------------------------+-------+------+-------+-------+-----------+----")

	for _, method := range []string{"posted", "lbutton_state", "lbutton_hold"} {
		for _, c := range conditions {
			setWindowTopmost(other.window, false)
			if c.covered {
				_ = platform.AXWindow(other.pid, other.window, "move", 40, 40, 0, 0)
				if c.front == "chrome" {
					setWindowTopmost(other.window, true)
				}
			} else {
				_ = platform.AXWindow(other.pid, other.window, "move", 840, 60, 0, 0)
			}
			time.Sleep(120 * time.Millisecond)

			if c.front == "chrome" {
				bringFront(t, dc.pid, dc.win)
			} else {
				bringFront(t, other.pid, other.window)
			}
			time.Sleep(80 * time.Millisecond)

			otherWin := windowSize(other.pid, other.window)
			var px, py float64
			switch c.pointer {
			case "other":
				px, py = otherWin.X+otherWin.W-60, otherWin.Y+otherWin.H-60
			case "chrome_blank":
				px, py = blankX, blankY
			case "chrome_bin", "over_bin_xy":
				px, py = binX, binY
			}
			platform.WarpMouse(px, py)
			time.Sleep(50 * time.Millisecond)
			ptrWin := dragWindowClassAt(px, py)

			from := dc.events.count()
			fronts, stop := watchFront()
			start := time.Now()
			runRawDrag(dc.win, cardX, cardY, binX, binY, method)
			ended := dc.events.waitKind(from, "dragend", 400*time.Millisecond)
			evs := dc.events.since(from)
			sawStart := false
			for _, ev := range evs {
				if ev.Kind == "dragstart" {
					sawStart = true
				}
			}
			if sawStart && !ended {
				cancelStuckDrag(dc.win, binX, binY)
				ended = dc.events.waitKind(from, "dragend", 400*time.Millisecond)
				evs = dc.events.since(from)
			}
			elapsed := time.Since(start)
			stop()

			dragOver, dropped := 0, false
			for _, ev := range evs {
				switch ev.Kind {
				case "dragover":
					dragOver++
				case "drop":
					dropped = true
				}
			}
			chromeFronted := false
			if c.front == "other" {
				for _, sp := range *fronts {
					if sp.window == uintptr(dc.win) {
						chromeFronted = true
					}
				}
			}
			t.Logf("%-13s | %-7v | %-6s | %-12s | %-28s | %-5v | %-4d | %-5v | %-5v | %-9v | %d",
				method, c.covered, c.front, c.pointer, ptrWin, sawStart, dragOver, dropped, ended, chromeFronted, elapsed.Milliseconds())
		}
	}
}

func formatDragEvents(evs []dragEvent) string {
	if len(evs) == 0 {
		return "[]"
	}
	var parts []string
	t0 := evs[0].MS
	moves := 0
	for _, ev := range evs {
		if ev.Kind == "handle_move" {
			moves++
			if moves > 2 && moves%5 != 0 {
				continue
			}
		}
		extra := ""
		if len(ev.Detail) > 0 {
			b, _ := json.Marshal(ev.Detail)
			extra = string(b)
		}
		parts = append(parts, fmt.Sprintf("+%dms:%s%s", ev.MS-t0, ev.Kind, extra))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}
