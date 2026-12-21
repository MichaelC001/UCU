package platform

import (
	"image"
	_ "image/jpeg" // wallpapers
	_ "image/png"
	"math"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The agent cursor on Windows: one small layered window per session, click-through and
// never activated, stacked right above the target window so the user's windows in front
// still cover it, as on macOS (cursor.m and overlay.m). The windows live on a thread of
// their own, whose loop steps and redraws the cursors on the compositor's frames while
// one is showing and sleeps otherwise.

const (
	cursorSide = 132.0      // points: room for the fog at its largest, trailing the tip
	cursorTip  = 61.9       // points from the window's corner to the tip: the fog's center is the window's
	wmWake     = 0x8000 + 1 // WM_APP + 1: a command is waiting

	ulwAlpha            = 2
	acSrcAlpha          = 1
	wdaNone             = 0
	wdaExcludeCapture   = 0x11
	swpShowWindow       = 0x0040
	swpNoOwnerZOrder    = 0x0200
	swHide              = 0
	qsAllInput          = 0x04FF
	mwmoInputAvail      = 0x0004
	pmRemove            = 1
	spiGetDeskWallpaper = 0x0073
)

var (
	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procUpdateLayeredWindow      = user32.NewProc("UpdateLayeredWindow")
	procPeekMessageW             = user32.NewProc("PeekMessageW")
	procMsgWaitForMultipleObjEx  = user32.NewProc("MsgWaitForMultipleObjectsEx")
	procSetWindowDisplayAffinity = user32.NewProc("SetWindowDisplayAffinity")
	procMonitorFromPoint         = user32.NewProc("MonitorFromPoint")
	procSystemParametersInfoW    = user32.NewProc("SystemParametersInfoW")
	procDwmFlush                 = dwmapi.NewProc("DwmFlush")
	procDwmGetColorizationColor  = dwmapi.NewProc("DwmGetColorizationColor")
)

type wndClassEx struct {
	size, style                uint32
	proc                       uintptr
	clsExtra, wndExtra         int32
	instance, icon, cursor, bg uintptr
	menuName, className        *uint16
	iconSm                     uintptr
}

type cursorWin struct {
	tint                *[3]float64
	h                   hwnd
	m                   motion
	alpha, alphaTarget  float64
	target              hwnd // the window the cursor is stacked above; 0 for above everything
	arrival             chan struct{}
	lastActivity        float64
	press               []PathPoint
	pressUp, pressStart float64
	ending, shown       bool
	rippleAt            vec // global pixels
	rippleStart         float64
	rippling, rippleNew bool
	pendingClick        bool
	orderUntil, ordered float64
	cv                  canvas
	dib, dc             uintptr
}

var ov struct {
	once    sync.Once
	cmds    chan func()
	tid     uint32
	class   *uint16
	cursors map[string]*cursorWin
	index   map[string]int
	next    int
	base    *[3]float64 // the wallpaper's vivid color, hue turned for each session after the first
	last    float64
	start   time.Time
	mu      sync.Mutex
	windows map[hwnd]bool // for excluding the cursors from UCU's own screen copies
}

func nowSecs() float64 { return time.Since(ov.start).Seconds() }

// overlayDo runs f on the cursor thread.
func overlayDo(f func()) {
	ov.once.Do(func() {
		ov.cmds = make(chan func(), 64)
		ov.cursors, ov.index, ov.windows = map[string]*cursorWin{}, map[string]int{}, map[hwnd]bool{}
		ov.start = time.Now()
		ready := make(chan struct{})
		go overlayLoop(ready)
		<-ready
		go func() { b := wallpaperColor(); overlayDo(func() { ov.base = b }) }()
	})
	ov.cmds <- f
	procPostThreadMessageW.Call(uintptr(ov.tid), wmWake, 0, 0)
}

func overlayLoop(ready chan struct{}) {
	runtime.LockOSThread()
	ov.tid = windows.GetCurrentThreadId()
	ov.class, _ = windows.UTF16PtrFromString("UCUCursor")
	wc := wndClassEx{proc: syscall.NewCallback(func(h, msg, w, l uintptr) uintptr {
		r, _, _ := procDefWindowProcW.Call(h, msg, w, l)
		return r
	}), className: ov.class}
	wc.size = uint32(unsafe.Sizeof(wc))
	wc.instance, _, _ = procGetModuleHandleW.Call(0)
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	var msg [48]byte
	procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 0) // makes the thread's queue
	close(ready)
	for {
		for drained := false; !drained; {
			select {
			case f := <-ov.cmds:
				f()
			default:
				drained = true
			}
		}
		for {
			r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmRemove)
			if r == 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
		if overlayTick() {
			if r, _, _ := procDwmFlush.Call(); r != 0 { // composition off: pace by time
				time.Sleep(16 * time.Millisecond)
			}
			continue
		}
		procMsgWaitForMultipleObjEx.Call(0, 0, windows.INFINITE, qsAllInput, mwmoInputAvail)
		ov.last = nowSecs()
	}
}

// overlayTick steps and draws every cursor; it reports whether one is still live.
func overlayTick() bool {
	now := nowSecs()
	dt := now - ov.last
	ov.last = now
	busy := false
	for s, c := range ov.cursors {
		live := c.step(dt, now)
		c.render(now)
		if !live {
			c.hide()
			if c.ending {
				c.close()
				delete(ov.cursors, s)
			}
		}
		busy = busy || live
	}
	return busy
}

// sessionTint is the session's color: none for the first, whose fog is the plain blue.
func sessionTint(session string) *[3]float64 {
	i, ok := ov.index[session]
	if !ok {
		i = ov.next
		ov.index[session] = i
		ov.next++
	}
	if i == 0 {
		return nil
	}
	h, s := 0.58, 0.6
	if ov.base != nil {
		h, s, _ = rgbToHSV(ov.base[0], ov.base[1], ov.base[2])
	}
	r, g, b := hsvToRGB(math.Mod(h+0.618034*float64(i), 1), s, 0.92)
	return &[3]float64{r, g, b}
}

func cursorFor(session string) *cursorWin {
	c := ov.cursors[session]
	if c == nil {
		c = &cursorWin{tint: sessionTint(session), m: newMotion()}
		ov.cursors[session] = c
	}
	return c
}

// OverlayStart prepares the cursor overlay.
func OverlayStart() { overlayDo(func() {}) }

// OverlayMove glides a session's cursor to a global point, stacked right above window
// wid (0: above all windows). When timeoutMS <= 0 it returns immediately without waiting.
func OverlayMove(session string, x, y float64, timeoutMS int, wid uint32) bool {
	if timeoutMS <= 0 {
		overlayDo(func() { cursorFor(session).flyTo(vec{x, y}, hwnd(wid), nil, nowSecs()) })
		return true
	}
	arrived := make(chan struct{})
	overlayDo(func() { cursorFor(session).flyTo(vec{x, y}, hwnd(wid), arrived, nowSecs()) })
	select {
	case <-arrived:
		return true
	case <-time.After(time.Duration(timeoutMS) * time.Millisecond):
		return false
	}
}

// OverlayClick plays the press and ripple at the cursor.
func OverlayClick(session string) { overlayDo(func() { cursorFor(session).click(nowSecs()) }) }

// OverlayPress has the cursor follow a press from where it is.
func OverlayPress(session string, pts []PathPoint, up float64) {
	if len(pts) > 0 {
		overlayDo(func() { cursorFor(session).pressAlong(pts, up, nowSecs()) })
	}
}

// OverlayFail shakes the cursor.
func OverlayFail(session string) { overlayDo(func() { cursorFor(session).fail(nowSecs()) }) }

// OverlayEnd fades out an ended session's cursor, then closes its window and forgets the
// session's color.
func OverlayEnd(session string) {
	overlayDo(func() {
		delete(ov.index, session)
		if c := ov.cursors[session]; c != nil {
			c.end()
		}
	})
}

// OverlayColor is the hue and saturation (0–1) of the fog a session's cursor shows.
func OverlayColor(session string) (hue, saturation float64) {
	done := make(chan [3]float64, 1)
	overlayDo(func() { done <- fogColor(sessionTint(session)) })
	c := <-done
	hue, saturation, _ = rgbToHSV(c[0], c[1], c[2])
	return hue, saturation
}

// withoutCursors runs f with the cursors left out of screen copies.
func withoutCursors(f func()) {
	ov.mu.Lock()
	defer ov.mu.Unlock()
	for h := range ov.windows {
		procSetWindowDisplayAffinity.Call(uintptr(h), wdaExcludeCapture)
	}
	if len(ov.windows) > 0 {
		procDwmFlush.Call() // the change shows from the next composed frame
	}
	f()
	for h := range ov.windows {
		procSetWindowDisplayAffinity.Call(uintptr(h), wdaNone)
	}
}

// —— one cursor ——

func (c *cursorWin) signalArrival() {
	if c.arrival != nil {
		close(c.arrival)
		c.arrival = nil
	}
}

func scaleAt(p vec) float64 {
	mon, _, _ := procMonitorFromPoint.Call(uintptr(uint32(int32(p.x)))|uintptr(uint32(int32(p.y)))<<32, monitorDefaultToNearest)
	var dx, dy uint32
	if r, _, _ := procGetDpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); r != 0 || dx == 0 {
		return 1
	}
	return float64(dx) / 96
}

func (c *cursorWin) flyTo(target vec, wid hwnd, arrived chan struct{}, now float64) {
	c.signalArrival() // a superseded waiter
	c.arrival, c.lastActivity, c.target, c.alphaTarget, c.ending, c.pendingClick = arrived, now, wid, 1, false, false
	if wid != 0 && (!wid.valid() || wid.iconic() || wid.cloaked()) {
		c.hide() // minimized, closed or on another desktop: no cursor to see
		c.signalArrival()
		return
	}
	if c.alpha < 0.05 {
		c.alpha = 0
	}
	c.m.fly(target, scaleAt(target), c.alpha < 0.05)
	if c.h == 0 {
		c.open()
	}
	c.render(now)
	c.order()
	if c.m.landed {
		c.signalArrival()
	}
}

func (c *cursorWin) click(now float64) {
	c.lastActivity = now
	if c.m.flying && !c.m.landed {
		c.pendingClick = true
		return
	}
	c.m.click()
	c.rippleNew = true
}

func (c *cursorWin) fail(now float64) {
	c.m.fail()
	c.lastActivity = now
}

func (c *cursorWin) pressAlong(pts []PathPoint, up, now float64) {
	c.signalArrival()
	c.press, c.pressUp, c.pressStart, c.lastActivity, c.alphaTarget = pts, up, now, now, 1
	c.m.hold()
	c.rippleNew = true
}

// pressPointAt is where the press being followed is t seconds in.
func (c *cursorWin) pressPointAt(t float64) vec {
	p := c.press
	i := 0
	for i+1 < len(p) && p[i+1].At <= t {
		i++
	}
	if i+1 >= len(p) {
		return vec{p[i].X, p[i].Y}
	}
	u := 1.0
	if p[i+1].At > p[i].At {
		u = clamp((t-p[i].At)/(p[i+1].At-p[i].At), 0, 1)
	}
	return vec{p[i].X + (p[i+1].X-p[i].X)*u, p[i].Y + (p[i+1].Y-p[i].Y)*u}
}

func (c *cursorWin) end() {
	c.ending, c.alphaTarget = true, 0
	c.signalArrival()
}

func (c *cursorWin) step(dt, now float64) bool {
	dt = clamp(dt, 1.0/480, 1.0/30)
	if c.press != nil {
		t := now - c.pressStart
		c.m.follow(c.pressPointAt(t))
		c.lastActivity = now
		if t >= c.pressUp {
			c.m.letGo(now)
			c.press = nil
			c.orderUntil = now + 0.5
		}
	}
	// A press can bring the target forward over the cursor: it is put back above it.
	if c.target != 0 && c.shown && (c.press != nil || now < c.orderUntil) && now-c.ordered > 0.1 {
		c.order()
		c.ordered = now
	}
	c.m.step(dt, now)
	if c.m.landed {
		c.signalArrival()
		if c.pendingClick {
			c.pendingClick = false
			c.m.click()
			c.rippleNew = true
		}
	}
	if c.m.flying {
		c.lastActivity = now
	}
	if !c.m.flying && now-c.lastActivity > 9 {
		c.alphaTarget = 0
	}
	rate := dt / 0.5
	if c.alphaTarget > c.alpha {
		rate = dt / 0.18
		c.alpha = math.Min(c.alphaTarget, c.alpha+rate)
	} else {
		c.alpha = math.Max(c.alphaTarget, c.alpha-rate)
	}
	return c.m.flying || c.m.held || c.alpha > 0.001 || c.alphaTarget > 0
}

func (c *cursorWin) open() {
	ex := uintptr(wsExLayered | wsExTransparent | wsExNoActivate | wsExToolWindow)
	h, _, _ := procCreateWindowExW.Call(ex, uintptr(unsafe.Pointer(ov.class)), 0, 0x80000000, // WS_POPUP
		0, 0, 1, 1, 0, 0, 0, 0)
	c.h = hwnd(h)
	ov.mu.Lock()
	ov.windows[c.h] = true
	ov.mu.Unlock()
}

func (c *cursorWin) close() {
	if c.h == 0 {
		return
	}
	ov.mu.Lock()
	delete(ov.windows, c.h)
	ov.mu.Unlock()
	procDestroyWindow.Call(uintptr(c.h))
	c.freeCanvas()
	c.h, c.shown = 0, false
}

func (c *cursorWin) hide() {
	if c.shown {
		procShowWindow.Call(uintptr(c.h), swHide)
		c.shown = false
	}
}

// order stacks the window right above the target window, or above everything.
func (c *cursorWin) order() {
	if c.h == 0 {
		return
	}
	after := ^uintptr(0) // HWND_TOPMOST
	if c.target != 0 {
		prev, _, _ := procGetWindow.Call(uintptr(c.target), gwHwndPrev)
		if hwnd(prev) == c.h {
			if c.shown {
				return // already right above it
			}
			prev, _, _ = procGetWindow.Call(uintptr(c.h), gwHwndPrev)
		}
		after = prev // 0 is HWND_TOP: the target is the front window
		if prev != 0 && hwnd(prev).exStyle()&wsExTopmost != 0 && c.target.exStyle()&wsExTopmost == 0 {
			after = 0 // below a topmost window the cursor would become topmost itself
		}
	}
	procSetWindowPos.Call(uintptr(c.h), after, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate|swpNoOwnerZOrder|swpShowWindow)
	c.shown = true
}

func (c *cursorWin) freeCanvas() {
	if c.dc != 0 {
		procDeleteDC.Call(c.dc)
		procDeleteObject.Call(c.dib)
		c.dc, c.dib, c.cv.pix = 0, 0, nil
	}
}

// ensureCanvas makes the drawing surface for the display scale.
func (c *cursorWin) ensureCanvas(scale float64) bool {
	side := int(math.Ceil(cursorSide * scale))
	if c.dc != 0 && c.cv.side == side {
		c.cv.scale = scale
		return true
	}
	c.freeCanvas()
	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)
	bi := bitmapInfoHeader{width: int32(side), height: -int32(side), planes: 1, bits: 32}
	bi.size = uint32(unsafe.Sizeof(bi))
	var bits unsafe.Pointer
	c.dib, _, _ = procCreateDIBSection.Call(screen, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if c.dib == 0 || bits == nil {
		return false
	}
	c.dc, _, _ = procCreateCompatibleDC.Call(screen)
	procSelectObject.Call(c.dc, c.dib)
	c.cv = canvas{pix: unsafe.Slice((*byte)(bits), side*side*4), side: side, scale: scale}
	return true
}

func (c *cursorWin) render(now float64) {
	if c.h == 0 {
		return
	}
	if c.alpha <= 0.001 && !c.m.flying {
		c.rippleNew = false // a click the hidden cursor never showed is not played when it comes back
		return
	}
	ps := c.m.pose(now)
	scale := scaleAt(ps.tip)
	if !c.ensureCanvas(scale) {
		return
	}
	origin := vec{math.Round(ps.tip.x - cursorTip*scale), math.Round(ps.tip.y - cursorTip*scale)}
	if c.rippleNew {
		c.rippleAt, c.rippleStart, c.rippling, c.rippleNew = ps.tip, now, true, false
	}
	var rp *ripple
	if c.rippling {
		if age := now - c.rippleStart; age < rippleSecs {
			rp = &ripple{at: vec{(c.rippleAt.x - origin.x) / scale, (c.rippleAt.y - origin.y) / scale}, age: age}
		} else {
			c.rippling = false
		}
	}
	c.cv.draw(vec{(ps.tip.x - origin.x) / scale, (ps.tip.y - origin.y) / scale}, ps, c.alpha, c.tint, rp)
	procGdiFlush.Call()
	dst := point{int32(origin.x), int32(origin.y)}
	size := point{int32(c.cv.side), int32(c.cv.side)}
	var src point
	blend := uint32(0) | uint32(255)<<16 | uint32(acSrcAlpha)<<24 // AC_SRC_OVER, flags, alpha, format
	procUpdateLayeredWindow.Call(uintptr(c.h), 0, uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&size)),
		c.dc, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha)
}

// —— the sessions' colors ——

// wallpaperColor is the wallpaper's average hue made vivid, weighted toward its vivid
// pixels; the accent color when the wallpaper is grey or cannot be read.
func wallpaperColor() *[3]float64 {
	var buf [260]uint16
	procSystemParametersInfoW.Call(spiGetDeskWallpaper, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])), 0)
	if f, err := os.Open(windows.UTF16ToString(buf[:])); err == nil {
		img, _, err := image.Decode(f)
		f.Close()
		if err == nil {
			b := img.Bounds()
			var r, g, bl, total float64
			for y := range 12 {
				for x := range 12 {
					cr, cg, cb, _ := img.At(b.Min.X+(2*x+1)*b.Dx()/24, b.Min.Y+(2*y+1)*b.Dy()/24).RGBA()
					fr, fg, fb := float64(cr)/65535, float64(cg)/65535, float64(cb)/65535
					_, s, _ := rgbToHSV(fr, fg, fb)
					w := s + 0.05
					r, g, bl, total = r+fr*w, g+fg*w, bl+fb*w, total+w
				}
			}
			if v := vivid(r/total, g/total, bl/total); v != nil {
				return v
			}
		}
	}
	var argb uint32
	var opaque int32
	if r, _, _ := procDwmGetColorizationColor.Call(uintptr(unsafe.Pointer(&argb)), uintptr(unsafe.Pointer(&opaque))); r == 0 {
		return vivid(float64(argb>>16&0xFF)/255, float64(argb>>8&0xFF)/255, float64(argb&0xFF)/255)
	}
	return nil
}

func vivid(r, g, b float64) *[3]float64 {
	h, s, _ := rgbToHSV(r, g, b)
	if s < 0.12 {
		return nil
	}
	r, g, b = hsvToRGB(h, clamp(s*1.6, 0.55, 0.85), 0.92)
	return &[3]float64{r, g, b}
}

func rgbToHSV(r, g, b float64) (h, s, v float64) {
	mx, mn := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	v, d := mx, mx-mn
	if mx > 0 {
		s = d / mx
	}
	switch {
	case d == 0:
		h = 0
	case mx == r:
		h = math.Mod((g-b)/d+6, 6) / 6
	case mx == g:
		h = ((b-r)/d + 2) / 6
	default:
		h = ((r-g)/d + 4) / 6
	}
	return h, s, v
}

func hsvToRGB(h, s, v float64) (r, g, b float64) {
	i := math.Floor(h * 6)
	f := h*6 - i
	p, q, t := v*(1-s), v*(1-f*s), v*(1-(1-f)*s)
	switch int(i) % 6 {
	case 0:
		return v, t, p
	case 1:
		return q, v, p
	case 2:
		return p, v, t
	case 3:
		return p, q, v
	case 4:
		return t, p, v
	}
	return v, p, q
}
