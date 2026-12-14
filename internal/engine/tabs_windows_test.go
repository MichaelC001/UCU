package engine

import (
	_ "embed"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

//go:embed testdata/tabs.ps1
var tabsForm []byte

// A new tab was opened in Notepad behind the user, and the keys that followed went into the
// tab shown before, the user's own text; Backspace took some of it away, and the answers
// said only that no element had changed (Windows 11, 2026-12-13).
// With no focus anywhere in the window, the same keys went nowhere (2026-12-14).
func TestKeysStayOutOfAHiddenTab(t *testing.T) {
	const own = "the user's own text"
	for _, way := range []string{"hidden", "covered", "gone", "unfocused"} {
		t.Run(way, func(t *testing.T) {
			e, _ := testEngine(t)
			f := showForm(t, tabsForm, "ucu tabs", "-Way", way)
			user := startForm(t)
			bringFront(t, user.pid, user.window)
			fronts, stop := watchFront()
			defer stop()
			defer logTree(t, f.pid, f.window)
			do := func(tool string, args map[string]any) Result {
				t.Helper()
				raw, _ := json.Marshal(onWindow(f.pid, f.window, args))
				r := e.Call("test", "test", tool, raw)
				t.Logf("%s %v: %s", tool, args, Gist(r.Text, false))
				return r
			}
			holds := func(first, second string) {
				t.Helper()
				var s struct{ First, Second string }
				if !within(2*time.Second, func() bool {
					b, _ := os.ReadFile(f.state)
					_ = json.Unmarshal(b, &s)
					return s.First == first && s.Second == second
				}) {
					t.Errorf("the tabs hold %q and %q, want %q and %q", s.First, s.Second, first, second)
				}
			}
			press := func(tool string, args map[string]any) {
				t.Helper()
				r := do(tool, args)
				if refused := way == "gone"; r.IsError != refused || refused && !strings.Contains(r.Text, "not shown") {
					t.Errorf("%s %v: %s", tool, args, r.Text)
				}
			}
			after := func(second string) {
				t.Helper()
				if way == "gone" {
					second = ""
				}
				holds(own, second)
			}

			if r := do("press_key", map[string]any{"key": "End"}); r.IsError || !strings.Contains(r.Text, "First text") {
				t.Errorf("does not tell which field had the focus: %s", r.Text)
			}
			do("click", map[string]any{"target": "New tab"})
			time.Sleep(500 * time.Millisecond)
			press("press_key", map[string]any{"key": "j 7 shift+k"})
			after("j7K")
			do("click", map[string]any{"target": "Focus back"})
			time.Sleep(300 * time.Millisecond)
			press("press_key", map[string]any{"key": "BackSpace"})
			holds(own, map[bool]string{true: "", false: "j7"}[way == "gone"])
			do("click", map[string]any{"target": "Focus back"})
			time.Sleep(300 * time.Millisecond)
			press("type_text", map[string]any{"text": "8"})
			press("press_key", map[string]any{"key": "Return"})
			do("click", map[string]any{"target": "Focus back"})
			time.Sleep(300 * time.Millisecond)
			press("press_key", map[string]any{"key": "ctrl+a"})
			press("type_text", map[string]any{"text": "new"})
			after("new")
			if way != "gone" {
				do("click", map[string]any{"target": "Focus back"})
				time.Sleep(300 * time.Millisecond)
				press("type_text", map[string]any{"target": "Second text", "text": "er"})
				holds(own, "newer")
				do("click", map[string]any{"target": "Focus back"})
				time.Sleep(300 * time.Millisecond)
				runs(t, e, f.pid, f.window, `a.press("End"); a.press("BackSpace"); a.press("x"); return "";`)
				holds(own, "newex")
			}
			stop()
			neverInFront(t, *fronts, f.window)
		})
	}
}
