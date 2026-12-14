package platform

import (
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"ucu/test/windows/chat/chatwindow"
)

// In WeChat 12 of 38 ctrl+a came without Ctrl: the old text stayed and went out with the
// next message. None of four emoji arrived, and the result said all had (2026-12-12). The
// window here takes input as the Qt that WeChat is built on.
func TestQtWindowGetsChordsAndEmoji(t *testing.T) {
	type event struct {
		name   string
		fields map[string]any
	}
	events := make(chan event, 1000)
	go func() {
		runtime.LockOSThread()
		chatwindow.RunBehind(func(name string, fields map[string]any) { events <- event{name, fields} })
	}()
	ready := (<-events).fields["hwnd"].(uintptr)
	defer func() {
		clearFlash(hwnd(ready))
		postMessage(hwnd(ready), wmClose, 0, 0)
		time.Sleep(200 * time.Millisecond)
	}()
	input := func() (last string) { // what is in the box once no more comes
		for {
			select {
			case e := <-events:
				if s, ok := e.fields["input"].(string); ok {
					last = s
				}
			case <-time.After(300 * time.Millisecond):
				return last
			}
		}
	}
	pid := os.Getpid()
	press := func(key int, flags uint64) {
		to, err := PrepareKey(pid, false)
		if err != nil {
			t.Fatal(err)
		}
		KeyEvent(to, key, flags, true)
		KeyEvent(to, key, flags, false)
	}
	chat := hwnd(ready)
	_, thread := chat.pidTID()
	before := foregroundWindow()
	initial, ok := threadInfo(thread)
	if !ok || before == chat || initial.hwndFocus != 0 {
		t.Fatal("the test window must start behind the foreground and without focus")
	}
	stop, watched := make(chan struct{}), make(chan bool, 1)
	go func() {
		stable := true
		ticker := time.NewTicker(2 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				state, ok := threadInfo(thread)
				stable = stable && ok && foregroundWindow() == before &&
					state.hwndFocus == initial.hwndFocus && state.hwndActive == initial.hwndActive
			case <-stop:
				watched <- stable
				return
			}
		}
	}()
	typeForTest(t, pid, "你好😀\u2028草莓🍓 ✅")
	got := input()
	close(stop)
	stable := <-watched
	final, ok := threadInfo(thread)
	if got != "你好😀\n草莓🍓 ✅" {
		t.Errorf("typed text arrived as %q", got)
	}
	if !stable || !ok || foregroundWindow() != before ||
		final.hwndFocus != initial.hwndFocus || final.hwndActive != initial.hwndActive {
		t.Error("typing changed the system foreground, chat focus or active window")
	}
	for i := range 20 {
		press('A', FlagControl)
		press(0x2E, 0) // Delete
		if got := input(); got != "" {
			t.Fatalf("round %d: ctrl+a selected nothing, %q is left", i+1, got)
		}
		typeForTest(t, pid, "abc")
	}
}

// A message had come and lit WeChat's taskbar button, the only sign of it in sight, before
// UCU worked in the window. What UCU's input lights itself it puts out, also across a
// restart; real news stays lit across UCU's input and across a restart.
func TestTaskbarButtonLitByNewsStays(t *testing.T) {
	t.Setenv("UCU_HOME", t.TempDir())
	overlayDo(watchTaskButtons)
	<-taskButtonsReady
	events := make(chan map[string]any, 1000)
	go func() {
		runtime.LockOSThread()
		chatwindow.Run(func(_ string, fields map[string]any) { events <- fields }, 0)
	}()
	h := hwnd((<-events)["hwnd"].(uintptr))
	defer func() {
		clearFlash(h)
		postMessage(h, wmClose, 0, 0)
		time.Sleep(200 * time.Millisecond)
		taskButtons.Lock()
		delete(taskButtons.of, h)
		taskButtons.Unlock()
	}()
	time.Sleep(time.Second) // the taskbar shows its button
	button := func() (news, putOut bool) {
		taskButtons.Lock()
		defer taskButtons.Unlock()
		b := taskButtonOf(h)
		return b.news, !b.stopped.IsZero()
	}
	lit := func() bool {
		items, err := DesktopSnapshot()
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(items, func(it DesktopItem) bool { return it.Lit && buttonOf(it.Label, h) })
	}

	// Only a window that may not come forward has its button lit. This one belongs to the test's
	// own program, which Windows let come forward at the first key (2026-12-14).
	behind := func(when string) {
		t.Helper()
		if foregroundWindow().rootOwner() == h {
			t.Fatalf("%s: the window is in front, where no button is lit: run the test from another window", when)
		}
	}
	behind("before any input")
	procAllowSetForegroundWindow.Call(uintptr(settledForeground().pid()))
	if !lockFront() {
		t.Log("the window in front could not be held there")
	}
	defer unlockFront()

	const dark = 4 * time.Second // the taskbar ends the blink it is in first, about 3 s
	typeForTest(t, os.Getpid(), "你好")
	time.Sleep(dark)
	behind("after the first text")
	if news, putOut := button(); news || !putOut {
		t.Fatalf("after UCU's own input: taken for news %v, put out %v", news, putOut)
	}
	if lit() {
		t.Error("the button UCU's input lit is still lit")
	}

	// Simulate a restart right after UCU's input lit the button, before putOut ran. Left
	// alone, such a button is dark again after its blinks (measured: 7 s later).
	typeForTest(t, os.Getpid(), "重启")
	time.Sleep(100 * time.Millisecond)
	taskButtons.Lock()
	if b := taskButtons.of[h]; b != nil && b.out != nil {
		b.out.Stop()
	}
	taskButtons.of = map[hwnd]*taskButton{}
	taskButtons.Unlock()
	newsAtStart()
	time.Sleep(dark)
	if news, _ := button(); news || lit() {
		t.Fatalf("after restart with a button UCU lit: news %v, lit %v", news, lit())
	}

	chatwindow.News()
	time.Sleep(time.Second)
	if news, _ := button(); !news || !lit() {
		t.Fatalf("after a new message: news %v, lit %v", news, lit())
	}
	taskButtons.Lock()
	taskButtonOf(h).stopped = time.Time{}
	taskButtons.Unlock()
	typeForTest(t, os.Getpid(), "在的")
	time.Sleep(7 * time.Second) // until it has blinked its last
	if news, putOut := button(); !news || putOut || !lit() {
		t.Errorf("UCU's input after a new message: news %v, put out %v, lit %v", news, putOut, lit())
	}

	// Simulate a restart while real news is lit: it must still be known as news and stay lit.
	taskButtons.Lock()
	taskButtons.of = map[hwnd]*taskButton{}
	taskButtons.Unlock()
	newsAtStart()
	// In the dark half of a blink there is nothing to see, and the next blink tells (the second
	// of two runs of round 57, 110 ms later).
	known := false
	for until := time.Now().Add(3 * time.Second); !known && time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		news, _ := button()
		known = news && lit()
	}
	if news, _ := button(); !known {
		t.Errorf("after restart with real news: news %v, lit %v", news, lit())
	}
}

// Windows 11 Notepad scrolls tabs out of view when the tab strip overflows. Offscreen tabs
// are still listed when UI Automation exposes them, and any virtualized tabs the app leaves
// out are accounted for in Unlisted.
func TestNotepadTabsWhenNarrow(t *testing.T) {
	var np hwnd
	for _, h := range enumWindows() {
		if appWindow(h) && strings.EqualFold(h.class(), "Notepad") && !h.iconic() {
			np = h
			break
		}
	}
	if np == 0 {
		t.Skip("Notepad is not open")
	}
	pid := ownerPID(np)
	countTabs := func(snap *Snapshot) (listed, unlisted int) {
		for _, n := range snap.Nodes {
			if n.Role == "AXTab" {
				listed++
				if n.W <= 0 || n.X < snap.X || n.X+n.W > snap.X+snap.W {
					t.Logf("out of sight: %.0f,%.0f %.0fx%.0f, actions %v", n.X, n.Y, n.W, n.H, n.Actions)
				}
			}
			if n.Unlisted > 0 {
				unlisted += n.Unlisted
			}
		}
		return listed, unlisted
	}
	before, err := AXSnapshot(pid, uint32(np), 400, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	origListed, origUnlisted := countTabs(before)
	origTotal := origListed + origUnlisted
	t.Logf("before resize (%.0fx%.0f): listed=%d unlisted=%d", before.W, before.H, origListed, origUnlisted)
	if origTotal < 2 {
		t.Skip("Notepad has fewer than 2 tabs open")
	}
	if zoomed, _, _ := procIsZoomed.Call(uintptr(np)); zoomed != 0 {
		t.Skip("Notepad is maximized; not resizing")
	}
	if before.W > 700 {
		origW, origH := before.W, before.H
		defer func() {
			_ = AXWindow(pid, uint32(np), "resize", 0, 0, origW, origH)
		}()
		if err := AXWindow(pid, uint32(np), "resize", 0, 0, 650, origH); err != nil {
			t.Fatalf("resize narrower: %v", err)
		}
		time.Sleep(500 * time.Millisecond)
		narrow, err := AXSnapshot(pid, uint32(np), 400, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		listed, unlisted := countTabs(narrow)
		t.Logf("narrow (%.0fx%.0f): listed=%d unlisted=%d (expected total %d)", narrow.W, narrow.H, listed, unlisted, origTotal)
		if listed+unlisted != origTotal {
			t.Errorf("narrow Notepad accounted for %d listed + %d unlisted = %d tabs, want %d", listed, unlisted, listed+unlisted, origTotal)
		}
	}
}

func typeForTest(t *testing.T, pid int, s string) {
	t.Helper()
	to, err := PrepareKey(pid, true)
	if err != nil {
		t.Fatal(err)
	}
	UnicodeEvent(to, s)
}
