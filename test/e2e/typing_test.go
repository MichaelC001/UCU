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
	assertUndisturbed(t, since, []int{pid}, nil)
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
