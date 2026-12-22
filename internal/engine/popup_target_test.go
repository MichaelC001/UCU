package engine

import (
	"strings"
	"testing"

	"ucu/internal/platform"
)

// Prevents window-mutating operations on a popup window id from being redirected to its
// host main window, while preserving read-only host lookup for inspecting popup content.
func TestPopupHostBorrowingIsReadOnly(t *testing.T) {
	apps0, wins0, host0, axWin0 := appsOf, windowsOf, popupHostWindow, axWindow
	t.Cleanup(func() {
		appsOf, windowsOf, popupHostWindow, axWindow = apps0, wins0, host0, axWin0
		forgetWindows()
	})
	forgetWindows()

	const pid = 4242
	const mainWid uint32 = 100
	const popWid uint32 = 200
	appsOf = func() ([]platform.App, error) {
		return []platform.App{{PID: pid, Name: "TestApp", BundleID: "local.test.app"}}, nil
	}
	windowsOf = func(p int) ([]platform.Window, error) {
		if p != pid {
			return nil, nil
		}
		return []platform.Window{{ID: mainWid, Title: "Main Document", X: 10, Y: 20, W: 600, H: 400, Onscreen: true, Alpha: 1, Order: 1}}, nil
	}
	popupHostWindow = func(p int, wid uint32) uint32 {
		if p == pid && wid == popWid {
			return mainWid
		}
		return 0
	}

	// Read-only resolution borrows the host main window and records PopupOf.
	rt, err := resolveReadTarget("TestApp", "200")
	if err != nil {
		t.Fatalf("resolveReadTarget on popup id failed: %v", err)
	}
	if rt.win.ID != mainWid || rt.win.PopupOf != popWid {
		t.Fatalf("resolveReadTarget got ID=%d PopupOf=%d, want ID=%d PopupOf=%d", rt.win.ID, rt.win.PopupOf, mainWid, popWid)
	}
	rnt, err := readTargetNoReopen("TestApp", "200")
	if err != nil || rnt.win.ID != mainWid || rnt.win.PopupOf != popWid {
		t.Fatalf("readTargetNoReopen got ID=%d PopupOf=%d err=%v", rnt.win.ID, rnt.win.PopupOf, err)
	}

	// Acting resolution refuses to substitute the main window for the popup.
	if _, err := resolveTarget("TestApp", "200"); err == nil || !strings.Contains(err.Error(), "popup") || !strings.Contains(err.Error(), "100") {
		t.Fatalf("resolveTarget on popup id must refuse with explanation, got %v", err)
	}
	if _, err := targetNoReopen("TestApp", "200"); err == nil {
		t.Fatal("targetNoReopen on popup id must refuse")
	}

	// Every manage_window action targeting the popup id stops and never touches mainWid.
	axCalls := 0
	axWindow = func(int, uint32, string, float64, float64, float64, float64) error {
		axCalls++
		return nil
	}
	e := New(nil)
	for _, action := range []string{"close", "move", "resize", "minimize", "unminimize", "raise"} {
		a := windowArgs{
			appArgs: appArgs{App: "TestApp", Window: "200"},
			Action:  action,
			X:       50, Y: 60, Width: 500, Height: 300,
		}
		r := e.manageWindow("s", a)
		if !r.IsError {
			t.Fatalf("manage_window %s on popup %d succeeded: %s", action, popWid, r.Text)
		}
		if !strings.Contains(r.Text, "popup") || !strings.Contains(r.Text, "100") {
			t.Fatalf("manage_window %s error should explain popup->main mismatch, got: %s", action, r.Text)
		}
	}
	if axCalls != 0 {
		t.Fatalf("axWindow was called %d times on host main window, want 0", axCalls)
	}
}

// Guards manage_window against acting on a different window when a numeric window id
// resolves via title substring match or carries a PopupOf mismatch.
func TestManageWindowRefusesMismatchedNumericWindowID(t *testing.T) {
	apps0, wins0, host0, axWin0, target0 := appsOf, windowsOf, popupHostWindow, axWindow, targetFor
	t.Cleanup(func() {
		appsOf, windowsOf, popupHostWindow, axWindow, targetFor = apps0, wins0, host0, axWin0, target0
		forgetWindows()
	})
	forgetWindows()

	const pid = 4243
	const mainWid uint32 = 100
	appsOf = func() ([]platform.App, error) {
		return []platform.App{{PID: pid, Name: "Orders", BundleID: "local.test.orders"}}, nil
	}
	windowsOf = func(p int) ([]platform.Window, error) {
		if p != pid {
			return nil, nil
		}
		return []platform.Window{{ID: mainWid, Title: "Order 200", X: 10, Y: 20, W: 600, H: 400, Onscreen: true, Alpha: 1, Order: 1}}, nil
	}
	popupHostWindow = func(int, uint32) uint32 { return 0 }

	axCalls := 0
	axWindow = func(int, uint32, string, float64, float64, float64, float64) error {
		axCalls++
		return nil
	}
	e := New(nil)

	// Numeric window spec "200" must not close window 100 just because its title contains "200".
	r := e.manageWindow("s", windowArgs{appArgs: appArgs{App: "Orders", Window: "200"}, Action: "close"})
	if !r.IsError || !strings.Contains(r.Text, "200") || !strings.Contains(r.Text, "100") {
		t.Fatalf("expected numeric id mismatch refusal, got isError=%v text=%q", r.IsError, r.Text)
	}

	// Even if target resolution ever returned a target with PopupOf set, manageWindow refuses.
	targetFor = func(string, string) (target, error) {
		return target{
			app: platform.App{PID: pid, Name: "Orders"},
			win: platform.Window{ID: mainWid, Title: "Order 200", PopupOf: 200},
		}, nil
	}
	r = e.manageWindow("s", windowArgs{appArgs: appArgs{App: "Orders", Window: "200"}, Action: "close"})
	if !r.IsError || !strings.Contains(r.Text, "popup") {
		t.Fatalf("expected PopupOf refusal in manageWindow, got isError=%v text=%q", r.IsError, r.Text)
	}
	if axCalls != 0 {
		t.Fatalf("axWindow was called %d times, want 0", axCalls)
	}
}
