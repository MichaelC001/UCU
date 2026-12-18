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

func (v *fakeVault) has(item string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	_, ok := v.items[vaultName(item)]
	return ok
}

func stubSysDialogHooks(t *testing.T) {
	t.Helper()
	oldDlg, oldFill, oldPress, oldOrig, oldPic := sysDialogs, fillSysDialog, pressSysDialog, sysOriginOf, dialogPic
	oldInput, oldAuth, oldParse := watchDialogInput, watchDialogAuth, parseHostedFn
	watchDialogInput = func(int, uint32) (func() bool, func()) { return func() bool { return false }, func() {} }
	watchDialogAuth = func(string, string) (func() authOutcome, func()) { return func() authOutcome { return authUnknown }, func() {} }
	dialogPic = func(platform.SysDialog, string) ([]byte, error) { return nil, ErrNoScreenshot }
	t.Cleanup(func() {
		sysDialogs, fillSysDialog, pressSysDialog, sysOriginOf, dialogPic = oldDlg, oldFill, oldPress, oldOrig, oldPic
		watchDialogInput, watchDialogAuth, parseHostedFn = oldInput, oldAuth, oldParse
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
		sysDialogs = func([]string) []platform.SysDialog { return []platform.SysDialog{dlg} }

		var fills atomic.Int32
		firstFillStarted := make(chan struct{})
		fillSysDialog = func(platform.SysDialog, string) error {
			if fills.Add(1) == 1 {
				close(firstFillStarted)
			}
			return nil
		}
		pressSysDialog = func(platform.SysDialog, string) error { return nil }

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
		pressSysDialog = func(platform.SysDialog, string) error { return nil }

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
		watchDialogInput = func(int, uint32) (func() bool, func()) {
			return func() bool {
				mu.Lock()
				defer mu.Unlock()
				return userCancelled
			}, func() {}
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
		if err := c.Respond(Answer{ID: req.ID, Action: "always", Password: "wrong-password"}); err != nil {
			t.Fatalf("respond: %v", err)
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

	t.Run("SecurityAgent requires authd acceptance before saving", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			auth     authOutcome
			wantSave bool
		}{
			{"denied then closed", authDenied, false},
			{"cancelled", authCancelled, false},
			{"closed without acceptance", authUnknown, false},
			{"accepted", authAccepted, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				v := useFakeVault(t)
				stubSysDialogHooks(t)

				dlg := makeDlg("SecurityAgent", 7020)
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
				watchDialogAuth = func(string, string) (func() authOutcome, func()) {
					return func() authOutcome { return tc.auth }, func() {}
				}
				fillSysDialog = func(platform.SysDialog, string) error { return nil }
				pressSysDialog = func(platform.SysDialog, string) error {
					mu.Lock()
					open = false
					mu.Unlock()
					return nil
				}

				c := New()
				s := &sysSeen{first: time.Now(), dialog: dlg, path: appPath}
				c.mu.Lock()
				c.dialogs[dlg.Window] = s
				c.openSystem(s, false)
				reqID := s.req.req.ID
				c.mu.Unlock()

				_ = c.Respond(Answer{ID: reqID, Action: "always", Password: "secret"})
				if got := v.has("password"); got != tc.wantSave {
					t.Fatalf("saved=%v, want %v", got, tc.wantSave)
				}
			})
		}
	})

	t.Run("hosted dialog cancelled during outcome wait", func(t *testing.T) {
		v := useFakeVault(t)
		stubSysDialogHooks(t)

		dlg := platform.SysDialog{
			PID: 500, Owner: "System Settings", Window: 7030, Hosted: true,
			X: 100, Y: 100, W: 260, H: 338, Secure: true,
			FieldX: 230, FieldY: 329.5,
			Texts:   []string{"输入你的密码以继续。"},
			Buttons: []platform.SysButton{{Title: "解锁", Enabled: true, X: 230, Y: 366}, {Title: "取消", Enabled: true, X: 230, Y: 402}},
		}
		var mu sync.Mutex
		open, userCancelled := true, false
		sysDialogs = func([]string) []platform.SysDialog {
			mu.Lock()
			defer mu.Unlock()
			if !open {
				return nil
			}
			return []platform.SysDialog{{PID: 500, Owner: "System Settings", Window: 7030, Hosted: true, X: 100, Y: 100, W: 260, H: 338}}
		}
		parseHostedFn = func(platform.SysDialog) (platform.SysDialog, bool) { return dlg, true }
		watchDialogInput = func(int, uint32) (func() bool, func()) {
			return func() bool {
				mu.Lock()
				defer mu.Unlock()
				return userCancelled
			}, func() {}
		}

		c := New()
		c.hooks.RealInput = func(platform.SysDialog, [][2]float64, string) error {
			go func() {
				time.Sleep(100 * time.Millisecond)
				mu.Lock()
				userCancelled = true
				open = false
				mu.Unlock()
			}()
			return nil
		}
		s := &sysSeen{first: time.Now(), dialog: dlg, path: "/System/Applications/System Settings.app/Contents/MacOS/System Settings"}
		c.mu.Lock()
		c.dialogs[dlg.Window] = s
		c.openSystem(s, false)
		reqID := s.req.req.ID
		c.mu.Unlock()

		if err := c.Respond(Answer{ID: reqID, Action: "always", Password: "wrong-password"}); err != ErrDialogGone {
			t.Fatalf("cancelled hosted dialog returned %v, want ErrDialogGone", err)
		}
		if v.has("password") || v.has("rules") {
			t.Fatal("wrong password was saved after user cancelled hosted dialog")
		}
	})
}
