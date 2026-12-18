package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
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
	src := target{
		app: platform.App{PID: 101, Name: "Source", BundleID: "com.example.src", Path: "/Applications/Source.app"},
		win: platform.Window{ID: 11, Title: "SrcWin", X: 0, Y: 0, W: 400, H: 400, Onscreen: true},
	}
	dst := target{
		app: platform.App{PID: 202, Name: "Dest", BundleID: "com.example.dst", Path: "/Applications/Dest.app"},
		win: platform.Window{ID: 22, Title: "DstWin", X: 500, Y: 0, W: 400, H: 400, Onscreen: true},
	}
	srcKey, dstKey := appKey(src.app), appKey(dst.app)
	ctl := withRules(t, rulesJSON(t, []string{srcKey, dstKey, "desktop"}, nil, true))
	e := New(ctl)
	e.cursor = false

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
		done <- e.confirmCrossDragEndpoints("s1", src, dst, srcKey, dstKey, false, nil, dropNode, nil, nil, 100, 100, 600, 100)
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
		done2 <- e.confirmCrossDragEndpoints("s1", src, dst, srcKey, dstKey, false, nil, nil, nil, nil, 100, 100, 600, 100)
	}()
	select {
	case ev := <-sub.C:
		if ev.Type != "request.opened" || !strings.Contains(ev.Request.Body, "cashier.example/pay") {
			t.Fatalf("fallback multi-WebArea event = %+v, want cashier.example/pay", ev)
		}
		// Denying the SOURCE app while the DESTINATION payment card is open must withdraw it!
		ctl.SetPaused(false)
		cfgFile := filepath.Join(os.Getenv("UCU_HOME"), "config.json")
		_ = os.WriteFile(cfgFile, []byte(rulesJSON(t, []string{dstKey}, []string{srcKey}, true)), 0o600)
		// Bump mtime past coarse filesystem timestamp granularity so reload() always sees the edit
		// even when the new file has the exact same byte length as the old one.
		bump1 := time.Now().Add(2 * time.Second)
		_ = os.Chtimes(cfgFile, bump1, bump1)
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
	cfgFile := filepath.Join(os.Getenv("UCU_HOME"), "config.json")
	_ = os.WriteFile(cfgFile, []byte(rulesJSON(t, []string{srcKey, dstKey, "desktop"}, nil, true)), 0o600)
	bump2 := time.Now().Add(4 * time.Second)
	_ = os.Chtimes(cfgFile, bump2, bump2)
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
	if err := e.confirmCrossDragEndpoints("s1", src, dst, srcKey, dstKey, false, fromRisky, toRisky, nil, nil, 100, 100, 600, 100); err != nil {
		t.Fatalf("confirmCrossDragEndpoints: %v", err)
	}
	if len(scopes) != 2 {
		t.Fatalf("captured %d scopes, want 2", len(scopes))
	}
	for i, sc := range scopes {
		if !slices.Contains(sc.Subjects, srcKey) || !slices.Contains(sc.Subjects, dstKey) {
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
	if err := recheckDragNode(src, s, origNode, nil, 100, 100); !errors.Is(err, errMoved) {
		t.Fatalf("recheckDragNode(spot) = %v, want errMoved when item changed", err)
	}
	if err := recheckDragNode(src, nil, origNode, nil, 100, 100); !errors.Is(err, errMoved) {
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

// TestCrossDragNumericTargetNamesAndIntraWindowOverlay verifies:
// 1. Targets whose names differ only by digits (e.g. "Client 1" vs "Client 2") are never treated
//    as identical when re-checking desktop items, bare window coordinates, or element-id spots.
// 2. For an element-id spot whose original node still reports bounds covering (x, y), a later
//    overlay/popover inside the same window at (x, y) is caught via hit testing and refused.
func TestCrossDragNumericTargetNamesAndIntraWindowOverlay(t *testing.T) {
	origSee, origElemAt, origRowWords, origWithin := seeNode, elementAt, rowWords, isWithin
	t.Cleanup(func() {
		seeNode, elementAt, rowWords, isWithin = origSee, origElemAt, origRowWords, origWithin
	})
	src := target{app: platform.App{PID: 101, Name: "Finder", BundleID: "com.apple.finder"}, win: platform.Window{ID: 11, X: 0, Y: 0, W: 400, H: 400}}

	// 1a. Ordinary window coordinate target: "Client 1" replaced by "Client 2".
	folder1 := &platform.Node{ID: 5, Role: "AXGroup", Label: "Client 1", X: 80, Y: 80, W: 120, H: 40}
	folder2 := &platform.Node{ID: 6, Role: "AXGroup", Label: "Client 2", X: 80, Y: 80, W: 120, H: 40}
	rowWords = func(int, uint32, int) []string { return nil }
	isWithin = func(int, uint32, int, int) bool { return false }
	elementAt = func(int, uint32, float64, float64) (*platform.Node, error) { return folder2, nil }
	if err := recheckDragNode(src, nil, folder1, nil, 100, 100); !errors.Is(err, errMoved) {
		t.Fatalf("coord target Client 1 -> Client 2: got %v, want errMoved", err)
	}

	// 1b. Element-id target renamed from "Client 1" to "Client 2" (only digit differs).
	seeNode = func(target, int) (*platform.Node, error) { return folder2, nil }
	s := &spot{n: folder1, x: 100, y: 100}
	if err := recheckDragNode(src, s, folder1, nil, 100, 100); !errors.Is(err, errMoved) {
		t.Fatalf("element-id target Client 1 -> Client 2: got %v, want errMoved", err)
	}

	// 1c. Element-id target still readable at original bounds, but an in-window popover/overlay now sits at (100, 100).
	popover := &platform.Node{ID: 99, Role: "AXButton", Label: "Confirm Overwrite", X: 50, Y: 50, W: 200, H: 120}
	seeNode = func(target, int) (*platform.Node, error) { return folder1, nil }
	elementAt = func(int, uint32, float64, float64) (*platform.Node, error) { return popover, nil }
	isWithin = func(int, uint32, int, int) bool { return false }
	if err := recheckDragNode(src, s, folder1, nil, 100, 100); !errors.Is(err, errMoved) {
		t.Fatalf("element-id target covered by intra-window popover: got %v, want errMoved", err)
	}

	// 1c-same: Another form/overlay inside the same window with the SAME role and SAME label
	// (different node ID and not a descendant of folder1) must still be refused.
	sameNameOverlay := &platform.Node{ID: 199, Role: "AXGroup", Label: "Client 1", X: 80, Y: 80, W: 120, H: 40}
	elementAt = func(int, uint32, float64, float64) (*platform.Node, error) { return sameNameOverlay, nil }
	isWithin = func(int, uint32, int, int) bool { return false }
	if err := recheckDragNode(src, s, folder1, nil, 100, 100); !errors.Is(err, errMoved) {
		t.Fatalf("element-id target covered by same-role same-label overlay: got %v, want errMoved", err)
	}

	// 1c-err: When hit-testing fails or returns nil, stop instead of assuming the target is uncovered.
	elementAt = func(int, uint32, float64, float64) (*platform.Node, error) { return nil, errors.New("hit unavailable") }
	if err := recheckDragNode(src, s, folder1, nil, 100, 100); !errors.Is(err, errMoved) {
		t.Fatalf("element-id target with failing hit-test: got %v, want errMoved", err)
	}
	elementAt = func(int, uint32, float64, float64) (*platform.Node, error) { return nil, nil }
	if err := recheckDragNode(src, s, folder1, nil, 100, 100); !errors.Is(err, errMoved) {
		t.Fatalf("element-id target with nil hit-test: got %v, want errMoved", err)
	}

	// 1d-extra. Row item with child hit stays allowed when row words match, and refuses when a row column digit changes.
	childText := &platform.Node{ID: 55, Role: "AXStaticText", Label: "Client 1", X: 85, Y: 85, W: 90, H: 20}
	sRow := &spot{n: folder1, x: 100, y: 100, words: []string{"Folder", "Client 1"}}
	seeNode = func(target, int) (*platform.Node, error) { return folder1, nil }
	elementAt = func(int, uint32, float64, float64) (*platform.Node, error) { return childText, nil }
	isWithin = func(_ int, _ uint32, inner, outer int) bool { return inner == childText.ID && outer == folder1.ID }
	rowWords = func(int, uint32, int) []string { return []string{"Folder", "Client 1"} }
	if err := recheckDragNode(src, sRow, folder1, nil, 100, 100); err != nil {
		t.Fatalf("unchanged row target with child hit failed: %v", err)
	}
	rowWords = func(int, uint32, int) []string { return []string{"Folder", "Client 2"} }
	if err := recheckDragNode(src, sRow, folder1, nil, 100, 100); !errors.Is(err, errMoved) {
		t.Fatalf("row target whose column changed from Client 1 to Client 2: got %v, want errMoved", err)
	}

	// 1d. Desktop coordinate target: folder "客户1" sorted away and replaced by "客户2".
	origAct, origPt, origDesk, origPress, origCombo, origLoc, origWarp, origRel, origScr := crossActivate, crossPointIn, crossPointOnDesktop, crossHIDPress, crossHIDCombo, crossMouseLoc, crossWarpMouse, crossReleaseMods, crossScreens
	origKeys, origAdm, origFr, origSame, origKB, origUF, origRest, origLock, origDelay := crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID, crossSameApp, crossKeyboardIn, crossUserFront, crossRestore, crossLockFront, crossSettleDelay
	origHit, origShell, origOwner := crossDesktopHit, crossIsDesktopShell, crossWindowOwnerAt
	origPlace, origStays, origThere, origApart, origInt := placePointer, keyboardStays, windowThere, windowApart, interrupted
	t.Cleanup(func() {
		crossActivate, crossPointIn, crossPointOnDesktop, crossHIDPress, crossHIDCombo, crossMouseLoc, crossWarpMouse, crossReleaseMods, crossScreens = origAct, origPt, origDesk, origPress, origCombo, origLoc, origWarp, origRel, origScr
		crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID, crossSameApp, crossKeyboardIn, crossUserFront, crossRestore, crossLockFront, crossSettleDelay = origKeys, origAdm, origFr, origSame, origKB, origUF, origRest, origLock, origDelay
		crossDesktopHit, crossIsDesktopShell, crossWindowOwnerAt = origHit, origShell, origOwner
		placePointer, keyboardStays, windowThere, windowApart, interrupted = origPlace, origStays, origThere, origApart, origInt
	})
	var mx, my float64 = 100, 100
	crossSettleDelay = 0
	crossActivate = func(int, uint32) error { return nil }
	crossPointIn = func(int, uint32, float64, float64) bool { return true }
	crossPointOnDesktop = func(float64, float64) bool { return true }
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
	crossIsDesktopShell = func(pid int) bool { return pid == 55 }
	crossWindowOwnerAt = func(float64, float64) int { return 55 }
	placePointer = func(x, y float64) { mx, my = x, y }
	keyboardStays = func(int, uint32) bool { return true }
	windowThere = func(float64, float64) uint32 { return src.win.ID }
	windowApart = func(t target, other uint32) bool { return other != t.win.ID }
	interrupted = func() bool { return false }

	deskFolder1 := &platform.Node{Role: "AXGroup", Label: "客户1", X: 580, Y: 80, W: 40, H: 40}
	deskFolder2 := &platform.Node{Role: "AXGroup", Label: "客户2", X: 580, Y: 80, W: 40, H: 40}
	var currentHit atomic.Pointer[platform.Node]
	currentHit.Store(deskFolder1)
	crossDesktopHit = func(float64, float64) *platform.Node { return currentHit.Load() }

	dropped := false
	crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
		if err := before(0); err != nil {
			return platform.UnwrapRetreat(err)
		}
		mx, my = pts[len(pts)-1].X, pts[len(pts)-1].Y
		currentHit.Store(deskFolder2)
		if err := before(len(pts)); err != nil {
			return platform.UnwrapRetreat(err)
		}
		dropped = true
		return nil
	}
	e := New(nil)
	e.cursor = false
	var outPress press
	err := e.runCrossDrag("s1", src, target{}, crossDragGuards{
		toDesktop: true,
		toNode:    deskFolder1,
	}, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress)
	if err == nil || dropped {
		t.Fatalf("desktop folder 客户1 -> 客户2 was allowed to drop (err=%v dropped=%v)", err, dropped)
	}
}

// TestCrossDragPaymentInvalidatedOnEitherEndpointMutation verifies that cross-window payment
// confirmations are withdrawn when either source or destination mutates while waiting, and that
// a previously approved payment drag cannot be reused after either endpoint mutates or when
// dragging a different source item to the same payment page.
func TestCrossDragPaymentInvalidatedOnEitherEndpointMutation(t *testing.T) {
	origURLs, origURL, origTree, origChrom := webURLsOf, webURLOf, treeOf, crossChromium
	t.Cleanup(func() {
		webURLsOf, webURLOf, treeOf, crossChromium = origURLs, origURL, origTree, origChrom
	})
	src := target{app: platform.App{PID: 101, Name: "Finder", BundleID: "com.apple.finder", Path: "/System/Library/CoreServices/Finder.app"}, win: platform.Window{ID: 11, Title: "Files"}}
	dst := target{app: platform.App{PID: 202, Name: "Chrome", BundleID: "com.google.Chrome", Path: "/Applications/Google Chrome.app"}, win: platform.Window{ID: 22, Title: "Checkout"}}
	srcKey, dstKey := appKey(src.app), appKey(dst.app)
	ctl := withRules(t, rulesJSON(t, []string{srcKey, dstKey}, nil, true))
	e := New(ctl)
	e.cursor = false

	sub := ctl.Subscribe(nil)
	defer ctl.Unsubscribe(sub)
	select {
	case <-sub.C: // snapshot
	case <-time.After(time.Second):
		t.Fatal("missing snapshot")
	}

	fileA := &platform.Node{ID: 1, Role: "AXRow", Label: "invoice-a.pdf"}
	fileB := &platform.Node{ID: 2, Role: "AXRow", Label: "invoice-b.pdf"}
	upload := &platform.Node{ID: 7, Role: "AXGroup", Label: "Upload zone", Web: true}
	crossChromium = func(pid int) bool { return pid == dst.app.PID }
	webURLsOf = func(pid int, wid uint32, id int) []string {
		if pid == dst.app.PID {
			return []string{"https://shop.example/checkout"}
		}
		return nil
	}
	webURLOf = func(int, uint32, int) string { return "" }
	treeOf = func(int, uint32, int, int, int) (*platform.Snapshot, error) { return &platform.Snapshot{}, nil }

	nextOf := func(typ string) control.Event {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-sub.C:
				if ev.Type == typ {
					return ev
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %s", typ)
			}
		}
	}

	// 2a. Mutating source window while payment card is waiting must withdraw the card immediately.
	doneA := make(chan error, 1)
	go func() {
		doneA <- e.confirmCrossDragEndpoints("s1", src, dst, srcKey, dstKey, false, fileA, upload, nil, nil, 100, 100, 600, 100)
	}()
	openedA := nextOf("request.opened")
	if openedA.Request.Kind != "payment" {
		t.Fatalf("kind = %q, want payment", openedA.Request.Kind)
	}
	ctl.InvalidateRisky(windowPlace(src), appPlace(src.app), desktopOf(src.app))
	closedA := nextOf("request.closed")
	if closedA.ID != openedA.Request.ID || closedA.Reason != "withdrawn" {
		t.Fatalf("expected payment card withdrawn on source mutation, got %+v", closedA)
	}
	if err := <-doneA; err == nil {
		t.Fatal("confirmCrossDragEndpoints succeeded despite source window mutating while payment card waited")
	}

	// 2b. Mutating destination browser via web channel while payment card waits must withdraw it too.
	doneB := make(chan error, 1)
	go func() {
		doneB <- e.confirmCrossDragEndpoints("s1", src, dst, srcKey, dstKey, false, fileA, upload, nil, nil, 100, 100, 600, 100)
	}()
	openedB := nextOf("request.opened")
	ctl.InvalidateRisky(tabPlace(9), webOf(dst.app))
	closedB := nextOf("request.closed")
	if closedB.ID != openedB.Request.ID || closedB.Reason != "withdrawn" {
		t.Fatalf("expected payment card withdrawn on destination web mutation, got %+v", closedB)
	}
	if err := <-doneB; err == nil {
		t.Fatal("confirmCrossDragEndpoints succeeded despite destination web mutation while payment card waited")
	}

	// 2c. Approve fileA -> checkout, then test fileB and source-window mutation.
	doneC := make(chan error, 1)
	go func() {
		doneC <- e.confirmCrossDragEndpoints("s1", src, dst, srcKey, dstKey, false, fileA, upload, nil, nil, 100, 100, 600, 100)
	}()
	openedC := nextOf("request.opened")
	if err := ctl.Respond(control.Answer{ID: openedC.Request.ID, Action: "allow"}); err != nil {
		t.Fatalf("respond allow: %v", err)
	}
	nextOf("request.closed")
	if err := <-doneC; err != nil {
		t.Fatalf("initial approved payment drag failed: %v", err)
	}
	// Switching to fileB (without even mutating) must NOT reuse fileA's payment approval.
	ctxShort, cancelShort := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancelShort()
	eShort := New(ctl)
	eShort.cursor = false
	eShort.ctx = ctxShort
	if err := eShort.confirmCrossDragEndpoints("s1", src, dst, srcKey, dstKey, false, fileB, upload, nil, nil, 100, 100, 600, 100); err == nil {
		t.Fatal("dragging different fileB to same checkout page reused fileA's payment approval")
	}
	// Drain any withdrawn/opened event from the timed-out fileB attempt.
	for len(sub.C) > 0 {
		<-sub.C
	}
	// Mutate source window, then retry the same fileA -> checkout: must re-prompt.
	ctl.InvalidateRisky(windowPlace(src), appPlace(src.app), desktopOf(src.app))
	ctxShort2, cancelShort2 := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancelShort2()
	eShort2 := New(ctl)
	eShort2.cursor = false
	eShort2.ctx = ctxShort2
	if err := eShort2.confirmCrossDragEndpoints("s1", src, dst, srcKey, dstKey, false, fileA, upload, nil, nil, 100, 100, 600, 100); err == nil {
		t.Fatal("retrying fileA after source window mutated reused old payment approval")
	}
}

// TestCrossDragTakeoverDuringCursorAnimationAndWaitSwitch verifies:
// 1. User moving the mouse during the demo cursor glide (crossMoveCursor) stops cleanly before
//    placePointer or crossHIDPress ever touches the real mouse or foreground.
// 2. User switching to a third app via keyboard while ready() is still waiting (pointer unmoved,
//    interrupted() false as on Windows) stops immediately as errDragTakeover without restoring
//    the previous foreground window.
func TestCrossDragTakeoverDuringCursorAnimationAndWaitSwitch(t *testing.T) {
	src := target{app: platform.App{PID: 101, Name: "Source"}, win: platform.Window{ID: 11, X: 0, Y: 0, W: 400, H: 400}}
	dst := target{app: platform.App{PID: 202, Name: "Dest"}, win: platform.Window{ID: 22, X: 500, Y: 0, W: 400, H: 400}}

	origAct, origPt, origPress, origCombo, origLoc, origWarp, origRel, origScr := crossActivate, crossPointIn, crossHIDPress, crossHIDCombo, crossMouseLoc, crossWarpMouse, crossReleaseMods, crossScreens
	origKeys, origAdm, origFr, origSame, origKB, origUF, origRest, origLock, origDelay, origMove, origNow := crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID, crossSameApp, crossKeyboardIn, crossUserFront, crossRestore, crossLockFront, crossSettleDelay, crossMoveCursor, crossNow
	origPlace, origStays, origThere, origApart, origInt := placePointer, keyboardStays, windowThere, windowApart, interrupted
	t.Cleanup(func() {
		crossActivate, crossPointIn, crossHIDPress, crossHIDCombo, crossMouseLoc, crossWarpMouse, crossReleaseMods, crossScreens = origAct, origPt, origPress, origCombo, origLoc, origWarp, origRel, origScr
		crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID, crossSameApp, crossKeyboardIn, crossUserFront, crossRestore, crossLockFront, crossSettleDelay, crossMoveCursor, crossNow = origKeys, origAdm, origFr, origSame, origKB, origUF, origRest, origLock, origDelay, origMove, origNow
		placePointer, keyboardStays, windowThere, windowApart, interrupted = origPlace, origStays, origThere, origApart, origInt
	})

	t.Run("mouse moved during cursor animation before placePointer", func(t *testing.T) {
		var mu sync.Mutex
		mx, my := 100.0, 100.0
		var placed, pressed, restored, warped atomic.Int32

		crossSettleDelay = 0
		crossActivate = func(int, uint32) error { return nil }
		crossPointIn = func(int, uint32, float64, float64) bool { return true }
		crossHIDCombo = func(int, uint64) {}
		crossMouseLoc = func() (float64, float64) { mu.Lock(); defer mu.Unlock(); return mx, my }
		crossWarpMouse = func(float64, float64) { warped.Add(1) }
		crossReleaseMods = func() {}
		crossScreens = func() ([]platform.Screen, error) { return []platform.Screen{{X: 0, Y: 0, W: 1600, H: 1000, Scale: 1}}, nil }
		crossKeysOnlyTo = func(int) func() { return func() {} }
		crossAdminHolds = func() error { return nil }
		crossFrontmostPID = func() int { return src.app.PID }
		crossSameApp = func(a, b int) bool { return a == b }
		crossKeyboardIn = func(pid int, _ uint32) bool { return pid == src.app.PID }
		crossUserFront = func(int) front { return front{pid: 999} }
		crossRestore = func(front) { restored.Add(1) }
		crossLockFront = func(*Engine) (func(), error) { return func() {}, nil }
		windowThere = func(x, _ float64) uint32 {
			if x < 450 {
				return src.win.ID
			}
			return dst.win.ID
		}
		windowApart = func(t target, other uint32) bool { return other != t.win.ID }
		keyboardStays = func(int, uint32) bool { return true }
		interrupted = func() bool { return false }
		crossMoveCursor = func(*Engine, string, float64, float64, uint32) {
			// Simulate user moving the real mouse away while the overlay cursor glides.
			mu.Lock()
			mx, my = 420, 420
			mu.Unlock()
		}
		placePointer = func(x, y float64) {
			placed.Add(1)
			mu.Lock()
			mx, my = x, y
			mu.Unlock()
		}
		crossHIDPress = func([]platform.PathPoint, float64, int, uint64, func(int) error) error {
			pressed.Add(1)
			return nil
		}

		e := New(nil)
		e.cursor = false
		var outPress press
		err := e.runCrossDrag("s1", src, dst, crossDragGuards{}, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress)
		if !errors.Is(err, errDragTakeover) {
			t.Fatalf("err = %v, want errDragTakeover", err)
		}
		if placed.Load() != 0 || pressed.Load() != 0 || restored.Load() != 0 || warped.Load() != 0 {
			t.Fatalf("after takeover during cursor glide: placed=%d pressed=%d restored=%d warped=%d (all must be 0)",
				placed.Load(), pressed.Load(), restored.Load(), warped.Load())
		}
	})

	t.Run("keyboard switch to third app during ready wait without mouse move", func(t *testing.T) {
		var restored, warped, pressed atomic.Int32
		var frontPID atomic.Int32
		frontPID.Store(999) // user's previous app initially

		crossSettleDelay = 0
		crossActivate = func(int, uint32) error { return nil }
		crossPointIn = func(int, uint32, float64, float64) bool { return true }
		crossHIDCombo = func(int, uint64) {}
		crossMouseLoc = func() (float64, float64) { return 100, 100 } // pointer never moves
		crossWarpMouse = func(float64, float64) { warped.Add(1) }
		crossReleaseMods = func() {}
		crossScreens = func() ([]platform.Screen, error) { return []platform.Screen{{X: 0, Y: 0, W: 1600, H: 1000, Scale: 1}}, nil }
		crossKeysOnlyTo = func(int) func() { return func() {} }
		crossAdminHolds = func() error { return nil }
		crossFrontmostPID = func() int { return int(frontPID.Load()) }
		crossSameApp = func(a, b int) bool { return a == b }
		var polls atomic.Int32
		crossKeyboardIn = func(int, uint32) bool {
			// On second ready() poll, user Cmd+Tab/Alt+Tab'd to an unrelated third app (777).
			if polls.Add(1) >= 2 {
				frontPID.Store(777)
			}
			return false
		}
		crossUserFront = func(int) front { return front{pid: 999} }
		crossRestore = func(front) { restored.Add(1) }
		crossLockFront = func(*Engine) (func(), error) { return func() {}, nil }
		crossMoveCursor = func(*Engine, string, float64, float64, uint32) {}
		crossNow = time.Now
		windowThere = func(x, _ float64) uint32 {
			if x < 450 {
				return src.win.ID
			}
			return dst.win.ID
		}
		windowApart = func(t target, other uint32) bool { return other != t.win.ID }
		keyboardStays = func(int, uint32) bool { return false }
		interrupted = func() bool { return false } // simulate Windows where InputInterrupted is always false
		placePointer = func(float64, float64) {}
		crossHIDPress = func([]platform.PathPoint, float64, int, uint64, func(int) error) error {
			pressed.Add(1)
			return nil
		}

		start := time.Now()
		e := New(nil)
		e.cursor = false
		var outPress press
		err := e.runCrossDrag("s1", src, dst, crossDragGuards{}, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress)
		if !errors.Is(err, errDragTakeover) {
			t.Fatalf("err = %v, want errDragTakeover when user switched to third app during ready wait", err)
		}
		if time.Since(start) > 1500*time.Millisecond {
			t.Fatalf("took %v; should stop immediately instead of waiting for 2.5s timeout", time.Since(start))
		}
		if restored.Load() != 0 || warped.Load() != 0 || pressed.Load() != 0 {
			t.Fatalf("restored=%d warped=%d pressed=%d (all must be 0)", restored.Load(), warped.Load(), pressed.Load())
		}
	})
}

// TestCrossDragClearsStaleMacInterruptFlag models macOS foreground.m where gInterrupted stays 1
// after a prior operation ends its tap and is only cleared when KeysOnlyTo starts a new tap.
// A subsequent cross-window drag after the user has stopped interacting must start its tap first
// so the stale interrupt flag does not permanently block it.
func TestCrossDragClearsStaleMacInterruptFlag(t *testing.T) {
	src := target{app: platform.App{PID: 101, Name: "Source"}, win: platform.Window{ID: 11, X: 0, Y: 0, W: 400, H: 400}}
	dst := target{app: platform.App{PID: 202, Name: "Dest"}, win: platform.Window{ID: 22, X: 500, Y: 0, W: 400, H: 400}}

	origAct, origPt, origPress, origCombo, origLoc, origWarp, origRel, origScr := crossActivate, crossPointIn, crossHIDPress, crossHIDCombo, crossMouseLoc, crossWarpMouse, crossReleaseMods, crossScreens
	origKeys, origAdm, origFr, origSame, origKB, origUF, origRest, origLock, origDelay, origMove, origNow := crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID, crossSameApp, crossKeyboardIn, crossUserFront, crossRestore, crossLockFront, crossSettleDelay, crossMoveCursor, crossNow
	origPlace, origStays, origThere, origApart, origInt := placePointer, keyboardStays, windowThere, windowApart, interrupted
	t.Cleanup(func() {
		crossActivate, crossPointIn, crossHIDPress, crossHIDCombo, crossMouseLoc, crossWarpMouse, crossReleaseMods, crossScreens = origAct, origPt, origPress, origCombo, origLoc, origWarp, origRel, origScr
		crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID, crossSameApp, crossKeyboardIn, crossUserFront, crossRestore, crossLockFront, crossSettleDelay, crossMoveCursor, crossNow = origKeys, origAdm, origFr, origSame, origKB, origUF, origRest, origLock, origDelay, origMove, origNow
		placePointer, keyboardStays, windowThere, windowApart, interrupted = origPlace, origStays, origThere, origApart, origInt
	})

	// Simulate stale gInterrupted = 1 left over from a previous interrupted foreground call.
	var gInterrupted atomic.Bool
	gInterrupted.Store(true)
	var tapStarts, tapEnds atomic.Int32
	var mx, my float64 = 100, 100

	crossSettleDelay = 0
	crossKeysOnlyTo = func(int) func() {
		tapStarts.Add(1)
		gInterrupted.Store(false) // mirrors ucu_keys_only_to resetting gInterrupted = 0
		return func() {
			tapEnds.Add(1)
			// mirrors ucu_keys_to_any NOT clearing gInterrupted
		}
	}
	interrupted = func() bool { return gInterrupted.Load() }
	crossActivate = func(int, uint32) error { return nil }
	crossPointIn = func(int, uint32, float64, float64) bool { return true }
	crossHIDCombo = func(int, uint64) {}
	crossMouseLoc = func() (float64, float64) { return mx, my }
	crossWarpMouse = func(x, y float64) { mx, my = x, y }
	crossReleaseMods = func() {}
	crossScreens = func() ([]platform.Screen, error) { return []platform.Screen{{X: 0, Y: 0, W: 1600, H: 1000, Scale: 1}}, nil }
	crossAdminHolds = func() error { return nil }
	crossFrontmostPID = func() int { return src.app.PID }
	crossSameApp = func(a, b int) bool { return a == b }
	crossKeyboardIn = func(pid int, _ uint32) bool { return pid == src.app.PID }
	crossUserFront = func(int) front { return front{pid: 999} }
	crossRestore = func(front) {}
	crossLockFront = func(*Engine) (func(), error) { return func() {}, nil }
	crossMoveCursor = func(*Engine, string, float64, float64, uint32) {}
	placePointer = func(x, y float64) { mx, my = x, y }
	keyboardStays = func(int, uint32) bool { return true }
	windowThere = func(x, _ float64) uint32 {
		if x < 450 {
			return src.win.ID
		}
		return dst.win.ID
	}
	windowApart = func(t target, other uint32) bool { return other != t.win.ID }
	completed := false
	crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
		for i := range pts {
			if err := before(i); err != nil {
				return platform.UnwrapRetreat(err)
			}
			mx, my = pts[i].X, pts[i].Y
		}
		if err := before(len(pts)); err != nil {
			return platform.UnwrapRetreat(err)
		}
		completed = true
		return nil
	}

	e := New(nil)
	e.cursor = false
	var outPress press
	if err := e.runCrossDrag("s1", src, dst, crossDragGuards{}, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress); err != nil {
		t.Fatalf("stale interrupt flag blocked subsequent cross-window drag: %v", err)
	}
	if !completed {
		t.Fatal("cross-window drag did not complete")
	}
	if tapStarts.Load() != 1 || tapEnds.Load() != 1 {
		t.Fatalf("tap lifecycle mismatch: starts=%d ends=%d, want 1/1", tapStarts.Load(), tapEnds.Load())
	}
}

// TestCrossDragPaymentBindingIncludesRowWordsAndRole verifies that cross-window payment
// confirmations bind to BOTH endpoints' row text, control role, and web frame chain so that
// a late approval for one list row ("Order 1") cannot match a retry after the page recycles
// the same element ID and button label ("Upload") for another row ("Order 2"), nor when the
// control's role or source row text changes.
func TestCrossDragPaymentBindingIncludesRowWordsAndRole(t *testing.T) {
	origURLs, origURL, origTree, origChrom, origAsk := webURLsOf, webURLOf, treeOf, crossChromium, askPaymentScoped
	t.Cleanup(func() {
		webURLsOf, webURLOf, treeOf, crossChromium, askPaymentScoped = origURLs, origURL, origTree, origChrom, origAsk
	})

	src := target{app: platform.App{PID: 101, Name: "Finder", BundleID: "com.apple.finder", Path: "/System/Library/CoreServices/Finder.app"}, win: platform.Window{ID: 11, Title: "Files"}}
	dst := target{app: platform.App{PID: 202, Name: "Chrome", BundleID: "com.google.Chrome", Path: "/Applications/Google Chrome.app"}, win: platform.Window{ID: 22, Title: "Checkout"}}
	srcKey, dstKey := appKey(src.app), appKey(dst.app)
	ctl := withRules(t, rulesJSON(t, []string{srcKey, dstKey}, nil, true))
	e := New(ctl)
	e.cursor = false

	fileNode := &platform.Node{ID: 1, Role: "AXRow", Label: "receipt.pdf"}
	uploadBtn := &platform.Node{ID: 7, Role: "AXButton", Label: "Upload", Web: true}
	uploadGroup := &platform.Node{ID: 7, Role: "AXGroup", Label: "Upload", Web: true}

	crossChromium = func(pid int) bool { return pid == dst.app.PID }
	webURLsOf = func(pid int, _ uint32, _ int) []string {
		if pid == dst.app.PID {
			return []string{"https://shop.example/checkout"}
		}
		return nil
	}
	webURLOf = func(int, uint32, int) string { return "" }
	treeOf = func(int, uint32, int, int, int) (*platform.Snapshot, error) { return &platform.Snapshot{}, nil }

	var captured []control.RiskyScope
	askPaymentScoped = func(_ *control.Controller, _ context.Context, _, _, _, _ string, scope control.RiskyScope, _ control.Aside) error {
		captured = append(captured, scope)
		return nil
	}

	srcRow1 := []string{"Receipt 1", "10 KB"}
	srcRow2 := []string{"Receipt 2", "10 KB"}
	order1 := []string{"Order 1", "$10", "Upload"}
	order2 := []string{"Order 2", "$999", "Upload"}

	call := func(dstNode *platform.Node, sWords, dWords []string) control.RiskyScope {
		t.Helper()
		before := len(captured)
		if err := e.confirmCrossDragEndpoints("s1", src, dst, srcKey, dstKey, false, fileNode, dstNode, sWords, dWords, 100, 100, 600, 100); err != nil {
			t.Fatalf("confirmCrossDragEndpoints: %v", err)
		}
		if len(captured) != before+1 {
			t.Fatalf("expected 1 scoped payment call, got %d", len(captured)-before)
		}
		return captured[len(captured)-1]
	}

	scOrder1 := call(uploadBtn, srcRow1, order1)
	scOrder1Repeat := call(uploadBtn, srcRow1, order1)
	scOrder2 := call(uploadBtn, srcRow1, order2)
	scSrcRow2 := call(uploadBtn, srcRow2, order1)
	scRoleChanged := call(uploadGroup, srcRow1, order1)

	if scOrder1.Key != scOrder1Repeat.Key {
		t.Fatalf("identical drag produced unstable keys: %q vs %q", scOrder1.Key, scOrder1Repeat.Key)
	}
	if scOrder1.Key == scOrder2.Key {
		t.Fatalf("Order 1 and Order 2 with recycled ID/label produced identical key %q", scOrder1.Key)
	}
	if scOrder1.Key == scSrcRow2.Key {
		t.Fatalf("different source row words produced identical key %q", scOrder1.Key)
	}
	if scOrder1.Key == scRoleChanged.Key {
		t.Fatalf("changed node role (AXButton vs AXGroup) produced identical key %q", scOrder1.Key)
	}
	if !slices.Contains(scOrder1.Places, windowPlace(src)) || !slices.Contains(scOrder1.Places, windowPlace(dst)) || !slices.Contains(scOrder1.Places, webOf(dst.app)) {
		t.Fatalf("scoped payment missing both endpoint places: %+v", scOrder1.Places)
	}
}

// TestCrossDragDisappearedElementNotReplacedBySameNameControl verifies that when an
// element-id source or destination disappears (seeNode fails), recheckDragNode and
// runCrossDrag refuse even if hit-testing at (x, y) finds a different node with the exact
// same role and label (e.g. a refreshed form replacing the original upload area), both
// before pressing and before dropping.
func TestCrossDragDisappearedElementNotReplacedBySameNameControl(t *testing.T) {
	origSee, origElemAt, origRowWords, origWithin := seeNode, elementAt, rowWords, isWithin
	origAct, origPt, origPress, origCombo, origLoc, origWarp, origRel, origScr := crossActivate, crossPointIn, crossHIDPress, crossHIDCombo, crossMouseLoc, crossWarpMouse, crossReleaseMods, crossScreens
	origKeys, origAdm, origFr, origSame, origKB, origUF, origRest, origLock, origDelay, origMove := crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID, crossSameApp, crossKeyboardIn, crossUserFront, crossRestore, crossLockFront, crossSettleDelay, crossMoveCursor
	origPlace, origStays, origThere, origApart, origInt := placePointer, keyboardStays, windowThere, windowApart, interrupted
	t.Cleanup(func() {
		seeNode, elementAt, rowWords, isWithin = origSee, origElemAt, origRowWords, origWithin
		crossActivate, crossPointIn, crossHIDPress, crossHIDCombo, crossMouseLoc, crossWarpMouse, crossReleaseMods, crossScreens = origAct, origPt, origPress, origCombo, origLoc, origWarp, origRel, origScr
		crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID, crossSameApp, crossKeyboardIn, crossUserFront, crossRestore, crossLockFront, crossSettleDelay, crossMoveCursor = origKeys, origAdm, origFr, origSame, origKB, origUF, origRest, origLock, origDelay, origMove
		placePointer, keyboardStays, windowThere, windowApart, interrupted = origPlace, origStays, origThere, origApart, origInt
	})

	src := target{app: platform.App{PID: 101, Name: "Source"}, win: platform.Window{ID: 11, X: 0, Y: 0, W: 400, H: 400}}
	dst := target{app: platform.App{PID: 202, Name: "Dest"}, win: platform.Window{ID: 22, X: 500, Y: 0, W: 400, H: 400}}

	srcOrig := &platform.Node{ID: 5, Role: "AXGroup", Label: "Upload file", X: 80, Y: 80, W: 120, H: 40}
	srcReplacement := &platform.Node{ID: 505, Role: "AXGroup", Label: "Upload file", X: 80, Y: 80, W: 120, H: 40}
	dstOrig := &platform.Node{ID: 7, Role: "AXGroup", Label: "Upload file", X: 580, Y: 80, W: 120, H: 40}
	dstReplacement := &platform.Node{ID: 707, Role: "AXGroup", Label: "Upload file", X: 580, Y: 80, W: 120, H: 40}

	rowWords = func(int, uint32, int) []string { return nil }
	isWithin = func(int, uint32, int, int) bool { return false }

	// Direct check: seeNode fails while elementAt returns a different node with identical role and label.
	seeNode = func(target, int) (*platform.Node, error) { return nil, errors.New("element gone") }
	elementAt = func(int, uint32, float64, float64) (*platform.Node, error) { return dstReplacement, nil }
	if err := recheckDragNode(dst, &spot{n: dstOrig, x: 600, y: 100}, dstOrig, nil, 600, 100); !errors.Is(err, errMoved) {
		t.Fatalf("disappeared element-id target replaced by same-name control: got %v, want errMoved", err)
	}

	// End-to-end runCrossDrag checks before press (source gone) and before release (destination gone).
	var mx, my float64 = 100, 100
	crossSettleDelay = 0
	crossActivate = func(int, uint32) error { return nil }
	crossPointIn = func(int, uint32, float64, float64) bool { return true }
	crossHIDCombo = func(int, uint64) {}
	crossMouseLoc = func() (float64, float64) { return mx, my }
	crossWarpMouse = func(x, y float64) { mx, my = x, y }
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
	crossMoveCursor = func(*Engine, string, float64, float64, uint32) {}
	placePointer = func(x, y float64) { mx, my = x, y }
	keyboardStays = func(int, uint32) bool { return true }
	windowThere = func(x, _ float64) uint32 {
		if x < 450 {
			return src.win.ID
		}
		return dst.win.ID
	}
	windowApart = func(t target, other uint32) bool { return other != t.win.ID }
	interrupted = func() bool { return false }

	srcSpot := &spot{n: srcOrig, x: 100, y: 100}
	dstSpot := &spot{n: dstOrig, x: 600, y: 100}
	guards := crossDragGuards{
		checkSrc: func() error { return recheckDragNode(src, srcSpot, srcOrig, nil, 100, 100) },
		checkDst: func() error { return recheckDragNode(dst, dstSpot, dstOrig, nil, 600, 100) },
	}

	// Case A: source disappears before pressing while another same-name control sits at (100, 100).
	seeNode = func(t target, id int) (*platform.Node, error) {
		if t.app.PID == src.app.PID && id == srcOrig.ID {
			return nil, errors.New("source element gone")
		}
		return dstOrig, nil
	}
	elementAt = func(pid int, _ uint32, _, _ float64) (*platform.Node, error) {
		if pid == src.app.PID {
			return srcReplacement, nil
		}
		return dstOrig, nil
	}
	pressed := false
	crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
		if err := before(0); err != nil {
			return platform.UnwrapRetreat(err)
		}
		pressed = true
		return nil
	}
	e := New(nil)
	e.cursor = false
	var outPress press
	if err := e.runCrossDrag("s1", src, dst, guards, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress); !errors.Is(err, errMoved) || pressed {
		t.Fatalf("source gone before press: err=%v pressed=%v, want errMoved and pressed=false", err, pressed)
	}

	// Case B: destination disappears before dropping while another same-name control takes its place.
	mx, my = 100, 100
	dstGone := false
	seeNode = func(t target, id int) (*platform.Node, error) {
		if t.app.PID == src.app.PID && id == srcOrig.ID {
			return srcOrig, nil
		}
		if t.app.PID == dst.app.PID && id == dstOrig.ID {
			if dstGone {
				return nil, errors.New("destination element gone")
			}
			return dstOrig, nil
		}
		return nil, errors.New("unknown element")
	}
	elementAt = func(pid int, _ uint32, _, _ float64) (*platform.Node, error) {
		if pid == src.app.PID {
			return srcOrig, nil
		}
		if dstGone {
			return dstReplacement, nil
		}
		return dstOrig, nil
	}
	dropped := false
	retreated := false
	crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
		if err := before(0); err != nil {
			return platform.UnwrapRetreat(err)
		}
		mx, my = pts[len(pts)-1].X, pts[len(pts)-1].Y
		dstGone = true
		if err := before(len(pts)); err != nil {
			retreated = platform.IsRetreat(err)
			return platform.UnwrapRetreat(err)
		}
		dropped = true
		return nil
	}
	if err := e.runCrossDrag("s1", src, dst, guards, 100, 100, 600, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress); !errors.Is(err, errMoved) || dropped || !retreated {
		t.Fatalf("destination gone before drop: err=%v dropped=%v retreated=%v, want errMoved with Retreat and dropped=false", err, dropped, retreated)
	}
}

// TestCrossDragPointerLagAndLateralTakeover verifies:
// 1. When the WindowServer pointer readout lags one step behind posted drag events on a long
//    cross-window drag (step distance > 8 pt), the pointer still lies on the recent drag
//    segment and is NOT misclassified as user takeover.
// 2. When the user actually pulls the pointer laterally off the drag path (>= 8 pt) or holds
//    it back while the drag moves on, takeover IS still caught cleanly without Escape/warp/restore.
func TestCrossDragPointerLagAndLateralTakeover(t *testing.T) {
	src := target{app: platform.App{PID: 101, Name: "Source"}, win: platform.Window{ID: 11, X: 0, Y: 0, W: 400, H: 400}}
	dst := target{app: platform.App{PID: 202, Name: "Dest"}, win: platform.Window{ID: 22, X: 500, Y: 0, W: 400, H: 400}}

	origAct, origPt, origPress, origCombo, origLoc, origWarp, origRel, origScr := crossActivate, crossPointIn, crossHIDPress, crossHIDCombo, crossMouseLoc, crossWarpMouse, crossReleaseMods, crossScreens
	origKeys, origAdm, origFr, origSame, origKB, origUF, origRest, origLock, origDelay, origMove, origNow := crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID, crossSameApp, crossKeyboardIn, crossUserFront, crossRestore, crossLockFront, crossSettleDelay, crossMoveCursor, crossNow
	origPlace, origStays, origThere, origApart, origInt := placePointer, keyboardStays, windowThere, windowApart, interrupted
	t.Cleanup(func() {
		crossActivate, crossPointIn, crossHIDPress, crossHIDCombo, crossMouseLoc, crossWarpMouse, crossReleaseMods, crossScreens = origAct, origPt, origPress, origCombo, origLoc, origWarp, origRel, origScr
		crossKeysOnlyTo, crossAdminHolds, crossFrontmostPID, crossSameApp, crossKeyboardIn, crossUserFront, crossRestore, crossLockFront, crossSettleDelay, crossMoveCursor, crossNow = origKeys, origAdm, origFr, origSame, origKB, origUF, origRest, origLock, origDelay, origMove, origNow
		placePointer, keyboardStays, windowThere, windowApart, interrupted = origPlace, origStays, origThere, origApart, origInt
	})

	setup := func(t *testing.T) (*float64, *float64, *atomic.Int32, *atomic.Int32, *atomic.Int32) {
		t.Helper()
		mx, my := 100.0, 100.0
		var escapes, warps, restores atomic.Int32
		crossSettleDelay = 0
		crossActivate = func(int, uint32) error { return nil }
		crossPointIn = func(int, uint32, float64, float64) bool { return true }
		crossHIDCombo = func(key int, _ uint64) {
			if key == platform.KeyEscape {
				escapes.Add(1)
			}
		}
		crossMouseLoc = func() (float64, float64) { return mx, my }
		crossWarpMouse = func(x, y float64) { warps.Add(1); mx, my = x, y }
		crossReleaseMods = func() {}
		crossScreens = func() ([]platform.Screen, error) { return []platform.Screen{{X: 0, Y: 0, W: 1600, H: 1000, Scale: 1}}, nil }
		crossKeysOnlyTo = func(int) func() { return func() {} }
		crossAdminHolds = func() error { return nil }
		crossFrontmostPID = func() int { return src.app.PID }
		crossSameApp = func(a, b int) bool { return a == b }
		crossKeyboardIn = func(pid int, _ uint32) bool { return pid == src.app.PID }
		crossUserFront = func(int) front { return front{pid: 999} }
		crossRestore = func(front) { restores.Add(1) }
		crossLockFront = func(*Engine) (func(), error) { return func() {}, nil }
		crossMoveCursor = func(*Engine, string, float64, float64, uint32) {}
		crossNow = time.Now
		placePointer = func(x, y float64) { mx, my = x, y }
		keyboardStays = func(int, uint32) bool { return true }
		windowThere = func(x, _ float64) uint32 {
			if x < 450 {
				return src.win.ID
			}
			return dst.win.ID
		}
		windowApart = func(t target, other uint32) bool { return other != t.win.ID }
		interrupted = func() bool { return false }
		return &mx, &my, &escapes, &warps, &restores
	}

	t.Run("one-step WindowServer pointer lag on long drag completes", func(t *testing.T) {
		mx, my, escapes, warps, restores := setup(t)
		completed := false
		maxLag := 0.0
		crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
			dwellIdx := len(pts) - 1 // repeated endpoint after 125ms dwell
			for i := range pts {
				// Simulate macOS WindowServer pointer location lagging one step behind the
				// previously posted drag event during active motion (~16ms steps); once the
				// pointer rests 125ms at the destination before the repeated endpoint, the
				// readout has caught up to the destination.
				if i == dwellIdx {
					*mx, *my = pts[i-1].X, pts[i-1].Y
				} else if i >= 2 {
					*mx, *my = pts[i-2].X, pts[i-2].Y
					if d := math.Hypot(pts[i-1].X-pts[i-2].X, pts[i-1].Y-pts[i-2].Y); d > maxLag {
						maxLag = d
					}
				}
				if err := before(i); err != nil {
					return platform.UnwrapRetreat(err)
				}
			}
			// After dropPause dwell at the destination, the real pointer has caught up to the end.
			*mx, *my = pts[len(pts)-1].X, pts[len(pts)-1].Y
			if err := before(len(pts)); err != nil {
				return platform.UnwrapRetreat(err)
			}
			completed = true
			return nil
		}
		e := New(nil)
		e.cursor = false
		var outPress press
		if err := e.runCrossDrag("s1", src, dst, crossDragGuards{}, 100, 100, 660, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress); err != nil {
			t.Fatalf("lagging pointer on long drag (max step %.1f pt) falsely aborted: %v", maxLag, err)
		}
		if !completed || maxLag < 15 {
			t.Fatalf("completed=%v maxLag=%.1f (expected completed=true with step > 15 pt)", completed, maxLag)
		}
		if escapes.Load() != 0 || warps.Load() != 1 || restores.Load() != 1 {
			t.Fatalf("escapes=%d warps=%d restores=%d, want 0/1/1", escapes.Load(), warps.Load(), restores.Load())
		}
	})

	t.Run("user pulls pointer laterally off drag path stops cleanly", func(t *testing.T) {
		mx, my, escapes, warps, restores := setup(t)
		var retreated bool
		stoppedAt := -1
		crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
			mid := len(pts) / 2
			for i := range pts {
				if i == mid {
					// User pulls pointer 14 pt laterally off the path.
					*mx, *my = pts[i-1].X, pts[i-1].Y+14
				} else if i >= 2 {
					*mx, *my = pts[i-2].X, pts[i-2].Y
				}
				if err := before(i); err != nil {
					stoppedAt = i
					retreated = platform.IsRetreat(err)
					return platform.UnwrapRetreat(err)
				}
			}
			return before(len(pts))
		}
		e := New(nil)
		e.cursor = false
		var outPress press
		err := e.runCrossDrag("s1", src, dst, crossDragGuards{}, 100, 100, 660, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress)
		if !errors.Is(err, errDragTakeover) {
			t.Fatalf("lateral user pull: err=%v, want errDragTakeover", err)
		}
		if stoppedAt != len(outPress.pts)/2 {
			t.Fatalf("stoppedAt=%d, want immediate stop at mid=%d", stoppedAt, len(outPress.pts)/2)
		}
		if retreated || escapes.Load() != 0 || warps.Load() != 0 || restores.Load() != 0 {
			t.Fatalf("after takeover: retreated=%v escapes=%d warps=%d restores=%d (all must be false/0)",
				retreated, escapes.Load(), warps.Load(), restores.Load())
		}
	})

	t.Run("user pulls pointer back along path during destination dwell stops before re-pulling", func(t *testing.T) {
		mx, my, escapes, warps, restores := setup(t)
		var retreated bool
		stoppedAt := -1
		crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
			dwellIdx := len(pts) - 1 // second identical endpoint point sent midway through dropPause
			for i := range pts {
				if i == dwellIdx {
					// After first arriving at destination, during the 125ms dwell before the
					// repeated endpoint event, the user pulls the mouse 20 pt back along the
					// incoming path toward the start.
					end := pts[dwellIdx-1]
					*mx, *my = end.X-20, end.Y
				} else if i >= 2 {
					*mx, *my = pts[i-2].X, pts[i-2].Y
				}
				if err := before(i); err != nil {
					stoppedAt = i
					retreated = platform.IsRetreat(err)
					return platform.UnwrapRetreat(err)
				}
			}
			*mx, *my = pts[len(pts)-1].X, pts[len(pts)-1].Y
			return before(len(pts))
		}
		e := New(nil)
		e.cursor = false
		var outPress press
		err := e.runCrossDrag("s1", src, dst, crossDragGuards{}, 100, 100, 660, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress)
		if !errors.Is(err, errDragTakeover) {
			t.Fatalf("pull back along path during destination dwell: err=%v, want errDragTakeover", err)
		}
		if stoppedAt != len(outPress.pts)-1 {
			t.Fatalf("stoppedAt=%d, want immediate stop at dwell checkpoint %d", stoppedAt, len(outPress.pts)-1)
		}
		if retreated || escapes.Load() != 0 || warps.Load() != 0 || restores.Load() != 0 {
			t.Fatalf("after dwell pullback takeover: retreated=%v escapes=%d warps=%d restores=%d (all must be false/0)",
				retreated, escapes.Load(), warps.Load(), restores.Load())
		}
	})

	t.Run("20ms two-step WindowServer lag on 10ms straight drag completes", func(t *testing.T) {
		mx, my, escapes, warps, restores := setup(t)
		completed := false
		maxLag := 0.0
		crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
			dwellIdx := len(pts) - 1
			for i := range pts {
				// Mirrors real macOS Finder drag measurement: straightStep is 10 ms (~24.7 pt/step)
				// and WindowServer pointer readout lagged 20 ms (2 steps, exactly at pts[i-3]).
				if i == dwellIdx {
					*mx, *my = pts[i-1].X, pts[i-1].Y
				} else if i >= 3 {
					*mx, *my = pts[i-3].X, pts[i-3].Y
					if d := math.Hypot(pts[i-1].X-pts[i-3].X, pts[i-1].Y-pts[i-3].Y); d > maxLag {
						maxLag = d
					}
				} else if i >= 1 {
					*mx, *my = pts[0].X, pts[0].Y
				}
				if err := before(i); err != nil {
					return platform.UnwrapRetreat(err)
				}
			}
			*mx, *my = pts[len(pts)-1].X, pts[len(pts)-1].Y
			if err := before(len(pts)); err != nil {
				return platform.UnwrapRetreat(err)
			}
			completed = true
			return nil
		}
		e := New(nil)
		e.cursor = false
		var outPress press
		if err := e.runCrossDrag("s1", src, dst, crossDragGuards{}, 100, 100, 660, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress); err != nil {
			t.Fatalf("20ms two-step lag on straight drag (max lag %.1f pt) falsely aborted: %v", maxLag, err)
		}
		if !completed || maxLag < 40 {
			t.Fatalf("completed=%v maxLag=%.1f, want completed=true with lag > 40 pt", completed, maxLag)
		}
		if escapes.Load() != 0 || warps.Load() != 1 || restores.Load() != 1 {
			t.Fatalf("escapes=%d warps=%d restores=%d, want 0/1/1", escapes.Load(), warps.Load(), restores.Load())
		}
	})

	t.Run("user pulls pointer backward along path within lag window stops immediately", func(t *testing.T) {
		mx, my, escapes, warps, restores := setup(t)
		var retreated bool
		stoppedAt := -1
		crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
			mid := len(pts) / 2
			for i := range pts {
				if i == mid {
					// At i=mid-1 the real pointer was already observed at pts[mid-2]; now the user
					// pulls it 16 pt backward along the exact drag line (dist=0, still inside the
					// 60 ms lag window). Monotonic arc-length tracking must stop on this very step.
					*mx, *my = pts[mid-2].X-16, pts[mid-2].Y
				} else if i >= 1 {
					*mx, *my = pts[i-1].X, pts[i-1].Y
				}
				if err := before(i); err != nil {
					stoppedAt = i
					retreated = platform.IsRetreat(err)
					return platform.UnwrapRetreat(err)
				}
			}
			return before(len(pts))
		}
		e := New(nil)
		e.cursor = false
		var outPress press
		err := e.runCrossDrag("s1", src, dst, crossDragGuards{}, 100, 100, 660, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress)
		if !errors.Is(err, errDragTakeover) {
			t.Fatalf("backward pull along path: err=%v, want errDragTakeover", err)
		}
		if stoppedAt != len(outPress.pts)/2 {
			t.Fatalf("stoppedAt=%d, want immediate stop at mid=%d", stoppedAt, len(outPress.pts)/2)
		}
		if retreated || escapes.Load() != 0 || warps.Load() != 0 || restores.Load() != 0 {
			t.Fatalf("after backward pull takeover: retreated=%v escapes=%d warps=%d restores=%d (all must be false/0)",
				retreated, escapes.Load(), warps.Load(), restores.Load())
		}
	})

	t.Run("user holds pointer stationary mid-drag stops once outside lag window", func(t *testing.T) {
		mx, my, escapes, warps, restores := setup(t)
		var retreated bool
		stoppedAt := -1
		crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
			holdAt := 6
			var holdX, holdY float64
			for i := range pts {
				if i < holdAt {
					if i >= 2 {
						*mx, *my = pts[i-2].X, pts[i-2].Y
					}
					holdX, holdY = *mx, *my
				} else {
					// User holds the pointer still while the drag keeps posting steps.
					*mx, *my = holdX, holdY
				}
				if err := before(i); err != nil {
					stoppedAt = i
					retreated = platform.IsRetreat(err)
					return platform.UnwrapRetreat(err)
				}
			}
			return before(len(pts))
		}
		e := New(nil)
		e.cursor = false
		var outPress press
		err := e.runCrossDrag("s1", src, dst, crossDragGuards{}, 100, 100, 660, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress)
		if !errors.Is(err, errDragTakeover) {
			t.Fatalf("held-still pointer: err=%v, want errDragTakeover", err)
		}
		if stoppedAt < 6 || stoppedAt >= len(outPress.pts)-1 {
			t.Fatalf("stoppedAt=%d (len=%d), want stop promptly mid-drag before reaching destination", stoppedAt, len(outPress.pts))
		}
		if retreated || escapes.Load() != 0 || warps.Load() != 0 || restores.Load() != 0 {
			t.Fatalf("after held-still takeover: retreated=%v escapes=%d warps=%d restores=%d (all must be false/0)",
				retreated, escapes.Load(), warps.Load(), restores.Load())
		}
	})

	t.Run("user pulls pointer backward by exactly 8 pt along path stops immediately", func(t *testing.T) {
		mx, my, escapes, warps, restores := setup(t)
		var retreated bool
		stoppedAt := -1
		crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
			mid := len(pts) / 2
			for i := range pts {
				if i == mid {
					// Boundary check matching the >= 8 pt lateral threshold: pulling back by
					// exactly 8 pt along the exact drag line must stop on this step.
					*mx, *my = pts[mid-2].X-8, pts[mid-2].Y
				} else if i >= 1 {
					*mx, *my = pts[i-1].X, pts[i-1].Y
				}
				if err := before(i); err != nil {
					stoppedAt = i
					retreated = platform.IsRetreat(err)
					return platform.UnwrapRetreat(err)
				}
			}
			return before(len(pts))
		}
		e := New(nil)
		e.cursor = false
		var outPress press
		err := e.runCrossDrag("s1", src, dst, crossDragGuards{}, 100, 100, 660, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress)
		if !errors.Is(err, errDragTakeover) {
			t.Fatalf("exact 8 pt backward pull: err=%v, want errDragTakeover", err)
		}
		if stoppedAt != len(outPress.pts)/2 {
			t.Fatalf("stoppedAt=%d, want immediate stop at mid=%d", stoppedAt, len(outPress.pts)/2)
		}
		if retreated || escapes.Load() != 0 || warps.Load() != 0 || restores.Load() != 0 {
			t.Fatalf("after exact 8 pt backward pull: retreated=%v escapes=%d warps=%d restores=%d (all must be false/0)",
				retreated, escapes.Load(), warps.Load(), restores.Load())
		}
	})

	t.Run("system stall over 60ms rejects stale pointer from before stall", func(t *testing.T) {
		mx, my, escapes, warps, restores := setup(t)
		clock := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		crossNow = func() time.Time { return clock }
		var retreated bool
		stoppedAt := -1
		crossHIDPress = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
			mid := len(pts) / 2
			for i := range pts {
				if i > 0 {
					step := time.Duration((pts[i].At - pts[i-1].At) * float64(time.Second))
					clock = clock.Add(step)
				}
				if i == mid {
					// Simulate a 100 ms system stall after pts[mid-1] was posted: scheduled
					// path timestamps still differ by only 10-20 ms, but the pointer staying
					// at pts[mid-2] is now 100 ms stale and must trigger user takeover.
					clock = clock.Add(100 * time.Millisecond)
					*mx, *my = pts[mid-2].X, pts[mid-2].Y
				} else if i >= 2 {
					*mx, *my = pts[i-2].X, pts[i-2].Y
				}
				if err := before(i); err != nil {
					stoppedAt = i
					retreated = platform.IsRetreat(err)
					return platform.UnwrapRetreat(err)
				}
			}
			return before(len(pts))
		}
		e := New(nil)
		e.cursor = false
		var outPress press
		err := e.runCrossDrag("s1", src, dst, crossDragGuards{}, 100, 100, 660, 100, pathOpts{dropPause: 0.25}, 0, func() error { return nil }, &outPress)
		if !errors.Is(err, errDragTakeover) {
			t.Fatalf("100ms stall with stale pointer: err=%v, want errDragTakeover", err)
		}
		if stoppedAt != len(outPress.pts)/2 {
			t.Fatalf("stoppedAt=%d, want immediate stop at mid=%d", stoppedAt, len(outPress.pts)/2)
		}
		if retreated || escapes.Load() != 0 || warps.Load() != 0 || restores.Load() != 0 {
			t.Fatalf("after stall takeover: retreated=%v escapes=%d warps=%d restores=%d (all must be false/0)",
				retreated, escapes.Load(), warps.Load(), restores.Load())
		}
	})
}
