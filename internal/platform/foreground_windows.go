package platform

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The foreground fallback: the target brought forward and real input through the system's
// queue, marked so UCU can tell it from the user's own.

const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseMove      = 0x0001
	mouseLeftDown  = 0x0002
	mouseLeftUp    = 0x0004
	mouseRightDown = 0x0008
	mouseRightUp   = 0x0010
	mouseWheel     = 0x0800
	mouseHWheel    = 0x1000

	keyExtended = 0x0001
	keyUp       = 0x0002
	keyUnicode  = 0x0004

	// inputMark is in every event UCU sends. Its lowest bit is set: PowerToys leaves alone
	// keys so marked, and remaps the others. On a PC where it makes the left Alt a Windows
	// key, an agent's Alt+D showed the desktop, every window minimized (0.82.1, 2026-12-12).
	inputMark = 0x55435547
)

type mouseInput struct {
	dx, dy    int32
	mouseData uint32
	flags     uint32
	time      uint32
	extra     uintptr
}

type keyInput struct {
	vk, scan uint16
	flags    uint32
	time     uint32
	extra    uintptr
}

type sendInput struct {
	typ  uint32
	_    uint32
	data [4]uint64 // the union
}

func mouseEvent(flags uint32, data uint32) sendInput {
	in := sendInput{typ: inputMouse}
	*(*mouseInput)(unsafe.Pointer(&in.data[0])) = mouseInput{mouseData: data, flags: flags, extra: inputMark}
	return in
}

func keyEvent(vk int, up bool) sendInput {
	in := sendInput{typ: inputKeyboard}
	var flags uint32
	if up {
		flags |= keyUp
	}
	if extendedKeys[vk] || vk == 0x5B || vk == 0x5C {
		flags |= keyExtended
	}
	// Without the scan code a browser gives the page no KeyboardEvent.code (2026-12-13).
	scan := uint16(scanBits(vk) >> 16)
	*(*keyInput)(unsafe.Pointer(&in.data[0])) = keyInput{vk: uint16(vk), scan: scan, flags: flags, extra: inputMark}
	return in
}

func send(events ...sendInput) {
	if len(events) > 0 {
		procSendInput.Call(uintptr(len(events)), uintptr(unsafe.Pointer(&events[0])), unsafe.Sizeof(events[0]))
	}
}

var debugging = os.Getenv("UCU_DEBUG") == "1"

// debugf logs to the daemon log, to the millisecond, when UCU_DEBUG=1: what UCU did around
// a change of the foreground window, to set against a record of the changes.
func debugf(format string, args ...any) {
	if debugging {
		log.Printf("%s "+format, append([]any{time.Now().Format("15:04:05.000")}, args...)...)
	}
}

// forceForeground brings a window to the front. Windows lets any process do that once the
// user has been idle past the foreground lock timeout; otherwise UCU switches from a thread
// attached to the one in front. Refused that too, it sends a mouse event that does nothing,
// after which Windows takes it for the process the last input came from (PowerToys does the
// same); a key with no meaning, which the window in front gets, is the last way. Another tool
// was typing into that window (2026-12-12).
// The attached switch is the fallback: it leaves the app that was in front with no active
// window and no focus (Notepad, which a click had brought forward while the user was away,
// then took no focus, and text named for its editor went in at the middle: 2026-12-12).
func forceForeground(h hwnd) bool {
	runtime.LockOSThread() // attached input is the thread's
	defer runtime.UnlockOSThread()
	if h.iconic() {
		procShowWindow.Call(uintptr(h), 9) // SW_RESTORE
	}
	if UserIdleSeconds()*1000 > float64(foregroundLockTimeout()) {
		if ok, _, _ := procSetForegroundWindow.Call(uintptr(h)); ok != 0 && cameForward(h, 60*time.Millisecond) {
			return true
		}
	}
	for try := range 3 {
		fg := foregroundWindow()
		_, fgTID := fg.pidTID()
		self := windows.GetCurrentThreadId()
		if fgTID != 0 && fgTID != self {
			procAttachThreadInput.Call(uintptr(self), uintptr(fgTID), 1)
		}
		ok, _, _ := procSetForegroundWindow.Call(uintptr(h))
		procBringWindowToTop.Call(uintptr(h))
		if fgTID != 0 && fgTID != self {
			procAttachThreadInput.Call(uintptr(self), uintptr(fgTID), 0)
		}
		wait := 20 * time.Millisecond
		if try == 2 {
			wait = 60 * time.Millisecond
		}
		if ok != 0 && cameForward(h, wait) || foregroundWindow().root() == h.root() {
			return true
		}
		switch try {
		case 0:
			debugf("%s not brought forward; sending a mouse event that does nothing", h.class())
			send(mouseEvent(0, 0))
		case 1:
			debugf("%s still not brought forward; sending a key that types nothing", h.class())
			send(keyEvent(vkNoName, false), keyEvent(vkNoName, true))
		}
	}
	return false
}

// cameForward waits up to wait for h to be the foreground window.
func cameForward(h hwnd, wait time.Duration) bool {
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if foregroundWindow().root() == h.root() {
			return true
		}
	}
	return false
}

// foregroundLockTimeout is how long, in ms, the user must be idle before any process may
// bring a window forward (200000 by default).
func foregroundLockTimeout() uint32 {
	const spiGetForegroundLockTimeout = 0x2000
	var ms uint32
	procSystemParametersInfoW.Call(spiGetForegroundLockTimeout, 0, uintptr(unsafe.Pointer(&ms)), 0)
	return ms
}

// Activate brings an app and one of its windows (0: its front one) to the front.
func Activate(pid int, wid uint32) error {
	h := hwnd(wid)
	if wid == 0 {
		wins := appWindows(pid)
		if len(wins) == 0 {
			return errors.New("the app has no window")
		}
		h = wins[0]
	}
	if !forceForeground(h) {
		return errors.New("Windows did not bring the window to the front")
	}
	return nil
}

// SameApp reports whether other is pid or another process of the same program.
func SameApp(pid, other int) bool {
	if pid == other {
		return true
	}
	a, b := processPath(pid), processPath(other)
	return a != "" && strings.EqualFold(a, b)
}

// HasKeyboard reports whether keyboard input goes to the app now.
func HasKeyboard(pid int) bool { return SameApp(pid, FrontmostPID()) }

// KeyboardIn reports whether keyboard input goes to a window, or a dialog of it: the app may
// have another window, with the user in it.
func KeyboardIn(pid int, wid uint32) bool {
	front := foregroundWindow()
	return front != 0 && front.rootOwner() == hwnd(wid).rootOwner()
}

// KeyboardStaysIn is KeyboardIn, which is quick here (see the Mac's).
func KeyboardStaysIn(pid int, wid uint32) bool { return KeyboardIn(pid, wid) }

// KeysOnlyTo does nothing: only the Mac can keep a key back once it is sent.
func KeysOnlyTo(int) (end func()) { return func() {} }

// KeysKept is 0 (see KeysOnlyTo).
func KeysKept() int { return 0 }

// PointIn reports whether a real click at a point lands in a window of the app's, and not in
// another than the one meant; a menu or a list over it may belong to no window.
func PointIn(pid int, wid uint32, x, y float64) bool {
	at := windowAtPoint(point{int32(x), int32(y)}).root()
	return SameApp(pid, WindowOwnerAt(x, y)) && (!at.captioned() || at.rootOwner() == hwnd(wid).rootOwner())
}

// KeyboardPID is the app receiving keyboard input right now.
func KeyboardPID() int { return ownerPID(settledForeground()) }

// FrontPoll is how often to look whether an app came forward. WeChat's picture window held
// the user's keyboard for 44 and 56 ms with a look every 100 ms (2026-12-12).
const FrontPoll = 5 * time.Millisecond

// KeyboardWindow is the window receiving keyboard input right now, to go back to.
func KeyboardWindow() uint32 { return uint32(settledForeground()) }

// MouseLocation is the real pointer position.
func MouseLocation() (float64, float64) {
	var p point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return float64(p.X), float64(p.Y)
}

// WarpMouse puts the real pointer back where it was.
func WarpMouse(x, y float64) { procSetCursorPos.Call(uintptr(int32(x)), uintptr(int32(y))) }

// HIDMove moves the real pointer to a point and leaves it there.
func HIDMove(x, y float64) {
	WarpMouse(x, y)
	send(mouseEvent(mouseMove, 0)) // a move of nothing, so the window under it hears of it
}

func buttonFlags(button int) (down, up uint32) {
	if button == 1 {
		return mouseRightDown, mouseRightUp
	}
	return mouseLeftDown, mouseLeftUp
}

// HIDClick clicks once with the real pointer at a point. nth counts the clicks made there in a
// row, which Windows makes a double click of by itself.
func WindowOf(pid int, wid uint32) bool {
	h := hwnd(wid)
	return h.valid() && (ownerPID(h) == pid || ownedDialog(h, pid))
}
func WindowFrame(pid int, wid uint32) (x, y, w, h float64, ok bool) {
	if !WindowOf(pid, wid) {
		return 0, 0, 0, 0, false
	}
	f := hwnd(wid).frame()
	if f.Right <= f.Left || f.Bottom <= f.Top {
		return 0, 0, 0, 0, false
	}
	return float64(f.Left), float64(f.Top), float64(f.Right - f.Left), float64(f.Bottom - f.Top), true
}
func InputInterrupted() bool    { return false }
func SecureEntry() bool         { return false }
func PlacePointer(x, y float64) { HIDMove(x, y) }
func HIDClick(x, y float64, button, nth int) {
	if nth <= 1 {
		HIDMove(x, y)
	}
	ClickHere(x, y, button, nth)
}
func ClickHere(x, y float64, button, nth int) {
	down, up := buttonFlags(button)
	send(mouseEvent(down, 0), mouseEvent(up, 0))
}

// HIDScroll turns the real wheel at a point; positive dy scrolls the content down.
func HIDScroll(x, y float64, dx, dy int, before func() error) error {
	perTurn := 60 * monitorScale(foregroundWindow())
	turn := func(flags uint32, px int) error {
		n := int(float64(px) / perTurn * 120)
		if px != 0 && n == 0 {
			n = int(float64(px) / abs(float64(px)) * 120)
		}
		if n != 0 {
			if err := before(); err != nil {
				return err
			}
			send(mouseEvent(flags, uint32(int32(n))))
		}
		return nil
	}
	if err := turn(mouseWheel, dy); err != nil {
		return err
	}
	return turn(mouseHWheel, -dx)
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

var modifierKeys = []struct {
	flag uint64
	vk   int
}{{FlagControl, 0x11}, {FlagOption, 0x12}, {FlagShift, 0x10}, {FlagCommand, 0x5B}}

func modifiersDown(flags uint64) {
	for _, m := range modifierKeys {
		if flags&m.flag != 0 {
			send(keyEvent(m.vk, false))
		}
	}
}

func modifiersUp(flags uint64) {
	for i := len(modifierKeys) - 1; i >= 0; i-- {
		if m := modifierKeys[i]; flags&m.flag != 0 {
			send(keyEvent(m.vk, true))
		}
	}
}

// HIDPress is Press with the real pointer, in whatever app is in front. Modifiers in flags
// are held for the press and let go after it.
func HIDPress(pts []PathPoint, up float64, button int, flags uint64, before func(int) error) error {
	if len(pts) == 0 {
		return nil
	}
	down, upFlag := buttonFlags(button)
	modifiersDown(flags)
	defer modifiersUp(flags)
	if err := before(0); err != nil {
		return err
	}
	send(mouseEvent(down, 0))
	start := time.Now()
	wait := func(at float64) {
		if d := time.Duration(at*float64(time.Second)) - time.Since(start); d > 0 {
			time.Sleep(d)
		}
	}
	abortRelease := func(err error) error {
		if len(pts) > 1 && IsRetreat(err) {
			HIDMove(pts[0].X, pts[0].Y)
		}
		send(mouseEvent(upFlag, 0))
		return UnwrapRetreat(err)
	}
	for i, p := range pts[1:] {
		wait(p.At)
		if err := before(i + 1); err != nil {
			return abortRelease(err)
		}
		HIDMove(p.X, p.Y)
	}
	wait(up)
	if err := before(len(pts)); err != nil {
		return abortRelease(err)
	}
	send(mouseEvent(upFlag, 0))
	return nil
}

// HIDCombo types a key with modifiers into whatever app is in front.
func HIDCombo(keycode int, flags uint64) {
	modifiersDown(flags)
	send(keyEvent(keycode, false), keyEvent(keycode, true))
	modifiersUp(flags)
}

// HIDKey is HIDCombo for a key meant as itself. The input method the user has on takes a real
// key that types a character for the beginning of a word, so into a field, or where it is
// about to compose, the character goes past it: to a page as pageKey does, elsewhere as a
// Unicode key event. Others, games among them, get the real key.
func HIDKey(keycode int, flags uint64, field bool) {
	h := settledForeground()
	if f := focusIn(h); f != 0 {
		h = f
	}
	r, types := keyChars[KeyStroke{Code: keycode, Flags: flags & FlagShift}]
	switch {
	case !types || flags&(FlagControl|FlagOption|FlagCommand) != 0 || !field && !composes(h):
		HIDCombo(keycode, flags)
	case h.chromium():
		pageKey(h, keycode, flags, r, true)
		pageKey(h, keycode, flags, r, false)
	default:
		send(unicodeEvent(uint16(r), false), unicodeEvent(uint16(r), true))
	}
}

// composes reports whether the input method of a window is on and set to its own language.
func composes(h hwnd) bool {
	const imeControl, getConversion, getOpen, native = 0x0283, 1, 5, 1
	ime, _, _ := procImmGetDefaultIMEWnd.Call(uintptr(h))
	if ime == 0 {
		return false
	}
	open, _ := sendWait(hwnd(ime), imeControl, getOpen, 0)
	mode, _ := sendWait(hwnd(ime), imeControl, getConversion, 0)
	return open != 0 && mode&native != 0
}

// HIDText types text into whatever app is in front as Unicode key events, which carry any
// character past the keyboard layout and the input method. It asks before each character,
// with how many went ahead of it, and stops at an error.
func HIDText(text string, before func(int) error) (bool, error) {
	for i, r := range []rune(text) {
		if err := before(i); err != nil {
			return true, err
		}
		if r == '\n' {
			HIDCombo(KeyReturn, 0)
			continue
		}
		for _, u := range utf16.Encode([]rune{r}) {
			send(unicodeEvent(u, false), unicodeEvent(u, true))
			time.Sleep(4 * time.Millisecond)
		}
	}
	return true, nil
}

func unicodeEvent(u uint16, up bool) sendInput {
	in := sendInput{typ: inputKeyboard}
	flags := uint32(keyUnicode)
	if up {
		flags |= keyUp
	}
	*(*keyInput)(unsafe.Pointer(&in.data[0])) = keyInput{scan: u, flags: flags, extra: inputMark}
	return in
}

// ModifiersHeld returns the modifier flags of the keys held down now.
func ModifiersHeld() uint64 {
	var flags uint64
	for _, m := range append(modifierKeys, struct {
		flag uint64
		vk   int
	}{FlagCommand, 0x5C}) {
		if r, _, _ := procGetAsyncKeyState.Call(uintptr(m.vk)); r&0x8000 != 0 {
			flags |= m.flag
		}
	}
	return flags
}

// ReleaseModifiers lets go of modifier keys left held.
func ReleaseModifiers() {
	for _, vk := range []int{0x10, 0x11, 0x12, 0x5B, 0x5C} {
		if r, _, _ := procGetAsyncKeyState.Call(uintptr(vk)); r&0x8000 != 0 {
			send(keyEvent(vk, true))
		}
	}
}

// WindowAt is the window a click at a point lands on, or 0.
func WindowAt(x, y float64) uint32 { return uint32(windowAtPoint(point{int32(x), int32(y)}).root()) }

// PointOnDesktop reports whether a real drop at a global point lands on the bare desktop
// rather than an application window covering it.
func PointOnDesktop(x, y float64) bool {
	h := windowAtPoint(point{int32(x), int32(y)}).root()
	if h == 0 {
		return true
	}
	c := h.class()
	return c == "Progman" || c == "WorkerW"
}

// WindowOwnerAt returns the app owning the window a click at a point lands on, or 0.
func WindowOwnerAt(x, y float64) int {
	h := windowAtPoint(point{int32(x), int32(y)}).root()
	if h == 0 || h.pid() == os.Getpid() {
		return 0
	}
	return ownerPID(h)
}

// IsDesktopShell reports whether pid is a Windows desktop shell process (Explorer or ShellExperienceHost).
func IsDesktopShell(pid int) bool {
	if pid <= 0 {
		return false
	}
	return isExplorer(pid) || strings.EqualFold(filepath.Base(processPath(pid)), "ShellExperienceHost.exe")
}

// ClientName names the program a command-line call came from, starting at pid and
// skipping shells; empty when unknown.
func ClientName(pid int) string {
	for _, p := range ProcessChain(pid) {
		if p.Path == "" { // a process it may not read, such as WSL's
			continue
		}
		name := strings.TrimSuffix(strings.ToLower(filepath.Base(p.Path)), ".exe")
		switch name {
		case "cmd", "powershell", "pwsh", "bash", "sh", "wsl", "wslhost", "conhost", "openconsole",
			"windowsterminal", "node", "ucu", "explorer":
			continue
		}
		return fileDescription(p.Path)
	}
	return ""
}

// ProcessChain is pid and its ancestors, nearest first. Windows gives no other process's
// environment without reading its memory, so Env stays empty.
func ProcessChain(pid int) []ChainProc {
	parent := map[int]int{}
	for e := range processes() {
		parent[int(e.ProcessID)] = int(e.ParentProcessID)
	}
	var out []ChainProc
	seen := map[int]bool{}
	for p := pid; p > 4 && !seen[p] && len(out) < 32; p = parent[p] {
		seen[p] = true
		out = append(out, ChainProc{PID: p, Path: processPath(p)})
	}
	return out
}
