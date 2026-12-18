package control

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ucu/internal/platform"
)

// fakeVault stands in for the macOS keychain in unit tests.
type fakeVault struct {
	mu        sync.Mutex
	items     map[string]string
	setErr    error
	setErrFor map[string]error
	deleteErr error
}

func useFakeVault(t *testing.T) *fakeVault {
	t.Helper()
	t.Setenv("UCU_HOME", t.TempDir())
	v := &fakeVault{items: map[string]string{}}
	oldGet, oldSet, oldDel := keychainGet, keychainSet, keychainDelete
	keychainGet = func(service string) (string, bool, error) {
		v.mu.Lock()
		defer v.mu.Unlock()
		val, ok := v.items[service]
		return val, ok, nil
	}
	keychainSet = func(service, value string) error {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.setErr != nil {
			return v.setErr
		}
		if err := v.setErrFor[service]; err != nil {
			return err
		}
		v.items[service] = value
		return nil
	}
	keychainDelete = func(service string) error {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.deleteErr != nil {
			return v.deleteErr
		}
		delete(v.items, service)
		return nil
	}
	t.Cleanup(func() { keychainGet, keychainSet, keychainDelete = oldGet, oldSet, oldDel })
	return v
}

func (v *fakeVault) seed(path, text, password string) {
	b, _ := json.Marshal([]Rule{{Path: path, Text: text}})
	v.mu.Lock()
	defer v.mu.Unlock()
	v.items[vaultName("rules")] = string(b)
	v.items[vaultName("password")] = password
}

func (v *fakeVault) get(item string) (string, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	val, ok := v.items[vaultName(item)]
	return val, ok
}

func (v *fakeVault) has(item string) bool {
	_, ok := v.get(item)
	return ok
}

func stubSysDialogHooks(t *testing.T) {
	t.Helper()
	oldDlg, oldFill, oldPress, oldOrig, oldPic := sysDialogs, fillSysDialog, pressSysDialog, sysOriginOf, dialogPic
	oldInput, oldAuth, oldParse, oldWin := watchDialogInput, watchDialogAuth, parseHostedFn, windowExists
	watchDialogInput = func(int, uint32) (func() bool, bool, func()) { return func() bool { return false }, true, func() {} }
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authUnknown }, true, func() {}
	}
	dialogPic = func(platform.SysDialog, string) ([]byte, error) { return nil, ErrNoScreenshot }
	windowExists = func(int, uint32) bool { return false }
	t.Cleanup(func() {
		sysDialogs, fillSysDialog, pressSysDialog, sysOriginOf, dialogPic = oldDlg, oldFill, oldPress, oldOrig, oldPic
		watchDialogInput, watchDialogAuth, parseHostedFn, windowExists = oldInput, oldAuth, oldParse, oldWin
	})
}

// Disconnecting and reconnecting while an invalidated system password is being auto-filled,
// after an auto-fill failure, or when deleting the keychain item fails must not auto-fill
// the password a second time.
func TestReconnectDoesNotRefillSystemPassword(t *testing.T) {
	const appPath = "/Applications/UcuPassDialog.app/Contents/MacOS/UcuPassDialog"
	makeDlg := func(win uint32) platform.SysDialog {
		return platform.SysDialog{
			PID: 777, Owner: "UcuPassDialog", Window: win, Secure: true,
			Texts:   []string{"UcuPassDialog wants to make changes."},
			Buttons: []platform.SysButton{{Title: "Cancel", Enabled: true}, {Title: "OK", Enabled: true}},
		}
	}

	t.Run("in-flight autoFill across reconnect", func(t *testing.T) {
		v := useFakeVault(t)
		stubSysDialogHooks(t)
		t.Setenv("UCU_SYSTEM_DIALOG_OWNERS", "UcuPassDialog")

		dlg := makeDlg(7001)
		v.seed(appPath, dialogText(dlg), "stale-wrong-pass")
		sysOriginOf = func(pid int) (Origin, map[string]string) {
			return Origin{PID: pid, Chain: []Proc{{PID: pid, Path: appPath}}}, nil
		}
		var mu sync.Mutex
		cleared := false
		sysDialogs = func([]string) []platform.SysDialog {
			mu.Lock()
			defer mu.Unlock()
			d := dlg
			d.SecureEmpty = cleared
			return []platform.SysDialog{d}
		}

		var fills atomic.Int32
		firstFillStarted := make(chan struct{})
		releaseRefusal := make(chan struct{})
		fillSysDialog = func(platform.SysDialog, string) error {
			if fills.Add(1) == 1 {
				close(firstFillStarted)
			}
			return nil
		}
		pressSysDialog = func(platform.SysDialog, string) error {
			go func() {
				<-releaseRefusal
				mu.Lock()
				cleared = true
				mu.Unlock()
			}()
			return nil
		}

		c := New()
		sub1 := c.Subscribe(nil)
		nextEventOf(t, sub1, "snapshot")
		c.scanDialogs()

		select {
		case <-firstFillStarted:
		case <-time.After(3 * time.Second):
			t.Fatal("first auto-fill did not start")
		}

		// Disconnect and reconnect while the first auto-fill is still waiting to confirm refusal.
		c.Unsubscribe(sub1)
		c.mu.Lock()
		c.forgetDialogs()
		c.mu.Unlock()

		sub2 := c.Subscribe(nil)
		defer c.Unsubscribe(sub2)
		nextEventOf(t, sub2, "snapshot")
		c.scanDialogs()
		close(releaseRefusal)

		ev := nextEventOf(t, sub2, "request.opened")
		if got := fills.Load(); got != 1 {
			t.Fatalf("stale password was auto-filled %d times across reconnect, want 1", got)
		}
		if !ev.Request.PasswordRejected {
			t.Fatalf("reconnected subscriber was not told the stored password was rejected: %+v", ev.Request)
		}
		if v.has("password") || v.has("rules") {
			t.Fatal("invalidated password or rule remained in keychain")
		}
	})

	t.Run("fillFailed keeps rules but does not refill same window on reconnect", func(t *testing.T) {
		v := useFakeVault(t)
		stubSysDialogHooks(t)
		t.Setenv("UCU_SYSTEM_DIALOG_OWNERS", "UcuPassDialog")

		dlg := makeDlg(7002)
		v.seed(appPath, dialogText(dlg), "pass")
		sysOriginOf = func(pid int) (Origin, map[string]string) {
			return Origin{PID: pid, Chain: []Proc{{PID: pid, Path: appPath}}}, nil
		}
		sysDialogs = func([]string) []platform.SysDialog { return []platform.SysDialog{dlg} }

		var fills atomic.Int32
		fillSysDialog = func(platform.SysDialog, string) error {
			fills.Add(1)
			return errors.New("busy")
		}

		c := New()
		sub1 := c.Subscribe(nil)
		nextEventOf(t, sub1, "snapshot")
		c.scanDialogs()
		nextEventOf(t, sub1, "request.opened")
		firstCount := fills.Load()
		if firstCount == 0 {
			t.Fatal("initial auto-fill never ran")
		}

		c.Unsubscribe(sub1)
		c.mu.Lock()
		c.forgetDialogs()
		c.mu.Unlock()

		sub2 := c.Subscribe(nil)
		defer c.Unsubscribe(sub2)
		nextEventOf(t, sub2, "snapshot")
		c.scanDialogs()
		nextEventOf(t, sub2, "request.opened")
		if got := fills.Load(); got != firstCount {
			t.Fatalf("reconnected subscriber refilled same window: fills went from %d to %d", firstCount, got)
		}
	})

	t.Run("keychain delete error still clears in-memory rules", func(t *testing.T) {
		v := useFakeVault(t)
		stubSysDialogHooks(t)
		t.Setenv("UCU_SYSTEM_DIALOG_OWNERS", "UcuPassDialog")

		dlg1 := makeDlg(7003)
		dlg2 := makeDlg(7004)
		v.seed(appPath, dialogText(dlg1), "stale-pass")
		v.deleteErr = errors.New("keychain locked")

		var mu sync.Mutex
		current := []platform.SysDialog{dlg1}
		sysDialogs = func([]string) []platform.SysDialog {
			mu.Lock()
			defer mu.Unlock()
			return append([]platform.SysDialog(nil), current...)
		}
		sysOriginOf = func(pid int) (Origin, map[string]string) {
			return Origin{PID: pid, Chain: []Proc{{PID: pid, Path: appPath}}}, nil
		}
		var fills atomic.Int32
		fillSysDialog = func(platform.SysDialog, string) error {
			fills.Add(1)
			return nil
		}
		pressSysDialog = func(platform.SysDialog, string) error {
			mu.Lock()
			current[0].SecureEmpty = true // dialog cleared password field on refusal
			mu.Unlock()
			return nil
		}

		c := New()
		sub := c.Subscribe(nil)
		defer c.Unsubscribe(sub)
		nextEventOf(t, sub, "snapshot")
		c.scanDialogs()
		ev1 := nextEventOf(t, sub, "request.opened")
		if !ev1.Request.PasswordRejected || fills.Load() != 1 {
			t.Fatalf("first dialog: rejected=%v fills=%d", ev1.Request.PasswordRejected, fills.Load())
		}

		// Second dialog opens: even though keychainDelete failed, in-memory rules are dropped
		// so the invalidated password must not be auto-filled again.
		mu.Lock()
		current = []platform.SysDialog{dlg2}
		mu.Unlock()
		c.scanDialogs()
		ev2 := nextEventOf(t, sub, "request.opened")
		if ev2.Request.PasswordRejected || fills.Load() != 1 {
			t.Fatalf("second dialog refilled invalidated password: rejected=%v fills=%d", ev2.Request.PasswordRejected, fills.Load())
		}
	})
	t.Run("transient scan miss does not refill same window", func(t *testing.T) {
		v := useFakeVault(t)
		stubSysDialogHooks(t)
		t.Setenv("UCU_SYSTEM_DIALOG_OWNERS", "UcuPassDialog")

		dlg := makeDlg(7005)
		v.seed(appPath, dialogText(dlg), "pass")
		sysOriginOf = func(pid int) (Origin, map[string]string) {
			return Origin{PID: pid, Chain: []Proc{{PID: pid, Path: appPath}}}, nil
		}
		var mu sync.Mutex
		listed := true
		sysDialogs = func([]string) []platform.SysDialog {
			mu.Lock()
			defer mu.Unlock()
			if !listed {
				return nil
			}
			return []platform.SysDialog{dlg}
		}
		windowExists = func(pid int, wid uint32) bool { return pid == dlg.PID && wid == dlg.Window }

		var fills atomic.Int32
		fillSysDialog = func(platform.SysDialog, string) error {
			fills.Add(1)
			return errors.New("busy")
		}

		c := New()
		sub := c.Subscribe(nil)
		defer c.Unsubscribe(sub)
		nextEventOf(t, sub, "snapshot")
		c.scanDialogs()
		nextEventOf(t, sub, "request.opened")
		firstCount := fills.Load()
		if firstCount == 0 {
			t.Fatal("initial auto-fill never ran")
		}

		// Dialog drops out of AX scan for 3 consecutive scans while WindowServer still lists it.
		mu.Lock()
		listed = false
		mu.Unlock()
		c.scanDialogs()
		c.scanDialogs()
		c.scanDialogs()

		// Dialog reappears in AX scan: must not auto-fill the same window again.
		mu.Lock()
		listed = true
		mu.Unlock()
		c.scanDialogs()
		nextEventOf(t, sub, "request.opened")
		if got := fills.Load(); got != firstCount {
			t.Fatalf("transient scan miss refilled same window: fills went from %d to %d", firstCount, got)
		}
	})
}

// If an agent supplies a wrong password with "Always Allow" and the user cancels the dialog
// before submit or while waiting for the outcome, the wrong password must never be saved.
func TestAlwaysAllowDoesNotSaveWrongPasswordWhenCancelled(t *testing.T) {
	const appPath = "/Applications/UcuPassDialog.app/Contents/MacOS/UcuPassDialog"
	makeDlg := func(owner string, win uint32) platform.SysDialog {
		return platform.SysDialog{
			PID: 778, Owner: owner, Window: win, Secure: true,
			Texts:   []string{"UcuPassDialog wants to make changes."},
			Buttons: []platform.SysButton{{Title: "Cancel", Enabled: true}, {Title: "OK", Enabled: true}},
		}
	}

	t.Run("cancelled before submit succeeds", func(t *testing.T) {
		v := useFakeVault(t)
		stubSysDialogHooks(t)
		t.Setenv("UCU_SYSTEM_DIALOG_OWNERS", "UcuPassDialog")

		dlg := makeDlg("UcuPassDialog", 7010)
		var mu sync.Mutex
		open := true
		sysDialogs = func([]string) []platform.SysDialog {
			mu.Lock()
			defer mu.Unlock()
			if !open {
				return nil
			}
			return []platform.SysDialog{dlg}
		}
		sysOriginOf = func(pid int) (Origin, map[string]string) {
			return Origin{PID: pid, Chain: []Proc{{PID: pid, Path: appPath}}}, nil
		}
		fillSysDialog = func(platform.SysDialog, string) error {
			mu.Lock()
			open = false
			mu.Unlock()
			return nil
		}
		pressSysDialog = func(platform.SysDialog, string) error { return errors.New("dialog gone") }

		c := New()
		sub := c.Subscribe(nil)
		defer c.Unsubscribe(sub)
		nextEventOf(t, sub, "snapshot")
		c.scanDialogs()
		req := nextEventOf(t, sub, "request.opened").Request

		if err := c.Respond(Answer{ID: req.ID, Action: "always", Password: "wrong-password"}); err == nil {
			t.Fatal("cancelled dialog before submit returned nil, want error")
		}
		if v.has("password") || v.has("rules") {
			t.Fatal("wrong password was saved into keychain after dialog was cancelled before submit")
		}
	})

	t.Run("user cancels during native outcome wait", func(t *testing.T) {
		v := useFakeVault(t)
		stubSysDialogHooks(t)
		t.Setenv("UCU_SYSTEM_DIALOG_OWNERS", "UcuPassDialog")

		dlg := makeDlg("UcuPassDialog", 7011)
		var mu sync.Mutex
		open, userCancelled := true, false
		sysDialogs = func([]string) []platform.SysDialog {
			mu.Lock()
			defer mu.Unlock()
			if !open {
				return nil
			}
			return []platform.SysDialog{dlg}
		}
		sysOriginOf = func(pid int) (Origin, map[string]string) {
			return Origin{PID: pid, Chain: []Proc{{PID: pid, Path: appPath}}}, nil
		}
		watchDialogInput = func(int, uint32) (func() bool, bool, func()) {
			return func() bool {
				mu.Lock()
				defer mu.Unlock()
				return userCancelled
			}, true, func() {}
		}
		fillSysDialog = func(platform.SysDialog, string) error { return nil }
		pressSysDialog = func(platform.SysDialog, string) error {
			// User clicks Cancel 50ms after wrong password was submitted.
			go func() {
				time.Sleep(50 * time.Millisecond)
				mu.Lock()
				userCancelled = true
				open = false
				mu.Unlock()
			}()
			return nil
		}

		c := New()
		sub := c.Subscribe(nil)
		defer c.Unsubscribe(sub)
		nextEventOf(t, sub, "snapshot")
		c.scanDialogs()
		req := nextEventOf(t, sub, "request.opened").Request

		if err := c.Respond(Answer{ID: req.ID, Action: "always", Password: "wrong-password"}); err != ErrDialogGone {
			t.Fatalf("cancelled dialog returned %v, want ErrDialogGone", err)
		}
		if v.has("password") || v.has("rules") {
			t.Fatal("wrong password was saved after user cancelled dialog")
		}
	})

	t.Run("cleared secure field rejects immediately", func(t *testing.T) {
		v := useFakeVault(t)
		stubSysDialogHooks(t)
		t.Setenv("UCU_SYSTEM_DIALOG_OWNERS", "UcuPassDialog")

		dlg := makeDlg("UcuPassDialog", 7012)
		var mu sync.Mutex
		cleared := false
		sysDialogs = func([]string) []platform.SysDialog {
			mu.Lock()
			defer mu.Unlock()
			d := dlg
			d.SecureEmpty = cleared
			return []platform.SysDialog{d}
		}
		sysOriginOf = func(pid int) (Origin, map[string]string) {
			return Origin{PID: pid, Chain: []Proc{{PID: pid, Path: appPath}}}, nil
		}
		fillSysDialog = func(platform.SysDialog, string) error { return nil }
		pressSysDialog = func(platform.SysDialog, string) error {
			mu.Lock()
			cleared = true
			mu.Unlock()
			return nil
		}

		c := New()
		sub := c.Subscribe(nil)
		defer c.Unsubscribe(sub)
		nextEventOf(t, sub, "snapshot")
		c.scanDialogs()
		req := nextEventOf(t, sub, "request.opened").Request

		start := time.Now()
		res, err := c.RespondDetail(Answer{ID: req.ID, Action: "always", Password: "wrong-password"})
		if err != nil {
			t.Fatalf("respond: %v", err)
		}
		if res.Action != "password" || res.SaveError == "" {
			t.Fatalf("rejected always direct reply = %+v, want downgraded Action=password and non-empty SaveError", res)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Errorf("cleared field took %v to detect rejection (should be immediate)", elapsed)
		}
		up := nextEventOf(t, sub, "request.updated")
		if !up.Request.PasswordRejected {
			t.Fatalf("card did not report PasswordRejected: %+v", up.Request)
		}
		if v.has("password") || v.has("rules") {
			t.Fatal("wrong password was saved after field cleared")
		}
	})

	t.Run("always-empty secure field does not false-reject accepted password", func(t *testing.T) {
		v := useFakeVault(t)
		stubSysDialogHooks(t)
		t.Setenv("UCU_SYSTEM_DIALOG_OWNERS", "UcuPassDialog")

		dlg := makeDlg("UcuPassDialog", 7013)
		dlg.SecureEmpty = true // hardened field that always reports empty even when filled
		var mu sync.Mutex
		open := true
		sysDialogs = func([]string) []platform.SysDialog {
			mu.Lock()
			defer mu.Unlock()
			if !open {
				return nil
			}
			return []platform.SysDialog{dlg}
		}
		sysOriginOf = func(pid int) (Origin, map[string]string) {
			return Origin{PID: pid, Chain: []Proc{{PID: pid, Path: appPath}}}, nil
		}
		fillSysDialog = func(platform.SysDialog, string) error { return nil }
		pressSysDialog = func(platform.SysDialog, string) error {
			go func() {
				time.Sleep(150 * time.Millisecond)
				mu.Lock()
				open = false
				mu.Unlock()
			}()
			return nil
		}

		c := New()
		sub := c.Subscribe(nil)
		defer c.Unsubscribe(sub)
		nextEventOf(t, sub, "snapshot")
		c.scanDialogs()
		req := nextEventOf(t, sub, "request.opened").Request

		if err := c.Respond(Answer{ID: req.ID, Action: "always", Password: "right-password"}); err != nil {
			t.Fatalf("respond: %v", err)
		}
		if !v.has("password") || !v.has("rules") {
			t.Fatal("accepted password was falsely rejected on a field that always reports empty")
		}
	})

	t.Run("real macOS dialogs require confirmed acceptance and active watches before saving", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			owner       string
			auth        authOutcome
			watchOK     bool
			authOK      bool
			ambiguous   bool
			setErr      error
			wantErr     error
			wantAction  string
			wantSaveErr bool
			wantNotice  bool
			wantSave    bool
		}{
			{"SecurityAgent denied then closed", "SecurityAgent", authDenied, true, true, false, nil, ErrDialogGone, "", false, false, false},
			{"SecurityAgent cancelled", "SecurityAgent", authCancelled, true, true, false, nil, ErrDialogGone, "", false, false, false},
			{"SecurityAgent unknown does not save", "SecurityAgent", authUnknown, true, true, false, nil, nil, "password", true, true, false},
			{"SecurityAgent watch failed does not save", "SecurityAgent", authAccepted, false, true, false, nil, nil, "password", true, true, false},
			{"SecurityAgent auth stream failed does not save", "SecurityAgent", authAccepted, true, false, false, nil, nil, "password", true, true, false},
			{"SecurityAgent concurrent dialog ambiguous does not save", "SecurityAgent", authAccepted, true, true, true, nil, nil, "password", true, true, false},
			{"SecurityAgent keychain write failure reports SaveError", "SecurityAgent", authAccepted, true, true, false, errors.New("keychain locked"), nil, "password", true, false, false},
			{"SecurityAgent accepted saves", "SecurityAgent", authAccepted, true, true, false, nil, nil, "always", false, false, true},
			{"coreautha unknown does not save", "coreautha", authUnknown, true, true, false, nil, nil, "password", true, true, false},
			{"coreautha accepted saves", "coreautha", authAccepted, true, true, false, nil, nil, "always", false, false, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				v := useFakeVault(t)
				v.setErr = tc.setErr
				stubSysDialogHooks(t)

				dlg := makeDlg(tc.owner, 7020)
				other := makeDlg(tc.owner, 7021)
				var mu sync.Mutex
				open := true
				sysDialogs = func([]string) []platform.SysDialog {
					mu.Lock()
					defer mu.Unlock()
					var out []platform.SysDialog
					if open {
						out = append(out, dlg)
					}
					if tc.ambiguous {
						out = append(out, other)
					}
					return out
				}
				watchDialogInput = func(int, uint32) (func() bool, bool, func()) {
					return func() bool { return false }, tc.watchOK, func() {}
				}
				watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
					return func(bool) authOutcome { return tc.auth }, tc.authOK, func() {}
				}
				fillSysDialog = func(platform.SysDialog, string) error { return nil }
				pressSysDialog = func(platform.SysDialog, string) error {
					mu.Lock()
					open = false
					mu.Unlock()
					return nil
				}

				c := New()
				s := &sysSeen{first: time.Now(), dialog: dlg, path: appPath, origin: Origin{PID: 777}}
				c.mu.Lock()
				c.dialogs[dlg.Window] = s
				c.openSystem(s, false)
				reqID := s.req.req.ID
				c.mu.Unlock()

				res, err := c.RespondDetail(Answer{ID: reqID, Action: "always", Password: "secret"})
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err=%v, want %v (res=%+v)", err, tc.wantErr, res)
				}
				if tc.wantErr == nil {
					if res.Action != tc.wantAction || (res.SaveError != "") != tc.wantSaveErr || (res.Notice != "") != tc.wantNotice {
						t.Fatalf("res=%+v, want Action=%q saveErr=%v notice=%v", res, tc.wantAction, tc.wantSaveErr, tc.wantNotice)
					}
				}
				if got := v.has("password"); got != tc.wantSave {
					t.Fatalf("saved=%v, want %v", got, tc.wantSave)
				}
			})
		}
	})

	t.Run("coreautha unknown while dialog stays open returns notice and reopens card unrejected", func(t *testing.T) {
		oldStart := fillStartTimeout
		fillStartTimeout = 80 * time.Millisecond
		t.Cleanup(func() { fillStartTimeout = oldStart })
		_ = useFakeVault(t)
		stubSysDialogHooks(t)

		dlg := makeDlg("coreautha", 7022)
		sysDialogs = func([]string) []platform.SysDialog { return []platform.SysDialog{dlg} }
		fillSysDialog = func(platform.SysDialog, string) error { return nil }
		pressSysDialog = func(platform.SysDialog, string) error { return nil }

		c := New()
		sub := c.Subscribe(nil)
		defer c.Unsubscribe(sub)
		nextEventOf(t, sub, "snapshot")
		s := &sysSeen{first: time.Now(), dialog: dlg, path: appPath, origin: Origin{PID: 777}}
		c.mu.Lock()
		c.dialogs[dlg.Window] = s
		c.openSystem(s, false)
		reqID := s.req.req.ID
		c.mu.Unlock()
		nextEventOf(t, sub, "request.opened")

		res, err := c.RespondDetail(Answer{ID: reqID, Action: "password", Password: "wrong"})
		if err != nil || res.Action != "password" || res.Notice == "" || res.SaveError != "" {
			t.Fatalf("coreautha unknown = (%+v, %v), want Action=password, non-empty Notice, empty SaveError", res, err)
		}
		up := nextEventOf(t, sub, "request.updated").Request
		if up.ID != reqID || up.PasswordRejected {
			t.Fatalf("reopened card = %+v, want same ID with PasswordRejected=false", up)
		}
	})

	t.Run("unknown outcome on autoFill keeps existing rules", func(t *testing.T) {
		v := useFakeVault(t)
		stubSysDialogHooks(t)

		dlg := makeDlg("coreautha", 7025)
		v.seed(appPath, dialogText(dlg), "stored-pass")
		var mu sync.Mutex
		open := true
		sysDialogs = func([]string) []platform.SysDialog {
			mu.Lock()
			defer mu.Unlock()
			if !open {
				return nil
			}
			return []platform.SysDialog{dlg}
		}
		watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
			return func(bool) authOutcome { return authUnknown }, true, func() {}
		}
		fillSysDialog = func(platform.SysDialog, string) error { return nil }
		pressSysDialog = func(platform.SysDialog, string) error {
			mu.Lock()
			open = false
			mu.Unlock()
			return nil
		}

		c := New()
		c.mu.Lock()
		c.loadRules()
		s := &sysSeen{first: time.Now(), dialog: dlg, path: appPath, origin: Origin{PID: 777}}
		c.dialogs[dlg.Window] = s
		c.autoDialogs[dlg.Window] = &sysAuto{pid: dlg.PID, filling: true, tried: true}
		c.mu.Unlock()

		c.autoFill(s)
		if !v.has("password") || !v.has("rules") {
			t.Fatal("unknown outcome deleted existing rules/password")
		}
	})

	t.Run("hosted dialog omits Always Allow and never confirms acceptance to save", func(t *testing.T) {
		v := useFakeVault(t)
		stubSysDialogHooks(t)

		dlg := platform.SysDialog{
			PID: 500, Owner: "System Settings", Window: 7030, Hosted: true,
			X: 100, Y: 100, W: 260, H: 338, Secure: true,
			FieldX: 230, FieldY: 329.5,
			Texts:   []string{"输入你的密码以继续。"},
			Buttons: []platform.SysButton{{Title: "解锁", Enabled: true, X: 230, Y: 366}, {Title: "取消", Enabled: true, X: 230, Y: 402}},
		}
		s := &sysSeen{first: time.Now(), dialog: dlg, path: "/System/Applications/System Settings.app/Contents/MacOS/System Settings"}
		c := New()
		c.mu.Lock()
		c.dialogs[dlg.Window] = s
		c.openSystem(s, false)
		acts := append([]Action(nil), s.req.req.Actions...)
		reqID := s.req.req.ID
		c.mu.Unlock()

		for _, a := range acts {
			if a.ID == "always" {
				t.Fatalf("hosted System Settings dialog must not offer Always Allow: %+v", acts)
			}
		}
		if err := c.Respond(Answer{ID: reqID, Action: "always", Password: "wrong-password"}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("always on hosted dialog returned %v, want ErrInvalid", err)
		}
		// Even direct verification of a vanished hosted dialog never returns fillAccepted.
		if got := verifyDialogGone(dlg, true, false, true, true, false, authAccepted); got != fillUnknown {
			t.Fatalf("verifyDialogGone(hosted) = %d, want fillUnknown (%d)", got, fillUnknown)
		}
		if got := verifyDialogGone(dlg, true, true, true, true, false, authUnknown); got != fillCancelled {
			t.Fatalf("verifyDialogGone(hosted cancelled) = %d, want fillCancelled (%d)", got, fillCancelled)
		}
		if v.has("password") || v.has("rules") {
			t.Fatal("password or rule saved for hosted dialog")
		}
	})

	t.Run("timeouts without explicit rejection return fillUnknown and keep existing rules", func(t *testing.T) {
		oldNative, oldHosted := fillStartTimeout, hostedOutcomeWait
		fillStartTimeout = 150 * time.Millisecond
		hostedOutcomeWait = 200 * time.Millisecond
		t.Cleanup(func() { fillStartTimeout, hostedOutcomeWait = oldNative, oldHosted })

		t.Run("native dialog readable past wait without busy or clear", func(t *testing.T) {
			v := useFakeVault(t)
			stubSysDialogHooks(t)

			dlg := makeDlg("SecurityAgent", 7040)
			v.seed(appPath, dialogText(dlg), "good-pass")
			sysDialogs = func([]string) []platform.SysDialog { return []platform.SysDialog{dlg} }
			fillSysDialog = func(platform.SysDialog, string) error { return nil }
			pressSysDialog = func(platform.SysDialog, string) error { return nil }

			c := New()
			c.mu.Lock()
			c.loadRules()
			s := &sysSeen{first: time.Now(), dialog: dlg, path: appPath, origin: Origin{PID: 777}}
			c.dialogs[dlg.Window] = s
			c.autoDialogs[dlg.Window] = &sysAuto{pid: dlg.PID, filling: true, tried: true}
			c.mu.Unlock()

			c.autoFill(s)
			if !v.has("password") || !v.has("rules") {
				t.Fatal("native verification timeout deleted existing password/rules")
			}
		})

		t.Run("hosted dialog still shown past wait without attributed denial", func(t *testing.T) {
			v := useFakeVault(t)
			stubSysDialogHooks(t)

			dlg := platform.SysDialog{
				PID: 500, Owner: "System Settings", Window: 7041, Hosted: true,
				X: 100, Y: 100, W: 260, H: 338, Secure: true,
				FieldX: 230, FieldY: 329.5,
				Texts:   []string{"输入你的密码以继续。"},
				Buttons: []platform.SysButton{{Title: "解锁", Enabled: true, X: 230, Y: 366}, {Title: "取消", Enabled: true, X: 230, Y: 402}},
			}
			v.seed("/System/Applications/System Settings.app/Contents/MacOS/System Settings", dialogText(dlg), "good-pass")
			sysDialogs = func([]string) []platform.SysDialog {
				return []platform.SysDialog{{PID: 500, Owner: "System Settings", Window: 7041, Hosted: true, X: 100, Y: 100, W: 260, H: 338}}
			}
			parseHostedFn = func(platform.SysDialog) (platform.SysDialog, bool) { return dlg, true }

			c := New()
			c.hooks.RealInput = func(_ platform.SysDialog, _ [][2]float64, _ string, beforeSend func()) error {
				if beforeSend != nil {
					beforeSend()
				}
				return nil
			}
			c.mu.Lock()
			c.loadRules()
			s := &sysSeen{first: time.Now(), dialog: dlg, path: "/System/Applications/System Settings.app/Contents/MacOS/System Settings"}
			c.dialogs[dlg.Window] = s
			c.autoDialogs[dlg.Window] = &sysAuto{pid: dlg.PID, hosted: true, filling: true, tried: true}
			c.mu.Unlock()

			c.autoFill(s)
			if !v.has("password") || !v.has("rules") {
				t.Fatal("hosted verification timeout deleted existing password/rules")
			}
		})
	})

	t.Run("rules save failure rolls back password in keychain", func(t *testing.T) {
		t.Run("deletes newly written password when none existed before", func(t *testing.T) {
			v := useFakeVault(t)
			stubSysDialogHooks(t)
			v.setErrFor = map[string]error{vaultName("rules"): errors.New("keychain write refused")}

			c := New()
			c.mu.Lock()
			err := c.addRule(Rule{Path: appPath, Text: "prompt"}, "brand-new-pass")
			c.mu.Unlock()
			if err == nil {
				t.Fatal("expected error when saving rules fails")
			}
			if v.has("password") || v.has("rules") {
				t.Fatal("orphan password remained in keychain after rules save failed")
			}
		})

		t.Run("restores previous password when updating fails", func(t *testing.T) {
			v := useFakeVault(t)
			stubSysDialogHooks(t)
			v.seed("/usr/bin/sudo", "existing prompt", "old-pass")
			v.setErrFor = map[string]error{vaultName("rules"): errors.New("keychain write refused")}

			c := New()
			c.mu.Lock()
			err := c.addRule(Rule{Path: appPath, Text: "new prompt"}, "new-pass")
			rulesLeft := len(c.rules)
			c.mu.Unlock()
			if err == nil {
				t.Fatal("expected error when saving rules fails")
			}
			got, ok := v.get("password")
			if !ok || got != "old-pass" {
				t.Fatalf("password after rollback = (%q, %v), want (old-pass, true)", got, ok)
			}
			if rulesLeft != 1 {
				t.Fatalf("in-memory rules count = %d, want 1", rulesLeft)
			}
		})
	})
}
