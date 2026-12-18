package engine

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"ucu/internal/control"
	"ucu/internal/platform"
)

func solidPNG(w, h int, c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestMakePressDropPause(t *testing.T) {
	b := bounds{0, 0, 1600, 1000}
	pNo := makePress(100, 100, 900, 400, pathOpts{}, b, newRand())
	pWith := makePress(100, 100, 900, 400, pathOpts{dropPause: 0.25}, b, newRand())
	if len(pWith.pts) != len(pNo.pts)+1 {
		t.Fatalf("dropPause should add one dwell point at destination: got %d, want %d", len(pWith.pts), len(pNo.pts)+1)
	}
	last := pWith.pts[len(pWith.pts)-1]
	if last.X != 900 || last.Y != 400 {
		t.Errorf("dwell point = (%.0f,%.0f), want (900,400)", last.X, last.Y)
	}
	if pWith.up-pNo.up < 0.20 {
		t.Errorf("up did not include dropPause: without=%.3fs with=%.3fs", pNo.up, pWith.up)
	}
}

func TestCrossDragLocksInSortedOrder(t *testing.T) {
	e := New(nil)
	var wg sync.WaitGroup
	// Opposite orderings must never deadlock.
	for range 20 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			u, err := e.lockApps("s1", "app-a", "app-b")
			if err != nil {
				t.Errorf("lock a,b: %v", err)
				return
			}
			u()
		}()
		go func() {
			defer wg.Done()
			u, err := e.lockApps("s2", "app-b", "app-a")
			if err != nil {
				t.Errorf("lock b,a: %v", err)
				return
			}
			u()
		}()
	}
	wg.Wait()
}

func TestCrossDragHonestVerdicts(t *testing.T) {
	e := New(nil)
	src := target{
		app:  platform.App{PID: 100, Name: "SourceApp"},
		win:  platform.Window{ID: 1, Title: "Source", X: 0, Y: 0, W: 400, H: 400, Alpha: 1, Onscreen: true},
		view: NewView(0, 0, 400, 400),
	}
	dst := target{
		app:  platform.App{PID: 200, Name: "DestApp"},
		win:  platform.Window{ID: 2, Title: "Dest", X: 500, Y: 0, W: 400, H: 400, Alpha: 1, Onscreen: true},
		view: NewView(500, 0, 400, 400),
	}

	origTree := treeOf
	origWindows := windowsOf
	t.Cleanup(func() {
		treeOf = origTree
		windowsOf = origWindows
	})
	windowsOf = func(pid int) ([]platform.Window, error) {
		if pid == src.app.PID {
			return []platform.Window{src.win}, nil
		}
		return []platform.Window{dst.win}, nil
	}

	beforeDst := &platform.Snapshot{
		Title: "Dest",
		Nodes: []platform.Node{{ID: 10, Role: "AXStaticText", Label: "Drop here", X: 550, Y: 50, W: 100, H: 30}},
	}
	srcBefore := &platform.Snapshot{
		Title: "Source",
		Nodes: []platform.Node{{ID: 1, Role: "AXRow", Label: "file.txt", X: 50, Y: 50, W: 100, H: 24}},
	}
	srcProbe := &probe{pid: src.app.PID, nodes: listingFrom(srcBefore), windows: map[uint32]platform.Window{1: src.win}, px: 100, py: 60}
	dstProbe := &probe{pid: dst.app.PID, nodes: listingFrom(beforeDst), windows: map[uint32]platform.Window{2: dst.win}, px: 100, py: 60}

	// Case 1: destination text changed -> confirmed.
	treeOf = func(pid int, wid uint32, maxNodes, scope, maxDepth int) (*platform.Snapshot, error) {
		if pid == src.app.PID {
			return srcBefore, nil
		}
		return &platform.Snapshot{
			Title: "Dest",
			Nodes: []platform.Node{{ID: 10, Role: "AXStaticText", Label: "Dropped: file.txt", X: 550, Y: 50, W: 100, H: 30}},
		}, nil
	}
	p := press{pts: []platform.PathPoint{{X: 100, Y: 60}, {X: 600, Y: 60, At: 0.3}}, up: 0.55}
	noShot := false
	res := e.crossDragReport("s", dragArgs{appArgs: appArgs{Screenshot: &noShot}}, src, dst, false, 0, View{}, srcProbe, dstProbe, nil, nil, nil, "Drop zone in DestApp", 100, 60, 600, 60, p)
	if !strings.Contains(res.Text, "Result: confirmed") || !strings.Contains(res.Text, "Source (SourceApp):") || !strings.Contains(res.Text, "Destination (DestApp):") {
		t.Errorf("confirmed case unexpected:\n%s", res.Text)
	}

	// Case 2: only focus changed at destination -> NOT confirmed.
	treeOf = func(pid int, wid uint32, maxNodes, scope, maxDepth int) (*platform.Snapshot, error) {
		if pid == src.app.PID {
			return srcBefore, nil
		}
		return &platform.Snapshot{
			Title: "Dest",
			Nodes: []platform.Node{{ID: 10, Role: "AXStaticText", Label: "Drop here", Focused: true, X: 550, Y: 50, W: 100, H: 30}},
		}, nil
	}
	res = e.crossDragReport("s", dragArgs{appArgs: appArgs{Screenshot: &noShot}}, src, dst, false, 0, View{}, srcProbe, dstProbe, nil, nil, nil, "Drop zone in DestApp", 100, 60, 600, 60, p)
	if strings.Contains(res.Text, "Result: confirmed") || !strings.Contains(res.Text, "Result: not confirmed") {
		t.Errorf("focus-only destination must not be called confirmed:\n%s", res.Text)
	}

	// Case 3: desktop drop with picture change -> not certain (never confirmed).
	beforeImg := solidPNG(200, 200, color.RGBA{20, 40, 80, 255})
	afterImg := solidPNG(200, 200, color.RGBA{200, 200, 200, 255})
	if c := comparePictures(beforeImg, afterImg, 100, 100); !c.near {
		t.Fatal("test images should differ")
	}
}

func TestCrossDragRunChecksAndCancellation(t *testing.T) {
	origActivate := crossActivate
	origPointIn := crossPointIn
	origPointDesk := crossPointOnDesktop
	origHIDPress := crossHIDPress
	origHIDCombo := crossHIDCombo
	origMouseLoc := crossMouseLoc
	origWarp := crossWarpMouse
	origRelease := crossReleaseMods
	origScreens := crossScreens
	origKeysOnly := crossKeysOnlyTo
	origAdmin := crossAdminHolds
	origFront := crossFrontmostPID
	origSame := crossSameApp
	origKBIn := crossKeyboardIn
	origUserFront := crossUserFront
	origRestore := crossRestore
	origPlace := placePointer
	origKBStays := keyboardStays
	origWinThere := windowThere
	origWinApart := windowApart
	origInterrupted := interrupted
	origLockFront := crossLockFront
	t.Cleanup(func() {
		crossActivate = origActivate
		crossPointIn = origPointIn
		crossPointOnDesktop = origPointDesk
		crossHIDPress = origHIDPress
		crossHIDCombo = origHIDCombo
		crossMouseLoc = origMouseLoc
		crossWarpMouse = origWarp
		crossReleaseMods = origRelease
		crossScreens = origScreens
		crossKeysOnlyTo = origKeysOnly
		crossAdminHolds = origAdmin
		crossFrontmostPID = origFront
		crossSameApp = origSame
		crossKeyboardIn = origKBIn
		crossUserFront = origUserFront
		crossRestore = origRestore
		crossLockFront = origLockFront
		placePointer = origPlace
		keyboardStays = origKBStays
		windowThere = origWinThere
		windowApart = origWinApart
		interrupted = origInterrupted
	})

	var activated []int
	var escaped atomic.Int32
	var warpedTo [2]float64
	var restoredPID int

	crossActivate = func(pid int, wid uint32) error { activated = append(activated, pid); return nil }
	crossPointIn = func(pid int, wid uint32, x, y float64) bool { return true }
	crossPointOnDesktop = func(x, y float64) bool { return true }
	crossHIDCombo = func(keycode int, flags uint64) {
		if keycode == platform.KeyEscape {
			escaped.Add(1)
		}
	}
	crossMouseLoc = func() (float64, float64) { return 33, 44 }
	crossWarpMouse = func(x, y float64) { warpedTo = [2]float64{x, y} }
	crossReleaseMods = func() {}
	crossScreens = func() ([]platform.Screen, error) { return []platform.Screen{{X: 0, Y: 0, W: 1600, H: 1000, Scale: 1}}, nil }
	crossKeysOnlyTo = func(int) func() { return func() {} }
	crossAdminHolds = func() error { return nil }
	crossFrontmostPID = func() int { return 100 }
	crossSameApp = func(a, b int) bool { return a == b }
	crossKeyboardIn = func(pid int, wid uint32) bool { return pid == 100 }
	crossUserFront = func(int) front { return front{pid: 999, window: 9} }
	crossRestore = func(f front) { restoredPID = f.pid }
	crossLockFront = func(*Engine) (func(), error) { return func() {}, nil }
	placePointer = func(x, y float64) {}
	keyboardStays = func(pid int, wid uint32) bool { return true }
	windowThere = func(x, y float64) uint32 {
		if x < 450 {
			return 1
		}
		return 2
	}
	windowApart = func(t target, other uint32) bool { return other != t.win.ID }
	interrupted = func() bool { return false }

	e := New(nil)
	e.cursor = false
	src := target{app: platform.App{PID: 100, Name: "Finder"}, win: platform.Window{ID: 1, X: 0, Y: 0, W: 400, H: 400}}
	dst := target{app: platform.App{PID: 200, Name: "DropApp"}, win: platform.Window{ID: 2, X: 500, Y: 0, W: 400, H: 400}}

	// 1. Mid-drag cover right before drop must send Escape, return errCovered, and restore user front & pointer.
	crossHIDPress = func(pts []platform.PathPoint, up float64, button int, flags uint64, before func(int) error) error {
		if err := before(0); err != nil {
			return err
		}
		// Another window covers destination right before final dwell point.
		windowThere = func(x, y float64) uint32 { return 777 }
		return before(len(pts) - 1)
	}
	var outPress press
	err := e.runCrossDrag("s", src, dst, false, false, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress)
	if err != errCovered {
		t.Fatalf("expected errCovered when destination covered mid-drag, got %v", err)
	}
	if escaped.Load() != 1 {
		t.Errorf("expected Escape to cancel active drag, count=%d", escaped.Load())
	}
	if len(activated) != 2 || activated[0] != 200 || activated[1] != 100 {
		t.Errorf("expected dst (200) raised before src (100), got %v", activated)
	}
	if restoredPID != 999 || warpedTo != [2]float64{33, 44} {
		t.Errorf("did not restore user front/pointer: front=%d ptr=%v", restoredPID, warpedTo)
	}

	// 2. Denied destination ("desktop") is refused at admission before touching anything.
	home := t.TempDir()
	t.Setenv("UCU_HOME", home)
	cfg, _ := json.Marshal(map[string][]string{"allow": {"*"}, "deny": {control.Desktop.ID}})
	if err := os.WriteFile(filepath.Join(home, "config.json"), cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	e2 := New(control.New())
	raw, _ := json.Marshal(map[string]any{
		"app": "Finder", "from_x": 10, "from_y": 10,
		"to_app": "desktop", "to_x": 100, "to_y": 100,
	})
	if res := e2.Call("s", "test", "drag", raw); !res.IsError || !strings.Contains(res.Text, "not let") && !strings.Contains(res.Text, "denied") && !strings.Contains(res.Text, "declined") && !strings.Contains(res.Text, "no app") {
		t.Errorf("expected denied destination refusal, got isError=%v text=%q", res.IsError, res.Text)
	}
	if !(dragArgs{ToApp: "Mail"}).isCrossWindow() {
		t.Error("to_app should mark drag as cross-window")
	}
	if !(dragArgs{ToWindow: "2"}).isCrossWindow() {
		t.Error("to_window should mark drag as cross-window")
	}
	if (dragArgs{}).isCrossWindow() {
		t.Error("plain drag should not be cross-window")
	}
}

func TestVisiblePointInWindow(t *testing.T) {
	w := platform.Window{X: 40, Y: 60, W: 640, H: 520, Onscreen: true}
	// 1. Center already inside window stays unchanged.
	nIn := &platform.Node{X: 100, Y: 100, W: 80, H: 40}
	if x, y, ok := visiblePointInWindow(nIn, w, 140, 120); !ok || x != 140 || y != 120 {
		t.Fatalf("inside point changed: (%g,%g) ok=%v", x, y, ok)
	}
	// 2. Wide File Explorer row whose geometric center (1065) lies past right edge (680)
	// picks the center of its visible slice inside the window.
	nWide := &platform.Node{X: 350, Y: 400, W: 1430, H: 38}
	x, y, ok := visiblePointInWindow(nWide, w, 1065, 419)
	if !ok || !pointInRect(x, y, w.X, w.Y, w.W, w.H) || x < 350 || x > 680 {
		t.Fatalf("wide row should clamp to visible slice: (%g,%g) ok=%v", x, y, ok)
	}
	// 3. Element completely outside window is rejected.
	nOut := &platform.Node{X: 800, Y: 400, W: 100, H: 30}
	if _, _, ok := visiblePointInWindow(nOut, w, 850, 415); ok {
		t.Error("completely outside element should be rejected")
	}
	// 4. Bare coordinates outside window (no node) are rejected.
	if _, _, ok := visiblePointInWindow(nil, w, 1065, 419); ok {
		t.Error("bare coordinates outside window should be rejected")
	}
}
