package platform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// An app that asks to come forward while UCU works in it behind the user's window is
// refused, and Windows lights its taskbar button instead: WeChat asks at every key, Chrome
// at every press, File Explorer at some, and the button said "new message" where there was
// none (2026-12-12). UCU puts out what its own input lit. A button that was lit before, or
// lights at another time, has news for the user and stays.

const (
	flashByInput = 150 * time.Millisecond // a flash this soon after an input is its doing
	flashOutWait = 250 * time.Millisecond // after the last input, for the button to be put out
)

// taskButton is what UCU knows of the taskbar button of a window, by its root owner.
type taskButton struct {
	input, flashed, stopped time.Time
	news                    bool        // lit by something else, until the user looks
	ours                    bool        // lit by UCU's input and not put out yet
	out                     *time.Timer // set while lit by UCU's input
}

var taskButtons struct {
	sync.Mutex
	of map[hwnd]*taskButton
}

var (
	watchButtonsOnce   sync.Once
	watchesTaskButtons atomic.Bool
	taskButtonsReady   = make(chan struct{}) // closed once the buttons lit at the start are known
	taskButtonsSaveCh  = make(chan struct{}, 1)
	taskButtonsSaveRun sync.Once
)

var (
	procRegisterShellHookWindow = user32.NewProc("RegisterShellHookWindow")
	procRegisterWindowMessageW  = user32.NewProc("RegisterWindowMessageW")
	procFlashWindowEx           = user32.NewProc("FlashWindowEx")
)

// watchTaskButtons has Windows tell of the taskbar's buttons, on the cursors' thread.
func watchTaskButtons() {
	watchButtonsOnce.Do(func() {
		told, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(utf16Ptr("SHELLHOOK"))))
		wc := wndClassEx{proc: syscall.NewCallback(func(h, msg, w, l uintptr) uintptr {
			if msg == told {
				taskButtonSaid(w, hwnd(l))
				return 0
			}
			r, _, _ := procDefWindowProcW.Call(h, msg, w, l)
			return r
		}), className: utf16Ptr("UCUTaskButtons")}
		wc.size = uint32(unsafe.Sizeof(wc))
		wc.instance, _, _ = procGetModuleHandleW.Call(0)
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		h, _, _ := procCreateWindowExW.Call(wsExToolWindow|wsExNoActivate, uintptr(unsafe.Pointer(wc.className)), 0, wsPopup, 0, 0, 0, 0, 0, 0, 0, 0)
		if ok, _, err := procRegisterShellHookWindow.Call(h); ok == 0 {
			debugf("no news of the taskbar's buttons: %v", err)
		}
		watchesTaskButtons.Store(true)
		go func() {
			defer close(taskButtonsReady)
			newsAtStart()
		}()
	})
}

func taskButtonOf(h hwnd) *taskButton {
	if taskButtons.of == nil {
		taskButtons.of = map[hwnd]*taskButton{}
	}
	b := taskButtons.of[h]
	if b == nil {
		b = &taskButton{}
		taskButtons.of[h] = b
	}
	return b
}

// mayFlash notes that an app's window gets input from UCU now, or has just handled it. The
// first input after the start waits until what was lit before is known: after it, nothing
// tells the two apart. Reading the taskbar takes 0.6 s.
func mayFlash(h hwnd) {
	if watchesTaskButtons.Load() {
		select {
		case <-taskButtonsReady:
		case <-time.After(2 * time.Second):
		}
	}
	taskButtons.Lock()
	defer taskButtons.Unlock()
	b := taskButtonOf(h.rootOwner())
	b.input = time.Now()
	if b.out != nil {
		b.out.Reset(flashOutWait)
	}
}

func taskButtonSaid(what uintptr, w hwnd) {
	const (
		destroyed = 2
		activated = 4
		flash     = 0x8006
		activeToo = 0x8004 // in full screen
	)
	taskButtons.Lock()
	defer taskButtons.Unlock()
	switch what {
	case destroyed:
		if b := taskButtons.of[w]; b != nil {
			if b.out != nil {
				b.out.Stop()
			}
			delete(taskButtons.of, w)
			scheduleTaskButtonsSave()
		}
	case activated, activeToo:
		if b := taskButtons.of[w.rootOwner()]; b != nil && (b.news || b.ours) {
			b.news, b.ours = false, false
			if b.out != nil {
				b.out.Stop()
				b.out = nil
			}
			scheduleTaskButtonsSave()
		}
	case flash: // said at every blink
		root := w.rootOwner()
		b := taskButtonOf(root)
		b.flashed = time.Now()
		switch {
		case b.news || b.out != nil || b.stopped.After(b.input) && time.Since(b.stopped) < flashByInput:
		case time.Since(b.input) > flashByInput:
			b.news = true
			debugf("the taskbar button of %s is lit by the app", w.class())
			scheduleTaskButtonsSave()
		default:
			b.ours = true
			scheduleTaskButtonsSave()
			b.out = time.AfterFunc(flashOutWait, func() { b.putOut(root) })
		}
	}
}

// clearFlash puts a window's taskbar button out. The taskbar first ends the blink it is in:
// the button goes dark about 3 s after it was lit, however often and in whatever way it is
// told (Windows 11 23H2, 2026-12-13).
func clearFlash(w hwnd) {
	stop := struct { // FLASHWINFO, with FLASHW_STOP
		size         uint32
		h            hwnd
		flags, count uint32
		timeout      uint32
	}{h: w}
	stop.size = uint32(unsafe.Sizeof(stop))
	procFlashWindowEx.Call(uintptr(unsafe.Pointer(&stop)))
}

func (b *taskButton) putOut(w hwnd) {
	taskButtons.Lock()
	b.out, b.ours, b.stopped = nil, false, time.Now()
	clearFlash(w)
	debugf("put out the taskbar button of %s, lit by UCU's input", w.class())
	taskButtons.Unlock()
	scheduleTaskButtonsSave()
}

// flushTaskButtons puts out every taskbar button UCU's input lit before the daemon stops.
func flushTaskButtons() {
	taskButtons.Lock()
	changed := false
	for w, b := range taskButtons.of {
		if b.out != nil {
			b.out.Stop()
			b.out = nil
		}
		if b.ours && !b.news {
			b.ours, b.stopped = false, time.Now()
			clearFlash(w)
			changed = true
		}
	}
	snap := snapshotTaskButtonsLocked()
	taskButtons.Unlock()
	if changed {
		writeTaskButtons(snap)
	}
}

type savedTaskButton struct {
	Window uint32 `json:"window"`
	PID    int    `json:"pid"`
}

type savedTaskButtons struct {
	Ours []savedTaskButton `json:"ours,omitempty"`
	News []savedTaskButton `json:"news,omitempty"`
}

func taskButtonsPath() string {
	dir := os.Getenv("UCU_HOME")
	if dir == "" {
		var err error
		if dir, err = DataDir(); err != nil {
			return ""
		}
	}
	return filepath.Join(dir, "taskbar-lit.json")
}

type taskButtonSnap struct {
	w          hwnd
	news, ours bool
}

func snapshotTaskButtonsLocked() []taskButtonSnap {
	out := make([]taskButtonSnap, 0, len(taskButtons.of))
	for w, b := range taskButtons.of {
		if b.news || b.ours {
			out = append(out, taskButtonSnap{w: w, news: b.news, ours: b.ours})
		}
	}
	return out
}

// scheduleTaskButtonsSave persists taskbar button state off the cursor window-message thread
// so slow disk I/O never stalls cursor updates or shell hook callbacks.
func scheduleTaskButtonsSave() {
	taskButtonsSaveRun.Do(func() {
		go func() {
			for range taskButtonsSaveCh {
				taskButtons.Lock()
				snap := snapshotTaskButtonsLocked()
				taskButtons.Unlock()
				writeTaskButtons(snap)
			}
		}()
	})
	select {
	case taskButtonsSaveCh <- struct{}{}:
	default:
	}
}

// writeTaskButtons records which windows UCU lit and which have real news so a restarted
// service does not mistake a button UCU lit for news, nor forget real news.
func writeTaskButtons(snap []taskButtonSnap) {
	path := taskButtonsPath()
	if path == "" {
		return
	}
	var s savedTaskButtons
	for _, item := range snap {
		if !item.w.valid() {
			continue
		}
		pid := ownerPID(item.w)
		if pid == 0 {
			continue
		}
		switch {
		case item.news:
			s.News = append(s.News, savedTaskButton{Window: uint32(item.w), PID: pid})
		case item.ours:
			s.Ours = append(s.Ours, savedTaskButton{Window: uint32(item.w), PID: pid})
		}
	}
	if len(s.Ours) == 0 && len(s.News) == 0 {
		_ = os.Remove(path)
		return
	}
	if b, err := json.Marshal(s); err == nil {
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		_ = os.WriteFile(path, b, 0o600)
	}
}

func loadTaskButtons() (ours, news map[hwnd]bool) {
	ours, news = map[hwnd]bool{}, map[hwnd]bool{}
	path := taskButtonsPath()
	if path == "" {
		return ours, news
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ours, news
	}
	var s savedTaskButtons
	if json.Unmarshal(raw, &s) != nil {
		return ours, news
	}
	for _, e := range s.Ours {
		if h := hwnd(e.Window); h.valid() && ownerPID(h) == e.PID {
			ours[h.rootOwner()] = true
		}
	}
	for _, e := range s.News {
		if h := hwnd(e.Window); h.valid() && ownerPID(h) == e.PID {
			news[h.rootOwner()] = true
		}
	}
	return ours, news
}
