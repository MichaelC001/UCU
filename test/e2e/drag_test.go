//go:build e2e

package e2e

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"ucu/internal/browser"
	"ucu/internal/platform"
)

// Beside the notes window, not under it: a system drag and drop lands in the window on top
// at that point, the notes window when it stands in for the user's app.
func launchDrag(t *testing.T) (string, int, platform.Window) {
	app := fixtureApp("EvalDrag", "drag.swift")
	statePath := filepath.Join(work, fmt.Sprintf("drag-%d.json", time.Now().UnixNano()))
	pid, win := launch(t, app, app+"/Contents/MacOS/EvalDrag "+statePath, statePath,
		ftoa(originX+480), ftoa(originY), "480", "460")
	return statePath, pid, win
}

func num(path, key string) float64 {
	f, _ := readJSON(path)[key].(float64)
	return f
}

// Drags and long presses from the background reach an app's own tracking: a slider, a text
// selection, a view that follows the pointer (with the modifiers held and for as long as
// asked), and a press-and-hold gesture. Before any of them, a plain click selects in a list
// in a window that is not key, which it did not do (2026-12-12), and one with Command adds
// to what is selected.
func TestDrag(t *testing.T) {
	statePath, pid, win := launchDrag(t)
	since := time.Now()
	app := strconv.Itoa(pid)
	st := getState(t, app)
	w, _ := pixelSize(st)
	scale := float64(w) / win.W
	px := func(points float64) int { return int(points * scale) }

	rows := func(want string) {
		t.Helper()
		eventually(t, "selected "+want, func() bool { return fmt.Sprint(readJSON(statePath)["rows"]) == want })
	}
	call(t, "click", map[string]any{"app": app, "element": st.find(t, "row", "Row one").ID, "screenshot": false})
	rows("[Row one]")
	call(t, "click", map[string]any{"app": app, "element": st.find(t, "row", "Row three").ID, "modifiers": "cmd", "screenshot": false})
	rows("[Row one Row three]")

	level := st.find(t, "slider", "Level")
	call(t, "drag", map[string]any{"app": app, "from_x": px(26), "from_y": level.Y, "to_x": px(win.W - 60), "to_y": level.Y, "screenshot": false})
	eventually(t, "the slider moved", func() bool { return num(statePath, "slider") > 70 })

	words := st.find(t, "textarea", "Words")
	line := words.Y - px(12) // the text's one line is at the top of the view
	call(t, "drag", map[string]any{"app": app, "from_x": px(22), "from_y": line, "to_x": px(150), "to_y": line, "path": "human", "screenshot": false})
	eventually(t, "words selected", func() bool {
		sel, _ := readJSON(statePath)["selection"].([]any)
		return len(sel) == 2 && sel[1].(float64) >= 8
	})

	pad := st.find(t, "group", "Pad")
	out := call(t, "drag", map[string]any{"app": app, "from_element": pad.ID, "to_x": pad.X + px(150), "to_y": pad.Y + px(20),
		"hold": 0.4, "modifiers": "shift", "path": "human", "jitter": true, "screenshot": false})
	eventually(t, "the pad saw the press end", func() bool { return num(statePath, "ups") == 1 })
	if num(statePath, "downs") != 1 || num(statePath, "drags") < 20 {
		t.Errorf("one press with its moves: %v\n%s", readJSON(statePath), out)
	}
	if int(num(statePath, "flags"))&0x20000 == 0 {
		t.Errorf("shift is held for the drag: flags %#x", int(num(statePath, "flags")))
	}
	if ms := num(statePath, "heldMs"); ms < 500 {
		t.Errorf("held 0.4 s before a human move: %v ms", ms)
	}

	call(t, "click", map[string]any{"app": app, "element": st.find(t, "group", "Hold box").ID, "hold": 0.8, "screenshot": false})
	eventually(t, "the long press was recognized", func() bool { return num(statePath, "longPress") == 1 })

	// A plain drag is as before: held 0.06 s, 24 moves 0.01 s apart.
	call(t, "drag", map[string]any{"app": app, "from_element": pad.ID, "to_x": pad.X - px(100), "to_y": pad.Y, "screenshot": false})
	eventually(t, "the second press ended", func() bool { return num(statePath, "ups") == 2 })
	if ms := num(statePath, "heldMs"); ms < 280 || ms > 450 {
		t.Errorf("a plain drag lasts about 0.3 s: %v ms", ms)
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}

// What an agent does first in a window that has just opened reaches its page: a click in
// WebKit (9 of 24 new windows lost it, and the result said confirmed, 2026-12-13) and a drag
// in Chrome. One that was lost must at least not be called confirmed.
func TestFirstPressInANewWindow(t *testing.T) {
	first := func(name, page, role, label, event string, open func(t *testing.T, page string) int, press func(app string, at element) string) {
		for i := range 3 {
			t.Run(fmt.Sprint(name, i), func(t *testing.T) {
				host := fmt.Sprint(name, time.Now().UnixNano())
				app := strconv.Itoa(open(t, strings.Replace(webURL, "index.html", page, 1)+"?host="+host))
				eventually(t, "page loaded", func() bool { return events.count(host, "load") > 0 })
				out := press(app, getState(t, app).find(t, role, label))
				for end := time.Now().Add(2 * time.Second); events.count(host, event) == 0; time.Sleep(50 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatalf("the page did not get it; UCU said:\n%s", out)
					}
				}
				if n := events.count(host, event); n != 1 {
					t.Errorf("%d times %s", n, event)
				}
			})
		}
	}
	first("webkit", "index.html", "textfield", "Name field", "fieldclick", func(t *testing.T, page string) int {
		pid, _ := openWebKit(t, page)
		return pid
	}, func(app string, at element) string {
		return call(t, "click", map[string]any{"app": app, "element": at.ID, "screenshot": false})
	})
	if os.Getenv("UCU_E2E_FOCUS") != "1" {
		return // Chrome with a window brings itself forward as it starts
	}
	first("chrome", "drag.html", "button", "Handle", "slider", func(t *testing.T, page string) int {
		pid, _, _ := openChrome(t, fmt.Sprint("first-profile-", time.Now().UnixNano()), fmt.Sprintf("--window-position=%d,%d", int(originX+520), int(originY)), "--window-size=640,640", page)
		standInForUser(t)
		return pid
	}, func(app string, at element) string {
		return call(t, "drag", map[string]any{"app": app, "from_element": at.ID, "to_x": at.X + 120, "to_y": at.Y, "screenshot": false})
	})
}

// A view that starts a system drag and drop, dragged from the background: the item is
// dropped, and the keyboard is with the user's app after. The drop hands the keyboard to the
// app for about 0.2 s, and the system gives it back (measured on macOS 27). It needs an app
// of the user's in front with the keyboard.
func TestDragAndDrop(t *testing.T) {
	needsFocus(t)
	if platform.KeyboardPID() == 0 {
		standInForUser(t)
	}
	user := platform.KeyboardPID()
	statePath, pid, _ := launchDrag(t)
	app := strconv.Itoa(pid)
	st := getState(t, app)
	item, well := st.find(t, "group", "Item"), st.find(t, "group", "Well")
	out := call(t, "drag", map[string]any{"app": app, "from_element": item.ID, "to_element": well.ID, "screenshot": false})
	eventually(t, "the item was dropped", func() bool { return readJSON(statePath)["dropped"] == "ucu fixture item" })
	time.Sleep(500 * time.Millisecond)
	if now := platform.KeyboardPID(); now != user {
		t.Errorf("the keyboard is back with the user's app %d; it is with %d\n%s", user, now, out)
	}
}

// Drags and long presses with the real pointer: modifiers held by their keys and let go,
// the user's app and pointer given back. A background drag after them still selects text:
// once the app has been in front, its window is made key again (it was not, 2026-12-04).
func TestDragForeground(t *testing.T) {
	needsFocus(t)
	userPID, _ := frontApp()
	mx, my := platform.MouseLocation()
	statePath, pid, win := launchDrag(t)
	app := strconv.Itoa(pid)
	st := getState(t, app)
	w, _ := pixelSize(st)
	px := func(points float64) int { return int(points * float64(w) / win.W) }

	words := st.find(t, "textarea", "Words")
	selected := func(from, to float64) func() bool {
		line := words.Y - px(12) // the text's one line is at the top of the view
		call(t, "drag", map[string]any{"app": app, "from_x": px(from), "from_y": line, "to_x": px(to), "to_y": line, "path": "human", "screenshot": false})
		return func() bool {
			sel, _ := readJSON(statePath)["selection"].([]any)
			return len(sel) == 2 && sel[1].(float64) >= math.Abs(to-from)/12
		}
	}
	eventually(t, "words selected from the background", selected(22, 80))

	level := st.find(t, "slider", "Level")
	callWhenIdle(t, "drag", map[string]any{"app": app, "from_x": px(26), "from_y": level.Y, "to_x": px(win.W - 60), "to_y": level.Y,
		"path": "human", "jitter": true, "foreground": true, "screenshot": false})
	eventually(t, "the slider moved", func() bool { return num(statePath, "slider") > 70 })
	pad := st.find(t, "group", "Pad")
	callWhenIdle(t, "drag", map[string]any{"app": app, "from_element": pad.ID, "to_x": pad.X + px(120), "to_y": pad.Y,
		"hold": 0.3, "modifiers": "option", "foreground": true, "screenshot": false})
	eventually(t, "the pad saw the press end", func() bool { return num(statePath, "ups") == 1 })
	if int(num(statePath, "flags"))&0x80000 == 0 {
		t.Errorf("option is held for the drag: flags %#x", int(num(statePath, "flags")))
	}
	callWhenIdle(t, "click", map[string]any{"app": app, "element": st.find(t, "group", "Hold box").ID, "hold": 1, "jitter": true, "foreground": true, "screenshot": false})
	eventually(t, "the long press was recognized", func() bool { return num(statePath, "longPress") == 1 })
	eventually(t, "more words selected from the background after the app was in front", selected(210, 100)) // away from the first selection: a press in it would drag the text

	if now, _ := frontApp(); now != userPID {
		t.Errorf("front app not restored: was %d, now %d", userPID, now)
	}
	if held := platform.ModifiersHeld(); held != 0 {
		t.Errorf("modifiers left held: %#x", held)
	}
	if x, y := platform.MouseLocation(); x != mx || y != my {
		t.Errorf("pointer not put back: was %.0f,%.0f, now %.0f,%.0f", mx, my, x, y)
	}
}

func launchDrop(t *testing.T, x, y float64) (string, int, platform.Window) {
	app := fixtureApp("EvalDrop", "drop.swift")
	statePath := filepath.Join(work, fmt.Sprintf("drop-%d.json", time.Now().UnixNano()))
	pid, win := launch(t, app, app+"/Contents/MacOS/EvalDrop "+statePath, statePath,
		ftoa(x), ftoa(y), "380", "320")
	return statePath, pid, win
}

// Putting a file on the clipboard via osascript and pasting with Cmd+V in the background
// delivers the file URL to a background app without taking focus.
func TestClipboardFilePasteBackground(t *testing.T) {
	// Save the user's clipboard before changing it, and put it back on cleanup.
	backupDir := t.TempDir()
	backupSwift := filepath.Join(backupDir, "clip.swift")
	backupBin := filepath.Join(backupDir, "clip")
	backupFile := filepath.Join(backupDir, "clip.plist")
	src := `import AppKit
let args = CommandLine.arguments
let pb = NSPasteboard.general
if args[1] == "save" {
    var items: [[String: Data]] = []
    for item in pb.pasteboardItems ?? [] {
        var d: [String: Data] = [:]
        for ty in item.types { if let data = item.data(forType: ty) { d[ty.rawValue] = data } }
        items.append(d)
    }
    let data = try PropertyListSerialization.data(fromPropertyList: items, format: .binary, options: 0)
    try data.write(to: URL(fileURLWithPath: args[2]))
} else {
    let data = try Data(contentsOf: URL(fileURLWithPath: args[2]))
    let items = try PropertyListSerialization.propertyList(from: data, format: nil) as! [[String: Data]]
    pb.clearContents()
    if !items.isEmpty {
        let objs: [NSPasteboardItem] = items.map { d in
            let it = NSPasteboardItem()
            for (k, v) in d { it.setData(v, forType: NSPasteboard.PasteboardType(k)) }
            return it
        }
        pb.writeObjects(objs)
    }
}
`
	if err := os.WriteFile(backupSwift, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("swiftc", "-O", backupSwift, "-o", backupBin).CombinedOutput(); err != nil {
		t.Fatalf("compile clip helper: %v\n%s", err, out)
	}
	if out, err := exec.Command(backupBin, "save", backupFile).CombinedOutput(); err != nil {
		t.Fatalf("save clipboard: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command(backupBin, "restore", backupFile).Run() })

	sample := filepath.Join(t.TempDir(), "ucu-paste-sample.txt")
	if err := os.WriteFile(sample, []byte("hello from clipboard\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	statePath, pid, _ := launchDrop(t, originX+500, originY)
	since := time.Now()
	app := strconv.Itoa(pid)

	script := fmt.Sprintf(`set the clipboard to (POSIX file %q)`, sample)
	if out, err := exec.Command("osascript", "-e", script).CombinedOutput(); err != nil {
		t.Fatalf("osascript set clipboard: %v\n%s", err, out)
	}
	out := call(t, "press_key", map[string]any{"app": app, "key": "cmd+v", "screenshot": false})
	eventually(t, "file URL pasted in background", func() bool {
		files, _ := readJSON(statePath)["pastedFiles"].([]any)
		for _, f := range files {
			if s, ok := f.(string); ok && strings.HasSuffix(s, "ucu-paste-sample.txt") {
				return true
			}
		}
		return false
	})
	t.Logf("press_key cmd+v output:\n%s", out)
	assertUndisturbed(t, since, []int{pid}, nil)
}

// Cross-window drag with the real pointer: between two test apps, from Finder into a test
// app, and refusal when the destination point is covered. Runs only when nobody uses the Mac.
func TestCrossWindowDrag(t *testing.T) {
	needsFocus(t)
	userPID, _ := frontApp()
	mx, my := platform.MouseLocation()

	// 1. Cross-app drag between EvalDrag and EvalDrop placed side by side.
	_, dragPID, _ := launchDrag(t)
	dropState, dropPID, _ := launchDrop(t, originX+680, originY)
	dragApp, dropApp := strconv.Itoa(dragPID), strconv.Itoa(dropPID)
	call(t, "manage_window", map[string]any{"app": dragApp, "action": "move", "x": originX + 120, "y": originY})
	time.Sleep(200 * time.Millisecond)
	stDrag := getState(t, dragApp)
	stDrop := getState(t, dropApp)
	item := stDrag.find(t, "group", "Item")
	zone := stDrop.find(t, "group", "Drop zone")

	out := callWhenIdle(t, "drag", map[string]any{
		"app": dragApp, "from_element": item.ID,
		"to_app": dropApp, "to_element": zone.ID,
		"screenshot": false,
	})
	eventually(t, "EvalDrop received dragged string", func() bool {
		return readJSON(dropState)["droppedText"] == "ucu fixture item"
	})
	if !strings.Contains(out, "Destination (") || !strings.Contains(out, "Source (") {
		t.Errorf("result should report both source and destination:\n%s", out)
	}
	if !strings.Contains(out, "Result: confirmed") {
		t.Errorf("expected confirmed drop when Drop status label changed:\n%s", out)
	}

	// 2. Covered destination: move EvalDrag directly over EvalDrop and verify refusal.
	call(t, "manage_window", map[string]any{"app": dragApp, "action": "move", "x": originX + 640, "y": originY})
	if out, ok := callMaybe(t, "drag", map[string]any{
		"app": dragApp, "from_element": item.ID,
		"to_app": dropApp, "to_element": zone.ID,
		"screenshot": false,
	}); ok || !strings.Contains(out, "covered") {
		t.Errorf("expected covered refusal, ok=%v out=%s", ok, out)
	}
	call(t, "manage_window", map[string]any{"app": dragApp, "action": "move", "x": originX + 120, "y": originY})

	// 3. Real Finder -> EvalDrop file drag from a temporary folder.
	folder := t.TempDir()
	sampleName := "ucu-drop-sample.txt"
	samplePath := filepath.Join(folder, sampleName)
	if err := os.WriteFile(samplePath, []byte("dragged from Finder\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("open", "-g", folder).Run(); err != nil {
		t.Fatalf("open temp folder in Finder: %v", err)
	}
	folderTitle := filepath.Base(folder)
	var finderWin string
	eventually(t, "Finder opened temp folder", func() bool {
		lw := call(t, "list_windows", map[string]any{"app": "Finder"})
		for _, line := range strings.Split(lw, "\n") {
			if strings.Contains(line, folderTitle) {
				if fields := strings.Fields(line); len(fields) > 0 {
					finderWin = fields[0]
					return true
				}
			}
		}
		return false
	})
	t.Cleanup(func() {
		_, _ = callMaybe(t, "manage_window", map[string]any{"app": "Finder", "window": finderWin, "action": "close"})
	})
	call(t, "manage_window", map[string]any{"app": "Finder", "window": finderWin, "action": "move", "x": originX + 40, "y": originY})
	call(t, "manage_window", map[string]any{"app": "Finder", "window": finderWin, "action": "resize", "width": 620, "height": 420})
	time.Sleep(300 * time.Millisecond)

	finderOut := call(t, "get_app_state", map[string]any{"app": "Finder", "window": finderWin, "screenshot": false})
	reFile := regexp.MustCompile(`(?m)^\s*(\d+)\s+\S+\s+"[^"\n]*` + regexp.QuoteMeta(sampleName))
	m := reFile.FindStringSubmatch(finderOut)
	if m == nil {
		t.Fatalf("could not find %s in Finder state:\n%s", sampleName, finderOut)
	}
	fileID, _ := strconv.Atoi(m[1])
	stDrop = getState(t, dropApp)
	zone = stDrop.find(t, "group", "Drop zone")

	out = callWhenIdle(t, "drag", map[string]any{
		"app": "Finder", "window": finderWin, "from_element": fileID,
		"to_app": dropApp, "to_element": zone.ID,
		"screenshot": false,
	})
	eventually(t, "EvalDrop received Finder file", func() bool {
		files, _ := readJSON(dropState)["droppedFiles"].([]any)
		for _, f := range files {
			if s, ok := f.(string); ok && strings.HasSuffix(s, sampleName) {
				return true
			}
		}
		return false
	})
	t.Logf("Finder -> EvalDrop result:\n%s", out)

	if now, _ := frontApp(); now != userPID {
		t.Errorf("front app not restored: was %d, now %d", userPID, now)
	}
	if held := platform.ModifiersHeld(); held != 0 {
		t.Errorf("modifiers left held: %#x", held)
	}
	if x, y := platform.MouseLocation(); x != mx || y != my {
		t.Errorf("pointer not put back: was %.0f,%.0f, now %.0f,%.0f", mx, my, x, y)
	}
}

// A page's control that takes only real input (a range) moves with mode=window, from the
// background, and with mode=foreground; the agent's tab is shown for the press and the
// user's tab put back. Chrome with a window brings itself forward as it starts.
func TestBrowserPressModes(t *testing.T) {
	needsFocus(t)
	appPath := chromePath(t)
	profile := filepath.Join(work, "modes-profile")
	if err := browser.WriteHostManifest(filepath.Join(profile, "NativeMessagingHosts"), ucuBin); err != nil {
		t.Fatal(err)
	}
	chrome := exec.Command(filepath.Join(appPath, "Contents/MacOS/Google Chrome for Testing"),
		"--user-data-dir="+profile, "--load-extension="+filepath.Join(root, "bin/chrome-extension"),
		"--no-first-run", "--no-default-browser-check", fmt.Sprintf("--window-position=%d,%d", int(originX+520), int(originY)),
		"--window-size=640,640", webURL+"?host=modesuser")
	if err := chrome.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { endProcesses(profile); _ = chrome.Wait() })
	linked := false
	for deadline := time.Now().Add(30 * time.Second); !linked && time.Now().Before(deadline); {
		_, linked = callMaybe(t, "browser_tabs", map[string]any{})
	}
	if !linked {
		t.Fatal("the extension did not link to the daemon")
	}
	standInForUser(t)
	userPID, _ := frontApp()

	page := call(t, "browser_open", map[string]any{"url": strings.Replace(webURL, "index.html", "drag.html", 1) + "?host=modes"})
	tab, _ := strconv.Atoi(regexp.MustCompile(`Tab (\d+):`).FindStringSubmatch(page)[1])
	since := time.Now()
	out := call(t, "browser_drag", map[string]any{"tab_id": tab, "element": webElement(t, page, "textfield", "Range"), "dx": 100, "mode": "window"})
	eventually(t, "the range took real input from the background", func() bool { return events.find("modes", "range", nil) })
	if !strings.Contains(out, "background pointer events") {
		t.Errorf("the result says how the press went:\n%s", out)
	}
	if tl := tabLine(t, "modesuser"); !strings.Contains(tl, "the tab the user is looking at") {
		t.Errorf("the user's tab is shown again: %s", tl)
	}
	assertUndisturbed(t, since, []int{chrome.Process.Pid}, nil)

	callWhenIdle(t, "browser_drag", map[string]any{"tab_id": tab, "element": webElement(t, page, "button", "Handle"), "dx": 150, "mode": "foreground", "path": "human"})
	eventually(t, "the slider took the real pointer", func() bool { return events.find("modes", "slider", nil) })
	if now, _ := frontApp(); now != userPID {
		t.Errorf("front app not restored: was %d, now %d", userPID, now)
	}
}
