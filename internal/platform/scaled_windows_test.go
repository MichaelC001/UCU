package platform

import (
	"bufio"
	"encoding/json"
	"fmt"
	"image/color"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"ucu/test/windows/scaledwindow"
)

const scaledMode = "UCU_TEST_SCALED"

// TestScaledWindowRole is the app of the test below, in a process of its own: Windows converts
// between processes.
func TestScaledWindowRole(t *testing.T) {
	app, child, _ := strings.Cut(os.Getenv(scaledMode), " ")
	mode, err := strconv.ParseInt(app, 10, 64)
	if err != nil {
		t.Skip("started by TestPointerInAppsThatDoNotKnowTheScale")
	}
	inside, err := strconv.ParseInt(child, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	out := json.NewEncoder(os.Stdout)
	scaledwindow.Run(scaledwindow.Awareness(mode), scaledwindow.Awareness(inside), func(event string, fields map[string]any) {
		fields["event"] = event
		out.Encode(fields)
	})
}

// On a monitor at 200%, an app that does not know the scale got double clicks, right clicks and
// drags at half the place: row 4 opened for row 8, and a slider did not move (2026-12-14). Every
// kind of app gets all that UCU posts at a point where it was meant to be, and its picture,
// which points are taken from, is of its whole window.
func TestPointerInAppsThatDoNotKnowTheScale(t *testing.T) {
	for _, m := range []struct {
		name          string
		app, children scaledwindow.Awareness
	}{
		{"unaware", scaledwindow.Unaware, scaledwindow.Unaware},
		{"system aware", scaledwindow.SystemAware, scaledwindow.SystemAware},
		{"per monitor", scaledwindow.PerMonitor, scaledwindow.PerMonitor},
		{"per monitor v2", scaledwindow.PerMonitorV2, scaledwindow.PerMonitorV2},
		{"scaled by GDI", scaledwindow.GDIScaled, scaledwindow.GDIScaled},
		{"unaware parts in an aware window", scaledwindow.PerMonitorV2, scaledwindow.Unaware},
	} {
		t.Run(m.name, func(t *testing.T) { testScaled(t, m.app, m.children) })
	}
}

type scaledEvent struct {
	Event, In, Message string
	X, Y, Row, At      int
	Ready              scaledwindow.Ready
}

func testScaled(t *testing.T, app, children scaledwindow.Awareness) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestScaledWindowRole$")
	cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d %d", scaledMode, int64(app), int64(children)))
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	events := make(chan scaledEvent, 1000)
	go func() {
		defer close(events)
		for lines := bufio.NewScanner(pipe); lines.Scan(); {
			var e scaledEvent
			if json.Unmarshal(lines.Bytes(), &e) == nil {
				events <- e
			}
		}
	}()
	first, ok := <-events
	defer func() {
		postMessage(hwnd(first.Ready.HWND), wmClose, 0, 0)
		kill := time.AfterFunc(3*time.Second, func() { cmd.Process.Kill() })
		for range events {
		}
		cmd.Wait()
		kill.Stop()
	}()
	if !ok || first.Event != "ready" {
		t.Fatalf("no window: %+v", first)
	}
	time.Sleep(300 * time.Millisecond)
	top, parts := hwnd(first.Ready.HWND), map[string]scaledwindow.Part{}
	for _, p := range first.Ready.Parts {
		parts[p.Name] = p
	}
	t.Logf("the window draws at %d dpi, its monitor at %.0f", first.Ready.DPI, 96*monitorScale(top))
	target := Target{PID: cmd.Process.Pid, Window: uint32(top)}

	// at is where a point of a part, in the part's own units, is on the screen.
	at := func(in string, x, y float64) (gx, gy float64) {
		p := parts[in]
		var r rect
		var o point
		user32.NewProc("GetClientRect").Call(p.HWND, uintptr(unsafe.Pointer(&r)))
		procClientToScreen.Call(p.HWND, uintptr(unsafe.Pointer(&o)))
		return float64(o.X) + x*float64(r.Right)/float64(p.W), float64(o.Y) + y*float64(r.Bottom)/float64(p.H)
	}
	got := func() (all []scaledEvent) {
		for {
			select {
			case e, ok := <-events:
				if !ok {
					t.Fatal("the window is gone")
				}
				all = append(all, e)
			case <-time.After(300 * time.Millisecond):
				return all
			}
		}
	}
	arrived := func(what, in string, x, y float64, messages ...string) {
		t.Helper()
		seen := map[string]bool{}
		for _, e := range got() {
			if e.Event != "mouse" {
				continue
			}
			seen[e.Message] = true
			if e.In != in || math.Abs(float64(e.X)-x) > 1.5 || math.Abs(float64(e.Y)-y) > 1.5 {
				t.Errorf("%s: %s arrived in %s at %d,%d, not in %s at %.0f,%.0f", what, e.Message, e.In, e.X, e.Y, in, x, y)
			}
		}
		for _, m := range messages {
			if !seen[m] {
				t.Errorf("%s: %s did not arrive", what, m)
			}
		}
	}
	do := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	got()

	// Its picture as it draws itself, which is all there is of a window the system's capture
	// refuses, a message box or this one: each part's color is where the screen has the part.
	wr, fr := top.rect(), top.frame()
	crop := rect{fr.Left - wr.Left, fr.Top - wr.Top, fr.Right - wr.Left, fr.Bottom - wr.Top}
	mx, my := at("inner", float64(parts["inner"].W)/2, float64(parts["inner"].H)/2)
	cx, cy := at("canvas", float64(parts["canvas"].W)*0.9, float64(parts["canvas"].H)*0.9)
	screen, _, _ := procGetDC.Call(0)
	printed, err := printedPicture(screen, top, wr.Right-wr.Left, wr.Bottom-wr.Top, crop, 0, 0)
	procReleaseDC.Call(0, screen)
	do("printed picture", err)
	if printed == nil {
		t.Fatal("the window did not draw itself")
	}
	for _, p := range []struct {
		in    string
		x, y  float64
		color uintptr // the system color its class is filled with
	}{{"inner", mx, my, 13 /* COLOR_HIGHLIGHT */}, {"canvas", cx, cy, 5 /* COLOR_WINDOW */}} {
		c, _, _ := user32.NewProc("GetSysColor").Call(p.color)
		want := color.NRGBA{uint8(c), uint8(c >> 8), uint8(c >> 16), 255}
		if got := printed.NRGBAAt(int(p.x)-int(fr.Left), int(p.y)-int(fr.Top)); got != want {
			t.Errorf("%s is %v in the window's picture, not %v", p.in, got, want)
		}
	}

	// The windows the app draws itself, one in the other.
	for _, in := range []string{"canvas", "inner"} {
		p := parts[in]
		x, y := math.Round(float64(p.W)*0.9), math.Round(float64(p.H)*0.85)
		gx, gy := at(in, x, y)
		do("click", Click(target, gx, gy, 0, 1, false, false))
		arrived("a click", in, x, y, "left down", "left up")
		do("double click", Click(target, gx, gy, 0, 2, false, false))
		arrived("a double click", in, x, y, "left double", "left up")
		do("right click", Click(target, gx, gy, 1, 1, false, false))
		arrived("a right click", in, x, y, "right down", "right up")
		do("long press", Press(target, []PathPoint{{X: gx, Y: gy}}, 0.1, 0, 0, false))
		arrived("a long press", in, x, y, "left down", "left up")
		do("scroll", Scroll(target, gx, gy, -60, -60))
		arrived("the wheel", in, x, y, "wheel", "hwheel")
	}

	// The standard list: row 8 opens, and the right button goes to row 4.
	row := float64(first.Ready.RowHeight)
	gx, gy := at("list", float64(parts["list"].W)/2, 7.5*row)
	do("double click", Click(target, gx, gy, 0, 2, false, false))
	opened := 0
	for _, e := range got() {
		if e.Event == "opened" {
			opened = e.Row
		}
	}
	if opened != 8 {
		t.Errorf("a double click on row 8 opened row %d", opened)
	}
	gx, gy = at("list", float64(parts["list"].W)/2, 3.5*row)
	do("right click", Click(target, gx, gy, 1, 1, false, false))
	pressed := 0
	for _, e := range got() {
		if e.Message == "right down" {
			pressed = e.Row
		}
	}
	if pressed != 4 {
		t.Errorf("a right click on row 4 went to row %d", pressed)
	}

	// The standard slider: its thumb, at the start, goes to the middle.
	s := parts["slider"]
	x0, y0 := at("slider", 13*float64(s.DPI)/96, float64(s.H)/3)
	x1, y1 := at("slider", float64(s.W)/2, float64(s.H)/3)
	do("drag", Press(target, []PathPoint{{X: x0, Y: y0}, {X: (x0 + x1) / 2, Y: y0, At: 0.05}, {X: x1, Y: y1, At: 0.1}}, 0.15, 0, 0, false))
	slid := -1
	for _, e := range got() {
		if e.Event == "slider" {
			slid = e.At
		}
	}
	if slid < 45 || slid > 55 {
		t.Errorf("the slider dragged to the middle is at %d of 100", slid)
	}
}
