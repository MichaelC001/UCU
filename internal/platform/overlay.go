//go:build darwin

package platform

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

// The overlay runs on the AppKit main loop; these calls are safe from any goroutine.

// OverlayStart prepares the cursor overlay.
func OverlayStart() { C.ucu_overlay_start() }

// OverlayMove glides a session's cursor to a global point, stacked right above window
// wid (0: above all windows), and blocks until it lands (or the timeout passes).
func OverlayMove(session string, x, y float64, timeoutMS int, wid uint32) bool {
	s, fs := cstr(session)
	defer fs()
	return C.ucu_overlay_move(s, C.double(x), C.double(y), C.int(timeoutMS), C.uint32_t(wid)) != 0
}

// OverlayClick plays the press and ripple at the cursor.
func OverlayClick(session string) {
	s, fs := cstr(session)
	defer fs()
	C.ucu_overlay_click(s)
}

// OverlayPress has the cursor follow a press from where it is: pressed at the first point,
// along the others at their times, let go up seconds after it starts. It returns at once.
func OverlayPress(session string, pts []PathPoint, up float64) {
	if len(pts) == 0 {
		return
	}
	s, fs := cstr(session)
	defer fs()
	xs, ys, ts := cPath(pts)
	C.ucu_overlay_press(s, &xs[0], &ys[0], &ts[0], C.int(len(pts)), C.double(up))
}

// OverlayFail shakes the cursor.
func OverlayFail(session string) {
	s, fs := cstr(session)
	defer fs()
	C.ucu_overlay_fail(s)
}

// OverlayEnd is for a session that has ended: its cursor fades out, then the cursor's
// window is closed, and the session's color is forgotten.
func OverlayEnd(session string) {
	s, fs := cstr(session)
	defer fs()
	C.ucu_overlay_end(s)
}

// OverlayColor is the hue and saturation (0–1) of the fog a session's cursor shows. A
// session gets its color on first use, so asking before its cursor appears fixes it.
// It waits for the AppKit main loop.
func OverlayColor(session string) (hue, saturation float64) {
	s, fs := cstr(session)
	defer fs()
	var h, sat C.double
	C.ucu_overlay_color(s, &h, &sat)
	return float64(h), float64(sat)
}
