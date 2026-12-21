package engine

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"ucu/internal/platform"
)

type desktopArgs struct {
	Display           int    `json:"display"`
	Screenshot        *bool  `json:"screenshot"`
	ScreenshotFormat  string `json:"screenshot_format"`
	ScreenshotQuality int    `json:"screenshot_quality"`
}

// getDesktopState shows one display plus the desktop's own controls: menu bar status
// items, Dock items and the front app's menu titles; on Windows the taskbar's buttons and
// its notification area's icons.
func (e *Engine) getDesktopState(a desktopArgs) Result {
	screens, err := platform.Screens()
	if err != nil || a.Display < 0 || a.Display >= len(screens) {
		return errorResult("display must be 0..%d", len(screens)-1)
	}
	items, err := platform.DesktopSnapshot()
	if err != nil {
		return errorResult("%v", err)
	}
	d := screens[a.Display]
	view := NewView(d.X, d.Y, d.W, d.H)
	pw, ph := view.PixelSize()

	var b strings.Builder
	b.WriteString("Displays:")
	unit := "pt"
	if runtime.GOOS == "windows" {
		unit = "px" // Windows counts the monitors' own pixels
	}
	for i, s := range screens {
		fmt.Fprintf(&b, " %d = %dx%d %s at %d,%d;", i, int(s.W), int(s.H), unit, int(s.X), int(s.Y))
	}
	var r Result
	shot := false
	if a.Screenshot == nil || *a.Screenshot {
		png, err := platform.CaptureDisplay(a.Display, pw, ph)
		if err != nil {
			fmt.Fprintf(&b, "\nNo screenshot: %v", err)
		} else {
			r.Images, shot = [][]byte{e.encodeOutputImage(png, a.ScreenshotFormat, a.ScreenshotQuality)}, true
			fmt.Fprintf(&b, "\nScreenshot of display %d: %dx%d px; @x,y below are pixels in it (items on other displays have none).", a.Display, pw, ph)
		}
	}
	if !shot {
		fmt.Fprintf(&b, "\n@x,y below are pixels of a %dx%d px screenshot of display %d (items on other displays have none).", pw, ph, a.Display)
	}
	sections := []struct{ key, title string }{
		{"menu", "Front app menu (use invoke_menu with that app for commands)"},
		{"status", "Menu bar status items"},
		{"dock", "Dock"},
	}
	if runtime.GOOS == "windows" {
		sections = sections[1:]
		sections[0].title = "Notification area (hidden icons only while their flyout, opened from the taskbar, is open)"
		sections[1].title = "Taskbar"
		if slices.ContainsFunc(items, func(it platform.DesktopItem) bool { return it.Kind == "notice" }) {
			sections = append(sections, struct{ key, title string }{"notice", "Notifications shown now"})
		}
	}
	for _, kind := range sections {
		longest := 60
		if kind.key == "notice" {
			longest = 500 // a notification's name is all it says
		}
		fmt.Fprintf(&b, "\n%s:\n", kind.title)
		for _, it := range items {
			if it.Kind != kind.key {
				continue
			}
			fmt.Fprintf(&b, "  %d %s", it.ID, strconv.Quote(clip(it.Label, longest)))
			if it.App != "" {
				fmt.Fprintf(&b, " (%s)", it.App)
			}
			if it.Lit {
				b.WriteString(" [lit: it wants the user's attention, as for a new message]")
			}
			cx, cy := it.X+it.W/2, it.Y+it.H/2
			if cx >= d.X && cx < d.X+d.W && cy >= d.Y && cy < d.Y+d.H {
				px, py := view.ToPixel(cx, cy)
				fmt.Fprintf(&b, " @%d,%d", px, py)
			}
			b.WriteByte('\n')
		}
	}
	b.WriteString("Desktop items open menus or switch apps, which takes keyboard focus: click them with app=\"desktop\", the element id and allow_focus_change=true.\n")
	if runtime.GOOS == "windows" {
		b.WriteString("A flyout or menu an icon opens is read with get_app_state on the program that shows it. Notifications are listed while they show; the clock opens the notification center.\n")
	}
	r.Text = b.String()
	return r
}

func isDesktop(app string) bool { return strings.EqualFold(strings.TrimSpace(app), "desktop") }

// desktopPress presses a desktop item. It changes focus (a menu opens or an app comes
// forward), so it needs explicit permission and waits until the user pauses.
func (e *Engine) desktopPress(session string, id int, action string, allow bool) Result {
	if !allow {
		return errorResult("desktop items take keyboard focus when used; pass allow_focus_change=true to proceed")
	}
	n, err := platform.AXInfo(0, 0, id)
	if err != nil {
		return errorResult("%v; call get_desktop_state again", err)
	}
	if err := platform.AdminHoldsInput(); err != nil {
		return errorResult("%v", err)
	}
	if err := e.waitUserIdle(); err != nil {
		return errorResult("%v", err)
	}
	if err := platform.AdminHoldsInput(); err != nil {
		return errorResult("%v", err)
	}
	e.moveCursor(session, n.X+n.W/2, n.Y+n.H/2, 0) // menu bar and Dock: above all windows
	if action == "" {
		action = "AXPress"
	}
	before, front := appsNow(), platform.FrontmostPID()
	took, err := performed(axPerform((target{ended: e.ended}).input(), id, action))
	if err != nil {
		e.cursorFail(session)
		return errorResult("%v", err)
	}
	e.cursorClick(session)
	settle()
	note := fmt.Sprintf("Pressed desktop item %d %q%s.", id, n.Label, took)
	for pid, a := range appsNow() {
		if _, was := before[pid]; !was || pid != front && pid == platform.FrontmostPID() {
			note += fmt.Sprintf(" %s shows now: get_app_state app=\"%d\" reads it.", a.Name, pid)
		}
	}
	return Result{Text: note + " A menu it opened is listed by get_app_state on its app; call get_desktop_state to look again."}
}

func appsNow() map[int]platform.App {
	out := map[int]platform.App{}
	apps, _ := platform.Apps()
	for _, a := range apps {
		out[a.PID] = a
	}
	return out
}

var userIdle = platform.UserIdleSeconds // a variable for tests

// waitUserIdle waits until there has been no keyboard or mouse input anywhere for a
// second, before an action that takes focus away from whatever the user is doing.
func (e *Engine) waitUserIdle() error {
	deadline := time.Now().Add(5 * time.Second)
	for userIdle() < 1.0 {
		if err := e.ended(); err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return errors.New("the user is typing or using the mouse; this action takes focus, so it waits for a pause. Retry shortly")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := wordFinished(keyboardPID(), deadline); err != nil {
		return err
	}
	return e.ended()
}
