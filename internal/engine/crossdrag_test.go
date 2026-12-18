package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
	var curX, curY float64 = 33, 44

	crossActivate = func(pid int, wid uint32) error { activated = append(activated, pid); return nil }
	crossPointIn = func(pid int, wid uint32, x, y float64) bool { return true }
	crossPointOnDesktop = func(x, y float64) bool { return true }
	crossHIDCombo = func(keycode int, flags uint64) {
		if keycode == platform.KeyEscape {
			escaped.Add(1)
		}
	}
	crossMouseLoc = func() (float64, float64) { return curX, curY }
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
	placePointer = func(x, y float64) { curX, curY = x, y }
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

	// 1. Mid-drag cover right before drop must send Escape, Retreat, return errCovered, and restore user front & pointer.
	var retreated bool
	crossHIDPress = func(pts []platform.PathPoint, up float64, button int, flags uint64, before func(int) error) error {
		if err := before(0); err != nil {
			return platform.UnwrapRetreat(err)
		}
		curX, curY = pts[len(pts)-2].X, pts[len(pts)-2].Y
		// Another window covers destination right before final dwell point.
		windowThere = func(x, y float64) uint32 { return 777 }
		err := before(len(pts) - 1)
		retreated = platform.IsRetreat(err)
		return platform.UnwrapRetreat(err)
	}
	var outPress press
	err := e.runCrossDrag("s", src, dst, crossDragGuards{}, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress)
	if err != errCovered || !retreated {
		t.Fatalf("expected retreated errCovered when destination covered mid-drag, got err=%v retreated=%v", err, retreated)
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

// Any user takeover during a cross-window drag (moving the mouse alone, moving it during
// the final dwell before release, switching to a third app during a window or desktop drag,
// or acting during the post-release settle delay) must stop without continuing the drag,
// without sending Escape to the new front window, and without warping the pointer or focus.
func TestCrossDragUserTakeoverStopsCleanly(t *testing.T) {
	origActivate, origPointIn, origPointDesk := crossActivate, crossPointIn, crossPointOnDesktop
	origHIDPress, origHIDCombo, origMouseLoc := crossHIDPress, crossHIDCombo, crossMouseLoc
	origWarp, origRelease, origScreens := crossWarpMouse, crossReleaseMods, crossScreens
	origKeysOnly, origAdmin, origFront := crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID
	origSame, origKBIn, origUserFront := crossSameApp, crossKeyboardIn, crossUserFront
	origRestore, origLockFront := crossRestore, crossLockFront
	origPlace, origKBStays, origWinThere, origWinApart, origInt := placePointer, keyboardStays, windowThere, windowApart, interrupted
	t.Cleanup(func() {
		crossActivate, crossPointIn, crossPointOnDesktop = origActivate, origPointIn, origPointDesk
		crossHIDPress, crossHIDCombo, crossMouseLoc = origHIDPress, origHIDCombo, origMouseLoc
		crossWarpMouse, crossReleaseMods, crossScreens = origWarp, origRelease, origScreens
		crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID = origKeysOnly, origAdmin, origFront
		crossSameApp, crossKeyboardIn, crossUserFront = origSame, origKBIn, origUserFront
		crossRestore, crossLockFront = origRestore, origLockFront
		placePointer, keyboardStays, windowThere, windowApart, interrupted = origPlace, origKBStays, origWinThere, origWinApart, origInt
	})

	src := target{app: platform.App{PID: 100, Name: "Finder"}, win: platform.Window{ID: 1, X: 0, Y: 0, W: 400, H: 400}}
	dst := target{app: platform.App{PID: 200, Name: "DropApp"}, win: platform.Window{ID: 2, X: 500, Y: 0, W: 400, H: 400}}

	cases := []struct {
		name      string
		toDesktop bool
		stage     string // "mid_move", "dwell_move", "desktop_third_app", "window_third_app", "post_release_move"
	}{
		{"mouse moved mid-drag", false, "mid_move"},
		{"mouse moved during final dwell before release", false, "dwell_move"},
		{"switched to third app during desktop drag", true, "desktop_third_app"},
		{"switched to third app during window drag", false, "window_third_app"},
		{"mouse moved during post-release settle", false, "post_release_move"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var curX, curY float64 = 33, 44
			var escapes, warps, restores int
			frontPID := 100

			crossActivate = func(int, uint32) error { return nil }
			crossPointIn = func(int, uint32, float64, float64) bool { return true }
			crossPointOnDesktop = func(float64, float64) bool { return true }
			crossHIDCombo = func(code int, _ uint64) {
				if code == platform.KeyEscape {
					escapes++
				}
			}
			crossMouseLoc = func() (float64, float64) {
				mu.Lock()
				defer mu.Unlock()
				return curX, curY
			}
			crossWarpMouse = func(float64, float64) { warps++ }
			crossReleaseMods = func() {}
			crossScreens = func() ([]platform.Screen, error) { return []platform.Screen{{X: 0, Y: 0, W: 1600, H: 1000, Scale: 1}}, nil }
			crossKeysOnlyTo = func(int) func() { return func() {} }
			crossAdminHolds = func() error { return nil }
			crossFrontmostPID = func() int {
				mu.Lock()
				defer mu.Unlock()
				return frontPID
			}
			crossSameApp = func(a, b int) bool { return a == b }
			crossKeyboardIn = func(pid int, _ uint32) bool { return pid == 100 }
			crossUserFront = func(int) front { return front{pid: 999, window: 9} }
			crossRestore = func(front) { restores++ }
			crossLockFront = func(*Engine) (func(), error) { return func() {}, nil }
			placePointer = func(x, y float64) {
				mu.Lock()
				curX, curY = x, y
				mu.Unlock()
			}
			keyboardStays = func(int, uint32) bool {
				mu.Lock()
				defer mu.Unlock()
				return frontPID == 100
			}
			windowThere = func(x, y float64) uint32 {
				if x < 450 {
					return 1
				}
				return 2
			}
			windowApart = func(t target, other uint32) bool { return other != t.win.ID }
			interrupted = func() bool { return false }

			origShell, origHit, origDelay := crossIsDesktopShell, crossDesktopHit, crossSettleDelay
			t.Cleanup(func() { crossIsDesktopShell, crossDesktopHit, crossSettleDelay = origShell, origHit, origDelay })
			crossIsDesktopShell = func(pid int) bool { return pid == 55 }
			crossDesktopHit = func(float64, float64) *platform.Node { return nil }
			crossSettleDelay = 20 * time.Millisecond

			var gotRetreat bool
			crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
				if err := before(0); err != nil {
					gotRetreat = platform.IsRetreat(err)
					return platform.UnwrapRetreat(err)
				}
				for i := 1; i < len(pts); i++ {
					if i == 1 {
						mu.Lock()
						switch tc.stage {
						case "mid_move":
							curX += 50 // user moved mouse without clicking or switching apps
						case "desktop_third_app", "window_third_app":
							frontPID = 300 // user switched to an unrelated third app
						}
						mu.Unlock()
					}
					if err := before(i); err != nil {
						gotRetreat = platform.IsRetreat(err)
						return platform.UnwrapRetreat(err)
					}
					mu.Lock()
					curX, curY = pts[i].X, pts[i].Y
					mu.Unlock()
				}
				if tc.stage == "dwell_move" {
					mu.Lock()
					curX += 60 // user moved mouse during final dwell before mouse-up
					mu.Unlock()
				}
				if err := before(len(pts)); err != nil {
					gotRetreat = platform.IsRetreat(err)
					return platform.UnwrapRetreat(err)
				}
				if tc.stage == "post_release_move" {
					// Simulate user moving the mouse during the post-release settle window.
					go func() {
						time.Sleep(5 * time.Millisecond)
						mu.Lock()
						curX += 80
						mu.Unlock()
					}()
				}
				return nil
			}

			e := New(nil)
			e.cursor = false
			var outPress press
			err := e.runCrossDrag("s", src, dst, crossDragGuards{toDesktop: tc.toDesktop}, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress)
			if tc.stage == "post_release_move" {
				if err != nil {
					t.Fatalf("completed drag must stay succeeded on post-release user move, got %v", err)
				}
				if warps != 0 || restores != 0 || escapes != 0 {
					t.Fatalf("post-release user move disturbed user: warps=%d restores=%d escapes=%d", warps, restores, escapes)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "took over") {
				t.Fatalf("expected takeover error, got %v", err)
			}
			if gotRetreat {
				t.Fatal("user takeover must abort in place, not Retreat")
			}
			if escapes != 0 || warps != 0 || restores != 0 {
				t.Fatalf("user takeover must not send Escape or disturb pointer/focus: escapes=%d warps=%d restores=%d", escapes, warps, restores)
			}
		})
	}
}

// A desktop control (e.g. Dock Trash) covered by a third-party app window or hidden must be
// refused rather than dropping into the unrelated covering app.
func TestCrossDragDesktopControlCoveredByThirdPartyRefused(t *testing.T) {
	origActivate, origPointIn, origPointDesk := crossActivate, crossPointIn, crossPointOnDesktop
	origHIDPress, origHIDCombo, origMouseLoc := crossHIDPress, crossHIDCombo, crossMouseLoc
	origWarp, origRelease, origScreens := crossWarpMouse, crossReleaseMods, crossScreens
	origKeysOnly, origAdmin, origFront := crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID
	origSame, origKBIn, origUserFront := crossSameApp, crossKeyboardIn, crossUserFront
	origRestore, origLockFront := crossRestore, crossLockFront
	origOwner, origDeskOwner, origDeskInfo, origDeskHit := crossWindowOwnerAt, crossDesktopOwner, crossDesktopInfo, crossDesktopHit
	origShell, origDelay := crossIsDesktopShell, crossSettleDelay
	origPlace, origKBStays, origWinThere, origWinApart, origInt := placePointer, keyboardStays, windowThere, windowApart, interrupted
	t.Cleanup(func() {
		crossActivate, crossPointIn, crossPointOnDesktop = origActivate, origPointIn, origPointDesk
		crossHIDPress, crossHIDCombo, crossMouseLoc = origHIDPress, origHIDCombo, origMouseLoc
		crossWarpMouse, crossReleaseMods, crossScreens = origWarp, origRelease, origScreens
		crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID = origKeysOnly, origAdmin, origFront
		crossSameApp, crossKeyboardIn, crossUserFront = origSame, origKBIn, origUserFront
		crossRestore, crossLockFront = origRestore, origLockFront
		crossWindowOwnerAt, crossDesktopOwner, crossDesktopInfo, crossDesktopHit = origOwner, origDeskOwner, origDeskInfo, origDeskHit
		crossIsDesktopShell, crossSettleDelay = origShell, origDelay
		placePointer, keyboardStays, windowThere, windowApart, interrupted = origPlace, origKBStays, origWinThere, origWinApart, origInt
	})

	src := target{app: platform.App{PID: 100, Name: "Finder"}, win: platform.Window{ID: 1, X: 0, Y: 0, W: 400, H: 400}}
	trashNode := &platform.Node{ID: 99, Role: "AXDockItem", Label: "Trash", X: 580, Y: 80, W: 40, H: 40}
	crossSettleDelay = 0
	crossActivate = func(int, uint32) error { return nil }
	crossPointIn = func(int, uint32, float64, float64) bool { return true }
	crossIsDesktopShell = func(pid int) bool { return pid == 55 }
	crossHIDCombo = func(int, uint64) {}
	crossWarpMouse = func(float64, float64) {}
	crossReleaseMods = func() {}
	crossScreens = func() ([]platform.Screen, error) { return []platform.Screen{{X: 0, Y: 0, W: 1600, H: 1000, Scale: 1}}, nil }
	crossKeysOnlyTo = func(int) func() { return func() {} }
	crossAdminHolds = func() error { return nil }
	crossFrontmostPID = func() int { return 100 }
	crossSameApp = func(a, b int) bool { return a == b }
	crossKeyboardIn = func(pid int, _ uint32) bool { return pid == 100 }
	crossUserFront = func(int) front { return front{pid: 999, window: 9} }
	crossRestore = func(front) {}
	crossLockFront = func(*Engine) (func(), error) { return func() {}, nil }
	keyboardStays = func(int, uint32) bool { return true }
	windowThere = func(x, y float64) uint32 {
		if x < 450 {
			return 1
		}
		return 8880
	}
	windowApart = func(t target, other uint32) bool { return other != t.win.ID }
	interrupted = func() bool { return false }

	t.Run("desktop control covered by third-party app before release", func(t *testing.T) {
		var curX, curY float64 = 100, 100
		pressed := 0
		placePointer = func(x, y float64) { curX, curY = x, y }
		crossMouseLoc = func() (float64, float64) { return curX, curY }
		crossPointOnDesktop = func(float64, float64) bool { return false }
		crossDesktopInfo = func(int) (*platform.Node, error) { return trashNode, nil }
		crossWindowOwnerAt = func(float64, float64) int {
			if pressed > 0 {
				return 888 // unrelated third-party app popped over Dock Trash before drop
			}
			return 55 // Dock
		}
		crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
			if err := before(0); err != nil {
				return platform.UnwrapRetreat(err)
			}
			pressed++
			curX, curY = pts[len(pts)-1].X, pts[len(pts)-1].Y
			return platform.UnwrapRetreat(before(len(pts)))
		}
		e := New(nil)
		e.cursor = false
		var outPress press
		guards := crossDragGuards{toDesktop: true, deskItem: true, deskOwnerPID: 55, toNode: trashNode}
		if err := e.runCrossDrag("s", src, target{}, guards, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress); err == nil {
			t.Fatal("desktop control covered by unrelated third-party app (pid 888) was allowed to drop")
		}
	})

	t.Run("desktop control hides leaving bare desktop before release", func(t *testing.T) {
		var curX, curY float64 = 100, 100
		pressed := 0
		placePointer = func(x, y float64) { curX, curY = x, y }
		crossMouseLoc = func() (float64, float64) { return curX, curY }
		crossPointOnDesktop = func(float64, float64) bool { return pressed > 0 }
		crossDesktopInfo = func(int) (*platform.Node, error) {
			if pressed > 0 {
				return &platform.Node{ID: 99, Role: "AXDockItem", Label: "Trash", X: 580, Y: 1050, W: 40, H: 40}, nil // auto-hid off screen
			}
			return trashNode, nil
		}
		crossWindowOwnerAt = func(float64, float64) int {
			if pressed > 0 {
				return 0 // bare desktop after Dock hid
			}
			return 55
		}
		crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
			if err := before(0); err != nil {
				return platform.UnwrapRetreat(err)
			}
			pressed++
			curX, curY = pts[len(pts)-1].X, pts[len(pts)-1].Y
			return platform.UnwrapRetreat(before(len(pts)))
		}
		e := New(nil)
		e.cursor = false
		var outPress press
		guards := crossDragGuards{toDesktop: true, deskItem: true, deskOwnerPID: 55, toNode: trashNode}
		if err := e.runCrossDrag("s", src, target{}, guards, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress); err == nil {
			t.Fatal("hidden desktop control dropped onto bare desktop instead of refusing")
		}
	})

	t.Run("coordinate desktop drop detects item change before release", func(t *testing.T) {
		var curX, curY float64 = 100, 100
		pressed := 0
		placePointer = func(x, y float64) { curX, curY = x, y }
		crossMouseLoc = func() (float64, float64) { return curX, curY }
		crossPointOnDesktop = func(float64, float64) bool { return true }
		origIcon := &platform.Node{Role: "AXGroup", Label: "Inbox", X: 580, Y: 80, W: 40, H: 40}
		otherIcon := &platform.Node{Role: "AXGroup", Label: "Trash", X: 580, Y: 80, W: 40, H: 40}
		crossDesktopHit = func(float64, float64) *platform.Node {
			if pressed > 0 {
				return otherIcon
			}
			return origIcon
		}
		crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
			if err := before(0); err != nil {
				return platform.UnwrapRetreat(err)
			}
			pressed++
			curX, curY = pts[len(pts)-1].X, pts[len(pts)-1].Y
			return platform.UnwrapRetreat(before(len(pts)))
		}
		e := New(nil)
		e.cursor = false
		var outPress press
		guards := crossDragGuards{toDesktop: true, deskItem: false, toNode: origIcon}
		if err := e.runCrossDrag("s", src, target{}, guards, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress); err == nil {
			t.Fatal("coordinate desktop drop proceeded after the desktop item under the point changed")
		}
	})
}

// Cross-window drag confirmations must bind BOTH endpoints (subjects and places) so mutating
// or denying either window/app withdraws the other endpoint's confirmation card, re-verify
// source before pressing and destination before dropping, and check full nested payment page
// chains on both browser endpoints (including multi-WebArea fallback when no node was hit).
func TestCrossDragBothEndScopesAndNestedPaymentChain(t *testing.T) {
	ctl := withRules(t, `{"allow": ["com.example.src", "com.example.dst", "desktop"], "confirm_risky": true}`)
	e := New(ctl)
	e.cursor = false

	src := target{
		app: platform.App{PID: 101, Name: "Source", BundleID: "com.example.src", Path: "/Applications/Source.app"},
		win: platform.Window{ID: 11, Title: "SrcWin", X: 0, Y: 0, W: 400, H: 400, Onscreen: true},
	}
	dst := target{
		app: platform.App{PID: 202, Name: "Dest", BundleID: "com.example.dst", Path: "/Applications/Dest.app"},
		win: platform.Window{ID: 22, Title: "DstWin", X: 500, Y: 0, W: 400, H: 400, Onscreen: true},
	}

	// Part 1: nested checkout ancestor along AXWebURLs chain must be caught even when the
	// hit node's innermost iframe URL is neutral.
	origURL, origURLs, origChrom, origTree := webURLOf, webURLsOf, crossChromium, treeOf
	t.Cleanup(func() { webURLOf, webURLsOf, crossChromium, treeOf = origURL, origURLs, origChrom, origTree })
	crossChromium = func(int) bool { return false }
	webURLOf = func(int, uint32, int) string { return "https://upload.example/dropzone" }
	webURLsOf = func(int, uint32, int) []string {
		return []string{"https://upload.example/dropzone", "https://shop.example/checkout"}
	}
	sub := ctl.Subscribe(nil)
	defer ctl.Unsubscribe(sub)
	<-sub.C // snapshot

	dropNode := &platform.Node{ID: 9, Role: "AXGroup", Label: "Upload area", Web: true}
	done := make(chan error, 1)
	go func() {
		done <- e.confirmCrossDragEndpoints("s1", src, dst, "com.example.src", "com.example.dst", false, nil, dropNode, 100, 100, 600, 100)
	}()
	select {
	case ev := <-sub.C:
		if ev.Type != "request.opened" || !strings.Contains(ev.Request.Body, "shop.example/checkout") {
			t.Fatalf("unexpected payment event: %+v", ev)
		}
		_ = ctl.Respond(control.Answer{ID: ev.Request.ID, Action: "block"})
		if err := <-done; err == nil {
			t.Fatal("blocked ancestor checkout page must return error")
		}
		<-sub.C // request.closed
	case err := <-done:
		t.Fatalf("nested checkout ancestor was missed by confirmCrossDragEndpoints (err=%v)", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for nested checkout payment prompt")
	}

	// Part 2: browser fallback with no hit node must inspect ALL AXWebAreas in the window,
	// not only the first one, and bind the payment card to BOTH source and destination subjects.
	crossChromium = func(pid int) bool { return pid == dst.app.PID }
	treeOf = func(pid int, wid uint32, _, _, _ int) (*platform.Snapshot, error) {
		if pid == dst.app.PID && wid == dst.win.ID {
			return &platform.Snapshot{Nodes: []platform.Node{
				{ID: 1, Role: "AXWebArea", Web: true},
				{ID: 2, Role: "AXWebArea", Web: true},
			}}, nil
		}
		return &platform.Snapshot{}, nil
	}
	webURLOf = func(int, uint32, int) string { return "" }
	webURLsOf = func(_ int, _ uint32, id int) []string {
		if id == 1 {
			return []string{"https://portal.example/dashboard"}
		}
		if id == 2 {
			return []string{"https://widget.example/upload", "https://cashier.example/pay"}
		}
		return nil
	}
	done2 := make(chan error, 1)
	go func() {
		done2 <- e.confirmCrossDragEndpoints("s1", src, dst, "com.example.src", "com.example.dst", false, nil, nil, 100, 100, 600, 100)
	}()
	select {
	case ev := <-sub.C:
		if ev.Type != "request.opened" || !strings.Contains(ev.Request.Body, "cashier.example/pay") {
			t.Fatalf("fallback multi-WebArea event = %+v, want cashier.example/pay", ev)
		}
		// Denying the SOURCE app while the DESTINATION payment card is open must withdraw it!
		ctl.SetPaused(false)
		_ = os.WriteFile(filepath.Join(os.Getenv("UCU_HOME"), "config.json"), []byte(`{"allow":["com.example.dst"],"deny":["com.example.src"],"confirm_risky":true}`), 0o600)
		if err := ctl.Respond(control.Answer{ID: ev.Request.ID, Action: "allow"}); err != control.ErrExpired {
			t.Fatalf("approving dst payment card after denying src returned %v, want ErrExpired", err)
		}
		<-sub.C // request.closed (withdrawn)
		if err := <-done2; err == nil {
			t.Fatal("payment confirm went ahead after source app was denied")
		}
	case err := <-done2:
		t.Fatalf("second AXWebArea checkout page was missed (err=%v)", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for multi-WebArea payment prompt")
	}

	// Restore allow rule for both endpoints.
	_ = os.WriteFile(filepath.Join(os.Getenv("UCU_HOME"), "config.json"), []byte(`{"allow":["com.example.src","com.example.dst","desktop"],"confirm_risky":true}`), 0o600)
	crossChromium = func(int) bool { return false }

	// Part 3: cross-drag risky confirmations must bind BOTH endpoints' subjects and places.
	var scopes []control.RiskyScope
	origAsk := askRisky
	askRisky = func(_ *control.Controller, _ context.Context, _, _, _, _, _ string, scope control.RiskyScope, _ control.Aside) error {
		scopes = append(scopes, scope)
		return nil
	}
	t.Cleanup(func() { askRisky = origAsk })

	fromRisky := &platform.Node{ID: 5, Role: "AXRow", Label: "Send Draft"}
	toRisky := &platform.Node{ID: 8, Role: "AXButton", Label: "Trash"}
	if err := e.confirmCrossDragEndpoints("s1", src, dst, "com.example.src", "com.example.dst", false, fromRisky, toRisky, 100, 100, 600, 100); err != nil {
		t.Fatalf("confirmCrossDragEndpoints: %v", err)
	}
	if len(scopes) != 2 {
		t.Fatalf("captured %d scopes, want 2", len(scopes))
	}
	for i, sc := range scopes {
		if !slices.Contains(sc.Subjects, "com.example.src") || !slices.Contains(sc.Subjects, "com.example.dst") {
			t.Errorf("scope[%d] missing both endpoint subjects: %+v", i, sc.Subjects)
		}
		if !slices.Contains(sc.Places, windowPlace(src)) || !slices.Contains(sc.Places, windowPlace(dst)) ||
			!slices.Contains(sc.Places, webOf(src.app)) || !slices.Contains(sc.Places, webOf(dst.app)) {
			t.Errorf("scope[%d] missing both endpoint places: %+v", i, sc.Places)
		}
	}

	// Part 4: recheckDragNode must detect when source changes before press or destination changes before drop,
	// and runCrossDrag must invoke checkSrc before pressing and checkDst (with Retreat) before releasing.
	origSee, origElemAt := seeNode, elementAt
	t.Cleanup(func() { seeNode, elementAt = origSee, origElemAt })
	origNode := &platform.Node{ID: 5, Role: "AXRow", Label: "invoice-a.pdf", X: 80, Y: 80, W: 120, H: 40}
	replacedNode := &platform.Node{ID: 5, Role: "AXRow", Label: "secret-b.pdf", X: 80, Y: 80, W: 120, H: 40}
	seeNode = func(target, int) (*platform.Node, error) { return replacedNode, nil }
	elementAt = func(int, uint32, float64, float64) (*platform.Node, error) { return replacedNode, nil }
	s := &spot{n: origNode, x: 100, y: 100}
	if err := recheckDragNode(src, s, origNode, 100, 100); !errors.Is(err, errMoved) {
		t.Fatalf("recheckDragNode(spot) = %v, want errMoved when item changed", err)
	}
	if err := recheckDragNode(src, nil, origNode, 100, 100); !errors.Is(err, errMoved) {
		t.Fatalf("recheckDragNode(coord) = %v, want errMoved when item under coord changed", err)
	}

	// Verify runCrossDrag stops before pressing when source changes and retreats before dropping when destination changes.
	origAct, origPt, origPress, origCombo, origLoc, origWarp, origRel, origScr := crossActivate, crossPointIn, crossHIDPress, crossHIDCombo, crossMouseLoc, crossWarpMouse, crossReleaseMods, crossScreens
	origKeys, origAdm, origFr, origSame, origKB, origUF, origRest, origLock, origDelay := crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID, crossSameApp, crossKeyboardIn, crossUserFront, crossRestore, crossLockFront, crossSettleDelay
	origPlace, origStays, origThere, origApart, origInt := placePointer, keyboardStays, windowThere, windowApart, interrupted
	t.Cleanup(func() {
		crossActivate, crossPointIn, crossHIDPress, crossHIDCombo, crossMouseLoc, crossWarpMouse, crossReleaseMods, crossScreens = origAct, origPt, origPress, origCombo, origLoc, origWarp, origRel, origScr
		crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID, crossSameApp, crossKeyboardIn, crossUserFront, crossRestore, crossLockFront, crossSettleDelay = origKeys, origAdm, origFr, origSame, origKB, origUF, origRest, origLock, origDelay
		placePointer, keyboardStays, windowThere, windowApart, interrupted = origPlace, origStays, origThere, origApart, origInt
	})
	var mx, my float64
	crossSettleDelay = 0
	crossActivate = func(int, uint32) error { return nil }
	crossPointIn = func(int, uint32, float64, float64) bool { return true }
	crossHIDCombo = func(int, uint64) {}
	crossMouseLoc = func() (float64, float64) { return mx, my }
	crossWarpMouse = func(float64, float64) {}
	crossReleaseMods = func() {}
	crossScreens = func() ([]platform.Screen, error) { return []platform.Screen{{X: 0, Y: 0, W: 1600, H: 1000, Scale: 1}}, nil }
	crossKeysOnlyTo = func(int) func() { return func() {} }
	crossAdminHolds = func() error { return nil }
	crossFrontmostPID = func() int { return src.app.PID }
	crossSameApp = func(a, b int) bool { return a == b }
	crossKeyboardIn = func(pid int, _ uint32) bool { return pid == src.app.PID }
	crossUserFront = func(int) front { return front{pid: 999} }
	crossRestore = func(front) {}
	crossLockFront = func(*Engine) (func(), error) { return func() {}, nil }
	placePointer = func(x, y float64) { mx, my = x, y }
	keyboardStays = func(int, uint32) bool { return true }
	windowThere = func(x, y float64) uint32 {
		if x < 450 {
			return src.win.ID
		}
		return dst.win.ID
	}
	windowApart = func(t target, other uint32) bool { return other != t.win.ID }
	interrupted = func() bool { return false }

	var dstRetreated bool
	dstChanged := false
	crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
		if err := before(0); err != nil {
			return platform.UnwrapRetreat(err)
		}
		mx, my = pts[len(pts)-1].X, pts[len(pts)-1].Y
		dstChanged = true
		err := before(len(pts))
		dstRetreated = platform.IsRetreat(err)
		return platform.UnwrapRetreat(err)
	}
	var outPress press
	// Source changed before press -> refuses at i == 0.
	if err := e.runCrossDrag("s1", src, dst, crossDragGuards{
		checkSrc: func() error { return errMoved },
	}, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress); !errors.Is(err, errMoved) {
		t.Fatalf("changed source before press: got %v, want errMoved", err)
	}
	// Destination changed before release -> retreats with errMoved.
	if err := e.runCrossDrag("s1", src, dst, crossDragGuards{
		checkSrc: func() error { return nil },
		checkDst: func() error {
			if dstChanged {
				return errMoved
			}
			return nil
		},
	}, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress); !errors.Is(err, errMoved) || !dstRetreated {
		t.Fatalf("changed destination before release: err=%v retreated=%v, want errMoved with Retreat", err, dstRetreated)
	}
}
