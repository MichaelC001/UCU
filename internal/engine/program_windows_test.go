package engine

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"ucu/internal/platform"
	"ucu/internal/script"
	"ucu/test/windows/chat/chatwindow"
)

// Programs (run_script) in real windows, with another window standing for the user's in
// front all along. What counts is what the app itself says it got.

//go:embed testdata/program.ps1
var programForm []byte

//go:embed testdata/wpf.ps1
var wpfForm []byte

func init() {
	// A window that takes input as WeChat does, in a program named as WeChat's.
	roles["chat-window"] = func() {
		runtime.LockOSThread()
		out, err := os.Create(os.Args[2])
		if err != nil {
			os.Exit(1)
		}
		chatwindow.RunBehind(func(event string, fields map[string]any) {
			b, _ := json.Marshal(map[string]any{"event": event, "fields": fields})
			_, _ = out.Write(append(b, '\n'))
		})
	}
	// UCU with a program that computes without end.
	roles["busy-program"] = func() {
		exe, _ := os.Executable()
		_, _ = script.Run(context.Background(), script.Program{Path: exe, Args: []string{script.WorkerCommand}}, "for (;;) {}", nil,
			func(script.Request) script.Reply { return script.Reply{} }, func() string { return "" })
	}
}

type stockState struct {
	Rows, Picked []string
	Menu         int
	Pin, Item    string
	Asked        int
	Answers      []string
	Shelf        float64
}

func (f form) holds() (s stockState) {
	b, _ := os.ReadFile(f.state)
	_ = json.Unmarshal(b, &s)
	return s
}

// runs has a program do its work in the window, and fails with what the window is made of
// when it does not end well.
func runs(t *testing.T, e *Engine, pid int, window uint32, code string) Result {
	t.Helper()
	began := time.Now()
	r := runProgram(e, fmt.Sprintf("const a = app(%d, %d);\n%s", pid, window, code))
	t.Logf("%v: %s", time.Since(began).Round(time.Millisecond), r.Text)
	if r.IsError {
		t.Errorf("the program did not end well")
	}
	return r
}

func logTree(t *testing.T, pid int, window uint32) {
	t.Helper()
	snap, err := platform.AXSnapshot(pid, window, 400, 0, 0)
	if err != nil {
		t.Log(err)
		return
	}
	var b strings.Builder
	for _, n := range snap.Nodes {
		fmt.Fprintf(&b, "%s%d %s %q = %#v selected %v %q\n", strings.Repeat("  ", n.Depth), n.ID, n.Role, n.Label, n.Value, n.Selected, n.Actions)
	}
	t.Log("elements:\n" + b.String())
}

// With visual styles on, as Visual Studio starts every program, the system names the controls
// otherwise: a drop-down list then told nothing of its options (2026-12-14).
func TestProgramFillsADotNetWindow(t *testing.T) {
	t.Run("plain", func(t *testing.T) { fillADotNetWindow(t) })
	t.Run("visual styles", func(t *testing.T) { fillADotNetWindow(t, "-Themed") })
}

func fillADotNetWindow(t *testing.T, args ...string) {
	e, _ := testEngine(t)
	f := showForm(t, programForm, "ucu program", args...)
	user := startForm(t)
	bringFront(t, user.pid, user.window)
	fronts, stop := watchFront()
	defer stop()
	defer logTree(t, f.pid, f.window)

	r := runs(t, e, f.pid, f.window, `
const stock = [["Jam", "jar", true], ["Oats", "bag", false], ["Tea", "box", true], ["Rice", "bag", false]];
stock.forEach(([name, unit, organic], i) => {
  a.fill("Item", name); a.select("Unit", unit); a.check("Organic", organic);
  a.click("Add"); a.waitFor((i + 1) + " items");
});
a.fill("PIN", "new 1");
try { a.select("Unit", "crate"); print("crate chosen"); } catch (e) { print("refused: " + e.message); }
const rows = a.rows().filter(r => /^(Jam|Oats|Tea|Rice)$/.test(r.cells[0]));
a.click(rows[0]); a.click(rows[2], {modifiers: "ctrl"});
a.menu("Stock > Count again");
return "read " + rows.map(r => r.cells.join("|")).join(", ") + "; prices " + a.rows().filter(r => /Salt|Pepper/.test(r.cells[0])).map(r => r.cells.join("|")).join(", ");`)
	want := []string{"Jam|jar|yes", "Oats|bag|no", "Tea|box|yes", "Rice|bag|no"}
	for _, part := range []string{"read " + strings.Join(want, ", "), "prices Salt|3, Pepper|5", "refused: ", `"bag"`} {
		if !strings.Contains(r.Text, part) {
			t.Errorf("not in the result: %s", part)
		}
	}
	if s := f.holds(); !slices.Equal(s.Rows, want) || !slices.Equal(s.Picked, []string{"Jam", "Tea"}) || s.Menu != 1 || s.Pin != "new 1" {
		t.Errorf("the window holds %+v", s)
	}

	r = runs(t, e, f.pid, f.window, `
const rows = a.rows().filter(r => /^(Jam|Oats|Tea|Rice)$/.test(r.cells[0]));
a.click(rows[1]); a.click(rows[3], {modifiers: "shift"});
try { a.fill("Shelf", 7); return "shelf set"; } catch (e) { return "shelf: " + e.message; }`)
	s := f.holds()
	if !slices.Equal(s.Picked, []string{"Oats", "Tea", "Rice"}) {
		t.Errorf("with Shift: %q selected", s.Picked)
	}
	if !strings.Contains(r.Text, "shelf set") || s.Shelf != 7 {
		t.Errorf("the slider is at %v", s.Shelf)
	}
	// The tool for one step said "confirmed" and the slider had stayed.
	raw, _ := json.Marshal(onWindow(f.pid, f.window, map[string]any{"target": "Shelf", "value": "3"}))
	if r := e.Call("test", "test", "set_value", raw); r.IsError || f.holds().Shelf != 3 {
		t.Errorf("set_value of the slider, now at %v: %s", f.holds().Shelf, r.Text)
	}
	// A key after a fill goes into the field filled, which was written without the focus.
	runs(t, e, f.pid, f.window, `a.fill("Item", "Salt"); a.press("End"); a.type("y"); a.fill("PIN", "new 2"); a.type("!"); return "";`)
	if s := f.holds(); s.Item != "Salty" || s.Pin != "new 2!" {
		t.Errorf("after a fill, keys went elsewhere: %+v", s)
	}
	stop()
	brieflyInFront(t, *fronts, user.window, f.window)
}

func TestProgramFillsAWPFWindow(t *testing.T) {
	e, _ := testEngine(t)
	f := showForm(t, wpfForm, "ucu wpf")
	user := startForm(t)
	bringFront(t, user.pid, user.window)
	fronts, stop := watchFront()
	defer stop()
	defer logTree(t, f.pid, f.window)
	r := runs(t, e, f.pid, f.window, `
for (const [name, kind, organic] of [["Jam", "jar", true], ["Oats", "bag", false], ["Tea", "box", true]]) {
  a.fill("Item", name); a.select("Kind", kind); a.check("Organic", organic); a.click("Add");
}
a.fill("Shelf", 7);
const rows = a.rows().filter(r => /^(Jam|Oats|Tea)$/.test(r.cells[0]));
a.click(rows[0]); a.click(rows[2], {modifiers: "shift"});
return "read " + rows.map(r => r.cells.join("|")).join(", ");`)
	if !strings.Contains(r.Text, "read Jam|jar, Oats|bag, Tea|box") {
		t.Error("the rows were read otherwise")
	}
	if s := f.holds(); !slices.Equal(s.Rows, []string{"Jam|jar|yes", "Oats|bag|no", "Tea|box|yes"}) || !slices.Equal(s.Picked, []string{"Jam", "Oats", "Tea"}) || s.Shelf != 7 {
		t.Errorf("the window holds %+v", s)
	}
	// The tool for one step chooses as a program does.
	raw, _ := json.Marshal(onWindow(f.pid, f.window, map[string]any{"target": "Kind", "value": "bag"}))
	if r := e.Call("test", "test", "set_value", raw); r.IsError {
		t.Errorf("set_value of the list: %s", r.Text)
	}
	r = runs(t, e, f.pid, f.window, `a.fill("Item", "Figs"); a.click("Add"); return "";`)
	if s := f.holds(); len(s.Rows) != 4 || !strings.HasPrefix(s.Rows[3], "Figs|bag|") {
		t.Errorf("after set_value the window holds %+v", s)
	}
	stop()
	neverInFront(t, *fronts, f.window)
}

// A press that opens a message box answered only once the box was closed: the click took 13 s
// and was made a second time, and neither the box nor its window could be read (2026-12-13).
func TestMessageBoxOpenedByAPress(t *testing.T) {
	e, _ := testEngine(t)
	f := showForm(t, programForm, "ucu program", "-DrawnMenu") // it has a menu bar of the system or of its own
	user := startForm(t)
	bringFront(t, user.pid, user.window)
	fronts, stop := watchFront()
	defer stop()
	do := func(tool string, window uint32, args map[string]any) Result {
		t.Helper()
		raw, _ := json.Marshal(onWindow(f.pid, window, args))
		began := time.Now()
		r := e.Call("test", "test", tool, raw)
		t.Logf("%s %s: %v\n%s", tool, raw, time.Since(began).Round(time.Millisecond), r.Text)
		return r
	}
	box := func() (id uint32) {
		wins, _ := platform.Windows(f.pid)
		for _, w := range wins {
			if w.Title == "ucu message" {
				id = w.ID
			}
		}
		return id
	}
	for i, c := range []struct {
		target, answer string
		button         int
	}{{"Ask", "Cancel", 1}, {"Ask", "OK", 0}, {"Ask from the bar", "Cancel", 1}, {"Ask by a link", "OK", 0}, {"Ask when ticked", "Cancel", 1}} {
		began := time.Now()
		r := do("click", f.window, map[string]any{"target": c.target})
		if took := time.Since(began); r.IsError || took > 3*time.Second {
			t.Errorf("%s: the click took %v", c.target, took)
		}
		var message uint32
		if !within(3*time.Second, func() bool { message = box(); return message != 0 }) {
			t.Fatalf("%s: no message box", c.target)
		}
		var buttons []platform.Node
		if snap, err := platform.AXSnapshot(f.pid, message, 100, 0, 0); err != nil {
			t.Errorf("%s: the message box is not read: %v", c.target, err)
		} else {
			for _, n := range snap.Nodes {
				if n.Role == "AXButton" { // named in the system's language; the title bar's are not listed
					buttons = append(buttons, n)
				}
			}
		}
		if len(buttons) == 2 {
			do("click", message, map[string]any{"element": buttons[c.button].ID})
		} else {
			t.Errorf("%s: the message box has %d buttons: %+v", c.target, len(buttons), buttons)
			do("press_key", message, map[string]any{"key": "Escape"})
		}
		if !within(5*time.Second, func() bool { return len(f.holds().Answers) == i+1 }) {
			t.Fatalf("%s: the message box was not answered: %+v", c.target, f.holds())
		}
		time.Sleep(300 * time.Millisecond)
		if s := f.holds(); s.Asked != i+1 || len(buttons) == 2 && s.Answers[i] != c.answer {
			t.Errorf("%s: asked %d times in all, want %d; answers %q, want the last to be %s", c.target, s.Asked, i+1, s.Answers, c.answer)
		}
	}
	// The same from a menu the program draws itself.
	if r := do("list_menus", f.window, map[string]any{"path": "Tools"}); !strings.Contains(r.Text, "Ask from a menu") {
		t.Errorf("the menu's items are not listed")
	}
	do("invoke_menu", f.window, map[string]any{"path": "Tools > Ask from a menu"})
	var message uint32
	if !within(3*time.Second, func() bool { message = box(); return message != 0 }) {
		t.Errorf("the menu item opened no message box")
	} else if snap, err := platform.AXSnapshot(f.pid, message, 100, 0, 0); err != nil {
		t.Errorf("opened from a menu, the message box is not read: %v", err)
	} else {
		for _, n := range snap.Nodes {
			if n.Role == "AXButton" {
				do("click", message, map[string]any{"element": n.ID})
				break
			}
		}
	}
	if !within(5*time.Second, func() bool { return len(f.holds().Answers) == 6 }) || f.holds().Asked != 6 {
		t.Errorf("asked from a menu: %+v", f.holds())
	}
	// A field that is disabled takes nothing, and says so.
	for tool, args := range map[string]map[string]any{"type_text": {"target": "Closed", "text": "x"}, "set_value": {"target": "Closed", "value": "x"}} {
		if r := do(tool, f.window, args); !r.IsError || !strings.Contains(r.Text, "disabled") {
			t.Errorf("%s into a disabled field did not say so", tool)
		}
	}
	stop()
	neverInFront(t, *fronts, f.window)
}

// Tidying files in File Explorer as its tip says, in one program. It takes the clipboard.
func TestProgramTidiesUpFiles(t *testing.T) {
	e, call := testEngine(t)
	dir := filepath.Join(t.TempDir(), fmt.Sprintf("ucu-tidy-%d", time.Now().UnixNano()%1e6))
	// The other folder comes first: Return opened it after a click on the name of "ucu sorted".
	if err := os.MkdirAll(filepath.Join(dir, "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ucu one", "ucu two", "ucu three", "ucu keep"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	user := startForm(t)
	bringFront(t, user.pid, user.window)
	fronts, stop := watchFront()
	defer stop()
	path, _ := json.Marshal(filepath.ToSlash(dir))
	r := runProgram(e, "const a = open("+string(path)+`);
const at = a.windows().find(w => w.title.includes("ucu-tidy-"));
print("window " + a.app + " " + at.id);
a.manage("resize", {width: 1400, height: 1000});
const item = name => ({role: "row", name});
a.press("ctrl+shift+n"); a.type("ucu sorted"); a.press("Return");
a.waitFor(item("ucu sorted"));
const files = a.rows().filter(r => /^ucu (one|two|three)$/.test(r.name));
files.forEach((r, i) => a.click(r, i ? {modifiers: "ctrl"} : {}));
print("selected " + a.rows().filter(r => r.selected).map(r => r.name).sort().join(", "));
a.press("ctrl+x");
const written = a.elements().find(e => e.role === "textfield" && e.value === "ucu sorted");
print(written ? "clicked its name" : "this view shows no names");
a.click(written || item("ucu sorted")); a.press("Return"); a.waitGone(item("ucu keep"));
a.press("ctrl+v"); a.waitFor(item("ucu three"));
print("moved " + a.rows().map(r => r.name).filter(n => /^ucu /.test(n)).sort().join(", "));
a.press("alt+up"); a.waitFor(item("ucu keep"));
const left = a.rows().filter(r => /^ucu /.test(r.name));
a.click(left[0]); a.click(left[1], {modifiers: "shift"});
return "left " + left.map(r => r.name).sort().join(", ") + "; range " + a.rows().filter(r => r.selected).length;`)
	stop()
	t.Log(r.Text)
	var pid int
	var window uint32
	if _, at, ok := strings.Cut(r.Text, "window "); ok {
		_, _ = fmt.Sscan(at, &pid, &window)
	}
	if window != 0 {
		logTree(t, pid, window)
		brieflyInFront(t, *fronts, user.window, window)
		call("manage_window", map[string]any{"app": fmt.Sprint(pid), "window": fmt.Sprint(window), "action": "close"})
	}
	if r.IsError {
		t.Error("the program did not end well")
	}
	for _, part := range []string{"selected ucu one, ucu three, ucu two", "moved ucu one, ucu three, ucu two", "left ucu keep, ucu sorted; range 2"} {
		if !strings.Contains(r.Text, part) {
			t.Errorf("not in the result: %s", part)
		}
	}
	for _, name := range []string{"ucu one", "ucu two", "ucu three"} {
		if _, err := os.Stat(filepath.Join(dir, "ucu sorted", name)); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "ucu keep")); err != nil {
		t.Error(err)
	}
}

// An app read from its picture alone: a program clicks a point and types, and gets the
// picture back; asking for elements says what to use instead.
func TestProgramWritesInAChatByItsPicture(t *testing.T) {
	e, _ := testEngine(t)
	platform.SetQuietApps(QuietApps)
	t.Cleanup(func() { platform.SetQuietApps(nil) })
	dir := t.TempDir()
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	exe, events := filepath.Join(dir, "weixin.exe"), filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(exe, self, 0o755); err != nil {
		t.Fatal(err)
	}
	chat := exec.Command(exe, "chat-window", events)
	if err := chat.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = chat.Process.Kill(); _ = chat.Wait() })
	pid := chat.Process.Pid
	var win platform.Window
	if !within(20*time.Second, func() bool {
		wins, _ := platform.Windows(pid)
		for _, w := range wins {
			if w.Title == "聊天测试" {
				win = w
			}
		}
		return win.ID != 0
	}) {
		t.Fatal("the chat window did not open")
	}
	time.Sleep(time.Second)
	user := startForm(t)
	bringFront(t, user.pid, user.window)
	fronts, stop := watchFront()
	defer stop()
	x, y := NewView(win.X, win.Y, win.W, win.H).ToPixel(win.X+win.W*0.2, win.Y+win.H*0.8)
	r := runs(t, e, pid, win.ID, fmt.Sprintf(`
try { a.elements(); print("has elements"); } catch (e) { print("refused: " + e.message); }
a.click([%d, %d]); a.type("你好，program"); a.press("Return");`, x, y))
	if !strings.Contains(r.Text, "refused: ") || !strings.Contains(r.Text, "ocr()") || len(r.Images) == 0 {
		t.Errorf("%d pictures, and: %s", len(r.Images), r.Text)
	}
	sent := func() (messages []string) {
		f, err := os.Open(events)
		if err != nil {
			return nil
		}
		defer f.Close()
		for lines := bufio.NewScanner(f); lines.Scan(); {
			var l struct {
				Event  string
				Fields struct{ Message string }
			}
			if json.Unmarshal(lines.Bytes(), &l) == nil && l.Event == "sent" {
				messages = append(messages, l.Fields.Message)
			}
		}
		return messages
	}
	if !within(3*time.Second, func() bool { return slices.Equal(sent(), []string{"你好，program"}) }) {
		t.Errorf("sent: %q", sent())
	}
	stop()
	neverInFront(t, *fronts, win.ID)
}

// The process a program runs in shows no window and ends with UCU, also while it computes;
// its own limit would end it only after 10 s.
func TestProgramEndsWithUCU(t *testing.T) {
	ucu := exec.Command(os.Args[0], "busy-program")
	if err := ucu.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ucu.Process.Kill(); _ = ucu.Wait() }()
	worker := uint32(0)
	if !within(5*time.Second, func() bool { worker = childOf(uint32(ucu.Process.Pid)); return worker != 0 }) {
		t.Fatal("the program's process did not start")
	}
	time.Sleep(time.Second)
	if wins, _ := platform.Windows(int(worker)); len(wins) > 0 {
		t.Errorf("it shows %+v", wins)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, worker)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if err := ucu.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if state, _ := windows.WaitForSingleObject(h, 3000); state != windows.WAIT_OBJECT_0 {
		t.Error("the program's process goes on after UCU ended")
	}
}

func childOf(parent uint32) uint32 {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)
	p := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &p); err == nil; err = windows.Process32Next(snap, &p) {
		if p.ParentProcessID == parent && strings.EqualFold(windows.UTF16ToString(p.ExeFile[:]), filepath.Base(os.Args[0])) {
			return p.ProcessID
		}
	}
	return 0
}
