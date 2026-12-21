package platform

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// After clicking Windows 11 File Explorer's WinUI address bar in the background,
// the window lost its thread focus while WinUI kept the address box ready. On the
// first character ("C" of "C:\..."), explorerKeys called takeFocus(DirectUIHWND),
// which activated the window inside its thread and let WinUI restore focus to the
// address bar island; ignoring takeFocus's error posted "C" to the file list while
// ":\..." went to the address bar, so Return launched the default browser with a
// malformed URL (2026-12-21).
func TestExplorerKeyTargetDoesNotDropKeyWhenListRefusesFocus(t *testing.T) {
	const (
		root   uintptr = 0x100
		list   uintptr = 0x200
		island uintptr = 0x300
	)
	focusNow := uintptr(0)
	axText := false
	barMarked := false
	got := resolveExplorerKeyTarget(root, explorerKeyOps{
		rootClass:     "CabinetWClass",
		baseClass:     "cabinetwclass",
		axTextFocused: func() bool { return axText },
		listOf:        func() uintptr { return list },
		holdsFocus:    func(uintptr) bool { return false },
		takeListFocus: func(uintptr) error {
			// Activating the window inside Explorer's thread restores focus to
			// the WinUI address bar island instead of the file list.
			focusNow = island
			axText = true
			return errors.New("the control did not take the focus")
		},
		currentFocus: func() uintptr { return focusNow },
		isIsland:     func(h uintptr) bool { return h == island },
		markBar:      func() { barMarked = true },
	})
	if got != island {
		t.Fatalf("target = 0x%x, want address-bar island 0x%x (list 0x%x would drop the first character)", got, island, list)
	}
	if !barMarked {
		t.Error("expected explorerBar to be marked active when WinUI text input took focus")
	}
}

func TestExplorerKeyTargetCachesActiveIslandTextField(t *testing.T) {
	const (
		list   uintptr = 0x200
		island uintptr = 0x300
	)
	barMarked := false
	got := resolveExplorerKeyTarget(island, explorerKeyOps{
		rootClass:     "CabinetWClass",
		baseClass:     "microsoft.ui.content.desktopchildsitebridge",
		axTextFocused: func() bool { return true },
		listOf:        func() uintptr { t.Fatal("unexpected list lookup"); return list },
		isIsland:      func(h uintptr) bool { return h == island },
		markBar:       func() { barMarked = true },
	})
	if got != island {
		t.Fatalf("target = 0x%x, want island 0x%x", got, island)
	}
	if !barMarked {
		t.Error("expected explorerBar to be cached once UIA confirms text focus in the island")
	}
}

func TestExplorerKeyTargetRoutesToListWhenListTakesFocus(t *testing.T) {
	const (
		root uintptr = 0x100
		list uintptr = 0x200
	)
	took := false
	got := resolveExplorerKeyTarget(root, explorerKeyOps{
		rootClass:     "CabinetWClass",
		baseClass:     "cabinetwclass",
		axTextFocused: func() bool { return false },
		listOf:        func() uintptr { return list },
		holdsFocus:    func(uintptr) bool { return false },
		takeListFocus: func(uintptr) error { took = true; return nil },
		currentFocus:  func() uintptr { return list },
		isIsland:      func(uintptr) bool { return false },
		markBar:       func() {},
	})
	if !took {
		t.Fatal("expected takeListFocus to be called")
	}
	if got != list {
		t.Fatalf("target = 0x%x, want file list 0x%x", got, list)
	}
}

func TestStandDownFileKeysStopsLingeringWatch(t *testing.T) {
	var reg fileKeyWatchRegistry
	var stops atomic.Int32
	w := reg.add(6220, func() { stops.Add(1) })
	w.linger(5*time.Second, func() { reg.remove(6220, w) })

	// Standing down a different pid leaves this watch running.
	reg.standDown(9999)
	if stops.Load() != 0 {
		t.Fatalf("standDown on unrelated pid stopped watch (%d times)", stops.Load())
	}

	// Standing down pid 6220 cancels the lingering timer and stops the watch once immediately.
	reg.standDown(6220)
	if stops.Load() != 1 {
		t.Fatalf("standDown stopped watch %d times, want 1", stops.Load())
	}

	// Calling cancel/linger again after standDown is a no-op.
	w.linger(time.Millisecond, func() { reg.remove(6220, w) })
	time.Sleep(20 * time.Millisecond)
	if stops.Load() != 1 {
		t.Fatalf("watch stop ran %d times after standDown, want 1", stops.Load())
	}
}
