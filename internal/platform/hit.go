//go:build darwin

package platform

/*
#include "bridge.h"
*/
import "C"

import "os"

// windowAt is a window on screen at a point, as the window server lists them, front to back.
type windowAt struct {
	ID         uint32  `json:"id"`
	PID        int     `json:"pid"`
	Level      int     `json:"level"`
	Alpha      float64 `json:"alpha"`
	X, Y, W, H float64
}

func windowsAt(x, y float64) []windowAt {
	var out []windowAt
	_ = decode(C.ucu_windows_at(C.double(x), C.double(y)), &out)
	return out
}

// WindowAt is the window a click at a global point lands on, or 0, by the same rule as
// WindowOwnerAt.
func WindowAt(x, y float64) uint32 {
	screens, _ := Screens()
	w, _ := front(windowsAt(x, y), screens, os.Getpid())
	return w.ID
}

// WindowOwnerAt returns the pid owning the window a click at a global point lands on, or 0.
// It goes by the window list, not the system's hit test, which on macOS 27 names
// Notification Center over every app on the main display.
func WindowOwnerAt(x, y float64) int {
	screens, _ := Screens()
	w, _ := front(windowsAt(x, y), screens, os.Getpid())
	return w.PID
}

// overlayLevel is the Dock's window level; app windows stay below it.
const overlayLevel = 20

// cursorLevel is that of the window the system draws the pointer in (kCGCursorWindowLevel),
// which is under every real click once the pointer has moved there (macOS 27.2, 2026-12-14).
const cursorLevel = 2147483630

// draggingLevel is kCGDraggingWindowLevel, the floating drag preview under the pointer
// during a system drag-and-drop.
const draggingLevel = 500

// PointOnDesktop reports whether a real drop at a global point lands on the bare desktop
// rather than an application window covering it.
func PointOnDesktop(x, y float64) bool { return WindowAt(x, y) == 0 }

// front is the window a click at a point lands on, among the windows there (front to back).
// Passed over are ucu's own and fully transparent windows, the pointer's, drag previews,
// and the system's display-wide overlays: the Dock and Notification Center each keep a window
// as large as the display above every app, which the pointer goes through. Any other window
// counts, though it may let the pointer through: a real click is then refused rather than
// sent where it is not meant. ok is false when no window is there.
func front(ws []windowAt, screens []Screen, self int) (windowAt, bool) {
	for _, w := range ws {
		if w.PID == self || w.Alpha <= 0 || w.Level == cursorLevel || w.Level == draggingLevel || w.Level >= overlayLevel && coversScreen(w, screens) {
			continue
		}
		return w, true
	}
	return windowAt{}, false
}

func coversScreen(w windowAt, screens []Screen) bool {
	for _, s := range screens {
		if w.X <= s.X && w.Y <= s.Y && w.X+w.W >= s.X+s.W && w.Y+w.H >= s.Y+s.H {
			return true
		}
	}
	return false
}
