package engine

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"ucu/internal/platform"
)

// frames tells of every window that may be a store app's, for the log of a failure.
func frames() string {
	var b strings.Builder
	class := func(h windows.HWND) string {
		buf := make([]uint16, 256)
		n, _ := windows.GetClassName(h, &buf[0], int32(len(buf)))
		return windows.UTF16ToString(buf[:n])
	}
	title := windows.NewLazySystemDLL("user32.dll").NewProc("GetWindowTextW")
	tell := func(h windows.HWND, indent string) {
		c := class(h)
		if !strings.HasPrefix(c, "ApplicationFrame") && !strings.HasPrefix(c, "Windows.UI.Core") && !strings.HasPrefix(c, "WinUI") {
			return
		}
		var pid, cloaked uint32
		_, _ = windows.GetWindowThreadProcessId(h, &pid)
		_ = windows.DwmGetWindowAttribute(h, windows.DWMWA_CLOAKED, unsafe.Pointer(&cloaked), 4)
		text := make([]uint16, 256)
		title.Call(uintptr(h), uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)))
		fmt.Fprintf(&b, "%s%d %s %q pid %d visible %v cloaked %d\n", indent, h, c, windows.UTF16ToString(text), pid, windows.IsWindowVisible(h), cloaked)
	}
	child := windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr { tell(h, "    "); return 1 })
	_ = windows.EnumWindows(windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		tell(h, "")
		windows.EnumChildWindows(h, child, nil)
		return 1
	}), nil)
	return b.String()
}

func init() {
	platform.StoreHelper = true
	roles[platform.StoreCommand] = func() {
		if err := platform.OpenStoreApp(os.Args[2]); err != nil {
			os.Exit(1)
		}
	}
}

// clickOwnWindow clicks a window of this process with the real mouse. It does not take the
// focus, as UCU's banner does not, and Windows lets its process come to the front next.
func clickOwnWindow(t *testing.T) {
	t.Helper()
	user32 := windows.NewLazySystemDLL("user32.dll")
	made := make(chan uintptr)
	go func() {
		runtime.LockOSThread()
		const topmostNoActivate, popupVisible = 0x08000088, 0x90000000
		class, _ := windows.UTF16PtrFromString("BUTTON")
		h, _, _ := user32.NewProc("CreateWindowExW").Call(topmostNoActivate, uintptr(unsafe.Pointer(class)), 0, popupVisible, 20, 20, 120, 60, 0, 0, 0, 0)
		made <- h
		var msg [64]byte
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if r, _, _ := user32.NewProc("PeekMessageW").Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0, 1); r != 0 {
				user32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg[0])))
			}
		}
		user32.NewProc("DestroyWindow").Call(h)
	}()
	if h := <-made; h == 0 {
		t.Fatal("no window to click")
	}
	time.Sleep(200 * time.Millisecond)
	platform.HIDClick(80, 50, 0, 1)
	time.Sleep(200 * time.Millisecond)
}

func isOpen(name string) bool {
	_, err := targetNoReopen(name, "")
	return err == nil
}

// Opened after the user had clicked UCU's banner, Calculator came forward, was sent back
// before its content was in, and stayed suspended without a window (2026-12-13). It uses the
// real mouse.
func TestStoreAppsOpenBehindTheUser(t *testing.T) {
	e, _ := testEngine(t)
	user := startForm(t)
	for _, c := range []struct{ open, program string }{{"calc", "calculatorapp.exe"}, {"Settings", "systemsettings.exe"}} {
		t.Run(c.open, func(t *testing.T) {
			if isOpen(c.program) {
				t.Skip("the user has it open")
			}
			for i := range 3 {
				bringFront(t, user.pid, user.window)
				if i > 0 {
					clickOwnWindow(t)
				}
				fronts, stop := watchFront()
				began := time.Now()
				r := e.Call("test", "test", "open_app", []byte(fmt.Sprintf(`{"app":%q}`, c.open)))
				t.Logf("%d: after %v: %s", i, time.Since(began), clip(r.Text, 300))
				at, err := targetNoReopen(c.program, "")
				if r.IsError || err != nil || !strings.HasPrefix(r.Text, "Opened ") {
					t.Errorf("%d: not opened: %v\n%s", i, err, frames())
				}
				if !strings.Contains(r.Text, at.app.Name) {
					t.Errorf("%d: the answer names another app than %s", i, at.app.Name)
				}
				watched := 500 * time.Millisecond
				if i == 2 { // one came forward by itself after 10 s
					watched = 12 * time.Second
				}
				time.Sleep(watched)
				stop()
				for _, f := range *fronts {
					t.Logf("in front: window %d for %v, from %v", f.window, f.lasted, f.at)
				}
				if err == nil {
					inFrontFor(t, 300*time.Millisecond, *fronts, user.window, at.win.ID)
					raw := fmt.Sprintf(`{"app":"%d","window":"%d","action":"close"}`, at.app.PID, at.win.ID)
					if r := e.Call("test", "test", "manage_window", []byte(raw)); r.IsError {
						t.Errorf("closing it: %s", r.Text)
					}
				}
				if !within(5*time.Second, func() bool { return !isOpen(c.program) }) {
					t.Fatalf("%d: it stays open\n%s", i, frames())
				}
			}
		})
	}
}

// Paint's sliders refused a value: it was written to their text, which only reads, and not to
// their number (2026-12-13).
func TestPaintSliders(t *testing.T) {
	e, _ := testEngine(t)
	if isOpen("mspaint.exe") {
		t.Skip("the user has Paint open")
	}
	user := startForm(t)
	bringFront(t, user.pid, user.window)
	if r := e.Call("test", "test", "open_app", []byte(`{"app":"mspaint"}`)); r.IsError {
		t.Skip(r.Text)
	}
	at, err := targetNoReopen("mspaint.exe", "")
	if err != nil {
		t.Skipf("no Paint here: %v", err)
	}
	defer func() {
		raw := fmt.Sprintf(`{"app":"%d","window":"%d","action":"close"}`, at.app.PID, at.win.ID)
		e.Call("test", "test", "manage_window", []byte(raw))
	}()
	time.Sleep(time.Second)
	snap, err := platform.AXSnapshot(at.app.PID, at.win.ID, maxNodes, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	bringFront(t, user.pid, user.window)
	fronts, stop := watchFront()
	for _, n := range snap.Nodes {
		if n.Role != "AXSlider" {
			continue
		}
		for _, value := range []string{"20", "100000"} {
			err := at.inputFor(&n).AXSetValue(n.ID, value)
			now, _ := platform.AXInfo(at.app.PID, at.win.ID, n.ID)
			t.Logf("slider %q, %v %q: set to %s: %v; now %+v", n.Label, n.Value, n.Actions, value, err, now)
			if err == nil && now != nil && !tookValue(n, rawText(now.Value), value) {
				t.Errorf("%q says it took %s and shows %v", n.Label, value, now.Value)
			}
			if value == "20" && err != nil || value != "20" && (err == nil || !strings.Contains(err.Error(), "it goes from")) {
				t.Errorf("%q set to %s: %v", n.Label, value, err)
			}
		}
	}
	time.Sleep(500 * time.Millisecond)
	stop()
	brieflyInFront(t, *fronts, user.window, at.win.ID)
}
