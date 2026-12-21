package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"ucu/internal/platform"
)

var (
	expUser32                = windows.NewLazySystemDLL("user32.dll")
	expEnumChildWindows      = expUser32.NewProc("EnumChildWindows")
	expGetGUIThreadInfo      = expUser32.NewProc("GetGUIThreadInfo")
	expGetWindowThreadProcID = expUser32.NewProc("GetWindowThreadProcessId")
	expGetClassNameW         = expUser32.NewProc("GetClassNameW")
	expIsWindowVisible       = expUser32.NewProc("IsWindowVisible")
	expEnableWindow          = expUser32.NewProc("EnableWindow")
	expPostMessageW          = expUser32.NewProc("PostMessageW")
	expSendMessageTimeoutW   = expUser32.NewProc("SendMessageTimeoutW")
	expAttachThreadInput     = expUser32.NewProc("AttachThreadInput")
	expGetKeyboardState      = expUser32.NewProc("GetKeyboardState")
	expSetKeyboardState      = expUser32.NewProc("SetKeyboardState")
)

type expGUIThreadInfo struct {
	cbSize        uint32
	flags         uint32
	hwndActive    uintptr
	hwndFocus     uintptr
	hwndCapture   uintptr
	hwndMenuOwner uintptr
	hwndMoveSize  uintptr
	hwndCaret     uintptr
	rcCaret       [4]int32
}

func expClass(h uintptr) string {
	if h == 0 {
		return "none"
	}
	buf := make([]uint16, 128)
	n, _, _ := expGetClassNameW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

var (
	expEnumMu  sync.Mutex
	expEnumOut []uintptr
	expEnumCB  = windows.NewCallback(func(h, _ uintptr) uintptr {
		expEnumOut = append(expEnumOut, h)
		return 1
	})
)

func expChildren(root uintptr) []uintptr {
	expEnumMu.Lock()
	defer expEnumMu.Unlock()
	expEnumOut = nil
	expEnumChildWindows.Call(root, expEnumCB, 0)
	out := make([]uintptr, len(expEnumOut))
	copy(out, expEnumOut)
	return out
}

func expThreadFocuses(root uintptr) string {
	seen := map[uint32]bool{}
	var parts []string
	for _, h := range append([]uintptr{root}, expChildren(root)...) {
		var pid uint32
		tid, _, _ := expGetWindowThreadProcID.Call(h, uintptr(unsafe.Pointer(&pid)))
		t := uint32(tid)
		if t == 0 || seen[t] {
			continue
		}
		seen[t] = true
		gi := expGUIThreadInfo{cbSize: uint32(unsafe.Sizeof(expGUIThreadInfo{}))}
		if r, _, _ := expGetGUIThreadInfo.Call(uintptr(t), uintptr(unsafe.Pointer(&gi))); r != 0 && gi.hwndFocus != 0 {
			vis, _, _ := expIsWindowVisible.Call(gi.hwndFocus)
			parts = append(parts, fmt.Sprintf("tid=%d:focus=%s(0x%x,vis=%v)", t, expClass(gi.hwndFocus), gi.hwndFocus, vis != 0))
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "; ")
}

func expPostCtrlL(h uintptr) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var pid uint32
	tid, _, _ := expGetWindowThreadProcID.Call(h, uintptr(unsafe.Pointer(&pid)))
	self := windows.GetCurrentThreadId()
	attached := false
	var before [256]byte
	if tid != 0 && uint32(tid) != self {
		if r, _, _ := expAttachThreadInput.Call(uintptr(self), tid, 1); r != 0 {
			attached = true
			expGetKeyboardState.Call(uintptr(unsafe.Pointer(&before[0])))
			now := before
			now[0x11] |= 0x80 // VK_CONTROL
			now[0xA2] |= 0x80 // VK_LCONTROL
			expSetKeyboardState.Call(uintptr(unsafe.Pointer(&now[0])))
		}
	}
	const wmKeyDown, wmKeyUp = 0x0100, 0x0101
	expPostMessageW.Call(h, wmKeyDown, 'L', 1|(0x26<<16))
	var res uintptr
	expSendMessageTimeoutW.Call(h, 0, 0, 0, 0x3, 250, uintptr(unsafe.Pointer(&res)))
	time.Sleep(20 * time.Millisecond)
	expPostMessageW.Call(h, wmKeyUp, 'L', 1|(0x26<<16)|(3<<30))
	expSendMessageTimeoutW.Call(h, 0, 0, 0, 0x3, 250, uintptr(unsafe.Pointer(&res)))
	time.Sleep(30 * time.Millisecond)
	if attached {
		expSetKeyboardState.Call(uintptr(unsafe.Pointer(&before[0])))
		expAttachThreadInput.Call(uintptr(self), tid, 0)
	}
}

// TestExperimentExplorerAddressBar diagnoses item 6 on Windows 11 File Explorer:
// why step-by-step address bar input (shortcut to open, then type, then Return) fails
// while single-call input with "\n" succeeds, across both background and foreground paths.
func TestExperimentExplorerAddressBar(t *testing.T) {
	e, call := testEngine(t)
	origPID, origWin := platform.FrontmostPID(), platform.KeyboardWindow()
	t.Cleanup(func() { _ = platform.Activate(origPID, origWin) })

	root := t.TempDir()
	stamp := fmt.Sprint(time.Now().UnixNano() % 1e6)
	nameA, nameB := "ucu-addrA-"+stamp, "ucu-addrB-"+stamp
	dirA, dirB := filepath.Join(root, nameA), filepath.Join(root, nameB)
	for _, d := range []string{dirA, dirB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	var pid int
	var win uint32
	call("open_app", map[string]any{"app": dirA})
	if !within(10*time.Second, func() bool {
		for _, a := range explorers(t) {
			wins, _ := platform.Windows(a.PID)
			for _, w := range wins {
				if strings.Contains(w.Title, nameA) {
					pid, win = a.PID, w.ID
					return true
				}
			}
		}
		return false
	}) {
		t.Fatalf("File Explorer window for %s did not open", dirA)
	}
	t.Cleanup(func() {
		_ = platform.AXWindow(pid, win, "close", 0, 0, 0, 0)
	})

	other := startForm(t)
	bringFront(t, other.pid, other.window)
	time.Sleep(300 * time.Millisecond)

	callRaw := func(tool string, args map[string]any) Result {
		raw, _ := json.Marshal(onWindow(pid, win, args))
		return e.Call("test", "test", tool, raw)
	}

	docNow := func() string {
		p, unk := platform.AXWindowDocument(pid, win)
		if unk {
			return "<unknown>"
		}
		return p
	}

	inspect := func(tag string) {
		fg := uintptr(windows.GetForegroundWindow())
		axf := platform.AXFocused(pid, win)
		axDesc := "nil"
		if axf != nil {
			axDesc = fmt.Sprintf("id=%d role=%s label=%q val=%q textInput=%v focused=%v rect=%.0f,%.0f,%.0fx%.0f",
				axf.ID, axf.Role, axf.Label, fmt.Sprint(axf.Value), axf.TextInput, axf.Focused, axf.X, axf.Y, axf.W, axf.H)
		}
		t.Logf("[%s] doc=%q fg=%s(0x%x) threadFocus=[%s] AXFocused=[%s]",
			tag, docNow(), expClass(fg), fg, expThreadFocuses(uintptr(win)), axDesc)
	}

	findAddressCandidates := func(tag string) []platform.Node {
		snap, err := platform.AXSnapshot(pid, win, maxNodes, 0, 0)
		if err != nil {
			t.Logf("[%s] AXSnapshot err: %v", tag, err)
			return nil
		}
		var out []platform.Node
		for _, n := range snap.Nodes {
			low := strings.ToLower(n.Label)
			if n.TextInput || strings.Contains(low, "address") || strings.Contains(n.Label, "地址") ||
				(n.Role == "AXTextField" || n.Role == "AXComboBox" || n.Role == "AXToolbar") && n.Y < snap.Y+160 {
				out = append(out, n)
			}
		}
		for _, n := range out {
			t.Logf("[%s] addr-candidate: id=%d role=%s label=%q val=%q textInput=%v focused=%v actions=%v rect=%.0f,%.0f,%.0fx%.0f",
				tag, n.ID, n.Role, n.Label, fmt.Sprint(n.Value), n.TextInput, n.Focused, n.Actions, n.X, n.Y, n.W, n.H)
		}
		return out
	}

	pickAddressField := func(cands []platform.Node) *platform.Node {
		for i := range cands {
			n := &cands[i]
			low := strings.ToLower(n.Label)
			if n.TextInput && (strings.Contains(low, "address") || strings.Contains(n.Label, "地址")) {
				return n
			}
		}
		for i := range cands {
			n := &cands[i]
			low := strings.ToLower(n.Label)
			if strings.Contains(low, "address") || strings.Contains(n.Label, "地址") {
				return n
			}
		}
		return nil
	}

	resetToA := func() {
		// Dismiss any open WinUI address bar so the breadcrumb/address field returns to its
		// initial state before the next case.
		_ = callRaw("press_key", map[string]any{"key": "Escape"})
		time.Sleep(150 * time.Millisecond)
		if strings.EqualFold(docNow(), dirA) {
			bringFront(t, other.pid, other.window)
			return
		}
		// Navigate back to dirA via foreground Ctrl+L + type + Return (kept in front).
		bringFront(t, pid, win)
		_ = callRaw("press_key", map[string]any{"key": "ctrl+l", "foreground": true})
		_ = callRaw("type_text", map[string]any{"text": dirA + "\n", "foreground": true})
		if !within(4*time.Second, func() bool { return strings.EqualFold(docNow(), dirA) }) {
			t.Logf("[resetToA] warning: Explorer stayed at %q instead of %q", docNow(), dirA)
		}
		bringFront(t, other.pid, other.window)
		time.Sleep(200 * time.Millisecond)
	}

	t.Logf("dirA=%s dirB=%s pid=%d win=0x%x", dirA, dirB, pid, win)
	inspect("initial")
	cands := findAddressCandidates("initial")

	// Case 1: Background step-by-step with Ctrl+L.
	resetToA()
	r1 := callRaw("press_key", map[string]any{"key": "ctrl+l"})
	t.Logf("case1 ctrl+l: isErr=%v %s", r1.IsError, Gist(r1.Text, true))
	inspect("case1-after-ctrl+l")
	r2 := callRaw("type_text", map[string]any{"text": dirB})
	t.Logf("case1 type_text: isErr=%v %s", r2.IsError, Gist(r2.Text, true))
	inspect("case1-after-type")
	r3 := callRaw("press_key", map[string]any{"key": "Return"})
	t.Logf("case1 Return: isErr=%v %s", r3.IsError, Gist(r3.Text, true))
	ok1 := within(2*time.Second, func() bool { return strings.EqualFold(docNow(), dirB) })
	t.Logf("RESULT case1 (bg ctrl+l -> type -> Return): navigated=%v doc=%q", ok1, docNow())

	// Case 2: Background step-by-step with Alt+D.
	resetToA()
	r1 = callRaw("press_key", map[string]any{"key": "alt+d"})
	t.Logf("case2 alt+d: isErr=%v %s", r1.IsError, Gist(r1.Text, true))
	inspect("case2-after-alt+d")
	r2 = callRaw("type_text", map[string]any{"text": dirB})
	t.Logf("case2 type_text: isErr=%v %s", r2.IsError, Gist(r2.Text, true))
	inspect("case2-after-type")
	r3 = callRaw("press_key", map[string]any{"key": "Return"})
	t.Logf("case2 Return: isErr=%v %s", r3.IsError, Gist(r3.Text, true))
	ok2 := within(2*time.Second, func() bool { return strings.EqualFold(docNow(), dirB) })
	t.Logf("RESULT case2 (bg alt+d -> type -> Return): navigated=%v doc=%q", ok2, docNow())

	// Case 3: Background Ctrl+L + single type_text with "\n".
	resetToA()
	_ = callRaw("press_key", map[string]any{"key": "ctrl+l"})
	inspect("case3-after-ctrl+l")
	r2 = callRaw("type_text", map[string]any{"text": dirB + "\n"})
	t.Logf("case3 type_text(\\n): isErr=%v %s", r2.IsError, Gist(r2.Text, true))
	ok3 := within(2*time.Second, func() bool { return strings.EqualFold(docNow(), dirB) })
	t.Logf("RESULT case3 (bg ctrl+l -> type+\\n): navigated=%v doc=%q", ok3, docNow())

	// Case 4: Background targeting the address element directly.
	if addr := pickAddressField(cands); addr != nil {
		// 4a: click -> type -> Return
		resetToA()
		c := pickAddressField(findAddressCandidates("case4a-pre"))
		if c != nil {
			r1 = callRaw("click", map[string]any{"element": c.ID})
			t.Logf("case4a click(addr): isErr=%v %s", r1.IsError, Gist(r1.Text, true))
			inspect("case4a-after-click")
			r2 = callRaw("type_text", map[string]any{"text": dirB})
			t.Logf("case4a type_text: isErr=%v %s", r2.IsError, Gist(r2.Text, true))
			inspect("case4a-after-type")
			r3 = callRaw("press_key", map[string]any{"key": "Return"})
			t.Logf("case4a Return: isErr=%v %s", r3.IsError, Gist(r3.Text, true))
			ok4a := within(2*time.Second, func() bool { return strings.EqualFold(docNow(), dirB) })
			t.Logf("RESULT case4a (bg click addr -> type -> Return): navigated=%v doc=%q", ok4a, docNow())
		}

		// 4b: type_text(element=addr, dirB) -> press_key(Return)
		resetToA()
		c = pickAddressField(findAddressCandidates("case4b-pre"))
		if c != nil {
			r2 = callRaw("type_text", map[string]any{"element": c.ID, "text": dirB})
			t.Logf("case4b type_text(elem): isErr=%v %s", r2.IsError, Gist(r2.Text, true))
			inspect("case4b-after-type")
			r3 = callRaw("press_key", map[string]any{"key": "Return"})
			t.Logf("case4b Return: isErr=%v %s", r3.IsError, Gist(r3.Text, true))
			ok4b := within(2*time.Second, func() bool { return strings.EqualFold(docNow(), dirB) })
			t.Logf("RESULT case4b (bg type(elem) -> Return): navigated=%v doc=%q", ok4b, docNow())
		}

		// 4c: type_text(element=addr, dirB+"\n")
		resetToA()
		c = pickAddressField(findAddressCandidates("case4c-pre"))
		if c != nil {
			r2 = callRaw("type_text", map[string]any{"element": c.ID, "text": dirB + "\n"})
			t.Logf("case4c type_text(elem,\\n): isErr=%v %s", r2.IsError, Gist(r2.Text, true))
			ok4c := within(2*time.Second, func() bool { return strings.EqualFold(docNow(), dirB) })
			t.Logf("RESULT case4c (bg type(elem,+\\n)): navigated=%v doc=%q", ok4c, docNow())
		}
	} else {
		t.Log("no address bar candidate found in initial UIA snapshot")
	}

	// Case 5: Foreground (with user's other window in front!) step-by-step vs single-call "\n".
	resetToA()
	r1 = callRaw("press_key", map[string]any{"key": "ctrl+l", "foreground": true})
	t.Logf("case5a fg ctrl+l: isErr=%v %s", r1.IsError, Gist(r1.Text, true))
	inspect("case5a-after-fg-ctrl+l-and-restore")
	r2 = callRaw("type_text", map[string]any{"text": dirB, "foreground": true})
	t.Logf("case5a fg type: isErr=%v %s", r2.IsError, Gist(r2.Text, true))
	inspect("case5a-after-fg-type-and-restore")
	r3 = callRaw("press_key", map[string]any{"key": "Return", "foreground": true})
	t.Logf("case5a fg Return: isErr=%v %s", r3.IsError, Gist(r3.Text, true))
	ok5a := within(2*time.Second, func() bool { return strings.EqualFold(docNow(), dirB) })
	t.Logf("RESULT case5a (fg ctrl+l -> fg type -> fg Return, user in front): navigated=%v doc=%q", ok5a, docNow())

	resetToA()
	if c := pickAddressField(findAddressCandidates("case5b-pre")); c != nil {
		r2 = callRaw("type_text", map[string]any{"element": c.ID, "text": dirB + "\n", "foreground": true})
		t.Logf("case5b fg type(elem,\\n): isErr=%v %s", r2.IsError, Gist(r2.Text, true))
		inspect("case5b-after-fg-type")
		ok5b := within(2*time.Second, func() bool { return strings.EqualFold(docNow(), dirB) })
		t.Logf("RESULT case5b (fg type(elem,+\\n), user in front): navigated=%v doc=%q", ok5b, docNow())
	}

	// Case 6: Low-level background Ctrl+L routing probe (which child HWND opens the address bar?)
	// and whether EnableWindow(root, 0/1) (shielded) collapses an open address bar.
	resetToA()
	var targets []struct {
		name string
		h    uintptr
	}
	targets = append(targets, struct {
		name string
		h    uintptr
	}{"root:" + expClass(uintptr(win)), uintptr(win)})
	for _, ch := range expChildren(uintptr(win)) {
		cls := expClass(ch)
		vis, _, _ := expIsWindowVisible.Call(ch)
		if vis == 0 {
			continue
		}
		if cls == "DirectUIHWND" || strings.Contains(cls, "InputSite") || strings.Contains(cls, "DesktopChildSiteBridge") || strings.Contains(cls, "Address") {
			targets = append(targets, struct {
				name string
				h    uintptr
			}{fmt.Sprintf("%s(0x%x)", cls, ch), ch})
		}
	}
	for _, tgt := range targets {
		expPostCtrlL(tgt.h)
		time.Sleep(150 * time.Millisecond)
		inspect("case6-raw-ctrl+l->" + tgt.name)
		if axf := platform.AXFocused(pid, win); axf != nil && axf.TextInput {
			t.Logf("case6: %s opened a focused TextInput; testing EnableWindow(0/1)...", tgt.name)
			expEnableWindow.Call(uintptr(win), 0)
			time.Sleep(50 * time.Millisecond)
			expEnableWindow.Call(uintptr(win), 1)
			time.Sleep(100 * time.Millisecond)
			inspect("case6-after-EnableWindow01->" + tgt.name)
			break
		}
	}
}
