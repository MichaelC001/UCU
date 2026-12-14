package engine

import (
	"testing"

	"ucu/internal/platform"
)

// Chrome's accessibility action turned Ctrl-click on an ARIA option into a plain click,
// replacing the selection after the page's delayed update (2026-12-13).
func TestChromeBackgroundModifiedSelection(t *testing.T) {
	_, call := testEngine(t)
	front := startForm(t)
	web := startChromeAt(t, "/modifier-selection")
	bringFront(t, front.pid, front.window)
	spans, stop := watchFront()
	defer stop()
	x, y := platform.MouseLocation()

	click := func(name, modifier string) {
		t.Helper()
		call("click", onWindow(web.pid, web.agent, map[string]any{"target": name, "modifiers": modifier}))
	}
	want := func(event, value string) {
		t.Helper()
		if got := web.events.last("Agent", event, value); got != value {
			web.events.Lock()
			defer web.events.Unlock()
			t.Errorf("%s: got %q, want %q; page events: %v", event, got, value, web.events.all)
		}
	}

	click("Cream", "ctrl")
	want("native-state", "Amber+Cream")
	want("native", "Amber+Cream")
	click("Cream", "ctrl")
	want("native-state", "Amber")
	want("native", "Amber")
	click("Blue", "ctrl")
	want("click", "Blue|ctrl")
	want("selection", "Red+Blue")
	click("Green", "shift")
	want("click", "Green|shift")
	want("selection", "Red+Green+Blue")

	stop()
	brieflyInFront(t, *spans, front.window, web.agent)
	if nowX, nowY := platform.MouseLocation(); nowX != x || nowY != y {
		t.Error("the real pointer moved")
	}
}
