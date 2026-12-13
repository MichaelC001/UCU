//go:build e2e

package e2e

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ucu/internal/platform"
)

// callMaybe runs a tool and returns its output and whether it succeeded.
func callMaybe(t *testing.T, tool string, args map[string]any) (string, bool) {
	t.Helper()
	b, _ := jsonMarshal(args)
	out, err := exec.Command(ucuBin, "call", tool, string(b)).CombinedOutput()
	return string(out), err == nil
}

// callWhenIdle retries a call that waits for the user to pause typing or pointing.
func callWhenIdle(t *testing.T, tool string, args map[string]any) string {
	t.Helper()
	for i := 0; i < 15; i++ {
		out, ok := callMaybe(t, tool, args)
		if ok {
			return out
		}
		if !strings.Contains(out, "waits for a pause") {
			t.Fatalf("ucu call %s: %s", tool, out)
		}
		time.Sleep(2 * time.Second)
	}
	t.Skip("the user kept using the Mac; foreground steps need a pause")
	return ""
}

func clipboardHash() string {
	out, _ := exec.Command("pbpaste").Output()
	return fmt.Sprintf("%x", sha256.Sum256(out))
}

func TestVerdicts(t *testing.T) {
	_, pid, _ := launchNotes(t)
	since := time.Now()
	app := strconv.Itoa(pid)
	st := parseState(call(t, "get_app_state", map[string]any{"app": app, "screenshot": false}))

	if out := call(t, "click", map[string]any{"app": app, "element": st.find(t, "button", "Add").ID}); !strings.Contains(out, "Result: confirmed") {
		t.Fatalf("click verdict:\n%s", out)
	}
	// A field that cannot scroll: nothing changes, and nothing beeps (an unhandled key would).
	if out := call(t, "scroll", map[string]any{"app": app, "element": st.find(t, "textfield", "Name").ID, "direction": "down"}); !strings.Contains(out, "no visible change") {
		t.Fatalf("no-op verdict:\n%s", out)
	}
	body := st.find(t, "textarea", "Body")
	if out, ok := callMaybe(t, "perform_action", map[string]any{"app": app, "element": body.ID, "action": "ShowMenu"}); ok || !strings.Contains(out, "allow_focus_change") {
		t.Fatalf("ShowMenu without permission should be refused:\n%s", out)
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}

func TestMenus(t *testing.T) {
	needsFocus(t)
	_, pid, _ := launchNotes(t)
	app := strconv.Itoa(pid)
	st := parseState(call(t, "get_app_state", map[string]any{"app": app, "screenshot": false}))
	body := st.find(t, "textarea", "Body")
	out := callWhenIdle(t, "perform_action", map[string]any{"app": app, "element": body.ID, "action": "ShowMenu", "allow_focus_change": true, "screenshot": false})
	if !strings.Contains(out, "Open menu") || !strings.Contains(out, `menuitem "Paste"`) {
		t.Fatalf("open context menu not listed:\n%s", out)
	}
	call(t, "press_key", map[string]any{"app": app, "key": "Escape", "screenshot": false})
}

// A save panel is a sheet with a window of its own, which the app does not list among its
// windows: read by that window it gave only recognized text (2026-12-13). A file is saved
// through it from the background, named in the window UCU said had opened.
func TestSavePanel(t *testing.T) {
	statePath, pid, win := launchNotes(t)
	app := strconv.Itoa(pid)
	since := time.Now()
	call(t, "invoke_menu", map[string]any{"app": app, "path": "Fixture > Save Sheet", "screenshot": false})
	var sheet string
	eventually(t, "the panel opened", func() bool {
		wins, _ := platform.Windows(pid)
		for _, w := range wins {
			if w.ID != win.ID && w.Onscreen && w.W > 200 && w.H > 100 {
				sheet = strconv.Itoa(int(w.ID))
			}
		}
		return sheet != ""
	})
	time.Sleep(time.Second)
	out := call(t, "get_app_state", map[string]any{"app": app, "window": sheet, "screenshot": false})
	t.Log(out)
	st := parseState(out)
	// Another process draws the panel and takes its keys: sent to the app they did nothing,
	// and the agent went to the foreground for "Go to the folder" (2026-12-13).
	keys := func(key, want string) {
		if out := call(t, "press_key", map[string]any{"app": app, "window": sheet, "key": key, "screenshot": false}); !strings.Contains(out, want) {
			t.Errorf("%s in the panel: %s", key, out)
		}
	}
	keys("cmd+shift+g", "Opened window")
	keys("Escape", "Closed window")
	name := "kept-" + sheet + ".txt"
	t.Log(call(t, "set_value", map[string]any{"app": app, "window": sheet, "element": st.find(t, "textfield", "").ID, "value": name, "screenshot": false}))
	t.Log(call(t, "click", map[string]any{"app": app, "window": sheet, "element": st.find(t, "button", "Keep").ID, "screenshot": false}))
	eventually(t, "the file was saved under the new name", func() bool {
		_, err := os.Stat(filepath.Join(filepath.Dir(statePath), name))
		return err == nil
	})
	assertUndisturbed(t, since, []int{pid}, nil)
}

func TestForeground(t *testing.T) {
	needsFocus(t)
	statePath, pid, win := launchNotes(t)
	app := strconv.Itoa(pid)
	st := parseState(call(t, "get_app_state", map[string]any{"app": app, "screenshot": false}))
	userPID, _ := frontApp()
	clip := clipboardHash()

	w, _ := pixelSize(st)
	scale := float64(w) / win.W
	callWhenIdle(t, "click", map[string]any{"app": app, "x": w / 2, "y": int((win.H - 38) * scale), "foreground": true, "screenshot": false})
	eventually(t, "foreground canvas click", eq(statePath, "canvas", 1))
	callWhenIdle(t, "type_text", map[string]any{"app": app, "element": st.find(t, "textarea", "Body").ID, "text": "前台 ok", "foreground": true, "screenshot": false})
	eventually(t, "foreground typing", eq(statePath, "text", "前台 ok"))
	callWhenIdle(t, "press_key", map[string]any{"app": app, "key": "cmd+i", "foreground": true, "screenshot": false})
	eventually(t, "foreground menu shortcut", eq(statePath, "count", 1))

	if now, _ := frontApp(); now != userPID {
		t.Errorf("front app not restored: was %d, now %d", userPID, now)
	}
	// The user's app comes back also when a menu the agent opened has the keyboard, and when
	// the keys go to the process that draws a save panel: both left the app in front, "your
	// app was put back" (2026-12-13).
	body := st.find(t, "textarea", "Body").ID
	callWhenIdle(t, "click", map[string]any{"app": app, "element": body, "button": "right", "allow_focus_change": true, "screenshot": false})
	callWhenIdle(t, "click", map[string]any{"app": app, "element": body, "foreground": true, "screenshot": false})
	if now, _ := frontApp(); now != userPID {
		t.Errorf("not restored after a menu: was %d, now %d", userPID, now)
	}
	call(t, "invoke_menu", map[string]any{"app": app, "path": "Fixture > Save Sheet", "screenshot": false})
	if out := callWhenIdle(t, "press_key", map[string]any{"app": app, "key": "cmd+shift+g", "foreground": true, "screenshot": false}); !strings.Contains(out, "Opened window") {
		t.Errorf("a real key in the panel: %s", out)
	}
	if now, _ := frontApp(); now != userPID {
		t.Errorf("not restored after a key in a panel: was %d, now %d", userPID, now)
	}
	call(t, "press_key", map[string]any{"app": app, "key": "Escape", "screenshot": false})
	call(t, "press_key", map[string]any{"app": app, "key": "Escape", "screenshot": false})

	// Shortcuts pressed in the foreground must not leave a modifier held: the user's next
	// keys would carry it (Esc turned into ⌘Esc).
	if held := platform.ModifiersHeld(); held != 0 {
		t.Errorf("modifiers left held after foreground input: %#x", held)
	}
	// An app that brings itself forward after a background action is sent back.
	call(t, "invoke_menu", map[string]any{"app": app, "path": "Fixture > Come Forward", "screenshot": false})
	time.Sleep(2 * time.Second)
	if now, _ := frontApp(); now != userPID {
		t.Errorf("self-activation not undone: front is %d, expected %d", now, userPID)
	}
	if clipboardHash() != clip {
		t.Error("clipboard not restored")
	}
}

// An app that comes forward by itself after a background action is sent back each time; one
// the user just opened with Return, as from a launcher, stays.
func TestComesForward(t *testing.T) {
	needsFocus(t)
	_, pid, _ := launchNotes(t)
	app := strconv.Itoa(pid)
	standInForUser(t)
	user, _ := frontApp()
	menu := func(item string) map[string]any {
		return map[string]any{"app": app, "path": "Fixture > " + item, "screenshot": false}
	}

	call(t, "invoke_menu", menu("Come Forward Twice"))
	time.Sleep(2500 * time.Millisecond)
	if now, _ := frontApp(); now != user {
		t.Errorf("the second time was not undone: front is %d, expected %d", now, user)
	}

	spec := strconv.Itoa(user) // the stand-in: its text takes a Return in silence
	call(t, "click", map[string]any{"app": spec, "element": getState(t, spec).find(t, "textarea", "Body").ID, "screenshot": false})
	done := make(chan bool)
	go func() { callMaybe(t, "invoke_menu", menu("Come Forward")); close(done) }()
	time.Sleep(300 * time.Millisecond) // it comes forward half a second after it is asked to
	platform.HIDCombo(platform.KeyReturn, 0)
	<-done
	time.Sleep(2500 * time.Millisecond)
	if now, _ := frontApp(); now != pid {
		t.Errorf("an app opened with Return was sent back: front is %d, expected %d", now, pid)
	}
	if err := platform.Activate(user, 0); err != nil {
		t.Log(err)
	}
}

func TestBrowser(t *testing.T) {
	needsFocus(t)
	pid, _, _ := openChrome(t, "browser-profile",
		fmt.Sprintf("--window-position=%d,%d", int(originX+760), int(originY)), "--window-size=640,700", webURL+"?host=nav0")
	eventually(t, "first page", func() bool { return events.count("nav0", "load") > 0 })
	standInForUser(t)
	since := time.Now()
	app := strconv.Itoa(pid)

	call(t, "open_url", map[string]any{"app": app, "url": webURL + "?host=nav1", "screenshot": false})
	eventually(t, "front tab navigated", func() bool { return events.count("nav1", "load") > 0 })
	assertUndisturbed(t, since, []int{pid}, nil)

	userPID, _ := frontApp()
	editor := getState(t, app).find(t, "textarea", "Editor")
	callWhenIdle(t, "type_text", map[string]any{"app": app, "element": editor.ID, "text": "富文本 ok", "foreground": true, "screenshot": false})
	typed := func() bool {
		return events.find("nav1", "editor", func(ev map[string]any) bool { return strings.Contains(fmt.Sprint(ev["value"]), "富文本 ok") })
	}
	for deadline := time.Now().Add(3 * time.Second); !typed(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the rich editor did not get the text; it got %q", events.values("nav1", "editor", "value"))
		}
	}
	callWhenIdle(t, "open_url", map[string]any{"app": app, "url": webURL + "?host=nav2", "new_tab": true, "screenshot": false})
	eventually(t, "new tab loaded", func() bool { return events.count("nav2", "load") > 0 })
	if now, _ := frontApp(); now != userPID {
		t.Errorf("front app not restored: was %d, now %d", userPID, now)
	}
}

// An app that is running with no window gets one, in the background, when an agent
// turns to it: no error to recover from, no extra call.
func TestReopen(t *testing.T) {
	app := fixtureApp("EvalReopen", "reopen.swift")
	pid, _ := launch(t, app, app+"/Contents/MacOS/EvalReopen", ftoa(originX+60), ftoa(originY+560))
	spec := strconv.Itoa(pid)
	since := time.Now()
	call(t, "manage_window", map[string]any{"app": spec, "action": "close", "screenshot": false})
	eventually(t, "the window closed", func() bool {
		ws, _ := platform.Windows(pid)
		for _, w := range ws {
			if w.Onscreen && w.W >= 40 {
				return false
			}
		}
		return true
	})
	out := call(t, "get_app_state", map[string]any{"app": spec, "screenshot": false})
	if !strings.Contains(out, `button "Hello"`) {
		t.Fatalf("the app must be given its window back:\n%s", out)
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}
