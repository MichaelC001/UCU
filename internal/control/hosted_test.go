package control

import (
	"errors"
	"maps"
	"slices"
	"testing"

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
