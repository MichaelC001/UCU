//go:build darwin

package platform

import (
	"math"
	"testing"
)

func TestPermissionGuideDockFrame(t *testing.T) {
	// Primary display 1440x900; visibleFrame (0, 60, 1440, 815) (60 pt Dock at bottom, 25 pt menu bar).
	const (
		vx, vy, vw, vh = 0, 60, 1440, 815
		primaryH       = 900
		panelW, panelH = 384, 118
	)
	check := func(name string, x, y, w, h, wx, wy, ww, wh float64) {
		t.Helper()
		if math.Abs(x-wx) > 1 || math.Abs(y-wy) > 1 || math.Abs(w-ww) > 1 || math.Abs(h-wh) > 1 {
			t.Errorf("%s: got (%.0f, %.0f, %.0f, %.0f), want (%.0f, %.0f, %.0f, %.0f)",
				name, x, y, w, h, wx, wy, ww, wh)
		}
	}

	// 1. Standard System Settings window (width 715 -> clamped to 480, docked 8 pt below).
	x, y, w, h := guideDockFrame(360, 100, 715, 500, panelW, panelH, vx, vy, vw, vh, primaryH)
	check("docked below wide settings", x, y, w, h, 478, 174, 480, 118)

	// 2. Narrow window (width 300 -> clamped up to 340).
	x, y, w, h = guideDockFrame(500, 120, 300, 400, panelW, panelH, vx, vy, vw, vh, primaryH)
	check("clamped min width 340", x, y, w, h, 480, 254, 340, 118)

	// 3. System Settings near bottom edge -> flips 8 pt above.
	x, y, w, h = guideDockFrame(400, 340, 420, 480, panelW, panelH, vx, vy, vw, vh, primaryH)
	check("flip above near bottom", x, y, w, h, 400, 568, 420, 118)

	// 4. Clamped horizontally when Settings is pushed past right edge.
	x, y, w, h = guideDockFrame(1250, 100, 400, 400, panelW, panelH, vx, vy, vw, vh, primaryH)
	check("clamped inside right edge", x, y, w, h, 1028, 274, 400, 118)

	// 5. System Settings absent (empty rect) -> bottom-right corner fallback.
	x, y, w, h = guideDockFrame(0, 0, 0, 0, panelW, panelH, vx, vy, vw, vh, primaryH)
	check("corner fallback", x, y, w, h, 1036, 80, 384, 118)
}
