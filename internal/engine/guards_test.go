package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"ucu/internal/control"
	"ucu/internal/platform"
)

// What keeps a call to what the user allowed while it is under way. All of it was found
// missing in the review of 2026-12-14.

// Only the tools that work on items of the screen take "desktop" for the screen. For others it
// is an app's name: the approval for the screen had opened an app of that name.
func TestDesktopIsTheScreenToTwoToolsOnly(t *testing.T) {
	for _, tool := range Tools {
		if _, takes := tool.InputSchema["properties"].(map[string]any)["app"]; !takes {
			continue
		}
		s, _, _, _ := subjectOf(tool.admitBy, json.RawMessage(`{"app":"desktop"}`))
		if screen := tool.Name == "click" || tool.Name == "perform_action"; (s.ID == control.Desktop.ID) != screen {
			t.Errorf("%s is admitted as %q", tool.Name, s.ID)
		}
	}
}

// A key may press another button than the one in focus as the call began.
func TestEachPressOfAButtonIsAsked(t *testing.T) {
	press, focused := keyEvent, focusedIn
	t.Cleanup(func() { keyEvent, focusedIn = press, focused })
	field := &platform.Node{ID: 1, Role: "AXTextField", TextInput: true}
	del := &platform.Node{ID: 2, Role: "AXButton", Label: "Delete"}
	send := &platform.Node{ID: 3, Role: "AXButton", Label: "Send"}
	tab, space, enter := KeyCombo{Code: platform.KeyTab}, KeyCombo{Code: platform.KeySpace}, KeyCombo{Code: platform.KeyReturn}
	keys := func(combos ...KeyCombo) func(target) error {
		return func(t target) error { _, err := pressCombos(t, combos); return err }
	}
	refused := errors.New("refused")
	for _, c := range []struct {
		name  string
		order []*platform.Node // Tab goes through them
		send  func(target) error
		no    string // the button the user says no to
		asked string
		sent  int
	}{
		{"Tab, then space", []*platform.Node{field, del}, keys(tab, space), "Delete", "Delete", 1},
		{"one button, then another", []*platform.Node{send, del}, keys(space, tab, space), "Delete", "Send,Delete", 2},
		{"one button twice", []*platform.Node{send}, keys(space, space), "", "Send", 2},
		{"a button a Tab stays on", []*platform.Node{send}, keys(space, tab, space), "", "Send", 3},
		{"typed", []*platform.Node{field, del}, func(t target) error { return typeRunes(t, "\t\n", nil) }, "Delete", "Delete", 1},
		{"no button", []*platform.Node{field, field}, keys(enter, tab, enter), "", "", 3},
	} {
		at, sent := 0, 0
		var shows time.Time // an app tells of the new focus a little late
		focusedIn = func(int, uint32) *platform.Node {
			if i := at - 1; i >= 0 && time.Now().Before(shows) {
				return c.order[i]
			}
			return c.order[at]
		}
		keyEvent = func(_, code int, _ uint64, down bool) {
			if !down {
				return
			}
			sent++
			if code == platform.KeyTab && at+1 < len(c.order) {
				at, shows = at+1, time.Now().Add(100*time.Millisecond)
			}
		}
		var asked []string
		on := target{presses: &pressGuard{at: c.order[0], ask: func(label string) error {
			asked = append(asked, label)
			if label == c.no {
				return refused
			}
			return nil
		}}}
		err := c.send(on)
		if got := strings.Join(asked, ","); got != c.asked || sent != c.sent || errors.Is(err, refused) != (c.no != "") {
			t.Errorf("%s: asked about %q and sent %d keys, %v", c.name, got, sent, err)
		}
	}
}

// The rest of a password stays back once the field has lost the focus, and the error does not
// tell any of it. An app that says nothing of its focus gets all of it, as before.
func TestPasswordStopsWhenTheFocusLeaves(t *testing.T) {
	write, focused, see := unicodeEvent, focusedIn, seeNode
	t.Cleanup(func() { unicodeEvent, focusedIn, seeNode = write, focused, see })
	field := &platform.Node{ID: 1 << 30, Role: "AXTextField", Sub: "AXSecureTextField", TextInput: true, Web: true}
	user := &platform.Node{ID: 2, Role: "AXTextField", Label: "User name", TextInput: true, Web: true}
	for _, c := range []struct {
		name          string
		before, after *platform.Node
		dropField     bool
		sent          int
	}{
		{"to another field", field, user, false, 1},
		{"to no field it tells of", field, nil, false, 1},
		{"nowhere", field, field, false, 7},
		{"never told", nil, nil, false, 7},
		{"told late to be elsewhere", nil, user, false, 1},
		{"lost before first key", nil, nil, false, 0},
		{"field gone mid-typing", nil, nil, true, 1},
	} {
		sent := ""
		seeNode = func(target, int) (*platform.Node, error) {
			if c.dropField && sent != "" {
				return nil, errors.New("element gone")
			}
			cp := *field
			return &cp, nil
		}
		focusedIn = func(int, uint32) *platform.Node {
			if sent == "" {
				return c.before
			}
			return c.after
		}
		unicodeEvent = func(_ int, s string) { sent += s }
		f := axField{target{app: platform.App{PID: 1 << 30}}, field}
		on := f.t
		on.stays = f.keepsKeys(c.name == "lost before first key")
		err := typeStrings(on, "hunter2")
		if len(sent) != c.sent || (err != nil) != (c.sent < 7) {
			t.Errorf("%s: %d characters sent, %v", c.name, len(sent), err)
		}
		if err != nil && (strings.Contains(err.Error(), "hunter2") || c.sent > 0 && !strings.Contains(err.Error(), "1 of the 7")) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// A call that waits for another one's long press in front ends with the user's pause, their
// no to the app, or the agent giving it up, and does not go ahead after it.
func TestWaitForTheFrontEnds(t *testing.T) {
	for name, stop := range map[string]func(ctl *control.Controller, rules func(string), cancel func()){
		"paused":    func(ctl *control.Controller, _ func(string), _ func()) { ctl.SetPaused(true) },
		"shut out":  func(_ *control.Controller, rules func(string), _ func()) { rules(denied) },
		"cancelled": func(_ *control.Controller, _ func(string), cancel func()) { cancel() },
	} {
		ctl, rules := ruled(t)
		ctx, cancel := context.WithCancel(context.Background())
		e := New(ctl).For(ctx, true)
		e.using.Store(&appUse{"s", "test.fake", "Fake"})
		e.fg <- struct{}{} // another call's
		done := make(chan error, 1)
		go func() {
			letGo, err := e.lockFront()
			if err == nil {
				letGo()
			}
			done <- err
		}()
		time.Sleep(150 * time.Millisecond)
		stop(ctl, rules, cancel)
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: it went ahead", name)
			}
		case <-time.After(2 * time.Second):
			t.Errorf("%s: it waits on", name)
		}
		<-e.fg
		ctl.SetPaused(false)
		cancel()
	}
}

// The second click of a double click does not go to what the first one uncovered.
func TestClicksInFrontStopWithTheWindow(t *testing.T) {
	click, takes, there, move, mouse := hidClick, frontTakes, windowThere, placePointer, pointerNow
	t.Cleanup(func() { hidClick, frontTakes, windowThere, placePointer, pointerNow = click, takes, there, move, mouse })
	ctx, cancel := contextFor(t)
	for _, c := range []struct {
		name         string
		gone, cancel bool
		made         int
	}{{"as asked", false, false, 2}, {"the window closed", true, false, 1}, {"the app's other window is under it", false, false, 1}, {"pointer moved", false, false, 1}, {"given up", false, true, 1}} {
		made := 0
		hidClick = func(_, _ float64, _, nth int) {
			if made++; nth != made {
				t.Errorf("click %d sent as number %d", made, nth)
			}
			if c.cancel {
				cancel()
			}
		}
		frontTakes = func(target, float64, float64) bool { return made == 0 || !c.gone }
		windowThere = func(float64, float64) uint32 {
			if made > 0 && c.name == "the app's other window is under it" {
				return 8
			}
			return 7
		}
		placePointer = func(float64, float64) {}
		pointerNow = func() (float64, float64) {
			if made > 0 && c.name == "pointer moved" {
				return 20, 20
			}
			return 1, 1
		}
		if err := New(nil).For(ctx, true).frontClick(target{}, 1, 1, 0, 2); made != c.made || (err == nil) != (c.made == 2) {
			t.Errorf("%s: %d clicks, %v", c.name, made, err)
		}
	}
}

func TestDelayedFocusBeforeSending(t *testing.T) {
	press, focus := keyEvent, focusedIn
	defer func() { keyEvent, focusedIn = press, focus }()
	for _, scenario := range []string{"two tabs", "two arrows", "pause", "first key after waiting", "question moved"} {
		sent := 0
		nodes := []platform.Node{{ID: 1, Role: "AXTextField"}, {ID: 2, Role: "AXTextField"}, {ID: 3, Role: "AXButton", Label: "Delete"}}
		var times []time.Time
		stopped := false
		focusedIn = func(int, uint32) *platform.Node {
			switch scenario {
			case "pause":
				stopped = sent > 0
				return &nodes[0]
			case "first key after waiting":
				return &nodes[2]
			case "question moved":
				if stopped {
					return &nodes[1]
				}
				return &nodes[2]
			}
			n := 0
			for _, at := range times {
				if time.Since(at) > 100*time.Millisecond {
					n++
				}
			}
			return &nodes[n]
		}
		keyEvent = func(_ int, k int, _ uint64, down bool) {
			if down {
				if k == platform.KeyTab || k == platform.NamedKeys["down"] {
					times = append(times, time.Now())
				}
				sent++
			}
		}
		g := &pressGuard{at: &nodes[0], ask: func(s string) error {
			if scenario == "question moved" {
				stopped = true
				return nil
			}
			return errors.New("blocked")
		}}
		at := target{presses: g, ended: func() error {
			if stopped && scenario == "pause" {
				return errors.New("paused")
			}
			return nil
		}}
		combos := []KeyCombo{{Code: platform.KeyTab}, {Code: platform.KeyTab}, {Code: platform.KeySpace}}
		if scenario == "two arrows" {
			combos[0].Code, combos[1].Code = platform.NamedKeys["down"], platform.NamedKeys["down"]
		}
		if scenario == "pause" {
			combos = combos[1:]
		}
		if scenario == "first key after waiting" || scenario == "question moved" {
			combos = combos[2:]
		}
		if scenario == "question moved" {
			g.at = &nodes[2]
		}
		_, err := pressCombos(at, combos)
		if err == nil || sent != len(combos)-1 {
			t.Errorf("%s: sent %d err %v", scenario, sent, err)
		}
	}
}

func TestPasswordKeySequence(t *testing.T) {
	press, focus := keyEvent, focusedIn
	defer func() { keyEvent, focusedIn = press, focus }()
	n := &platform.Node{ID: 1, Role: "AXTextField", Sub: "AXSecureTextField", TextInput: true}
	sent := 0
	focusedIn = func(int, uint32) *platform.Node { return n }
	keyEvent = func(_ int, k int, _ uint64, down bool) {
		if down {
			sent++
			n = &platform.Node{ID: 2, Role: "AXTextField", TextInput: true}
		}
	}
	at := target{presses: &pressGuard{at: n, ask: func(string) error { return nil }}}
	_, err := pressCombos(at, []KeyCombo{{Code: 1}, {Code: 2}, {Code: 3}})
	if sent != 1 || err == nil {
		t.Errorf("sent %d, %v", sent, err)
	}
	inFakeWindow(t, *n)
	r := runProgram(New(nil), `app("Fake").press("1 2 3");throw new Error("stop")`)
	if strings.Contains(r.Text, "1 2 3") {
		t.Error("key sequence in program report")
	}
}

func TestDialogLosesProtectionDuringTyping(t *testing.T) {
	oldFocus, oldFront, oldEntry, oldInput := focusedIn, frontTakes, secureEntry, interrupted
	defer func() { focusedIn, frontTakes, secureEntry, interrupted = oldFocus, oldFront, oldEntry, oldInput }()
	for _, test := range []string{"secure input ended", "another field", "user click", "covered dialog"} {
		changed := false
		focusedIn = func(int, uint32) *platform.Node {
			if changed && test == "another field" {
				return &platform.Node{ID: 2, TextInput: true}
			}
			return nil
		}
		secureEntry = func() bool { return !changed || test != "secure input ended" }
		interrupted = func() bool { return changed && test == "user click" }
		frontTakes = func(target, float64, float64) bool { return !changed || test != "covered dialog" }
		at := target{}
		at.stays = at.dialogFocus(1, 1)
		if err := at.beforeKey(-1, false); err != nil {
			t.Fatal(err)
		}
		changed = true
		if err := at.beforeKey(-1, false); err == nil {
			t.Error(test)
		}
	}
}

func TestFieldMustStillTakeTheSelection(t *testing.T) {
	w := inFakeWindow(t, platform.Node{ID: 1, Role: "AXTextField", TextInput: true}, platform.Node{ID: 2, Role: "AXTextField", TextInput: true})
	w.focus = 1
	at := target{field: &w.nodes[0]}
	if err := at.beforeKey(1, false); err != nil {
		t.Fatal(err)
	}
	w.focus = 2
	if err := at.beforeKey(1, false); err == nil {
		t.Fatal("would select the other field")
	}
}

// Return ends a file's new name in Finder, whose field is another element at each look: it was
// refused as "the keyboard focus changed" (2026-12-14).
func TestReturnInAFieldMadeAnew(t *testing.T) {
	press, focus := keyEvent, focusedIn
	defer func() { keyEvent, focusedIn = press, focus }()
	id, sent := 1, 0
	focusedIn = func(int, uint32) *platform.Node {
		id++
		return &platform.Node{ID: id, Role: "AXTextField", TextInput: true}
	}
	keyEvent = func(_ int, _ int, _ uint64, down bool) {
		if down {
			sent++
		}
	}
	at := target{presses: &pressGuard{at: &platform.Node{ID: 1, Role: "AXTextField", TextInput: true}, ask: func(string) error { return nil }}}
	if _, err := pressCombos(at, []KeyCombo{{Code: platform.KeyReturn}}); err != nil || sent != 1 {
		t.Errorf("sent %d, %v", sent, err)
	}
}

// A hosted System Settings password dialog that moved while UCU waited for the user to
// pause (for instance down by ~37 pt, putting the old password coordinate onto the username
// row) must not receive clicks or password keys at its stale coordinates.
func TestHostedDialogMovedWhileWaitingSendsNothing(t *testing.T) {
	oldIdle, oldAdmin, oldAct, oldKbIn, oldPtIn := userIdle, fgAdminHolds, fgActivate, fgKeyboardIn, fgPointIn
	oldOnly, oldKept, oldRel, oldWarp, oldCombo := fgKeysOnlyTo, fgKeysKept, fgReleaseMods, fgWarpMouse, hidCombo
	oldKM, oldClick, oldPlace, oldPtr, oldStays := readKeymap, hidClick, placePointer, pointerNow, keyboardStays
	oldThere, oldTakes, oldFocus, oldEntry, oldInt := windowThere, frontTakes, focusedIn, secureEntry, interrupted
	oldKbPID, oldKbWin, oldFront, oldHasKb, oldOwned, oldGets, oldComp, oldFrame := keyboardPID, keyboardWindow, frontmostPID, fgHasKeyboard, windowOwned, inputGets, composing, windowFrame
	oldGuard := fgGuardFocus
	t.Cleanup(func() {
		userIdle, fgAdminHolds, fgActivate, fgKeyboardIn, fgPointIn = oldIdle, oldAdmin, oldAct, oldKbIn, oldPtIn
		fgKeysOnlyTo, fgKeysKept, fgReleaseMods, fgWarpMouse, hidCombo = oldOnly, oldKept, oldRel, oldWarp, oldCombo
		readKeymap, hidClick, placePointer, pointerNow, keyboardStays = oldKM, oldClick, oldPlace, oldPtr, oldStays
		windowThere, frontTakes, focusedIn, secureEntry, interrupted = oldThere, oldTakes, oldFocus, oldEntry, oldInt
		keyboardPID, keyboardWindow, frontmostPID, fgHasKeyboard, windowOwned, inputGets, composing, windowFrame = oldKbPID, oldKbWin, oldFront, oldHasKb, oldOwned, oldGets, oldComp, oldFrame
		fgGuardFocus = oldGuard
	})

	d := platform.SysDialog{PID: 999, Owner: "System Settings", Window: 4242, Hosted: true,
		X: 100, Y: 100, W: 260, H: 338, Secure: true, FieldX: 230, FieldY: 329.5}
	submit := [2]float64{230, 366}

	composing = func(int) bool { return false }
	fgAdminHolds = func() error { return nil }
	fgActivate = func(int, uint32) error { return nil }
	fgKeyboardIn = func(int, uint32) bool { return true }
	fgKeysOnlyTo = func(int) func() { return func() {} }
	fgKeysKept = func() int { return 0 }
	fgReleaseMods = func() {}
	fgWarpMouse = func(float64, float64) {}
	fgGuardFocus = func(int, uint32, front, time.Duration, int) {}
	readKeymap = func() map[string]platform.KeyStroke {
		return map[string]platform.KeyStroke{"a": {Code: 0}, "s": {Code: 1}, "e": {Code: 2}, "c": {Code: 3}, "r": {Code: 4}, "t": {Code: 5}}
	}
	keyboardPID = func() int { return 0 }
	keyboardWindow = func() uint32 { return 0 }
	frontmostPID = func() int { return 0 }
	fgHasKeyboard = func(int) bool { return true }
	windowOwned = func(int, uint32) bool { return true }
	inputGets = func(uint32) error { return nil }
	keyboardStays = func(int, uint32) bool { return true }
	// Hosted dialogs expose no AX elements; Secure Keyboard Entry may be globally on (e.g. Terminal).
	focusedIn = func(int, uint32) *platform.Node { return nil }
	secureEntry = func() bool { return true }
	interrupted = func() bool { return false }

	for _, tc := range []struct {
		name           string
		wantMoved      bool
		wantErr        bool
		wantClick      int
		wantKeys       int
		wantBeforeSend int
	}{
		{"moved 37pt while waiting for user idle", true, true, 0, 0, 0},
		{"resized while waiting for user idle", true, true, 0, 0, 0},
		{"moved outside old point during activation", true, true, 0, 0, 0},
		{"moved 37pt after field click before typing", false, true, 1, 0, 1},
		{"stationary dialog", false, false, 2, 7, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			curX, curY, curW, curH := d.X, d.Y, d.W, d.H
			polls := 0
			userIdle = func() float64 {
				polls++
				if polls == 1 {
					switch tc.name {
					case "moved 37pt while waiting for user idle":
						curY = d.Y + 37 // old password Y now lands on the username field
					case "resized while waiting for user idle":
						curH = d.H + 80
					}
					return 0.1
				}
				return 2.0
			}
			activated := false
			fgActivate = func(int, uint32) error {
				activated = true
				if tc.name == "moved outside old point during activation" {
					curX = d.X + 400 // old click points now fall completely outside the moved window
				}
				return nil
			}
			windowFrame = func(pid int, wid uint32) (float64, float64, float64, float64, bool) {
				if pid != d.PID || wid != d.Window {
					return 0, 0, 0, 0, false
				}
				return curX, curY, curW, curH, true
			}
			fgPointIn = func(_ int, _ uint32, x, y float64) bool {
				return x >= curX && x < curX+curW && y >= curY && y < curY+curH
			}
			frontTakes = func(_ target, x, y float64) bool { return fgPointIn(d.PID, d.Window, x, y) }
			windowThere = func(x, y float64) uint32 {
				if fgPointIn(d.PID, d.Window, x, y) {
					return d.Window
				}
				return 0
			}
			px, py := 0.0, 0.0
			placePointer = func(x, y float64) { px, py = x, y }
			pointerNow = func() (float64, float64) { return px, py }

			clicks, keys, beforeSends := 0, 0, 0
			hidClick = func(float64, float64, int, int) {
				clicks++
				if tc.name == "moved 37pt after field click before typing" {
					curY = d.Y + 37
				}
			}
			hidCombo = func(int, uint64) { keys++ }

			err := New(nil).RealInputToDialog(d, [][2]float64{{d.FieldX, d.FieldY}, submit}, "secret", func() {
				beforeSends++
				if !activated || clicks != 0 {
					t.Errorf("beforeSend ran at wrong time: activated=%v clicks=%d", activated, clicks)
				}
			})
			if (err != nil) != tc.wantErr || errors.Is(err, control.ErrDialogMoved) != tc.wantMoved || clicks != tc.wantClick || keys != tc.wantKeys || beforeSends != tc.wantBeforeSend {
				t.Fatalf("err=%v moved=%v clicks=%d keys=%d beforeSend=%d (want err=%v moved=%v clicks=%d keys=%d beforeSend=%d)",
					err, errors.Is(err, control.ErrDialogMoved), clicks, keys, beforeSends, tc.wantErr, tc.wantMoved, tc.wantClick, tc.wantKeys, tc.wantBeforeSend)
			}
		})
	}

	// Waiting for another call holding foreground input must honor dialogFrontWait and
	// never start dialog input/auth watches while blocked.
	t.Run("foreground lock timeout aborts before beforeSend", func(t *testing.T) {
		oldLimit := dialogFrontWait
		dialogFrontWait = 150 * time.Millisecond
		t.Cleanup(func() { dialogFrontWait = oldLimit })
		windowFrame = func(int, uint32) (float64, float64, float64, float64, bool) {
			return d.X, d.Y, d.W, d.H, true
		}
		e := New(nil)
		e.fg <- struct{}{} // another foreground call holds the lock
		defer func() { <-e.fg }()
		beforeSends := 0
		start := time.Now()
		err := e.RealInputToDialog(d, [][2]float64{{d.FieldX, d.FieldY}, submit}, "secret", func() { beforeSends++ })
		if err == nil || errors.Is(err, control.ErrDialogMoved) || beforeSends != 0 || time.Since(start) > time.Second {
			t.Fatalf("timeout result: err=%v beforeSend=%d elapsed=%v", err, beforeSends, time.Since(start))
		}
	})

	// Switching to a dialog on another desktop slides its CGWindowBounds across the screen for
	// ~0.5-1 s before settling at its real coordinates: sliding frames must not abort as moved,
	// while a dialog that settles at a shifted position (e.g. +37 pt) must still return ErrDialogMoved.
	t.Run("other-space slide animation settles back at original frame", func(t *testing.T) {
		userIdle = func() float64 { return 2.0 }
		slideFrames := []float64{-1200, -600, -100}
		activated := false
		poll := 0
		fgActivate = func(int, uint32) error { activated = true; return nil }
		fgKeyboardIn = func(int, uint32) bool { return activated && poll >= len(slideFrames) }
		windowFrame = func(int, uint32) (float64, float64, float64, float64, bool) {
			if !activated {
				return d.X, d.Y, d.W, d.H, true
			}
			if poll < len(slideFrames) {
				x := slideFrames[poll]
				poll++
				return x, d.Y, d.W, d.H, true
			}
			return d.X, d.Y, d.W, d.H, true
		}
		fgPointIn = func(_ int, _ uint32, _, _ float64) bool { return activated && poll >= len(slideFrames) }
		frontTakes = func(target, float64, float64) bool { return true }
		windowThere = func(float64, float64) uint32 { return d.Window }
		px, py := 0.0, 0.0
		placePointer = func(x, y float64) { px, py = x, y }
		pointerNow = func() (float64, float64) { return px, py }
		clicks, keys, beforeSends := 0, 0, 0
		hidClick = func(float64, float64, int, int) { clicks++ }
		hidCombo = func(int, uint64) { keys++ }

		err := New(nil).RealInputToDialog(d, [][2]float64{{d.FieldX, d.FieldY}, submit}, "secret", func() { beforeSends++ })
		if err != nil || clicks != 2 || keys != 7 || beforeSends != 1 {
			t.Fatalf("cross-space slide then settle: err=%v clicks=%d keys=%d beforeSend=%d, want nil/2/7/1", err, clicks, keys, beforeSends)
		}
	})

	t.Run("other-space slide settles shifted 37pt still reports ErrDialogMoved", func(t *testing.T) {
		userIdle = func() float64 { return 2.0 }
		slideFrames := []float64{-1200, -600}
		activated := false
		poll := 0
		fgActivate = func(int, uint32) error { activated = true; return nil }
		fgKeyboardIn = func(int, uint32) bool { return activated && poll >= len(slideFrames) }
		windowFrame = func(int, uint32) (float64, float64, float64, float64, bool) {
			if !activated {
				return d.X, d.Y, d.W, d.H, true
			}
			if poll < len(slideFrames) {
				x := slideFrames[poll]
				poll++
				return x, d.Y, d.W, d.H, true
			}
			// Settled on the other space, but 37 pt lower than recorded.
			return d.X, d.Y + 37, d.W, d.H, true
		}
		fgPointIn = func(_ int, _ uint32, _, _ float64) bool { return activated && poll >= len(slideFrames) }
		frontTakes = func(target, float64, float64) bool { return true }
		windowThere = func(float64, float64) uint32 { return d.Window }
		clicks, keys, beforeSends := 0, 0, 0
		hidClick = func(float64, float64, int, int) { clicks++ }
		hidCombo = func(int, uint64) { keys++ }

		err := New(nil).RealInputToDialog(d, [][2]float64{{d.FieldX, d.FieldY}, submit}, "secret", func() { beforeSends++ })
		if !errors.Is(err, control.ErrDialogMoved) || clicks != 0 || keys != 0 || beforeSends != 0 {
			t.Fatalf("cross-space slide settled shifted: err=%v clicks=%d keys=%d beforeSend=%d, want ErrDialogMoved and 0/0/0", err, clicks, keys, beforeSends)
		}
	})

	t.Run("other-space slide settles shifted outside old point aborts promptly", func(t *testing.T) {
		userIdle = func() float64 { return 2.0 }
		slideFrames := []float64{-1200, -600}
		activated := false
		poll := 0
		fgActivate = func(int, uint32) error { activated = true; return nil }
		fgKeyboardIn = func(int, uint32) bool { return false }
		windowFrame = func(int, uint32) (float64, float64, float64, float64, bool) {
			if !activated {
				return d.X, d.Y, d.W, d.H, true
			}
			if poll < len(slideFrames) {
				x := slideFrames[poll]
				poll++
				return x, d.Y, d.W, d.H, true
			}
			return d.X + 400, d.Y, d.W, d.H, true
		}
		fgPointIn = func(int, uint32, float64, float64) bool { return false }
		start := time.Now()
		err := New(nil).RealInputToDialog(d, [][2]float64{{d.FieldX, d.FieldY}, submit}, "secret", nil)
		if !errors.Is(err, control.ErrDialogMoved) || time.Since(start) > time.Second {
			t.Fatalf("settled shifted outside old point: err=%v elapsed=%v, want prompt ErrDialogMoved", err, time.Since(start))
		}
	})
}

// inForeground must not call t.ended before activating the window: webPressWindow stores
// its one-shot post-activation position re-check in t.ended, which must run only inside fn
// right before pressing, after the browser window has come forward.
func TestInForegroundDoesNotRunTargetEndedBeforeActivate(t *testing.T) {
	oldIdle, oldAdmin, oldAct, oldKbIn, oldPtIn := userIdle, fgAdminHolds, fgActivate, fgKeyboardIn, fgPointIn
	oldOnly, oldKept, oldRel, oldWarp, oldPtr := fgKeysOnlyTo, fgKeysKept, fgReleaseMods, fgWarpMouse, pointerNow
	oldKbPID, oldKbWin, oldFront, oldHasKb := keyboardPID, keyboardWindow, frontmostPID, fgHasKeyboard
	oldStays, oldInt, oldGuard, oldComp := keyboardStays, interrupted, fgGuardFocus, composing
	t.Cleanup(func() {
		userIdle, fgAdminHolds, fgActivate, fgKeyboardIn, fgPointIn = oldIdle, oldAdmin, oldAct, oldKbIn, oldPtIn
		fgKeysOnlyTo, fgKeysKept, fgReleaseMods, fgWarpMouse, pointerNow = oldOnly, oldKept, oldRel, oldWarp, oldPtr
		keyboardPID, keyboardWindow, frontmostPID, fgHasKeyboard = oldKbPID, oldKbWin, oldFront, oldHasKb
		keyboardStays, interrupted, fgGuardFocus, composing = oldStays, oldInt, oldGuard, oldComp
	})

	// The real call asks the app with the keyboard on the main thread, which no run loop serves
	// in a test: with the user's caret in a Chrome field it waited for good (2026-12-19).
	composing = func(int) bool { return false }
	userIdle = func() float64 { return 2.0 }
	fgAdminHolds = func() error { return nil }
	fgKeyboardIn = func(int, uint32) bool { return true }
	fgPointIn = func(int, uint32, float64, float64) bool { return true }
	fgKeysOnlyTo = func(int) func() { return func() {} }
	fgKeysKept = func() int { return 0 }
	fgReleaseMods = func() {}
	fgWarpMouse = func(float64, float64) {}
	fgGuardFocus = func(int, uint32, front, time.Duration, int) {}
	pointerNow = func() (float64, float64) { return 0, 0 }
	keyboardPID = func() int { return 0 }
	keyboardWindow = func() uint32 { return 0 }
	frontmostPID = func() int { return 0 }
	fgHasKeyboard = func(int) bool { return true }
	keyboardStays = func(int, uint32) bool { return true }
	interrupted = func() bool { return false }

	activated, endedCalls, looked := false, 0, false
	fgActivate = func(int, uint32) error {
		if endedCalls != 0 {
			t.Fatalf("t.ended was called %d times before fgActivate", endedCalls)
		}
		activated = true
		return nil
	}
	targetWin := target{
		app: platform.App{PID: 555, Name: "Chrome"},
		win: platform.Window{ID: 88, X: 0, Y: 0, W: 800, H: 600},
		ended: func() error {
			endedCalls++
			if !activated {
				t.Fatal("t.ended ran before activateApp")
			}
			if !looked {
				looked = true
				return errors.New("page moved during activation")
			}
			return nil
		},
	}
	err := New(nil).inForeground(targetWin, [][2]float64{{100, 100}}, func() error {
		if endedCalls != 0 {
			t.Fatalf("t.ended was already consumed (%d calls) before fn ran", endedCalls)
		}
		return targetWin.ended()
	})
	if err == nil || !strings.Contains(err.Error(), "page moved during activation") || endedCalls != 1 {
		t.Fatalf("err=%v endedCalls=%d, want post-activation one-shot error once", err, endedCalls)
	}
}

// KeepBackgroundFileKeys keeps a 5 ms foreground watch alive for 350 ms after a background
// key action on Windows File Explorer. Without standing it down too, bringing Explorer
// forward within that window was immediately pushed back behind the previous window
// (Windows 11, 2026-12-22).
func TestStandDownStopsFileKeyWatches(t *testing.T) {
	old := standDownFileKeys
	t.Cleanup(func() { standDownFileKeys = old })
	var gotPID int
	standDownFileKeys = func(pid int) { gotPID = pid }
	standDown(6220)
	if gotPID != 6220 {
		t.Fatalf("standDown did not stand down File Explorer key watches: got pid %d, want 6220", gotPID)
	}
}
