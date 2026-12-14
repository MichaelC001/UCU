package platform

import "testing"

// open_app gave the agent the user's own tabs: Notepad's window had come back by itself, and
// any new window of the app was taken for the file's (2026-12-12).
func TestNamesFile(t *testing.T) {
	for _, c := range []struct {
		title, name string
		want        bool
	}{
		{"打开测试.txt - Notepad", "打开测试.txt", true},
		{"*打开测试 - 记事本", "打开测试.txt", true},
		{"photo.PNG - 画图", "Photo.png", true},
		{"照片 - photo.png", "photo.png", true},
		{`C:\work\notes.txt - Notepad++`, "notes.txt", true},
		{"● notes.txt - project - Visual Studio Code", "notes.txt", true},
		{"报告.docx [兼容模式] - Word", "报告.docx", true},
		{"报告  -  只读 - Excel", "报告.xlsx", true},
		{"a.txt - Notepad", "a.txt", true},
		{"a - b.txt - Notepad", "a - b.txt", true},

		{"购物清单 - Notepad", "打开测试.txt", false},
		{"Untitled - Notepad", "a.txt", false},
		{"old notes.txt - Notepad", "notes.txt", false},
		{"my-notes.txt - Notepad", "notes.txt", false},
		{"notes.md - Notepad", "notes.txt", false},
		{"notes 2.txt - Notepad", "notes.txt", false},
		{"会议打开测试.txt - Notepad", "打开测试.txt", false},
		{"", "a.txt", false},
		{"Notepad", ".txt", false},
	} {
		if got := namesFile(c.title, c.name); got != c.want {
			t.Errorf("%q names %q: %v", c.title, c.name, got)
		}
	}
}
