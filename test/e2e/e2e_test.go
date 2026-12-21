//go:build e2e

package e2e

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"ucu/internal/platform"
)

var (
	builds   = map[string]string{}
	buildsMu sync.Mutex
)

func fixtureApp(name, src string) string {
	buildsMu.Lock()
	defer buildsMu.Unlock()
	if p, ok := builds[name]; ok {
		return p
	}
	builds[name] = buildApp(name, src)
	return builds[name]
}

func launchNotes(t *testing.T, env ...string) (string, int, platform.Window) {
	app := fixtureApp("EvalNotes", "notes.swift")
	statePath := filepath.Join(work, fmt.Sprintf("notes-%d.json", time.Now().UnixNano()))
	pid, win := launchEnv(t, env, app, app+"/Contents/MacOS/EvalNotes "+statePath, statePath,
		ftoa(originX), ftoa(originY), "460", "380")
	return statePath, pid, win
}

// launchCalc opens the SwiftUI fixture with a state file of its own, which also tells this
// instance from the others the suite opens.
func launchCalc(t *testing.T, x, y float64) (string, int, platform.Window) {
	app := fixtureApp("EvalCalc", "calc.swift")
	statePath := filepath.Join(work, fmt.Sprintf("calc-%d.json", time.Now().UnixNano()))
	pid, win := launch(t, app, app+"/Contents/MacOS/EvalCalc "+statePath, statePath, ftoa(x), ftoa(y))
	return statePath, pid, win
}

func ftoa(f float64) string { return strconv.Itoa(int(f)) }

func eq(path, key string, want any) func() bool {
	return func() bool { return fmt.Sprint(readJSON(path)[key]) == fmt.Sprint(want) }
}

func TestAppKit(t *testing.T) {
	statePath, pid, win := launchNotes(t)
	since := time.Now()
	app := strconv.Itoa(pid)
	st := getState(t, app)

	add := st.find(t, "button", "Add")
	call(t, "click", map[string]any{"app": app, "element": add.ID})
	eventually(t, "count 1 after element click", eq(statePath, "count", 1))
	call(t, "click", map[string]any{"app": app, "x": add.X, "y": add.Y})
	eventually(t, "count 2 after pixel click", eq(statePath, "count", 2))

	name := st.find(t, "textfield", "Name")
	call(t, "type_text", map[string]any{"app": app, "element": name.ID, "text": "hello"})
	eventually(t, "typed name", eq(statePath, "field", "hello"))

	body := st.find(t, "textarea", "Body")
	call(t, "click", map[string]any{"app": app, "x": body.X, "y": body.Y})
	call(t, "type_text", map[string]any{"app": app, "text": "body text"})
	call(t, "press_key", map[string]any{"app": app, "key": "Return"})
	eventually(t, "body text and newline", eq(statePath, "text", "body text\n"))
	// Select All is a command of the app's menu, which acts in its key window only.
	call(t, "press_key", map[string]any{"app": app, "key": "cmd+a"})
	call(t, "type_text", map[string]any{"app": app, "text": "all"})
	eventually(t, "select all, then typing replaced the text", eq(statePath, "text", "all"))

	// The canvas has no accessibility element, so only a routed pointer event reaches it.
	w, _ := pixelSize(st)
	scale := float64(w) / win.W
	cx, cy := w/2, int((win.H-38)*scale) // canvas: 44 pt tall, 16 pt above the window's bottom edge
	out := call(t, "click", map[string]any{"app": app, "x": cx, "y": cy})
	t.Log(strings.SplitN(out, "\n", 2)[0])
	eventually(t, "canvas received a background mouse event", eq(statePath, "canvas", 1))

	call(t, "invoke_menu", map[string]any{"app": app, "path": "Fixture > Increment"})
	eventually(t, "count 3 after menu command", eq(statePath, "count", 3))
	call(t, "press_key", map[string]any{"app": app, "key": "cmd+i"})
	eventually(t, "count 4 after the menu's key equivalent", eq(statePath, "count", 4))

	assertUndisturbed(t, since, []int{pid}, [][2]float64{
		toGlobal(win, st, add.X, add.Y), toGlobal(win, st, body.X, body.Y), toGlobal(win, st, cx, cy),
	})
}

func TestSwiftUI(t *testing.T) {
	statePath, pid, win := launchCalc(t, originX+480, originY)
	since := time.Now()
	spec := strconv.Itoa(pid)
	st := getState(t, spec)

	call(t, "click", map[string]any{"app": spec, "element": st.find(t, "button", "7").ID})
	call(t, "click", map[string]any{"app": spec, "element": st.find(t, "button", "+").ID})
	eight := st.find(t, "button", "8")
	call(t, "click", map[string]any{"app": spec, "x": eight.X, "y": eight.Y})
	call(t, "click", map[string]any{"app": spec, "element": st.find(t, "button", "=").ID})
	eventually(t, "7 + 8 = 15", eq(statePath, "display", "15"))

	// Typing must reach the SwiftUI binding, not just the text field's view.
	note := st.find(t, "textfield", "Note")
	call(t, "type_text", map[string]any{"app": spec, "element": note.ID, "text": "note"})
	eventually(t, "note reached the model", eq(statePath, "note", "note"))

	assertUndisturbed(t, since, []int{pid}, [][2]float64{toGlobal(win, st, eight.X, eight.Y)})
}

// cachedPath is what setup.sh fetched; of several versions, the newest.
func cachedPath(env, pattern string) string {
	if v := os.Getenv(env); v != "" {
		return v
	}
	matches, _ := filepath.Glob(filepath.Join(root, "test/e2e/.cache", pattern))
	if len(matches) == 0 {
		return ""
	}
	return slices.MaxFunc(matches, compareVersions)
}

// compareVersions orders paths by the numbers in them, so that 154.0 comes after 99.0.
func compareVersions(a, b string) int {
	digits := regexp.MustCompile(`\d+`)
	na, nb := digits.FindAllString(a, -1), digits.FindAllString(b, -1)
	for i := 0; i < len(na) && i < len(nb); i++ {
		x, _ := strconv.Atoi(na[i])
		y, _ := strconv.Atoi(nb[i])
		if x != y {
			return cmp.Compare(x, y)
		}
	}
	return cmp.Compare(len(na), len(nb))
}

// chromePath is the Chrome for Testing that setup.sh fetched.
func chromePath(t *testing.T) string {
	t.Helper()
	appPath := cachedPath("UCU_E2E_CHROME", "chrome/chrome/*/chrome-mac-*/Google Chrome for Testing.app")
	if appPath == "" {
		t.Skip("Chrome for Testing not found; run test/e2e/setup.sh")
	}
	return appPath
}

// openChrome opens a Chrome for Testing window on a profile of its own, named name in the
// work folder; the browser and all its helpers end with the test.
// standInForUser puts a notes window in front with its field focused, as the app the
// user is typing in, so the keyboard checks mean what they say: with only the desktop in
// front and no field focused, macOS names as the focused app whichever app last focused
// something of its own, Chrome building its page's accessibility among them, though the
// user's keys would not go there (measured on macOS 27). It comes after Chrome, which
// brings itself forward as it starts.
func standInForUser(t *testing.T) {
	t.Helper()
	_, pid, win := launchNotes(t)
	app := strconv.Itoa(pid)
	field := getState(t, app).find(t, "textfield", "Name")
	// Brought forward before the click: coming forward within 3 s after one, it would be
	// sent back for the app the user had in front (guardFocus).
	if err := platform.Activate(pid, win.ID); err != nil {
		t.Fatalf("the stand-in did not come forward: %v", err)
	}
	call(t, "click", map[string]any{"app": app, "element": field.ID, "screenshot": false})
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		focused := platform.AXFocused(pid, win.ID)
		if platform.FrontmostPID() == pid && platform.KeyboardPID() == pid && focused != nil && strings.Contains(focused.Role, "TextField") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the stand-in is not in front with its field focused (front %d, keyboard %d, stand-in %d)", platform.FrontmostPID(), platform.KeyboardPID(), pid)
		}
	}
}

func openChrome(t *testing.T, name string, args ...string) (int, platform.Window, string) {
	t.Helper()
	appPath := chromePath(t)
	profile := filepath.Join(work, name)
	t.Cleanup(func() { endProcesses(profile) })
	args = append([]string{"--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check"}, args...)
	pid, win := launch(t, appPath, "MacOS/Google Chrome for Testing --user-data-dir="+profile, args...)
	return pid, win, profile
}

func TestChrome(t *testing.T) {
	needsFocus(t)
	pid, win, _ := openChrome(t, "chrome-profile",
		fmt.Sprintf("--window-position=%d,%d", int(originX+760), int(originY)), "--window-size=600,520",
		webURL+"?host=chrome")
	eventually(t, "page loaded", func() bool { return events.count("chrome", "load") > 0 })
	standInForUser(t)
	testWeb(t, pid, win, "chrome")
}

// openElectron shows pages in Electron, one window each, side by side.
func openElectron(t *testing.T, pages ...string) (int, platform.Window) {
	t.Helper()
	appPath := cachedPath("UCU_E2E_ELECTRON", "electron/node_modules/electron/dist/Electron.app")
	if appPath == "" {
		t.Skip("Electron not found; run test/e2e/setup.sh")
	}
	dir := filepath.Join(root, "test/e2e/fixtures/electron")
	profile := filepath.Join(work, "electron-profile") // its data, and a path the suite ends it by
	t.Cleanup(func() { endProcesses(profile) })
	args := []string{dir, "--user-data-dir=" + profile, "--url=" + pages[0], "--x=" + ftoa(originX), "--y=" + ftoa(originY+440)}
	if len(pages) > 1 {
		args = append(args, "--second="+pages[1])
	}
	return launch(t, appPath, "MacOS/Electron "+dir, args...)
}

// openWebKit shows a page in WebKit (Safari's engine) in a fixture window, without Safari or
// its data.
func openWebKit(t *testing.T, page string) (int, platform.Window) {
	t.Helper()
	app := fixtureApp("EvalWebKit", "webkit.swift")
	return launch(t, app, app+"/Contents/MacOS/EvalWebKit", page, ftoa(originX+480), ftoa(originY+440), "560", "620")
}

func TestElectron(t *testing.T) {
	pid, win := openElectron(t, webURL+"?host=electron")
	testWeb(t, pid, win, "electron")
}

func TestWebKit(t *testing.T) {
	pid, win := openWebKit(t, webURL+"?host=webkit")
	testWeb(t, pid, win, "webkit")
}

// A value goes into the field it is for: WebKit wrote a number into the field that had the
// focus, over the notes it held, "no visible change" (2026-12-13).
func TestWebKitFields(t *testing.T) {
	const host = "fields-webkit"
	pid, _ := openWebKit(t, strings.Replace(webURL, "index.html", "fields.html", 1)+"?host="+host)
	eventually(t, "page loaded", func() bool { return events.count(host, "load") > 0 })
	since := time.Now()
	app := strconv.Itoa(pid)
	set := func(tool, label, argument, value, id string) {
		t.Helper()
		out := call(t, tool, map[string]any{"app": app, "target": label, argument: value})
		eventually(t, label+" holds "+value+": "+out, func() bool {
			return events.find(host, id, func(ev map[string]any) bool { return ev["value"] == value })
		})
	}
	set("type_text", "Notes", "text", "kept", "notes")
	set("set_value", "Seats", "value", "3", "seats")
	set("set_value", "Session", "value", "Evening", "session")
	if events.find(host, "notes", func(ev map[string]any) bool { return ev["value"] != "" && ev["value"] != "kept" }) {
		t.Errorf("the notes were written over: %v", events.values(host, "notes", "value"))
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}

func testWeb(t *testing.T, pid int, win platform.Window, host string) {
	eventually(t, "page loaded", func() bool { return events.count(host, "load") > 0 })
	since := time.Now()
	app := strconv.Itoa(pid)
	st := getState(t, app)
	countIs := func(n int) func(map[string]any) bool {
		return func(ev map[string]any) bool { return fmt.Sprint(ev["count"]) == strconv.Itoa(n) }
	}

	inc := st.find(t, "button", "Increment")
	call(t, "click", map[string]any{"app": app, "element": inc.ID})
	eventually(t, "trusted click 1", func() bool { return events.find(host, "click", countIs(1)) })
	call(t, "click", map[string]any{"app": app, "x": inc.X, "y": inc.Y})
	eventually(t, "trusted click 2", func() bool { return events.find(host, "click", countIs(2)) })

	// A web field takes a click as pointer events (it has no press to perform): one
	// click, seen once by the page.
	field := st.find(t, "textfield", "Name field")
	call(t, "click", map[string]any{"app": app, "element": field.ID})
	eventually(t, "the field's single click", func() bool { return events.count(host, "fieldclick") == 1 })
	call(t, "type_text", map[string]any{"app": app, "element": field.ID, "text": "hello web"})
	eventually(t, "input events with the typed text", func() bool {
		return events.find(host, "input", func(ev map[string]any) bool { return ev["value"] == "hello web" })
	})
	call(t, "press_key", map[string]any{"app": app, "key": "Return"})
	eventually(t, "Enter keydown", func() bool {
		return events.find(host, "keydown", func(ev map[string]any) bool { return ev["key"] == "Enter" })
	})

	notes := st.find(t, "textarea", "Notes area")
	call(t, "type_text", map[string]any{"app": app, "element": notes.ID, "text": "多行 ok"})
	eventually(t, "textarea input event", func() bool {
		return events.find(host, "notes", func(ev map[string]any) bool { return ev["value"] == "多行 ok" })
	})
	// A rich editor ignores accessibility writes; with an input method enabled the tool
	// must say so (and point to foreground) instead of reporting success.
	editor := st.find(t, "textarea", "Editor")
	if out, ok := callMaybe(t, "type_text", map[string]any{"app": app, "element": editor.ID, "text": "rich ok"}); ok {
		eventually(t, "editor input event", func() bool {
			return events.find(host, "editor", func(ev map[string]any) bool { return strings.Contains(fmt.Sprint(ev["value"]), "rich ok") })
		})
	} else if !strings.Contains(out, "foreground=true") {
		t.Fatalf("rich editor: %s", out)
	}

	// Most of this field lies under another element: the click goes where the field shows.
	covered := st.find(t, "textfield", "Covered field")
	call(t, "click", map[string]any{"app": app, "element": covered.ID})
	eventually(t, "the covered field took the click", func() bool { return events.find(host, "covered", nil) })

	// A list that shows only while its field has focus stays open after the click, so
	// that an option can be chosen from it. WebKit drops the focus the moment the click
	// is over, as its app is not the active one; the field gets it back.
	combo := st.find(t, "textfield", "Combo field")
	call(t, "click", map[string]any{"app": app, "element": combo.ID})
	eventually(t, "the list opened", func() bool { return events.find(host, "combo-open", nil) })
	time.Sleep(time.Second)
	if events.count(host, "combo-close") >= events.count(host, "combo-open") {
		t.Error("the list closed by itself after the click")
	}
	call(t, "click", map[string]any{"app": app, "target": "Option A"})
	eventually(t, "an option chosen from the list", func() bool { return events.find(host, "combo-pick", nil) })

	// A double click always travels as routed pointer events (accessibility has no equivalent).
	box := st.find(t, "group", "Scroll box")
	call(t, "click", map[string]any{"app": app, "x": box.X, "y": box.Y, "count": 2})
	eventually(t, "trusted double click", func() bool { return events.find(host, "dblclick", nil) })

	// Chrome rebuilds the box's element once the double click selects its text: its id
	// from before is gone, as an agent would be told, so it is read again.
	box = getState(t, app).find(t, "group", "Scroll box")
	call(t, "scroll", map[string]any{"app": app, "element": box.ID, "direction": "down"})
	eventually(t, "nested scroll", func() bool {
		return events.find(host, "scroll", func(ev map[string]any) bool { return ev["scrollTop"].(float64) > 0 })
	})

	assertUndisturbed(t, since, []int{pid}, [][2]float64{toGlobal(win, st, inc.X, inc.Y)})
}

// The MCP path: handshake, then a tool call whose result carries text and a PNG.
func TestMCP(t *testing.T) {
	_, pid, _ := launchNotes(t)
	result := startMCP(t, "e2e").call(t, "get_app_state", map[string]any{"app": strconv.Itoa(pid)})
	content, _ := result["content"].([]any)
	var kinds []string
	for _, c := range content {
		kinds = append(kinds, fmt.Sprint(c.(map[string]any)["type"]))
	}
	if len(kinds) != 2 || kinds[0] != "text" || kinds[1] != "image" || result["isError"] == true {
		t.Fatalf("tools/call result = %v", result)
	}
	if text := content[0].(map[string]any)["text"].(string); !strings.Contains(text, "EvalNotes") {
		t.Fatalf("state text lacks the window: %s", text)
	}
}

// TestMCPJPEGAndOCR verifies optional lossy JPEG screenshot output over MCP while
// ensuring local OCR still runs on the lossless capture.
func TestMCPJPEGAndOCR(t *testing.T) {
	_, pid, _ := launchNotes(t)
	mcp := startMCP(t, "e2e-jpg")
	pngRes := mcp.call(t, "get_app_state", map[string]any{"app": strconv.Itoa(pid), "screenshot_format": "png"})
	jpgRes := mcp.call(t, "get_app_state", map[string]any{"app": strconv.Itoa(pid), "screenshot_format": "jpeg", "screenshot_quality": 85, "ocr": true})
	pngContent := pngRes["content"].([]any)
	jpgContent := jpgRes["content"].([]any)
	if len(jpgContent) != 2 || jpgRes["isError"] == true {
		t.Fatalf("unexpected jpeg result: %v", jpgRes)
	}
	pngImg := pngContent[1].(map[string]any)
	jpgImg := jpgContent[1].(map[string]any)
	if pngImg["mimeType"] != "image/png" {
		t.Fatalf("expected image/png, got %v", pngImg["mimeType"])
	}
	if jpgImg["mimeType"] != "image/jpeg" {
		t.Fatalf("expected image/jpeg, got %v", jpgImg["mimeType"])
	}
	pngLen := len(pngImg["data"].(string))
	jpgLen := len(jpgImg["data"].(string))
	t.Logf("MCP screenshot base64 size: PNG=%d, JPEG(q85)=%d (%.1f%%)", pngLen, jpgLen, 100*float64(jpgLen)/float64(pngLen))
	if jpgLen >= pngLen {
		t.Fatalf("expected JPEG (%d) smaller than PNG (%d)", jpgLen, pngLen)
	}
	if text := jpgContent[0].(map[string]any)["text"].(string); !strings.Contains(text, "Add") {
		t.Fatalf("OCR/state text missing expected label: %s", text)
	}
}

func TestAppendBeyondListing(t *testing.T) {
	state, pid, _ := launchNotes(t)
	app := strconv.Itoa(pid)
	st := parseState(call(t, "get_app_state", map[string]any{"app": app, "screenshot": false}))
	body := st.find(t, "textarea", "Body")
	write := func(text string) {
		call(t, "type_text", map[string]any{"app": app, "element": body.ID, "text": text, "screenshot": false})
	}
	prefix := strings.Repeat("x", 340)
	write(prefix)
	eventually(t, "long body", eq(state, "text", prefix))
	write("end567")
	eventually(t, "one append", eq(state, "text", prefix+"end567"))
}
