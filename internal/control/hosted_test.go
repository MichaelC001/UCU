package control

import (
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"ucu/internal/platform"
)

func box(text string, x, y, w, h int) platform.TextBox {
	return platform.TextBox{Text: text, X: x, Y: y, W: w, H: h}
}

// Text read from real System Settings windows on macOS 27.2 (2026-11-29), at twice their
// size in points.

// The New User sheet that follows a successful unlock asks for a password to be made, not
// for the user's: it is not a password dialog.
func TestHostedNewUserSheet(t *testing.T) {
	boxes := []platform.TextBox{
		box("新用户", 58, 62, 78, 32), box("全名", 58, 140, 54, 32), box("账户名称", 58, 213, 106, 34),
		box("这将用作个人文件夹的名称。", 60, 242, 279, 38), box("密码", 58, 320, 54, 30), box("密码要求", 60, 392, 90, 28),
		box("✕ 输入不少于4个字符的密码。", 60, 418, 307, 38), box("确认密码", 58, 496, 106, 30), box("密码提示", 58, 570, 108, 33),
		box("（推荐）", 60, 604, 68, 26), box("普通", 756, 64, 54, 30), box("全名", 826, 140, 54, 32),
		box("账户名称", 776, 214, 106, 32), box("必填", 826, 320, 56, 32), box("确认密码", 774, 496, 106, 32),
		box("密码提示", 774, 570, 108, 34), box("？", 54, 742, 22, 32), box("取消", 628, 746, 54, 30), box("创建用户", 772, 746, 104, 28),
	}
	if d, ok := layoutHosted(platform.SysDialog{W: 470, H: 411}, boxes); ok {
		t.Fatalf("read as a password dialog: %+v", d)
	}
}

// The unlock dialog of Users & Groups, and the Touch ID face of Privacy & Security, whose
// "Use Password" sits just above the bottom quarter.
func TestHostedDialogs(t *testing.T) {
	unlock := []platform.TextBox{
		box("“用户与群组”正在尝试解锁系统", 46, 169, 378, 35), box("设置。", 46, 208, 72, 34),
		box("输入你的密码以继续使用用户与", 46, 246, 362, 32), box("群组。", 48, 280, 68, 32),
		box("Alex", 40, 372, 68, 26), box("密码", 42, 444, 54, 30), box("解锁", 232, 532, 56, 30), box("取消", 232, 604, 54, 30),
	}
	touchID := []platform.TextBox{
		box("“隐私与安全”正在尝试修改你", 46, 170, 374, 32), box("系统设置。", 47, 203, 122, 36),
		box("使用触控ID或输入密码以继续使用", 48, 246, 392, 28), box("隐私与安全。", 50, 280, 144, 32),
		box("使用密码….", 198, 371, 129, 28), box("取消", 234, 444, 52, 26),
	}
	for _, c := range []struct {
		d       platform.SysDialog
		boxes   []platform.TextBox
		texts   []string
		buttons []string
		secure  bool
	}{
		{platform.SysDialog{W: 260, H: 338}, unlock, []string{"“用户与群组”正在尝试解锁系统设置。", "输入你的密码以继续使用用户与群组。"},
			[]string{"解锁", "取消"}, true},
		{platform.SysDialog{W: 260, H: 258}, touchID, []string{"“隐私与安全”正在尝试修改你系统设置。", "使用触控ID或输入密码以继续使用隐私与安全。"},
			[]string{"使用密码….", "取消"}, false},
	} {
		d, ok := layoutHosted(c.d, c.boxes)
		var buttons []string
		for _, b := range d.Buttons {
			buttons = append(buttons, b.Title)
		}
		slices.Sort(buttons)
		slices.Sort(c.buttons)
		if !ok || !slices.Equal(d.Texts, c.texts) || !slices.Equal(buttons, c.buttons) || d.Secure != c.secure {
			t.Errorf("ok=%v texts=%q buttons=%q secure=%v", ok, d.Texts, buttons, d.Secure)
		}
	}
}

func TestJoinWrapped(t *testing.T) {
	for _, c := range []struct {
		lines []platform.TextBox
		want  []string
	}{
		{[]platform.TextBox{{Text: "软件更新", W: 100}, {Text: "输入密码安装软件更新。", W: 260}},
			[]string{"软件更新", "输入密码安装软件更新。"}},
		{[]platform.TextBox{{Text: "System Settings is trying to", W: 400}, {Text: "unlock Users & Groups.", W: 300}},
			[]string{"System Settings is trying to unlock Users & Groups."}},
	} {
		if got := joinWrapped(c.lines); !slices.Equal(got, c.want) {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

// An answer chosen on the Touch ID face still means the same once the dialog has turned
// into its password face (after 60 s): ids follow what a button does, not its place.
func TestDialogActionIDs(t *testing.T) {
	path := "/System/Applications/System Settings.app/Contents/MacOS/System Settings"
	faces := []platform.SysDialog{
		{Owner: "System Settings", Hosted: true, Buttons: []platform.SysButton{{Title: "使用密码…."}, {Title: "取消"}}},
		{Owner: "System Settings", Hosted: true, Secure: true, Buttons: []platform.SysButton{{Title: "修改设置"}, {Title: "取消"}}},
		{Owner: "SecurityAgent", Secure: true, Buttons: []platform.SysButton{{Title: "修改设置"}, {Title: "取消"}}},
	}
	want := []map[string]string{
		{"password": "使用密码….", "cancel": "取消"},
		{"password": "修改设置", "cancel": "取消"},
		{"password": "修改设置", "cancel": "取消", "always": "修改设置"},
	}
	c := &Controller{}
	for i, d := range faces {
		r := &pending{sys: &sysRequest{dialog: d, seen: &sysSeen{path: path}}}
		c.describeDialog(r, false)
		got := map[string]string{}
		for _, a := range r.sys.acts {
			got[a.ID] = a.press
		}
		if len(got) != len(want[i]) {
			t.Errorf("face %d: %v", i, got)
		}
		for id, press := range want[i] {
			if got[id] != press {
				t.Errorf("face %d: %q presses %q, want %q", i, id, got[id], press)
			}
		}
	}
}

// A dialog dragged elsewhere is pressed where it is now, between its readings.
func TestMovedDialog(t *testing.T) {
	read := platform.SysDialog{X: 100, Y: 100, W: 260, H: 300, Secure: true, FieldX: 230, FieldY: 300,
		Buttons: []platform.SysButton{{Title: "取消", X: 170, Y: 380}, {Title: "好", X: 290, Y: 380}}}
	now := moved(read, platform.SysDialog{X: 400, Y: 50, W: 260, H: 300})
	if now.FieldX != 530 || now.FieldY != 250 || now.Buttons[1].X != 590 || now.Buttons[1].Y != 330 {
		t.Errorf("field %v,%v, button %+v", now.FieldX, now.FieldY, now.Buttons[1])
	}
	if read.Buttons[1].X != 290 {
		t.Errorf("the reading itself moved")
	}
}

// Of a password dialog's buttons, those that go ahead take the password; one that only
// shows details does not.
func TestPasswordButtons(t *testing.T) {
	d := platform.SysDialog{Owner: "SecurityAgent", Secure: true, Buttons: []platform.SysButton{
		{Title: "显示详细信息"}, {Title: "始终允许"}, {Title: "拒绝"}, {Title: "允许"}}}
	r := &pending{sys: &sysRequest{dialog: d, seen: &sysSeen{}}}
	(&Controller{}).describeDialog(r, false)
	takes := map[string]bool{}
	for _, a := range r.sys.acts {
		takes[a.press] = a.Password
	}
	want := map[string]bool{"显示详细信息": false, "始终允许": true, "拒绝": false, "允许": true}
	if !maps.Equal(takes, want) {
		t.Errorf("takes the password: %v, want %v", takes, want)
	}
	if r.req.Kind != "system_password" {
		t.Errorf("kind %q", r.req.Kind)
	}
}

// Who asked counts only when the log names one program.
func TestSoleRequester(t *testing.T) {
	one := "process: PID 673 code_url <private>\nprocess: PID 673 code_url <private>\n"
	if pid, several := soleRequester(one, authdPID); pid != 673 || several {
		t.Errorf("one program: %d %v", pid, several)
	}
	two := one + "process: PID 812 code_url <private>\n"
	if pid, several := soleRequester(two, authdPID); pid != 0 || !several {
		t.Errorf("two programs: %d %v", pid, several)
	}
}

// When a hosted dialog moves before real input begins (e.g. dragged down 37 pt while waiting
// for user idle), fillHosted re-reads the dialog at its new position and types into the
// updated password field coordinates; a failure after input started is never retried.
func TestFillHostedRereadsAfterDialogMoves(t *testing.T) {
	oldDlg, oldParse, oldInput, oldAuth := sysDialogs, parseHostedFn, watchDialogInput, watchDialogAuth
	t.Cleanup(func() { sysDialogs, parseHostedFn, watchDialogInput, watchDialogAuth = oldDlg, oldParse, oldInput, oldAuth })
	var watchStarts int
	watchDialogInput = func(int, uint32) (func() bool, bool, func()) {
		watchStarts++
		return func() bool { return false }, true, func() {}
	}
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authAccepted }, true, func() {}
	}

	y, gone := 100.0, false
	makeDialog := func(curY float64) platform.SysDialog {
		return platform.SysDialog{
			PID: 500, Owner: "System Settings", Window: 8801, Hosted: true,
			X: 100, Y: curY, W: 260, H: 338, Secure: true,
			FieldX:  230,
			FieldY:  curY + 229.5,
			Texts:   []string{"输入你的密码以继续。"},
			Buttons: []platform.SysButton{{Title: "解锁", Enabled: true, X: 230, Y: curY + 266}, {Title: "取消", Enabled: true, X: 230, Y: curY + 302}},
		}
	}
	sysDialogs = func([]string) []platform.SysDialog {
		if gone {
			return nil
		}
		return []platform.SysDialog{{PID: 500, Owner: "System Settings", Window: 8801, Hosted: true, X: 100, Y: y, W: 260, H: 338}}
	}
	parseHostedFn = func(d platform.SysDialog) (platform.SysDialog, bool) {
		return makeDialog(d.Y), true
	}

	c := New()
	var seen [][2]float64
	c.hooks.RealInput = func(d platform.SysDialog, pts [][2]float64, _ string, beforeSend func()) error {
		seen = append(seen, pts[0])
		if len(seen) == 1 {
			y = 137 // moved 37 pt down during waitUserIdle, before beforeSend runs
			return ErrDialogMoved
		}
		if beforeSend != nil {
			beforeSend()
		}
		gone = true
		return nil
	}
	if res, sent := c.fillHosted(makeDialog(100), "解锁", "secret", "", 0, true); !sent || res != fillUnknown {
		t.Fatalf("fillHosted after move = (%d, %v), want (fillUnknown, true)", res, sent)
	}
	if len(seen) != 2 || seen[0][1] != 329.5 || seen[1][1] != 366.5 {
		t.Fatalf("field points sent = %v, want [230 329.5] then [230 366.5]", seen)
	}
	if watchStarts != 1 {
		t.Fatalf("watchDialogInput started %d times, want 1 (only when actually sending)", watchStarts)
	}

	// An error after input started must not trigger a retry.
	gone, seen = false, nil
	c.hooks.RealInput = func(d platform.SysDialog, pts [][2]float64, _ string, beforeSend func()) error {
		seen = append(seen, pts[0])
		if beforeSend != nil {
			beforeSend()
		}
		return errors.New("the dialog moved or changed during input")
	}
	if res, sent := c.fillHosted(makeDialog(137), "解锁", "secret", "", 0, true); sent || res != fillUnknown || len(seen) != 1 {
		t.Fatalf("mid-input move: res=%d sent=%v attempts=%d (want fillUnknown, false, 1)", res, sent, len(seen))
	}
}

// Real macOS dialogs must never confirm acceptance from button grey-out alone: disappearing
// without attributed auth acceptance returns fillUnknown (or fillCancelled on user input),
// and only attributed authAccepted with active watches confirms fillAccepted.
func TestFillDialogRequiresObservedVerification(t *testing.T) {
	origFind, origFill, origPress := findSystemDialog, fillSysDialog, pressSysDialog
	origSys, origInput, origAuth := sysDialogs, watchDialogInput, watchDialogAuth
	t.Cleanup(func() {
		findSystemDialog, fillSysDialog, pressSysDialog = origFind, origFill, origPress
		sysDialogs, watchDialogInput, watchDialogAuth = origSys, origInput, origAuth
	})
	sysDialogs = func([]string) []platform.SysDialog { return nil }
	fillSysDialog = func(platform.SysDialog, string) error { return nil }

	base := platform.SysDialog{
		Window: 42, Owner: "SecurityAgent", Secure: true,
		Buttons: []platform.SysButton{{Title: "Cancel", Enabled: true}, {Title: "OK", Enabled: true}},
	}
	c := &Controller{}

	// Disappearing after user cancel input returns fillCancelled.
	watchDialogInput = func(int, uint32) (func() bool, bool, func()) { return func() bool { return true }, true, func() {} }
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authUnknown }, true, func() {}
	}
	submitted := false
	pressSysDialog = func(platform.SysDialog, string) error { submitted = true; return nil }
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) {
		if !submitted {
			return base, true
		}
		return d, false
	}
	if got, sent := c.fillDialog(base, "OK", "secret", "/usr/bin/tool", 123, true); !sent || got != fillCancelled {
		t.Fatalf("user-cancelled disappearance: got (%d, %v), want (fillCancelled=%d, true)", got, sent, fillCancelled)
	}

	// Disappearing after buttons greyed out WITHOUT attributed auth acceptance must stay fillUnknown
	// (never fillAccepted, which would save a wrong password if the user cancelled after buttons greyed out).
	watchDialogInput = func(int, uint32) (func() bool, bool, func()) { return func() bool { return false }, true, func() {} }
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authUnknown }, true, func() {}
	}
	submitted = false
	polls := 0
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) {
		if !submitted {
			return base, true
		}
		polls++
		if polls == 1 {
			busy := base
			busy.Buttons = []platform.SysButton{{Title: "Cancel", Enabled: false}, {Title: "OK", Enabled: false}}
			return busy, true
		}
		return d, false
	}
	if got, sent := c.fillDialog(base, "OK", "secret", "/usr/bin/tool", 123, true); !sent || got != fillUnknown {
		t.Fatalf("grey-out disappearance without authAccepted: got (%d, %v), want (fillUnknown=%d, true)", got, sent, fillUnknown)
	}

	// Disappearing with attributed authAccepted and active input watch confirms fillAccepted.
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authAccepted }, true, func() {}
	}
	submitted, polls = false, 0
	if got, sent := c.fillDialog(base, "OK", "secret", "/usr/bin/tool", 123, true); !sent || got != fillAccepted {
		t.Fatalf("attributed authAccepted disappearance: got (%d, %v), want (fillAccepted=%d, true)", got, sent, fillAccepted)
	}
}

func TestUnreadTimeoutDoesNotConfirmPasswordOrTriggerImmediateRejection(t *testing.T) {
	origFind, origFill, origPress, origDeadline := findSystemDialog, fillSysDialog, pressSysDialog, fillWaitDeadline
	origSys, origInput, origAuth := sysDialogs, watchDialogInput, watchDialogAuth
	t.Cleanup(func() {
		findSystemDialog, fillSysDialog, pressSysDialog, fillWaitDeadline = origFind, origFill, origPress, origDeadline
		sysDialogs, watchDialogInput, watchDialogAuth = origSys, origInput, origAuth
	})
	sysDialogs = func([]string) []platform.SysDialog { return nil }
	watchDialogInput = func(int, uint32) (func() bool, bool, func()) { return func() bool { return false }, true, func() {} }
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authUnknown }, true, func() {}
	}
	fillSysDialog = func(platform.SysDialog, string) error { return nil }

	base := platform.SysDialog{
		Window: 43, Owner: "SecurityAgent", Secure: true,
		Buttons: []platform.SysButton{{Title: "Cancel", Enabled: true}, {Title: "OK", Enabled: true}},
	}
	c := &Controller{}

	// Unread timeout followed by disappearance without attributed auth acceptance must stay unknown.
	submitted := false
	pressSysDialog = func(platform.SysDialog, string) error { submitted = true; return nil }
	polls := 0
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) {
		if !submitted {
			return base, true
		}
		polls++
		if polls == 1 {
			u := base
			u.Unread = true
			return u, true
		}
		return d, false
	}
	if got, sent := c.fillDialog(base, "OK", "secret", "/usr/bin/tool", 123, true); !sent || got != fillUnknown {
		t.Fatalf("unread then gone: got (%d, %v), want (fillUnknown=%d, true)", got, sent, fillUnknown)
	}

	// Staying unread until deadline expires must return fillUnknown (never fillRejected).
	fillWaitDeadline = 120 * time.Millisecond
	submitted = false
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) {
		u := base
		u.Unread = true
		return u, true
	}
	if got, sent := c.fillDialog(base, "OK", "secret", "/usr/bin/tool", 123, true); !sent || got != fillUnknown {
		t.Fatalf("persistent unread until deadline: got (%d, %v), want (fillUnknown=%d, true)", got, sent, fillUnknown)
	}
	fillWaitDeadline = origDeadline

	// Transient unread followed by readable enabled buttons must keep waiting, not immediately reject,
	// and accept once attributed auth confirmation arrives and the dialog closes.
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authAccepted }, true, func() {}
	}
	submitted, polls = false, 0
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) {
		if !submitted {
			return base, true
		}
		polls++
		switch polls {
		case 1:
			u := base
			u.Unread = true
			return u, true
		case 2:
			return base, true
		case 3:
			busy := base
			busy.Buttons = []platform.SysButton{{Title: "Cancel", Enabled: false}, {Title: "OK", Enabled: false}}
			return busy, true
		default:
			return d, false
		}
	}
	if got, sent := c.fillDialog(base, "OK", "secret", "/usr/bin/tool", 123, true); !sent || got != fillAccepted {
		t.Fatalf("transient unread then busy then attributed accept: got (%d, %v), want (fillAccepted=%d, true)", got, sent, fillAccepted)
	}

	// Answering "always" when outcome is fillUnknown must report effective action "password" with SaveError and Notice.
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authUnknown }, true, func() {}
	}
	submitted, polls = false, 0
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) {
		if !submitted {
			return base, true
		}
		u := base
		u.Unread = true
		if polls == 0 {
			polls++
			return u, true
		}
		return d, false
	}
	seen := &sysSeen{dialog: base, path: "/usr/bin/tool"}
	req := &pending{
		done: make(chan struct{}),
		sys: &sysRequest{
			dialog: base,
			seen:   seen,
			acts:   []sysAction{{Action: Action{ID: "always", Password: true}, press: "OK"}},
		},
	}
	res, err := c.answerSystem(req, Answer{ID: "r1", Action: "always", Password: "secret"})
	if err != nil {
		t.Fatalf("answerSystem unknown: %v", err)
	}
	if res.Action != "password" || res.SaveError == "" || res.Notice == "" {
		t.Fatalf("unknown always answer = %+v, want Action=password, SaveError and Notice", res)
	}
}

func TestHostedAndMultiRejectedDialogsOmitAlwaysAllow(t *testing.T) {
	c := &Controller{}
	path := "/usr/bin/tool"
	hosted := platform.SysDialog{
		Owner: "System Settings", Hosted: true, Secure: true,
		Buttons: []platform.SysButton{{Title: "Modify Settings", Enabled: true}, {Title: "Cancel", Enabled: true}},
	}
	rHosted := &pending{sys: &sysRequest{dialog: hosted, seen: &sysSeen{path: path}}}
	c.describeDialog(rHosted, false)
	for _, a := range rHosted.sys.acts {
		if a.ID == "always" {
			t.Fatalf("hosted dialog must not offer always action: %+v", rHosted.sys.acts)
		}
	}

	// After 2 failed attempts on the same dialog, conservatively stop offering always.
	native := platform.SysDialog{
		Owner: "SecurityAgent", Secure: true,
		Buttons: []platform.SysButton{{Title: "OK", Enabled: true}, {Title: "Cancel", Enabled: true}},
	}
	rRetry := &pending{sys: &sysRequest{dialog: native, seen: &sysSeen{path: path}, rejects: 2}}
	c.describeDialog(rRetry, true)
	for _, a := range rRetry.sys.acts {
		if a.ID == "always" {
			t.Fatalf("dialog after 2 rejections must not offer always action: %+v", rRetry.sys.acts)
		}
	}
}

func TestPasswordVerificationTimeoutReturnsUnknown(t *testing.T) {
	origFind, origFill, origPress := findSystemDialog, fillSysDialog, pressSysDialog
	origSys, origInput, origAuth := sysDialogs, watchDialogInput, watchDialogAuth
	origStart, origDeadline := fillStartTimeout, fillWaitDeadline
	origWait, origMaxWait, origStep, origGone, origReread := hostedOutcomeWait, hostedOutcomeMaxWait, hostedOutcomeStep, hostedGoneWait, rereadHostedDialog
	t.Cleanup(func() {
		findSystemDialog, fillSysDialog, pressSysDialog = origFind, origFill, origPress
		sysDialogs, watchDialogInput, watchDialogAuth = origSys, origInput, origAuth
		fillStartTimeout, fillWaitDeadline = origStart, origDeadline
		hostedOutcomeWait, hostedOutcomeMaxWait, hostedOutcomeStep, hostedGoneWait, rereadHostedDialog = origWait, origMaxWait, origStep, origGone, origReread
	})
	sysDialogs = func([]string) []platform.SysDialog { return nil }
	watchDialogInput = func(int, uint32) (func() bool, bool, func()) { return func() bool { return false }, true, func() {} }
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authUnknown }, true, func() {}
	}
	fillSysDialog = func(platform.SysDialog, string) error { return nil }
	pressSysDialog = func(platform.SysDialog, string) error { return nil }
	fillStartTimeout = 80 * time.Millisecond
	fillWaitDeadline = 400 * time.Millisecond

	base := platform.SysDialog{
		Window: 50, Owner: "SecurityAgent", Secure: true,
		Buttons: []platform.SysButton{{Title: "Cancel", Enabled: true}, {Title: "OK", Enabled: true}},
	}
	c := &Controller{}

	// Never observing buttons grey out before the start timeout must be fillUnknown (not fillRejected),
	// so auto-fill does not wipe saved rules on a timeout.
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) { return base, true }
	if got, sent := c.fillDialog(base, "OK", "secret", "/usr/bin/tool", 123, false); !sent || got != fillUnknown {
		t.Fatalf("no-busy start timeout: got (%d, %v), want (fillUnknown=%d, true)", got, sent, fillUnknown)
	}

	// Verify autoFill keeps existing rules and password intact when verification times out.
	origGet, origSet, origDel := keychainGet, keychainSet, keychainDelete
	t.Cleanup(func() { keychainGet, keychainSet, keychainDelete = origGet, origSet, origDel })
	t.Setenv("UCU_HOME", t.TempDir())
	vault := map[string]string{
		vaultName("password"): "secret",
		vaultName("rules"):    `[{"path":"/usr/bin/tool","text":"prompt"}]`,
	}
	keychainGet = func(item string) (string, bool, error) { v, ok := vault[item]; return v, ok, nil }
	keychainSet = func(item, val string) error { vault[item] = val; return nil }
	keychainDelete = func(item string) error { delete(vault, item); return nil }
	autoCtrl := &Controller{waiting: map[string]*pending{}, dialogs: map[uint32]*sysSeen{}}
	autoCtrl.autoFill(&sysSeen{dialog: base, path: "/usr/bin/tool"})
	if vault[vaultName("password")] != "secret" || vault[vaultName("rules")] == "" {
		t.Fatalf("autoFill deleted saved rules/password on verification timeout: %+v", vault)
	}

	// A hosted dialog that ends in hostedUnread at the max-wait timeout must return fillUnknown.
	hostedOutcomeWait = 40 * time.Millisecond
	hostedOutcomeMaxWait = 90 * time.Millisecond
	hostedOutcomeStep = 15 * time.Millisecond
	hostedGoneWait = 200 * time.Millisecond
	polls := 0
	rereadHostedDialog = func(_ *Controller, d platform.SysDialog) (platform.SysDialog, hostedState) {
		polls++
		if polls == 1 {
			return d, hostedShown
		}
		return d, hostedUnread
	}
	if got := c.hostedOutcome(platform.SysDialog{Window: 51, Hosted: true}, 0, false, func() bool { return false }, true, func(bool) authOutcome { return authUnknown }, true, false); got != fillUnknown {
		t.Fatalf("hosted unread timeout: got %d, want fillUnknown=%d", got, fillUnknown)
	}
}

func TestAddRuleFailureRestoresOrDeletesPasswordAndReportsError(t *testing.T) {
	origGet, origSet, origDel := keychainGet, keychainSet, keychainDelete
	origFind, origFill, origPress := findSystemDialog, fillSysDialog, pressSysDialog
	origSys, origInput, origAuth := sysDialogs, watchDialogInput, watchDialogAuth
	t.Cleanup(func() {
		keychainGet, keychainSet, keychainDelete = origGet, origSet, origDel
		findSystemDialog, fillSysDialog, pressSysDialog = origFind, origFill, origPress
		sysDialogs, watchDialogInput, watchDialogAuth = origSys, origInput, origAuth
	})
	t.Setenv("UCU_HOME", t.TempDir())
	sysDialogs = func([]string) []platform.SysDialog { return nil }
	watchDialogInput = func(int, uint32) (func() bool, bool, func()) { return func() bool { return false }, true, func() {} }
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authAccepted }, true, func() {}
	}

	store := map[string]string{}
	failRules := true
	failReadRules := false
	keychainGet = func(item string) (string, bool, error) {
		if failReadRules && item == vaultName("rules") {
			return "", false, errors.New("keychain read refused")
		}
		v, ok := store[item]
		return v, ok, nil
	}
	keychainSet = func(item, val string) error {
		if failRules && item == vaultName("rules") {
			return errors.New("keychain rules write failed")
		}
		store[item] = val
		return nil
	}
	keychainDelete = func(item string) error {
		delete(store, item)
		return nil
	}

	// Case 1: first save fails when writing rules — the newly written password must be deleted.
	c := &Controller{}
	if err := c.addRule(Rule{Path: "/usr/bin/tool", Text: "prompt"}, "new-pass"); err == nil {
		t.Fatal("expected rule save error")
	}
	if _, exists := store[vaultName("password")]; exists {
		t.Fatalf("orphan password left in keychain after first rule save failed")
	}

	// Case 2: updating with an existing password fails when writing rules — old password must be restored.
	store[vaultName("password")] = "old-pass"
	store[vaultName("rules")] = `[{"path":"/usr/bin/other","text":"other"}]`
	c2 := &Controller{}
	if err := c2.addRule(Rule{Path: "/usr/bin/tool", Text: "prompt"}, "new-pass"); err == nil {
		t.Fatal("expected rule save error")
	}
	if got := store[vaultName("password")]; got != "old-pass" {
		t.Fatalf("password after failed update = %q, want restored %q", got, "old-pass")
	}

	// Case 3: failing to read existing rules must abort saving so existing rules and password are never overwritten.
	failReadRules, failRules = true, false
	c3 := &Controller{}
	if err := c3.addRule(Rule{Path: "/usr/bin/tool", Text: "prompt"}, "new-pass"); err == nil {
		t.Fatal("expected error when reading existing rules fails")
	}
	if got := store[vaultName("password")]; got != "old-pass" {
		t.Fatalf("password overwritten despite loadRules error: got %q, want %q", got, "old-pass")
	}
	if got := store[vaultName("rules")]; got != `[{"path":"/usr/bin/other","text":"other"}]` {
		t.Fatalf("existing rules overwritten despite loadRules error: got %q", got)
	}
	failReadRules, failRules = false, true

	// Case 4: answerSystem reports downgraded action "password" with SaveError when addRule fails.
	fillSysDialog = func(platform.SysDialog, string) error { return nil }
	submitted := false
	pressSysDialog = func(platform.SysDialog, string) error { submitted = true; return nil }
	base := platform.SysDialog{
		Window: 52, Owner: "SecurityAgent", Secure: true,
		Buttons: []platform.SysButton{{Title: "Cancel", Enabled: true}, {Title: "OK", Enabled: true}},
	}
	step := 0
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) {
		if !submitted {
			return base, true
		}
		step++
		if step == 1 {
			busy := base
			busy.Buttons = []platform.SysButton{{Title: "Cancel", Enabled: false}, {Title: "OK", Enabled: false}}
			return busy, true
		}
		return d, false
	}
	req := &pending{
		done: make(chan struct{}),
		sys: &sysRequest{
			dialog: base,
			seen:   &sysSeen{dialog: base, path: "/usr/bin/tool"},
			acts:   []sysAction{{Action: Action{ID: "always", Password: true}, press: "OK"}},
		},
	}
	res, err := c2.answerSystem(req, Answer{ID: "r2", Action: "always", Password: "new-pass"})
	if err != nil {
		t.Fatalf("answerSystem: %v", err)
	}
	if res.Action != "password" || res.SaveError == "" {
		t.Fatalf("answerSystem result = %+v, want Action=password and SaveError", res)
	}
	if got := store[vaultName("password")]; got != "old-pass" {
		t.Fatalf("password after answerSystem rule save failure = %q, want %q", got, "old-pass")
	}
}

func TestHostedDialogVisibleTimeoutReturnsUnknownAndPreservesRules(t *testing.T) {
	origWait, origMaxWait, origStep, origGone, origReread := hostedOutcomeWait, hostedOutcomeMaxWait, hostedOutcomeStep, hostedGoneWait, rereadHostedDialog
	origGet, origSet, origDel := keychainGet, keychainSet, keychainDelete
	origSys, origInput, origAuth := sysDialogs, watchDialogInput, watchDialogAuth
	t.Cleanup(func() {
		hostedOutcomeWait, hostedOutcomeMaxWait, hostedOutcomeStep, hostedGoneWait, rereadHostedDialog = origWait, origMaxWait, origStep, origGone, origReread
		keychainGet, keychainSet, keychainDelete = origGet, origSet, origDel
		sysDialogs, watchDialogInput, watchDialogAuth = origSys, origInput, origAuth
	})
	t.Setenv("UCU_HOME", t.TempDir())
	sysDialogs = func([]string) []platform.SysDialog { return nil }
	watchDialogInput = func(int, uint32) (func() bool, bool, func()) { return func() bool { return false }, true, func() {} }
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authUnknown }, true, func() {}
	}

	hostedOutcomeWait = 40 * time.Millisecond
	hostedOutcomeMaxWait = 80 * time.Millisecond
	hostedOutcomeStep = 15 * time.Millisecond
	hostedGoneWait = 200 * time.Millisecond

	hosted := platform.SysDialog{
		Window: 60, Owner: "System Settings", Hosted: true, Secure: true,
		FieldX: 100, FieldY: 100,
		Buttons: []platform.SysButton{{Title: "Modify Settings", Enabled: true, X: 120, Y: 140}, {Title: "Cancel", Enabled: true, X: 60, Y: 140}},
	}
	rereadHostedDialog = func(_ *Controller, _ platform.SysDialog) (platform.SysDialog, hostedState) {
		return hosted, hostedShown
	}

	vault := map[string]string{
		vaultName("password"): "secret",
		vaultName("rules"):    `[{"path":"/System/Applications/System Settings.app/Contents/MacOS/System Settings","text":"prompt"}]`,
	}
	keychainGet = func(item string) (string, bool, error) { v, ok := vault[item]; return v, ok, nil }
	keychainSet = func(item, val string) error { vault[item] = val; return nil }
	keychainDelete = func(item string) error { delete(vault, item); return nil }

	realInputCalls := 0
	c := &Controller{
		waiting: map[string]*pending{},
		dialogs: map[uint32]*sysSeen{},
		hooks: Hooks{
			RealInput: func(_ platform.SysDialog, _ [][2]float64, password string, beforeSend func()) error {
				realInputCalls++
				if password != "secret" {
					t.Errorf("autoFill passed password %q, want %q", password, "secret")
				}
				if beforeSend != nil {
					beforeSend()
				}
				return nil
			},
		},
	}
	if got := c.hostedOutcome(hosted, 0, false, func() bool { return false }, true, func(bool) authOutcome { return authUnknown }, true, false); got != fillUnknown {
		t.Fatalf("hosted visible timeout: got %d, want fillUnknown=%d", got, fillUnknown)
	}
	c.autoFill(&sysSeen{dialog: hosted, path: "/System/Applications/System Settings.app/Contents/MacOS/System Settings"})
	if realInputCalls != 1 {
		t.Fatalf("autoFill must actually read the hosted dialog and send one password fill before checking timeout, got %d calls", realInputCalls)
	}
	if vault[vaultName("password")] != "secret" || vault[vaultName("rules")] == "" {
		t.Fatalf("autoFill deleted legacy rules/password after hosted timeout: %+v", vault)
	}
}

func TestRetryAlwaysClearsPriorSaveError(t *testing.T) {
	origFind, origFill, origPress := findSystemDialog, fillSysDialog, pressSysDialog
	origSys, origInput, origAuth := sysDialogs, watchDialogInput, watchDialogAuth
	origStart := fillStartTimeout
	origGet, origSet, origDel := keychainGet, keychainSet, keychainDelete
	t.Cleanup(func() {
		findSystemDialog, fillSysDialog, pressSysDialog = origFind, origFill, origPress
		sysDialogs, watchDialogInput, watchDialogAuth = origSys, origInput, origAuth
		fillStartTimeout = origStart
		keychainGet, keychainSet, keychainDelete = origGet, origSet, origDel
	})
	t.Setenv("UCU_HOME", t.TempDir())
	sysDialogs = func([]string) []platform.SysDialog { return nil }
	watchDialogInput = func(int, uint32) (func() bool, bool, func()) { return func() bool { return false }, true, func() {} }
	fillSysDialog = func(platform.SysDialog, string) error { return nil }
	fillStartTimeout = 40 * time.Millisecond

	vault := map[string]string{}
	keychainGet = func(item string) (string, bool, error) { v, ok := vault[item]; return v, ok, nil }
	keychainSet = func(item, val string) error { vault[item] = val; return nil }
	keychainDelete = func(item string) error { delete(vault, item); return nil }

	base := platform.SysDialog{
		Window: 61, Owner: "SecurityAgent", Secure: true,
		Buttons: []platform.SysButton{{Title: "Cancel", Enabled: true}, {Title: "OK", Enabled: true}},
	}
	c := &Controller{waiting: map[string]*pending{}, dialogs: map[uint32]*sysSeen{}}
	seen := &sysSeen{dialog: base, path: "/usr/bin/tool"}
	req := &pending{
		done: make(chan struct{}),
		sys: &sysRequest{
			dialog: base,
			seen:   seen,
			acts:   []sysAction{{Action: Action{ID: "always", Password: true}, press: "OK"}},
		},
	}

	// Attempt 1: times out with dialog still visible -> fillUnknown, SaveError and Notice reported, card reopened.
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authUnknown }, true, func() {}
	}
	pressSysDialog = func(platform.SysDialog, string) error { return nil }
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) { return base, true }
	res1, err := c.answerSystem(req, Answer{ID: "r-retry", Action: "always", Password: "secret"})
	if err != nil {
		t.Fatalf("attempt 1: %v", err)
	}
	if res1.Action != "password" || res1.SaveError == "" || res1.Notice == "" {
		t.Fatalf("attempt 1 result = %+v, want Action=password, SaveError and Notice", res1)
	}

	// Attempt 2: attributed authAccepted and dialog closes -> fillAccepted and saved; stale saveErr must be cleared.
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authAccepted }, true, func() {}
	}
	submitted := false
	pressSysDialog = func(platform.SysDialog, string) error { submitted = true; return nil }
	polls := 0
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) {
		if !submitted {
			return base, true
		}
		polls++
		if polls == 1 {
			busy := base
			busy.Buttons = []platform.SysButton{{Title: "Cancel", Enabled: false}, {Title: "OK", Enabled: false}}
			return busy, true
		}
		return d, false
	}
	res2, err := c.answerSystem(req, Answer{ID: "r-retry", Action: "always", Password: "secret"})
	if err != nil {
		t.Fatalf("attempt 2: %v", err)
	}
	if res2.Action != "always" || res2.SaveError != "" || res2.Notice != "" {
		t.Fatalf("attempt 2 result = %+v, want Action=always and empty SaveError/Notice", res2)
	}
	if req.saveErr != nil {
		t.Fatalf("stale saveErr remained on request after successful retry: %v", req.saveErr)
	}
}

// A password dialog whose submit button starts disabled while the password field is empty
// (such as Touch ID -> Use Password on macOS) enables that button once filled:
// - if a wrong password clears the field and disables OK again before the user cancels, it must
//   reject immediately (never treating empty-field OK disable as verified acceptance);
// - even if SecureEmpty is not observed before OK disables and the dialog disappears without
//   attributed auth acceptance, it must never return fillAccepted.
func TestFillDialogObservesSubmitButtonThatStartedDisabled(t *testing.T) {
	origFind, origFill, origPress := findSystemDialog, fillSysDialog, pressSysDialog
	origSys, origInput, origAuth := sysDialogs, watchDialogInput, watchDialogAuth
	origStart := fillStartTimeout
	t.Cleanup(func() {
		findSystemDialog, fillSysDialog, pressSysDialog = origFind, origFill, origPress
		sysDialogs, watchDialogInput, watchDialogAuth = origSys, origInput, origAuth
		fillStartTimeout = origStart
	})
	sysDialogs = func([]string) []platform.SysDialog { return nil }
	fillSysDialog = func(platform.SysDialog, string) error { return nil }
	fillStartTimeout = 80 * time.Millisecond

	// Initial reading has OK disabled (empty password field) and Cancel enabled.
	initial := platform.SysDialog{
		Window: 62, Owner: "coreautha", Secure: true,
		Buttons: []platform.SysButton{{Title: "Cancel", Enabled: true}, {Title: "OK", Enabled: false}},
	}
	filled := initial
	filled.Buttons = []platform.SysButton{{Title: "Cancel", Enabled: true}, {Title: "OK", Enabled: true}}
	c := &Controller{}

	// Case 1: OK disables while checking (field still non-empty), then re-enables -> fillRejected.
	watchDialogInput = func(int, uint32) (func() bool, bool, func()) { return func() bool { return false }, true, func() {} }
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authUnknown }, true, func() {}
	}
	submitted, polls := false, 0
	pressSysDialog = func(platform.SysDialog, string) error { submitted = true; return nil }
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) {
		if !submitted {
			return filled, true
		}
		polls++
		if polls == 1 {
			return initial, true // OK disabled during verification while field still holds password
		}
		return filled, true
	}
	if got, sent := c.fillDialog(initial, "OK", "wrong", "/usr/bin/tool", 123, true); !sent || got != fillRejected {
		t.Fatalf("initially-disabled OK rejected: got (%d, %v), want (fillRejected=%d, true)", got, sent, fillRejected)
	}

	// Case 2a: wrong password clears the field (SecureEmpty=true) causing OK to disable again,
	// then the user cancels -> must immediately return fillRejected before reaching busy/gone.
	clearedDisabled := initial
	clearedDisabled.SecureEmpty = true
	submitted, polls = false, 0
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) {
		if !submitted {
			return filled, true
		}
		polls++
		if polls == 1 {
			return clearedDisabled, true
		}
		return d, false
	}
	if got, sent := c.fillDialog(initial, "OK", "wrong", "/usr/bin/tool", 123, true); !sent || got != fillRejected {
		t.Fatalf("cleared field + disabled OK before cancel: got (%d, %v), want (fillRejected=%d, true)", got, sent, fillRejected)
	}

	// Case 2b: even if SecureEmpty was not observable before OK disabled and the user cancelled,
	// verifyDialogGone must classify it as fillCancelled (or fillUnknown without input watch), never fillAccepted.
	submitted, polls = false, 0
	userCancelled := false
	watchDialogInput = func(int, uint32) (func() bool, bool, func()) {
		return func() bool { return userCancelled }, true, func() {}
	}
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) {
		if !submitted {
			h := filled
			h.SecureEmpty = true // simulate hardened field so filledVisible is false
			return h, true
		}
		polls++
		if polls == 1 {
			return initial, true // OK disabled after wrong password cleared the field
		}
		userCancelled = true
		return d, false
	}
	if got, sent := c.fillDialog(initial, "OK", "wrong", "/usr/bin/tool", 123, true); !sent || got != fillCancelled {
		t.Fatalf("disabled OK then user cancel without SecureEmpty: got (%d, %v), want (fillCancelled=%d, true)", got, sent, fillCancelled)
	}

	// Case 3: OK disables while checking, attributed authAccepted arrives, and dialog disappears -> fillAccepted.
	watchDialogInput = func(int, uint32) (func() bool, bool, func()) { return func() bool { return false }, true, func() {} }
	watchDialogAuth = func(string, string, int) (func(bool) authOutcome, bool, func()) {
		return func(bool) authOutcome { return authAccepted }, true, func() {}
	}
	submitted, polls = false, 0
	findSystemDialog = func(d platform.SysDialog) (platform.SysDialog, bool) {
		if !submitted {
			return filled, true
		}
		polls++
		if polls == 1 {
			return initial, true
		}
		return d, false
	}
	if got, sent := c.fillDialog(initial, "OK", "right", "/usr/bin/tool", 123, true); !sent || got != fillAccepted {
		t.Fatalf("initially-disabled OK attributed accept: got (%d, %v), want (fillAccepted=%d, true)", got, sent, fillAccepted)
	}
}
