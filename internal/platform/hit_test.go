//go:build darwin

package platform

import "testing"

// Window lists at one point, front to back, as macOS 27 shows them: Notification Center and
// the Dock each keep a window as large as the display, over every app, that the pointer
// passes through.
const (
	ourPID     = 10
	centerPID  = 20 // Notification Center
	dockPID    = 30
	wechatPID  = 40 // never reached through accessibility
	editorPID  = 50
	dialogsPID = 60
)

var (
	display      = Screen{X: 0, Y: 0, W: 1512, H: 982}
	centerWindow = windowAt{ID: 1, PID: centerPID, Level: 23, Alpha: 1, W: 1512, H: 982}
	dockWindow   = windowAt{ID: 2, PID: dockPID, Level: 20, Alpha: 1, W: 1512, H: 982}
	dockTiles    = windowAt{ID: 8, PID: dockPID, Level: 20, Alpha: 1, X: 300, Y: 900, W: 900, H: 82}
	wechatWindow = windowAt{ID: 3, PID: wechatPID, Level: 0, Alpha: 1}
	editorWindow = windowAt{ID: 4, PID: editorPID, Level: 0, Alpha: 1}
	cursorWindow = windowAt{ID: 5, PID: ourPID, Level: 0, Alpha: 1}
	pointer      = windowAt{ID: 9, PID: 70, Level: cursorLevel, Alpha: 1, W: 28, H: 40}   // the window server's
	dragImage    = windowAt{ID: 10, PID: 70, Level: draggingLevel, Alpha: 1, W: 64, H: 64} // floating drag preview
	dialogWindow = windowAt{ID: 6, PID: dialogsPID, Level: 8, Alpha: 1}
)

func TestFrontPassesOverDisplayWideWindows(t *testing.T) {
	for _, c := range []struct {
		name string
		ws   []windowAt
		want int
	}{
		{"under Notification Center", []windowAt{centerWindow, wechatWindow}, wechatPID},
		{"under the Dock and Notification Center", []windowAt{centerWindow, dockWindow, wechatWindow}, wechatPID},
		{"under ucu's cursor", []windowAt{cursorWindow, editorWindow}, editorPID},
		{"with the pointer there", []windowAt{pointer, centerWindow, editorWindow}, editorPID},
		{"under a drag preview", []windowAt{pointer, dragImage, editorWindow}, editorPID},
		{"covered by another app", []windowAt{centerWindow, editorWindow, wechatWindow}, editorPID},
		{"under the Dock's own tiles", []windowAt{centerWindow, dockTiles, editorWindow}, dockPID},
		{"under another app's panel", []windowAt{dialogWindow, editorWindow}, dialogsPID},
		{"no window there", []windowAt{centerWindow, dockWindow}, 0},
	} {
		if w, _ := front(c.ws, []Screen{display}, ourPID); w.PID != c.want {
			t.Errorf("%s: %d, want %d", c.name, w.PID, c.want)
		}
	}
}

// A password is typed only where the dialog's own window takes the click.
func TestDialogTakesPoint(t *testing.T) {
	floating := windowAt{ID: 7, PID: editorPID, Level: 10, Alpha: 1, X: 600, Y: 400, W: 320, H: 180}
	for _, c := range []struct {
		name string
		ws   []windowAt
		want bool
	}{
		{"under the Dock and Notification Center", []windowAt{centerWindow, dockWindow, dialogWindow, editorWindow}, true},
		{"under ucu's cursor", []windowAt{cursorWindow, dialogWindow}, true},
		{"with the pointer there", []windowAt{pointer, dialogWindow}, true},
		{"under the Dock's own tiles", []windowAt{centerWindow, dockTiles, dialogWindow}, false},
		{"under another app's floating window", []windowAt{floating, dialogWindow}, false},
		{"covered at its level", []windowAt{{ID: 9, PID: editorPID, Level: 8, Alpha: 1}, dialogWindow}, false},
		{"not at the point", []windowAt{centerWindow, editorWindow}, false},
	} {
		w, ok := front(c.ws, []Screen{display}, ourPID)
		if got := ok && w.ID == dialogWindow.ID; got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
