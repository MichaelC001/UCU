package journal

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Lines as 0.2.5 wrote them, with the password "hunter2" sent as keys. This rewrites the user's
// files: what is not a key has to stay byte for byte, and a failure has to leave the old file.

const oldLog = `{"time":"2026-12-12T10:00:00.5+08:00","session":"s","client":"Codex","tool":"press_key","args":{"window":"18446744073709551615","key":"h","app":"Safari"},"ok":true,"summary":"Pressed h. Result: confirmed, 1 element(s) changed.","ms":12}
{"time":"2026-12-12T10:00:01+08:00","session":"s","client":"Codex","tool":"press_key","args":{"app":"Safari","key":"h u n t e r 2 Return"},"ok":true,"summary":"Pressed h u n t e r 2 Return. Result: the window closed","ms":1}
{"time":"2026-12-12T10:00:02+08:00","session":"s","client":"Codex","tool":"press_key","args":{"app":"Safari","key":"hunter2"},"ok":false,"summary":"unknown key \"hunter2\" in \"hunter2\"","ms":1}
{"time":"2026-12-12T10:00:03+08:00","session":"s","client":"Codex","tool":"batch","args":{"steps":[{"tool":"click","args":{"element":3}},{"tool":"press_key","args":{"app":"Safari","key":"h u n"}}]},"ok":true,"summary":"1. click: Clicked 3. Pressed h u n. Result: confirmed","ms":1}
{"time":"2026-12-12T10:00:04+08:00","session":"s","client":"Codex","tool":"press_key","args":{"app":"Notes","key":"cmd+s"},"ok":true,"summary":"Pressed cmd+s. Result: confirmed  <b>","ms":1}
{"time":"2026-12-12T10:00:05+08:00","session":"s","client":"Codex","tool":"get_app_state","args":{"app":"h"},"ok":true,"summary":"Pressed h. is a title","ms":1}
not json, "key":"x"
{"time":"2026-12-12T10:00:06+08:00","tool":"pre`

const newLog = `{"time":"2026-12-12T10:00:00.5+08:00","session":"s","client":"Codex","tool":"press_key","args":{"window":"18446744073709551615","key":"\u003c1 characters\u003e","app":"Safari"},"ok":true,"summary":"Pressed \u003c1 characters\u003e. Result: confirmed, 1 element(s) changed.","ms":12}
{"time":"2026-12-12T10:00:01+08:00","session":"s","client":"Codex","tool":"press_key","args":{"app":"Safari","key":"\u003c7 characters\u003e Return"},"ok":true,"summary":"Pressed \u003c7 characters\u003e Return. Result: the window closed","ms":1}
{"time":"2026-12-12T10:00:02+08:00","session":"s","client":"Codex","tool":"press_key","args":{"app":"Safari","key":"\u003c7 characters\u003e"},"ok":false,"summary":"unknown key (not kept)","ms":1}
{"time":"2026-12-12T10:00:03+08:00","session":"s","client":"Codex","tool":"batch","args":{"steps":[{"tool":"click","args":{"element":3}},{"tool":"press_key","args":{"app":"Safari","key":"\u003c3 characters\u003e"}}]},"ok":true,"summary":"1. click: Clicked 3. Pressed \u003c3 characters\u003e. Result: confirmed","ms":1}
`

func TestOldKeysLeaveTheLog(t *testing.T) {
	dir := t.TempDir()
	logs := LogFiles(filepath.Join(dir, "actions.jsonl"))
	for _, f := range logs {
		write(t, f, oldLog)
	}
	done := filepath.Join(dir, "done")
	if err := RemoveOldKeys(logs, filepath.Join(dir, "recordings"), done); err != nil {
		t.Fatal(err)
	}
	old := strings.SplitAfter(oldLog, "\n")
	for _, f := range logs {
		got := read(t, f)
		lines := strings.SplitAfter(got, "\n")
		if strings.Join(lines[:4], "") != newLog {
			t.Errorf("%s:\n%s", f, strings.Join(lines[:4], ""))
		}
		if strings.Join(lines[4:], "") != strings.Join(old[4:], "") {
			t.Errorf("changed:\n%s", strings.Join(lines[4:], ""))
		}
		if info, _ := os.Stat(f); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 { // Windows tells no such mode
			t.Error(info.Mode())
		}
	}
	// Once, and what went through it before comes out the same.
	again := read(t, logs[0])
	_ = os.Remove(done)
	if err := RemoveOldKeys(logs, dir, done); err != nil || read(t, logs[0]) != again {
		t.Errorf("a second time: %v", err)
	}
	write(t, logs[0], oldLog)
	if err := RemoveOldKeys(logs, dir, done); err != nil || read(t, logs[0]) != oldLog {
		t.Errorf("done already: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) > 0 {
		t.Error(left)
	}
}

func TestOldKeysLeaveRecordings(t *testing.T) {
	step := func(key, role, result string) string {
		return `{"n":1,"time":"2026-12-12T10:00:00+08:00","tool":"press_key","args":{"app":"Safari","key":` + key + `},"mark":{"app":"a","name":"Safari","pid":1,"window":"W","role":"` + role + `","rx":1.5,"ry":2},"result":` + result + `,"image":"step-001.png"}` + "\n"
	}
	kept := step(`"x"`, "AXTextField", `"Pressed x.\nResult: confirmed"`) + step(`"cmd+s Return"`, "", `"Pressed cmd+s Return."`)
	dir := t.TempDir()
	f := filepath.Join(dir, "recordings", "a [1]-20261212-100000", "steps.jsonl")
	write(t, f, kept+
		step(`"h"`, "AXWebArea", `"Pressed h.\nResult: confirmed"`)+
		step(`"a b Tab h u n t e r 2"`, "AXTextField", `"Pressed a b Tab h u n t e r 2."`)+
		strings.Replace(step(`"h"`, "AXTextField", `"Pressed h."`), `"rx"`, `"secure":true,"rx"`, 1))
	if err := RemoveOldKeys(nil, filepath.Join(dir, "recordings"), filepath.Join(dir, "done")); err != nil {
		t.Fatal(err)
	}
	one, two := `\u003c1 characters\u003e`, `\u003c2 characters\u003e Tab \u003c7 characters\u003e`
	want := kept + step(`"`+one+`"`, "AXWebArea", `"Pressed `+one+`.\nResult: confirmed"`) +
		step(`"`+two+`"`, "AXTextField", `"Pressed `+two+`."`) +
		strings.Replace(step(`"`+one+`"`, "AXTextField", `"Pressed `+one+`."`), `"rx"`, `"secure":true,"rx"`, 1)
	if got := read(t, f); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// A name with a slash made a recording two folders deep, and one that cannot be read now is
// tried again. What a run cut short left beside a file goes, without being written through.
func TestOldKeysLeaveEveryRecording(t *testing.T) {
	dir := t.TempDir()
	recordings, done := filepath.Join(dir, "recordings"), filepath.Join(dir, "done")
	line := strings.SplitAfter(oldLog, "\n")[1]
	deep, closed := filepath.Join(recordings, "work", "a", "steps.jsonl"), filepath.Join(recordings, "b", "steps.jsonl")
	write(t, deep, line)
	write(t, closed, line)
	other := filepath.Join(dir, "other")
	write(t, other, "other")
	if err := os.Symlink(other, deep+".tmp"); err != nil {
		write(t, deep+".tmp", line) // Windows makes links for administrators only
	}
	if err := os.Chmod(filepath.Dir(closed), 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Dir(closed), 0o700)
	_, probe := os.ReadDir(filepath.Dir(closed)) // Windows, or root, can still read it
	if err := RemoveOldKeys(nil, recordings, done); (err == nil) != (probe == nil) {
		t.Errorf("%v, and reading the folder: %v", err, probe)
	}
	_ = os.Chmod(filepath.Dir(closed), 0o700)
	if err := RemoveOldKeys(nil, recordings, done); err != nil {
		t.Error(err)
	}
	for _, f := range []string{deep, closed} {
		if got := read(t, f); !strings.Contains(got, `"key":"\u003c7 characters`) {
			t.Errorf("%s: %s", f, got)
		}
	}
	if _, err := os.Lstat(deep + ".tmp"); !os.IsNotExist(err) || read(t, other) != "other" {
		t.Errorf("%v, %q", err, read(t, other))
	}
}

// A file that cannot be rewritten stays as it was, and is tried again.
func TestOldKeysTriedAgain(t *testing.T) {
	dir := t.TempDir()
	f, done := filepath.Join(dir, "log", "actions.jsonl"), filepath.Join(dir, "done")
	write(t, f, oldLog)
	if err := os.Chmod(filepath.Dir(f), 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Dir(f), 0o700)
	if probe, err := os.Create(filepath.Join(filepath.Dir(f), "probe")); err == nil { // Windows, or root
		probe.Close()
		t.Skip("folders cannot be closed to writing here")
	}
	if err := RemoveOldKeys([]string{f}, dir, done); err == nil || read(t, f) != oldLog {
		t.Errorf("%v", err)
	}
	_ = os.Chmod(filepath.Dir(f), 0o700)
	if err := RemoveOldKeys([]string{f}, dir, done); err != nil || strings.Contains(read(t, f), "hunter2") {
		t.Errorf("%v", err)
	}
}

// An answer is kept to 300 characters, and to its first line.
func TestOldKeysInAnswersCutShort(t *testing.T) {
	for _, c := range []struct{ text, key, want string }{
		{"Pressed s e c r…", "s e c r e t", "Pressed <6 characters>…"},
		{"Pressed s Result: confirmed", "s\ne c", "Pressed <3 characters> Result: confirmed"},
		{"Pressed Tab\ns e c r e t", "Tab\ns e c r e t\nReturn", "Pressed Tab <6 characters> Return"},
		{"Pressed ..", ".", "Pressed <1 characters>."},
		{`unknown key "hunt…`, "hunter2", "unknown key (not kept)"},
		{`unknown modifier "se\"c" in "se\"c+ret"`, `se"c+ret`, "unknown modifier (not kept)"},
		{`the current keyboard layout cannot type "é"`, "é", "the current keyboard layout cannot type (not kept)"},
	} {
		if got := untold(c.text, []string{c.key}); got != c.want {
			t.Errorf("%q: %q, want %q", c.text, got, c.want)
		}
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
