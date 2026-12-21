package platform

import (
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestIsChromiumHelperClass(t *testing.T) {
	cases := []struct {
		cls  string
		want bool
	}{
		{"Chrome_WidgetWin_0", true},
		{"Chrome_WidgetWin_1", true},
		{"Chrome_RenderWidgetHostHWND", true},
		{"Notepad", false},
		{"CabinetWClass", false},
	}
	for _, tc := range cases {
		if got := isChromiumHelperClass(tc.cls); got != tc.want {
			t.Errorf("isChromiumHelperClass(%q) = %v, want %v", tc.cls, got, tc.want)
		}
	}
}

// TestHiddenChromiumGuard verifies that guardHiddenChromium disables and adds
// WS_EX_NOACTIVATE to hidden same-process Chromium helper and render windows while leaving
// visible sibling Chromium windows completely untouched, and restores original state cleanly.
func TestHiddenChromiumGuard(t *testing.T) {
	const (
		wsVisible = 0x10000000
		swShowNA  = 8
	)
	type wins struct {
		root, hiddenHelper, hiddenRender, visibleSibling hwnd
	}
	ready := make(chan wins, 1)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer close(done)

		inst, _, _ := procGetModuleHandleW.Call(0)
		proc := syscall.NewCallback(func(h, msg, w, l uintptr) uintptr {
			r, _, _ := procDefWindowProcW.Call(h, msg, w, l)
			return r
		})
		clsMain, _ := windows.UTF16PtrFromString("Chrome_WidgetWin_1")
		clsHelper, _ := windows.UTF16PtrFromString("Chrome_WidgetWin_0")
		clsRender, _ := windows.UTF16PtrFromString("Chrome_RenderWidgetHostHWND")
		for _, cls := range []*uint16{clsMain, clsHelper, clsRender} {
			wc := wndClassEx{proc: proc, instance: inst, className: cls}
			wc.size = uint32(unsafe.Sizeof(wc))
			procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		}
		tRoot, _ := windows.UTF16PtrFromString("Target Chromium")
		tHelper, _ := windows.UTF16PtrFromString("Hidden Helper")
		tSibling, _ := windows.UTF16PtrFromString("User Chromium")
		tRender, _ := windows.UTF16PtrFromString("Hidden Render")

		rootRaw, _, _ := procCreateWindowExW.Call(
			wsExNoActivate|wsExToolWindow, uintptr(unsafe.Pointer(clsMain)),
			uintptr(unsafe.Pointer(tRoot)), wsPopup|wsVisible,
			20, 20, 200, 120, 0, 0, inst, 0,
		)
		helperRaw, _, _ := procCreateWindowExW.Call(
			0, uintptr(unsafe.Pointer(clsHelper)),
			uintptr(unsafe.Pointer(tHelper)), wsPopup,
			0, 0, 100, 100, 0, 0, inst, 0,
		)
		renderRaw, _, _ := procCreateWindowExW.Call(
			0, uintptr(unsafe.Pointer(clsRender)),
			uintptr(unsafe.Pointer(tRender)), wsChild,
			0, 0, 80, 80, helperRaw, 0, inst, 0,
		)
		siblingRaw, _, _ := procCreateWindowExW.Call(
			wsExToolWindow, uintptr(unsafe.Pointer(clsMain)),
			uintptr(unsafe.Pointer(tSibling)), wsPopup|wsVisible,
			240, 20, 200, 120, 0, 0, inst, 0,
		)
		w := wins{
			root:           hwnd(rootRaw),
			hiddenHelper:   hwnd(helperRaw),
			hiddenRender:   hwnd(renderRaw),
			visibleSibling: hwnd(siblingRaw),
		}
		procShowWindow.Call(uintptr(w.root), swShowNA)
		procShowWindow.Call(uintptr(w.visibleSibling), swShowNA)
		ready <- w

		var msg [48]byte
		for {
			select {
			case <-stop:
				procDestroyWindow.Call(uintptr(w.hiddenRender))
				procDestroyWindow.Call(uintptr(w.hiddenHelper))
				procDestroyWindow.Call(uintptr(w.visibleSibling))
				procDestroyWindow.Call(uintptr(w.root))
				return
			default:
				r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmRemove)
				if r != 0 {
					procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
					procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
				} else {
					time.Sleep(5 * time.Millisecond)
				}
			}
		}
	}()

	w := <-ready
	defer func() {
		close(stop)
		<-done
	}()
	if w.root == 0 || w.hiddenHelper == 0 || w.hiddenRender == 0 || w.visibleSibling == 0 {
		t.Fatalf("failed to create test windows: %+v", w)
	}
	if !w.hiddenHelper.enabled() || w.hiddenHelper.exStyle()&wsExNoActivate != 0 {
		t.Fatalf("unexpected initial hidden helper state: enabled=%v ex=%#x", w.hiddenHelper.enabled(), w.hiddenHelper.exStyle())
	}

	restore := guardHiddenChromium(w.root)

	if w.hiddenHelper.enabled() || w.hiddenHelper.exStyle()&wsExNoActivate == 0 {
		t.Errorf("hidden helper not guarded: enabled=%v ex=%#x", w.hiddenHelper.enabled(), w.hiddenHelper.exStyle())
	}
	if w.hiddenRender.enabled() || w.hiddenRender.exStyle()&wsExNoActivate == 0 {
		t.Errorf("hidden render widget not guarded: enabled=%v ex=%#x", w.hiddenRender.enabled(), w.hiddenRender.exStyle())
	}
	if !w.visibleSibling.enabled() || w.visibleSibling.exStyle()&wsExNoActivate != 0 {
		t.Errorf("visible sibling Chromium window must not be modified: enabled=%v ex=%#x", w.visibleSibling.enabled(), w.visibleSibling.exStyle())
	}

	restore()
	restore() // idempotent

	if !w.hiddenHelper.enabled() || w.hiddenHelper.exStyle()&wsExNoActivate != 0 {
		t.Errorf("hidden helper not restored: enabled=%v ex=%#x", w.hiddenHelper.enabled(), w.hiddenHelper.exStyle())
	}
	if !w.hiddenRender.enabled() || w.hiddenRender.exStyle()&wsExNoActivate != 0 {
		t.Errorf("hidden render widget not restored: enabled=%v ex=%#x", w.hiddenRender.enabled(), w.hiddenRender.exStyle())
	}
}
