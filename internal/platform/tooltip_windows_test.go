package platform

import (
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestIsTooltipClass(t *testing.T) {
	cases := []struct {
		cls, base string
		want      bool
	}{
		{"tooltips_class32", "tooltips_class32", true},
		{"WindowsForms10.tooltips_class32.app.0.1", "tooltips_class32", true},
		{"CustomTooltipWnd", "CustomTooltipWnd", true},
		{"SysShadow", "SysShadow", false},
		{"TooltipShadow", "TooltipShadow", false},
		{"Chrome_WidgetWin_1", "Chrome_WidgetWin_1", false},
	}
	for _, tc := range cases {
		if got := isTooltipClass(tc.cls, tc.base); got != tc.want {
			t.Errorf("isTooltipClass(%q, %q) = %v, want %v", tc.cls, tc.base, got, tc.want)
		}
	}
}

// TestUnownedTooltipRead verifies that visible unowned tooltip windows on a window's UI
// thread are discovered and read via SendMessageTimeoutW, and that a hung window times
// out promptly within the 100 ms cap.
func TestUnownedTooltipRead(t *testing.T) {
	const (
		wsVisible = 0x10000000
		swShowNA  = 8
	)
	type handles struct {
		host, tip hwnd
	}
	ready := make(chan handles, 1)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer close(done)

		inst, _, _ := procGetModuleHandleW.Call(0)
		hostClass, _ := windows.UTF16PtrFromString("UCUTooltipTestHost")
		tipClass, _ := windows.UTF16PtrFromString("UCUCustomTooltipTest")
		proc := syscall.NewCallback(func(h, msg, w, l uintptr) uintptr {
			r, _, _ := procDefWindowProcW.Call(h, msg, w, l)
			return r
		})
		for _, cls := range []*uint16{hostClass, tipClass} {
			wc := wndClassEx{proc: proc, instance: inst, className: cls}
			wc.size = uint32(unsafe.Sizeof(wc))
			procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		}

		hostTitle, _ := windows.UTF16PtrFromString("Host Window")
		hostRaw, _, _ := procCreateWindowExW.Call(
			wsExNoActivate|wsExToolWindow, uintptr(unsafe.Pointer(hostClass)),
			uintptr(unsafe.Pointer(hostTitle)), wsPopup|wsVisible,
			40, 40, 200, 120, 0, 0, inst, 0,
		)
		tipTitle, _ := windows.UTF16PtrFromString("Save changes (Ctrl+S)")
		tipRaw, _, _ := procCreateWindowExW.Call(
			wsExNoActivate|wsExToolWindow|wsExTopmost, uintptr(unsafe.Pointer(tipClass)),
			uintptr(unsafe.Pointer(tipTitle)), wsPopup|wsVisible,
			60, 170, 180, 28, 0, 0, inst, 0,
		)
		host, tip := hwnd(hostRaw), hwnd(tipRaw)
		procShowWindow.Call(uintptr(host), swShowNA)
		procShowWindow.Call(uintptr(tip), swShowNA)
		ready <- handles{host: host, tip: tip}

		var msg [48]byte
		for {
			select {
			case <-stop:
				procDestroyWindow.Call(uintptr(tip))
				procDestroyWindow.Call(uintptr(host))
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

	h := <-ready
	defer func() {
		close(stop)
		<-done
	}()
	if h.host == 0 || h.tip == 0 {
		t.Fatal("failed to create test windows")
	}

	tips := unownedTooltipsOnThread(h.host, false)
	if len(tips) != 1 {
		t.Fatalf("expected 1 unowned tooltip, got %d: %+v", len(tips), tips)
	}
	if tips[0].Role != "AXHelpTag" || tips[0].Label != "Save changes (Ctrl+S)" {
		t.Fatalf("unexpected tooltip node: %+v", tips[0])
	}

	// Verify SendMessageTimeoutW does not hang on a thread that is not pumping messages.
	hungReady := make(chan hwnd, 1)
	hungRelease := make(chan struct{})
	hungDone := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer close(hungDone)
		inst, _, _ := procGetModuleHandleW.Call(0)
		cls, _ := windows.UTF16PtrFromString("UCUHungTooltipTest")
		proc := syscall.NewCallback(func(h, msg, w, l uintptr) uintptr {
			r, _, _ := procDefWindowProcW.Call(h, msg, w, l)
			return r
		})
		wc := wndClassEx{proc: proc, instance: inst, className: cls}
		wc.size = uint32(unsafe.Sizeof(wc))
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		title, _ := windows.UTF16PtrFromString("Hung Tooltip")
		raw, _, _ := procCreateWindowExW.Call(
			wsExNoActivate|wsExToolWindow, uintptr(unsafe.Pointer(cls)),
			uintptr(unsafe.Pointer(title)), wsPopup|wsVisible,
			80, 210, 120, 24, 0, 0, inst, 0,
		)
		hungReady <- hwnd(raw)
		<-hungRelease
		procDestroyWindow.Call(raw)
	}()
	hung := <-hungReady
	defer func() {
		close(hungRelease)
		<-hungDone
	}()
	start := time.Now()
	_, ok := readWindowTextTimeout(hung, tooltipTimeoutMS)
	elapsed := time.Since(start)
	if ok {
		t.Fatalf("expected hung tooltip read to fail on timeout")
	}
	if elapsed > 600*time.Millisecond {
		t.Fatalf("hung tooltip read took too long: %v", elapsed)
	}
}
