package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"ucu/internal/platform"
)

// Files were tidied up with the foreground, 27 s of it, because UCU's own note said so, and
// Ctrl+Space, meant to select several, opened PowerToys' preview (2026-12-12). This does the
// same work in the background: the files move, and File Explorer never comes forward. It
// takes the clipboard (cut and paste) and deletes nothing. On 2026-12-13 the untouched
// destination window took the foreground during paste; the foreground was also empty for
// over a minute during folder creation in a real Codex run.
func TestExplorerInBackground(t *testing.T) {
	e, call := testEngine(t)

	// Names without an extension: File Explorer may hide those.
	stamp := fmt.Sprint(time.Now().UnixNano() % 1e6)
	fromName, toName := "ucu-from-"+stamp, "ucu-to-"+stamp
	from, to := filepath.Join(t.TempDir(), fromName), filepath.Join(t.TempDir(), toName)
	for _, dir := range []string{filepath.Join(from, "ucu inner"), to} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"ucu one", "ucu two", "ucu three", "ucu four"} {
		if err := os.WriteFile(filepath.Join(from, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var pid int
	window := func(title string) uint32 {
		for _, a := range explorers(t) {
			wins, _ := platform.Windows(a.PID)
			for _, w := range wins {
				if strings.Contains(w.Title, title) {
					pid = a.PID
					return w.ID
				}
			}
		}
		return 0
	}
	open := func(dir, title string) uint32 {
		call("open_app", map[string]any{"app": dir})
		var w uint32
		if !within(10*time.Second, func() bool { w = window(title); return w != 0 }) {
			t.Fatalf("no window for %s", dir)
		}
		// Wide and high enough to show every file: a list tells of those in view alone, and
		// a narrow saved Explorer window pushes Details rows' centers past the right edge.
		was := windowSize(pid, w)
		_ = platform.AXWindow(pid, w, "resize", 0, 0, max(was.W, 1400), max(was.H, 1200))
		t.Cleanup(func() {
			_ = platform.AXWindow(pid, w, "resize", 0, 0, max(was.W, 1280), max(was.H, 860))
			call("manage_window", map[string]any{"app": fmt.Sprint(pid), "window": fmt.Sprint(w), "action": "close"})
		})
		return w
	}
	a, b := open(from, fromName), open(to, toName)
	if a == b {
		t.Skip("File Explorer opens folders as tabs of one window here")
	}
	time.Sleep(time.Second)
	user := startForm(t)
	bringFront(t, user.pid, user.window)

	fronts, stop := watchFront()
	defer stop()
	in := func(w uint32, args map[string]any) map[string]any { return onWindow(pid, w, args) }
	selected := func(w uint32, want ...string) {
		t.Helper()
		var got []string
		if !within(3*time.Second, func() bool {
			got = nil
			snap, err := platform.AXSnapshot(pid, w, 2000, 0, 0)
			if err != nil {
				return false
			}
			for _, n := range snap.Nodes {
				if n.Selected && strings.HasPrefix(n.Label, "ucu ") && !slices.Contains(got, n.Label) {
					got = append(got, n.Label)
				}
			}
			slices.Sort(got)
			return slices.Equal(got, want)
		}) {
			t.Errorf("selected: %q, want %q", got, want)
		}
	}
	exists := func(what string, paths ...string) {
		t.Helper()
		if !within(5*time.Second, func() bool {
			for _, p := range paths {
				if _, err := os.Stat(p); err != nil {
					return false
				}
			}
			return true
		}) {
			t.Errorf("%s: not there: %q", what, paths)
		}
	}

	call("press_key", in(a, map[string]any{"key": "ctrl+shift+n"}))
	call("type_text", in(a, map[string]any{"text": "first folder"}))
	call("press_key", in(a, map[string]any{"key": "Return"}))
	exists("a new folder before clicking the file list", filepath.Join(from, "first folder"))

	// Ctrl+Shift+5 is File Explorer's List view. The earlier test used
	// whichever view happened to be saved and clicked by name only.
	call("press_key", in(a, map[string]any{"key": "ctrl+shift+5"}))
	call("click", in(a, map[string]any{"target": "ucu one"}))
	selected(a, "ucu one")
	snap, err := platform.AXSnapshot(pid, a, 2000, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	find := func(name string) (platform.Node, int) {
		t.Helper()
		for i, n := range snap.Nodes {
			if n.Label == name && n.HasAction("Press") && n.W > 0 && n.H > 0 {
				return n, i
			}
		}
		t.Fatalf("no file item %q in the list", name)
		return platform.Node{}, -1
	}
	two, _ := find("ucu two")
	three, threeIdx := find("ucu three")
	beforeX, beforeY := platform.MouseLocation()
	toggle := func(args map[string]any, want string) {
		t.Helper()
		args["modifiers"] = "ctrl"
		if said := call("click", in(a, args)); !strings.Contains(said, want) {
			t.Errorf("expected %q, got %q", want, said)
		}
	}
	toggle(map[string]any{"element": two.ID}, "added to the selection")
	selected(a, "ucu one", "ucu two")
	win := windowSize(pid, a)
	view := NewView(win.X, win.Y, win.W, win.H)
	// Also intersect with the enclosing AXList viewport so Details-view rows never pick a
	// midpoint over File Explorer's right-hand Details pane.
	clickBox := three
	for i := threeIdx - 1; i >= 0; i-- {
		p := snap.Nodes[i]
		if p.Depth < three.Depth && p.Role == "AXList" && p.W > 0 && p.H > 0 {
			x0, y0 := max(clickBox.X, p.X), max(clickBox.Y, p.Y)
			x1, y1 := min(clickBox.X+clickBox.W, p.X+p.W), min(clickBox.Y+clickBox.H, p.Y+p.H)
			if x1 > x0 && y1 > y0 {
				clickBox.X, clickBox.Y, clickBox.W, clickBox.H = x0, y0, x1-x0, y1-y0
			}
			break
		}
	}
	gx, gy, ok := visiblePointInWindow(&clickBox, win, clickBox.X+clickBox.W/2, clickBox.Y+clickBox.H/2)
	if !ok {
		gx, gy = clickBox.X+clickBox.W/2, clickBox.Y+clickBox.H/2
	}
	x, y := view.ToPixel(gx, gy)
	// An explicitly zero hold means a single click, just as leaving it out does.
	toggle(map[string]any{"x": x, "y": y, "hold": 0}, "added to the selection")
	selected(a, "ucu one", "ucu three", "ucu two")
	toggle(map[string]any{"x": x, "y": y}, "removed from the selection")
	selected(a, "ucu one", "ucu two")
	if nowX, nowY := platform.MouseLocation(); nowX != beforeX || nowY != beforeY {
		t.Errorf("physical pointer moved from (%g,%g) to (%g,%g)", beforeX, beforeY, nowX, nowY)
	}

	call("press_key", in(a, map[string]any{"key": "ctrl+x"}))
	pasteStarted := time.Now()
	call("press_key", in(b, map[string]any{"key": "ctrl+v"}))
	exists("cut and paste", filepath.Join(to, "ucu one"), filepath.Join(to, "ucu two"))
	pasteEnded := time.Now()
	if platform.KeyboardWindow() != user.window {
		t.Error("paste did not return the foreground to the user")
	}

	call("press_key", in(b, map[string]any{"key": "ctrl+shift+n"}))
	time.Sleep(time.Second)
	call("type_text", in(b, map[string]any{"text": "ucu new"}))
	call("press_key", in(b, map[string]any{"key": "Return"}))
	exists("a new folder, named", filepath.Join(to, "ucu new"))

	call("click", in(a, map[string]any{"target": "ucu three"}))
	call("press_key", in(a, map[string]any{"key": "F2"}))
	call("type_text", in(a, map[string]any{"text": "ucu renamed"}))
	call("press_key", in(a, map[string]any{"key": "Return"}))
	exists("a file renamed", filepath.Join(from, "ucu renamed"))

	args, _ := json.Marshal(in(a, map[string]any{"key": "ctrl+a"}))
	mark := markFor(args)
	if mark == nil || !strings.EqualFold(mark.Document, from) {
		t.Fatalf("source folder path was not recorded: %+v", mark)
	}
	if _, err := e.Locate(*mark); err != nil {
		t.Errorf("cannot replay in the original folder: %v", err)
	}
	call("click", in(a, map[string]any{"target": "ucu inner"}))
	call("press_key", in(a, map[string]any{"key": "Return"}))
	if !within(5*time.Second, func() bool { return window("ucu inner") == a }) {
		t.Error("Return did not open the folder selected")
	} else if _, _, err := locateRecordedWindow(*mark); err == nil {
		t.Error("replay would select files in a different folder in the original window")
	}
	call("press_key", in(a, map[string]any{"key": "alt+up"}))
	if !within(5*time.Second, func() bool { return window(fromName) == a }) {
		t.Error("Alt+Up did not go to the folder above")
	}
	call("press_key", in(a, map[string]any{"key": "ctrl+a"}))
	selected(a, "ucu four", "ucu inner", "ucu renamed")

	stop()
	for i, span := range *fronts {
		// Shell paste briefly activated the untouched destination and returned in 21 ms
		// (Windows 11, 2026-12-13). Only a return to the original window counts.
		if span.window == uintptr(b) && !span.started.Before(pasteStarted) &&
			span.started.Before(pasteEnded) && i+1 < len(*fronts) {
			next := (*fronts)[i+1]
			if next.window == 0 && i+2 < len(*fronts) {
				next = (*fronts)[i+2]
			}
			if next.window == uintptr(user.window) && !next.started.After(pasteEnded) &&
				next.started.Sub(span.started) <= 100*time.Millisecond {
				continue
			}
		}
		neverInFront(t, []frontSpan{span}, a, b)
		if span.window == 0 && span.lasted > 150*time.Millisecond {
			t.Errorf("no foreground window for %v at %v", span.lasted, span.at)
		}
	}
	if platform.KeyboardWindow() != user.window {
		t.Error("the front window was not returned to the user")
	}
}

// Two Explorer tabs named alike exposed both file lists to accessibility,
// including the hidden one, at the same coordinates (Windows 11, 2026-12-17).
func TestReplayExplorerTabs(t *testing.T) {
	if windows.RtlGetVersion().BuildNumber < 22621 {
		t.Skip("File Explorer tabs require Windows 11 22H2")
	}
	e, call := testEngine(t)
	root := t.TempDir()
	name := fmt.Sprintf("ucu-tabs-%d", time.Now().UnixNano())
	a, b := filepath.Join(root, "A", name), filepath.Join(root, "B", name)
	for _, dir := range []string{a, b} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "same item"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	const moved = "moved item"
	if err := os.WriteFile(filepath.Join(b, moved), nil, 0600); err != nil {
		t.Fatal(err)
	}

	oldPID, oldWin := platform.FrontmostPID(), platform.KeyboardWindow()
	t.Cleanup(func() { _ = platform.Activate(oldPID, oldWin) })
	before, err := platform.OpenWindows()
	if err != nil {
		t.Fatal(err)
	}
	call("open_app", map[string]any{"app": a})
	var pid int
	var win uint32
	if !within(10*time.Second, func() bool {
		for _, app := range explorers(t) {
			wins, _ := platform.Windows(app.PID)
			for _, w := range wins {
				if strings.Contains(w.Title, name) {
					pid, win = app.PID, w.ID
					return true
				}
			}
		}
		return false
	}) {
		t.Fatal("test folder did not open")
	}
	key := func(k string) {
		call("press_key", onWindow(pid, win, map[string]any{"key": k, "foreground": true}))
	}
	bringFront(t, pid, win)
	if slices.ContainsFunc(before[pid], func(w platform.Window) bool { return w.ID == win }) {
		key("ctrl+w")
		t.Skip("Explorer reused a pre-existing window")
	}
	wasTab := windowSize(pid, win)
	_ = platform.AXWindow(pid, win, "resize", 0, 0, max(wasTab.W, 1400), max(wasTab.H, 1000))
	t.Cleanup(func() {
		_ = platform.AXWindow(pid, win, "resize", 0, 0, max(wasTab.W, 1280), max(wasTab.H, 860))
		_ = platform.AXWindow(pid, win, "close", 0, 0, 0, 0)
	})
	waitFor := func(dir string) {
		t.Helper()
		if !within(6*time.Second, func() bool {
			path, unknown := platform.AXWindowDocument(pid, win)
			return !unknown && strings.EqualFold(path, dir)
		}) {
			t.Fatalf("Explorer did not show %s", dir)
		}
	}
	waitFor(a)
	one := windowSize(pid, win).Title
	key("ctrl+t")
	if !within(5*time.Second, func() bool { return windowSize(pid, win).Title != one }) {
		t.Fatal("new tab did not open")
	}
	t.Cleanup(func() { key("ctrl+w") })
	key("ctrl+l")
	call("type_text", onWindow(pid, win, map[string]any{"text": b, "foreground": true}))
	key("Return")
	waitFor(b)

	fileItem := func(label string) int {
		t.Helper()
		var id int
		var lastSnap *platform.Snapshot
		var lastErr error
		if !within(5*time.Second, func() bool {
			snap, err := platform.AXSnapshot(pid, win, 2000, 0, 0)
			lastSnap, lastErr = snap, err
			if err != nil {
				return false
			}
			for _, n := range snap.Nodes {
				if n.Role == platform.ItemRole && n.Label == label {
					id = n.ID
					return true
				}
			}
			return false
		}) {
			doc, unknown := platform.AXWindowDocument(pid, win)
			if lastSnap != nil {
				t.Logf("diag: doc=%q unknown=%v nodes=%d truncated=%v", doc, unknown, len(lastSnap.Nodes), lastSnap.Truncated)
			} else {
				t.Logf("diag: doc=%q unknown=%v snapErr=%v", doc, unknown, lastErr)
			}
			logTree(t, pid, win)
			t.Fatalf("file %q did not appear", label)
		}
		return id
	}
	record := func(label string) *Mark {
		t.Helper()
		args, _ := json.Marshal(onWindow(pid, win, map[string]any{"element": fileItem(label)}))
		m := markFor(args)
		if m == nil || m.Label != label || !strings.EqualFold(m.Document, b) {
			t.Fatalf("could not record %q in B: %+v", label, m)
		}
		return m
	}
	shared, item := record("same item"), record(moved)
	if found, err := e.Locate(*item); err != nil || found["element"] == nil {
		t.Fatalf("original file missing in B: %v, %v", found, err)
	}
	key("ctrl+Tab")
	waitFor(a)
	if windowSize(pid, win).Title != shared.Window {
		t.Fatal("test needs identical window titles after switching tabs")
	}
	if _, err := e.Locate(*shared); err == nil {
		t.Fatal("replay accepted a different folder with the same title and filename")
	}

	if err := os.Rename(filepath.Join(b, moved), filepath.Join(a, moved)); err != nil {
		t.Fatal(err)
	}
	fileItem(moved)
	key("ctrl+Tab")
	waitFor(b)
	if found, err := e.Locate(*shared); err != nil || found["element"] == nil {
		t.Fatalf("replay did not resume in B: %v, %v", found, err)
	}
	if found, err := e.Locate(*item); err != nil || found["element"] != nil {
		t.Fatalf("expected the hidden file to be absent from the current folder: %v, %v", found, err)
	}
}

func explorers(t *testing.T) []platform.App {
	apps, err := platform.Apps()
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(apps, func(a platform.App) bool { return !strings.EqualFold(filepath.Base(a.Path), "explorer.exe") })
}

func windowSize(pid int, id uint32) (found platform.Window) {
	wins, _ := platform.Windows(pid)
	for _, w := range wins {
		if w.ID == id {
			return w
		}
	}
	return found
}
