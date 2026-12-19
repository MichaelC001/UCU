//go:build e2e

package e2e

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"ucu/internal/platform"
)

// bothWays runs a test as on a Mac with an input method, where text is written into the
// field, and as on one without, where it goes as keys (both are keys on a Mac without one).
// Keys are digits here: the user's own input method would compose letters.
func bothWays(t *testing.T, test func(t *testing.T, way string)) {
	t.Run("input method", func(t *testing.T) { test(t, "im") })
	t.Run("keys", func(t *testing.T) {
		restart := func() { _ = exec.Command(ucuBin, "stop").Run() }
		t.Setenv("UCU_NO_INPUT_METHOD", "1") // for the daemon the next call starts
		restart()
		defer restart()
		test(t, "keys")
	})
}

func loginPage(host string) string {
	return strings.Replace(webURL, "index.html", "login.html", 1) + "?host=" + host
}

func TestLoginPage(t *testing.T) {
	bothWays(t, func(t *testing.T, way string) {
		t.Run("Chromium", func(t *testing.T) {
			host := "login-electron-" + way
			pid, _ := openElectron(t, loginPage(host))
			testLogin(t, pid, host)
		})
		t.Run("WebKit", func(t *testing.T) {
			host := "login-webkit-" + way
			pid, _ := openWebKit(t, loginPage(host))
			testLogin(t, pid, host)
		})
	})
}

// On Windows, text for a field whose page moved the focus on went in with the labels around
// it, and text for a disabled field was "typed" while nothing was (2026-12-13).
func TestFieldsThatRefuse(t *testing.T) {
	bothWays(t, func(t *testing.T, way string) {
		for engine, open := range map[string]func(*testing.T, string) int{
			"Chromium": func(t *testing.T, url string) int { pid, _ := openElectron(t, url); return pid },
			"WebKit":   func(t *testing.T, url string) int { pid, _ := openWebKit(t, url); return pid },
		} {
			t.Run(engine, func(t *testing.T) {
				host := "refuse-" + engine + way
				pid := open(t, strings.Replace(webURL, "index.html", "fields.html", 1)+"?host="+host)
				eventually(t, "page loaded", func() bool { return events.count(host, "load") > 0 })
				app := strconv.Itoa(pid)
				out, ok := callMaybe(t, "type_text", map[string]any{"app": app, "target": "Restless", "text": "17"})
				time.Sleep(500 * time.Millisecond)
				if held := events.find(host, "restless", func(ev map[string]any) bool { return ev["value"] == "17" }); ok != held {
					t.Errorf("reported as typed: %v, in the field: %v: %s", ok, held, out)
				}
				if events.count(host, "next") > 0 {
					t.Errorf("the text went into the next field: %s", out)
				}
				// A field that hands the text on and empties itself took it, and the text was
				// sent again as keys: twice in a web terminal (2026-12-19).
				callMaybe(t, "type_text", map[string]any{"app": app, "target": "Terminal", "text": "ab"})
				time.Sleep(time.Second)
				if events.find(host, "terminal", func(ev map[string]any) bool { v, _ := ev["value"].(string); return len(v) > len("ab") }) {
					t.Errorf("the terminal got the text more than once: %v", events.values(host, "terminal", "value"))
				} else if !events.find(host, "terminal", func(ev map[string]any) bool { return ev["value"] == "ab" }) {
					t.Errorf("the terminal did not get the text: %v", events.values(host, "terminal", "value"))
				}
				if out, ok := callMaybe(t, "type_text", map[string]any{"app": app, "target": "Closed", "text": "17"}); ok || !strings.Contains(out, "is disabled") {
					t.Errorf("a disabled field: %s", out)
				}
			})
		}
	})
}

func TestLoginPageChrome(t *testing.T) {
	needsFocus(t)
	bothWays(t, func(t *testing.T, way string) {
		host := "login-chrome-" + way
		pid, _, _ := openChrome(t, host, fmt.Sprintf("--window-position=%d,%d", int(originX+760), int(originY)),
			"--window-size=600,520", loginPage(host))
		standInForUser(t)
		testLogin(t, pid, host)
	})
}

// testLogin fills in a login page. Text goes into the field it is for or nowhere: a password
// whose field did not get the focus went into the user name, in the clear, as "confirmed"
// (2026-12-12).
func testLogin(t *testing.T, pid int, host string) {
	eventually(t, "page loaded", func() bool { return events.count(host, "load") > 0 })
	since := time.Now()
	app := strconv.Itoa(pid)
	holds := func(field, value string) {
		t.Helper()
		eventually(t, field+" holds "+value, func() bool {
			return events.find(host, field, func(ev map[string]any) bool { return ev["value"] == value })
		})
	}
	typeInto := func(role, label, text string) (string, bool) {
		t.Helper()
		out, ok := callMaybe(t, "type_text", map[string]any{"app": app, "element": getState(t, app).find(t, role, label).ID, "text": text})
		t.Log(strings.SplitN(out, "\n", 2)[0]) // how it was typed
		return out, ok
	}

	// A page ignores keys while none of its fields has the focus: five letters were reported
	// as typed (2026-12-12).
	if out, ok := callMaybe(t, "type_text", map[string]any{"app": app, "text": "5"}); ok || !strings.Contains(out, "nothing was typed") {
		t.Errorf("typed with no field focused: %s", out)
	}

	if out, ok := typeInto("textfield", "User field", "17"); !ok || !strings.Contains(out, "Result: confirmed") {
		t.Errorf("the user name: %s", out)
	}
	holds("user", "17")

	out, ok := typeInto("securefield", "Stubborn pass", "7391")
	time.Sleep(500 * time.Millisecond)
	if events.count(host, "user") > 2 || events.find(host, "user", func(ev map[string]any) bool { return len(fmt.Sprint(ev["value"])) > 2 }) {
		t.Errorf("the password went into the user name: %s", out)
	}
	if written := events.count(host, "stubborn") > 0; ok != written {
		t.Errorf("reported as typed: %v, in the field: %v: %s", ok, written, out)
	}

	out, _ = typeInto("securefield", "Pass field", "7391")
	holds("pass", "7391")
	if !strings.Contains(out, "Result: confirmed") || strings.Contains(out, "unchanged") || strings.Contains(out, "7391") {
		t.Errorf("a password typed is reported as: %s", out)
	}

	typeInto("securefield", "Pass field", "55") // after what is there
	holds("pass", "739155")

	typeInto("combobox", "Search box", "1")
	holds("search", "1")
	out, _ = typeInto("combobox", "Search box", "2") // with a suggestion picked below
	holds("search", "12")
	if !strings.Contains(out, "Result: confirmed") {
		t.Errorf("text in the search box: %s", out)
	}

	// An editor with a role of its own reads like a text area: text written into it showed,
	// "confirmed", and the page heard nothing of it (Chrome 154, 2026-12-12).
	out, _ = typeInto("textarea", "Message", "8\n\n9")
	holds("message", "8 9")
	if !strings.Contains(out, "Result: confirmed") {
		t.Errorf("text in the message: %s", out)
	}

	// A field without a width was on no list of elements, so it had another id each time it
	// was asked for, and text that named no field was refused after a click in the editor it
	// belongs to (VS Code 1.150, 2026-12-12).
	area := getState(t, app).find(t, "group", "Code area")
	call(t, "click", map[string]any{"app": app, "x": area.X, "y": area.Y})
	if out, ok := callMaybe(t, "type_text", map[string]any{"app": app, "text": "6"}); !ok {
		t.Errorf("text after a click in the code area: %s", out)
	} else {
		holds("line", "6")
	}

	// A list names rows it does not show, where something else is: a click went to that,
	// "confirmed" (Chrome 154, 2026-12-12).
	for _, row := range []string{"Row 12", "Row 9"} {
		if out, ok := callMaybe(t, "click", map[string]any{"app": app, "target": row}); ok {
			eventually(t, "a click on "+row+": "+out, func() bool {
				return events.find(host, "row", func(ev map[string]any) bool { return ev["value"] == row })
			})
		} else if !strings.Contains(out, "no element matching") { // WebKit names none
			t.Errorf("%s: %s", row, out)
		}
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}

// Single letters, digits and marks pressed in a field reach it as they are, whatever input
// method the user has on: it took them for the beginning of a word (2026-12-13, WeChat's
// Pinyin: the page got a key being composed, and its field other text). In front, the app
// has the input method the user types with.
func TestLetterKeysPastTheInputMethod(t *testing.T) {
	t.Run("behind", func(t *testing.T) { testLetterKeys(t, false, false) })
	t.Run("in front", func(t *testing.T) {
		needsFocus(t)
		testLetterKeys(t, true, false)
	})
	t.Run("foreground", func(t *testing.T) {
		needsFocus(t)
		testLetterKeys(t, false, true)
	})
}

func testLetterKeys(t *testing.T, inFront, foreground bool) {
	const keys, text, seen = "j 7 shift+k , shift+1 n i", "j7K,!ni", "j KeyJ|7 Digit7|shift+K KeyK|, Comma|shift+! Digit1|n KeyN|i KeyI"
	press := func(t *testing.T, pid int, win uint32, field string) string {
		app := strconv.Itoa(pid)
		call(t, "click", map[string]any{"app": app, "target": field})
		if inFront {
			time.Sleep(6 * time.Second) // while the click is watched, the app is sent back
			_, before := frontApp()
			t.Cleanup(func() { _ = exec.Command("open", "-a", before).Run() })
			if err := platform.Activate(pid, win); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the app is in front", func() bool { return platform.KeyboardPID() == pid })
		}
		out := callWhenIdle(t, "press_key", map[string]any{"app": app, "key": keys, "foreground": foreground})
		time.Sleep(500 * time.Millisecond)
		return out
	}
	for engine, open := range map[string]func(*testing.T, string) (int, platform.Window){
		"Chromium": func(t *testing.T, page string) (int, platform.Window) { return openElectron(t, page) },
		"WebKit":   openWebKit,
	} {
		t.Run(engine, func(t *testing.T) {
			host := strings.ReplaceAll(t.Name(), "/", "-")
			pid, win := open(t, strings.Replace(webURL, "index.html", "fields.html", 1)+"?host="+host)
			eventually(t, "page loaded", func() bool { return events.count(host, "load") > 0 })
			out := press(t, pid, win.ID, "Notes")
			if got := strings.ReplaceAll(strings.Join(events.values(host, "keydown", "key"), "|"), " (trusted true)", ""); strings.ReplaceAll(got, "shift+Shift ShiftLeft|", "") != seen { // in front Shift is pressed too
				t.Errorf("the page got the keys %s; %s", got, out)
			}
			if got := events.values(host, "notes", "value"); len(got) == 0 || got[len(got)-1] != text+" (trusted true)" {
				t.Errorf("the field held %q; %s", got, out)
			}
		})
	}
	t.Run("AppKit", func(t *testing.T) {
		statePath, pid, win := launchNotes(t)
		out := press(t, pid, win.ID, "Body")
		if got := fmt.Sprint(readJSON(statePath)["text"]); got != text {
			t.Errorf("the text is %q; %s", got, out)
		}
	})
}

// A word the user has half typed in their input method is left alone: a key sent then ended up
// in it (2026-12-13). Needs an input method that composes letters, Pinyin for one, to be on.
func TestHalfTypedWordIsLeftAlone(t *testing.T) {
	needsFocus(t)
	if on, _ := exec.Command("defaults", "read", "com.apple.HIToolbox", "AppleSelectedInputSources").Output(); !strings.Contains(string(on), "Input Mode") {
		t.Skip("no input method is on")
	}
	leaves := func(t *testing.T, pid int, win uint32, field string) {
		app := strconv.Itoa(pid)
		call(t, "click", map[string]any{"app": app, "target": field})
		time.Sleep(6 * time.Second) // while the click is watched, the app is sent back
		_, before := frontApp()
		t.Cleanup(func() { _ = exec.Command("open", "-a", before).Run() })
		if err := platform.Activate(pid, win); err != nil {
			t.Fatal(err)
		}
		end := platform.KeysOnlyTo(pid)
		defer end()
		time.Sleep(700 * time.Millisecond)
		hold := func(key int) {
			if platform.KeyboardPID() != pid || platform.KeysKept() > 0 {
				t.Fatal("the app is not in front: no key is sent")
			}
			platform.HIDCombo(key, 0) // without Keymap read, a key alone, as a keyboard's
			time.Sleep(200 * time.Millisecond)
		}
		const n, i, escape = 45, 34, 53
		holds := func() string {
			if f := platform.AXFocused(pid, win); f != nil {
				return fmt.Sprint(f.Value)
			}
			return ""
		}
		hold(n)
		hold(i)
		defer hold(escape)
		if got := holds(); got != "ni" {
			t.Fatalf("no word begun: the field holds %q", got)
		}
		if out, err := exec.Command(ucuBin, "call", "press_key", fmt.Sprintf(`{"app":%q,"key":"j"}`, app)).CombinedOutput(); err == nil || !strings.Contains(string(out), "middle of a word") {
			t.Errorf("a key was sent into the word: %s", out)
		}
		if got := holds(); got != "ni" {
			t.Errorf("the word became %q", got)
		}
	}
	for engine, open := range map[string]func(*testing.T, string) (int, platform.Window){
		"Chromium": func(t *testing.T, page string) (int, platform.Window) { return openElectron(t, page) },
		"WebKit":   openWebKit,
	} {
		t.Run(engine, func(t *testing.T) {
			host := strings.ReplaceAll(t.Name(), "/", "-")
			pid, win := open(t, strings.Replace(webURL, "index.html", "fields.html", 1)+"?host="+host)
			eventually(t, "page loaded", func() bool { return events.count(host, "load") > 0 })
			leaves(t, pid, win.ID, "Notes")
		})
	}
	t.Run("AppKit", func(t *testing.T) {
		_, pid, win := launchNotes(t)
		leaves(t, pid, win.ID, "Body")
	})
}

// Keys for a window go into that window, wherever the app has its focus: they went into
// another window of the app, which had it (2026-12-12).
func TestKeysGoToTheNamedWindow(t *testing.T) {
	bothWays(t, func(t *testing.T, way string) {
		t.Run("AppKit", func(t *testing.T) {
			statePath, pid, _ := launchNotes(t, "UCU_TEST_SECOND_WINDOW=1")
			ids := map[string]uint32{}
			wins, _ := platform.Windows(pid)
			for _, w := range wins {
				ids[w.Title] = w.ID
			}
			testWindows(t, pid, [2]uint32{ids["EvalNotes"], ids["EvalSecond"]}, [2]string{"Name", "Second"},
				func(i int) string { return fmt.Sprint(readJSON(statePath)[[2]string{"field", "second"}[i]]) })
		})
		t.Run("Chromium", func(t *testing.T) {
			hosts := [2]string{"left-" + way, "right-" + way}
			pid, _ := openElectron(t, loginPage(hosts[0]), loginPage(hosts[1]))
			eventually(t, "both pages loaded", func() bool { return events.count(hosts[0], "load") > 0 && events.count(hosts[1], "load") > 0 })
			var ids [2]uint32
			wins, _ := platform.Windows(pid)
			for _, w := range wins {
				if w.Onscreen && w.H > 100 {
					if w.X < originX+300 {
						ids[0] = w.ID
					} else {
						ids[1] = w.ID
					}
				}
			}
			testWindows(t, pid, ids, [2]string{"User field", "User field"}, func(i int) string {
				last := ""
				events.find(hosts[i], "user", func(ev map[string]any) bool { last = fmt.Sprint(ev["value"]); return false })
				return last
			})
		})
	})
}

// A native password field accepts a write through accessibility and stays empty (macOS
// 27.2), which passed for typed.
func TestNativePassword(t *testing.T) {
	bothWays(t, func(t *testing.T, way string) {
		statePath, pid, _ := launchNotes(t, "UCU_TEST_SECOND_WINDOW=1")
		args := map[string]any{"app": strconv.Itoa(pid), "window": "EvalSecond", "target": "Secret", "text": "7391"}
		out := call(t, "type_text", args)
		eventually(t, "the password is in the field: "+out, eq(statePath, "secret", "7391"))
		if !strings.Contains(out, "Result: confirmed") || strings.Contains(out, "7391") {
			t.Errorf("a password typed is reported as: %s", out)
		}
	})
}

// testWindows clicks into the field of each of an app's two windows, then types into one and
// the other by naming the window only. value reads what a window's field holds.
func testWindows(t *testing.T, pid int, ids [2]uint32, fields [2]string, value func(int) string) {
	since := time.Now()
	app := strconv.Itoa(pid)
	for i, id := range ids {
		st := parseState(call(t, "get_app_state", map[string]any{"app": app, "window": fmt.Sprint(id), "screenshot": false}))
		call(t, "click", map[string]any{"app": app, "window": fmt.Sprint(id), "element": st.find(t, "textfield", fields[i]).ID})
	}
	want := [2]string{}
	for i, text := range []string{"1", "2", "3", "4"} {
		to := i % 2 // the window without the focus, each time
		want[to] += text
		args := map[string]any{"app": app, "window": fmt.Sprint(ids[to])}
		tool := "type_text"
		if i < 2 {
			args["text"] = text
		} else {
			tool, args["key"] = "press_key", text
		}
		out := call(t, tool, args)
		for w := range ids {
			eventually(t, fmt.Sprintf("after %s of %s, window %d holds %q, not %q: %s", tool, text, w+1, want[w], value(w), out), func() bool { return value(w) == want[w] })
		}
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}

// Real keys go to whatever has the keyboard, so it is asked before each character whether the
// app still has it: text for the agent's app must stop where the user goes elsewhere, and
// none of it may reach their window. That check is not to slow typing down either: 300
// characters went from 17 s to 27 s with it (2026-12-13).
func TestForegroundTypingStopsAtTheUser(t *testing.T) {
	needsFocus(t)
	t.Setenv("UCU_NO_INPUT_METHOD", "1") // keys, not a paste
	_ = exec.Command(ucuBin, "stop").Run()
	defer func() { _ = exec.Command(ucuBin, "stop").Run() }()
	before, beforePath := frontApp()
	t.Cleanup(func() { // once the windows below are gone: the next test notes who is in front
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			if now, _ := frontApp(); now == before {
				return
			}
			_ = exec.Command("open", "-a", beforePath).Run()
		}
	})
	statePath, pid, _ := launchNotes(t)
	userPath, user, userWin := launchNotes(t)
	if err := platform.Activate(user, userWin.ID); err != nil {
		t.Fatal(err)
	}
	app := strconv.Itoa(pid)
	text := strings.Repeat("0123456789", 30)
	body := getState(t, app).find(t, "textarea", "Body")
	args := map[string]any{"app": app, "element": body.ID, "text": text, "foreground": true, "screenshot": false}

	start := time.Now()
	callWhenIdle(t, "type_text", args)
	t.Logf("300 characters in %.1f s", time.Since(start).Seconds())
	eventually(t, "all of the text arrived", eq(statePath, "text", text))

	went := make(chan error, 1)
	go func() {
		for deadline := time.Now().Add(20 * time.Second); platform.KeyboardPID() != pid && time.Now().Before(deadline); {
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(3 * time.Second)
		went <- platform.Activate(user, userWin.ID)
	}()
	out, ok := callMaybe(t, "type_text", args)
	if err := <-went; err != nil {
		t.Fatal(err)
	}
	if ok || !strings.Contains(out, "characters were typed") {
		t.Errorf("typing went on after the user had gone elsewhere: %s", out)
	}
	time.Sleep(time.Second)
	if now := platform.KeyboardPID(); now != user {
		t.Errorf("the user is in %d, not in %d where they went", now, user)
	}
	if st := readJSON(userPath); fmt.Sprint(st["text"]) != "" || fmt.Sprint(st["field"]) != "" {
		t.Errorf("text reached the user's window: %v", st)
	}
}
