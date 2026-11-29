package l10n

import "testing"

func TestSpacing(t *testing.T) {
	for _, c := range []struct{ format, a, b, want string }{
		{"%[1]s 想操作%[2]s", "Claude Code", "微信", "Claude Code 想操作微信"},
		{"%[1]s 想操作%[2]s", "Claude Code", "Chrome", "Claude Code 想操作 Chrome"},
		{"即将在%[2]s中点击「%[1]s」", "Send", "EvalNotes", "即将在 EvalNotes 中点击「Send」"},
		{"%[1]s wants to use %[2]s", "Codex", "微信", "Codex wants to use 微信"},
	} {
		if got := F(c.format, c.a, c.b); got != c.want {
			t.Errorf("F(%q) = %q, want %q", c.format, got, c.want)
		}
	}
	// Arguments keep their type; two that meet get one space.
	if got := F("%d 个智能体在%s%s", 2, "微信", "Chrome"); got != "2 个智能体在微信 Chrome" {
		t.Errorf("F with a number and neighbours = %q", got)
	}
	if got := F("已完成 100%%，用时%d秒", 3); got != "已完成 100%，用时 3 秒" {
		t.Errorf("F with %%%% = %q", got)
	}
}
