package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"ucu/internal/control"
	"ucu/internal/platform"
)

// testEngine is an engine with settings of its own, under which an agent may use every app
// without a question, and a way to call its tools that logs what they answer.
func testEngine(t *testing.T) (*Engine, func(tool string, args map[string]any) string) {
	home := t.TempDir()
	t.Setenv("UCU_HOME", home)
	t.Setenv("UCU_CURSOR", "0")
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"allow":["*"],"confirm_risky":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	e := New(control.New())
	return e, func(tool string, args map[string]any) string {
		t.Helper()
		raw, _ := json.Marshal(args)
		r := e.Call("test", "test", tool, raw)
		line := Gist(r.Text, true)
		t.Logf("%s %s\n    %s", tool, raw, line)
		if r.IsError {
			t.Errorf("%s: %s", tool, r.Text)
		}
		return line
	}
}

// onWindow is the arguments of a call on one window.
func onWindow(pid int, window uint32, args map[string]any) map[string]any {
	args["app"], args["window"], args["screenshot"] = fmt.Sprint(pid), fmt.Sprint(window), false
	return args
}

func neverInFront(t *testing.T, fronts []frontSpan, windows ...uint32) {
	t.Helper()
	for _, f := range fronts {
		for _, w := range windows {
			if f.window == uintptr(w) {
				t.Errorf("window %d came forward for %v, %v into the work", w, f.lasted, f.at)
			}
		}
	}
}

// brieflyInFront lets the windows come forward for a tenth of a second when the user's is
// back right after: File Explorer did for 21 ms at a paste, Chrome for 37 to 52 ms at a
// click with Ctrl (2026-12-13).
func brieflyInFront(t *testing.T, fronts []frontSpan, user uint32, windows ...uint32) {
	t.Helper()
	inFrontFor(t, 100*time.Millisecond, fronts, user, windows...)
}

// inFrontFor is brieflyInFront with the time that is brief.
func inFrontFor(t *testing.T, brief time.Duration, fronts []frontSpan, user uint32, windows ...uint32) {
	t.Helper()
	for i, f := range fronts {
		back := i+1 < len(fronts) && fronts[i+1].window == uintptr(user)
		if i+2 < len(fronts) && fronts[i+1].window == 0 {
			back = fronts[i+2].window == uintptr(user) && fronts[i+2].started.Sub(f.started) <= brief
		}
		if f.lasted <= brief && back {
			continue
		}
		neverInFront(t, []frontSpan{f}, windows...)
	}
}

// startTyping types words over and over with real keys, as a user does who does not look at
// the screen, while one of the app's windows is in front. The end tells what was typed.
func startTyping(pid int, words string) (end func() string) {
	type input struct {
		kind     uint32
		_        uint32
		vk, scan uint16
		flags    uint32
		_        [24]byte
	}
	send := windows.NewLazySystemDLL("user32.dll").NewProc("SendInput")
	quit, done := make(chan bool), make(chan string)
	go func() {
		typed := ""
		for i := 0; ; i++ {
			select {
			case <-quit:
				done <- typed
				return
			case <-time.After(90 * time.Millisecond):
			}
			if platform.FrontmostPID() != pid {
				continue
			}
			c := words[i%len(words)]
			const keyboard, unicode, up = 1, 4, 2
			events := [2]input{{kind: keyboard, scan: uint16(c), flags: unicode}, {kind: keyboard, scan: uint16(c), flags: unicode | up}}
			send.Call(2, uintptr(unsafe.Pointer(&events[0])), unsafe.Sizeof(events[0]))
			typed += string(c)
		}
	}()
	return func() string { close(quit); return <-done }
}

func within(d time.Duration, ok func() bool) bool {
	for end := time.Now().Add(d); ; time.Sleep(100 * time.Millisecond) {
		if ok() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

type frontSpan struct {
	window     uintptr
	started    time.Time
	at, lasted time.Duration
}

// watchFront looks at which window is in front, again and again until stop: the system's
// messages about it also come when a window was only made active in its own program.
func watchFront() (*[]frontSpan, func()) {
	spans := &[]frontSpan{}
	quit, done := make(chan bool), make(chan bool)
	go func() {
		defer close(done)
		start := time.Now()
		for {
			h, observed := uintptr(windows.GetForegroundWindow()), time.Now()
			now := observed.Sub(start)
			if n := len(*spans); n == 0 || (*spans)[n-1].window != h {
				*spans = append(*spans, frontSpan{window: h, started: observed, at: now})
			} else {
				(*spans)[n-1].lasted = now - (*spans)[n-1].at
			}
			select {
			case <-quit:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	stopped := false
	return spans, func() {
		if !stopped {
			stopped = true
			close(quit)
			<-done
		}
	}
}
