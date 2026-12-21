//go:build e2e

// End-to-end tests drive real apps through the built `ucu` binary while the user's own
// app stays in front. Ground truth comes from the fixtures themselves (state files and
// web events), never from ucu's own reports. Run with `make e2e`.
package e2e

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"ucu/internal/platform"
)

var (
	root, ucuBin, work string
	home               string  // UCU_HOME of the test daemon
	originX, originY   float64 // top-left of the area the fixtures are placed in
	events             = &eventLog{}
	webURL             string
	watchLog           string
)

func TestMain(m *testing.M) {
	wd, _ := os.Getwd() // go test runs a package's tests in its folder; built with -trimpath, they know no other path
	root = filepath.Clean(filepath.Join(wd, "../.."))
	ucuBin = filepath.Join(root, "bin", "ucu")
	if b := os.Getenv("UCU_E2E_BIN"); b != "" { // e.g. the installed UCU.app binary
		ucuBin = b
	}
	var err error
	if work, err = os.MkdirTemp("", "ucu-e2e-"); err != nil {
		panic(err)
	}
	originX, originY = pickArea()
	// A daemon and settings of its own: the user's daemon and approvals are untouched,
	// and agents may operate every app without prompts.
	home = filepath.Join(work, "home")
	_ = os.MkdirAll(home, 0o700)
	_ = os.WriteFile(filepath.Join(home, "config.json"), []byte(allowAll), 0o600)
	os.Setenv("UCU_HOME", home)
	os.Setenv("UCU_CLIENT", "e2e")
	os.Unsetenv("CLAUDE_CODE_SESSION_ID") // calls stay in the "cli" session when run from Claude Code
	srv := httptest.NewServer(events.handler(filepath.Join(root, "test/e2e/fixtures/web")))
	webURL = srv.URL + "/index.html"
	sweep := func() {
		runEnds()
		_ = exec.Command(ucuBin, "stop").Run()
		endProcesses(work + "/")
	}
	end := func() {
		sweep()
		srv.Close()
		_ = os.RemoveAll(work)
	}
	stopAtTimeLimit(sweep, end)
	stopOnSignal(sweep, end)

	watch := buildApp("UcuWatch", "watch.swift")
	watchLog = filepath.Join(work, "watch.jsonl")
	if err := exec.Command(filepath.Join(watch, "Contents/MacOS/UcuWatch"), watchLog).Start(); err != nil {
		panic(err)
	}

	code := m.Run()
	end()
	os.Exit(code)
}

// stopAtTimeLimit takes over go test's time limit: when it runs out, the test binary
// panics and exits at once, so no cleanup runs and fixtures, browsers and system dialogs
// stay on the user's screen. Here the suite is ended first.
func stopAtTimeLimit(sweep, end func()) {
	flag.Parse()
	f := flag.Lookup("test.timeout")
	if f == nil {
		return
	}
	limit, _ := time.ParseDuration(f.Value.String())
	_ = f.Value.Set("0")
	if limit <= 0 {
		return
	}
	time.AfterFunc(limit, func() {
		buf := make([]byte, 1<<20)
		buf = buf[:runtime.Stack(buf, true)]
		fmt.Fprintf(os.Stderr, "e2e: still running after %v; ending the suite\n%s\n", limit, buf)
		stop(sweep, end)
	})
}

// stopOnSignal ends the suite the same way when it is ended from outside (kill, Ctrl-C),
// which would otherwise leave every fixture it opened on the screen.
func stopOnSignal(sweep, end func()) {
	got := make(chan os.Signal, 1)
	signal.Notify(got, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		fmt.Fprintf(os.Stderr, "e2e: %v; ending the suite\n", <-got)
		stop(sweep, end)
	}()
}

// stop ends a suite whose tests are still running. What they were starting (an app being
// opened, a daemon a call brings up) shows a moment after the first sweep, so a second one
// follows.
func stop(sweep, end func()) {
	sweep()
	time.Sleep(3 * time.Second)
	end()
	os.Exit(2)
}

var (
	endsMu sync.Mutex
	ends   []func()
)

// atEnd undoes, when the test ends, a change the test made to the Mac outside the work
// folder (a dialog on screen, a keychain item, an app in ~/Applications). Should the suite
// stop on its time limit first, when cleanups do not run, it is undone then.
func atEnd(t *testing.T, undo func()) {
	once := sync.OnceFunc(undo)
	endsMu.Lock()
	ends = append(ends, once)
	endsMu.Unlock()
	t.Cleanup(once)
}

func runEnds() {
	endsMu.Lock()
	list := ends
	ends = nil
	endsMu.Unlock()
	for i := len(list) - 1; i >= 0; i-- {
		list[i]()
	}
}

// endProcesses ends every process whose command line holds match, a path of this run's
// own (the work folder, a browser profile in it), which nothing else on the Mac holds.
// Fixtures are built into the work folder, and every program the tests open gets a path
// in it, so nothing they start outlives the suite. A browser starts helpers as it goes, and
// one killed mid-start leaves some, so it looks twice.
func endProcesses(match string) {
	for i := 0; i < 2; i++ {
		if i > 0 {
			time.Sleep(time.Second)
		}
		out, _ := exec.Command("ps", "-axo", "pid=,command=").Output()
		for _, line := range strings.Split(string(out), "\n") {
			pid, command, _ := strings.Cut(strings.TrimSpace(line), " ")
			if n, err := strconv.Atoi(pid); err == nil && n != os.Getpid() && strings.Contains(command, match) {
				_ = syscall.Kill(n, syscall.SIGKILL)
			}
		}
	}
}

// pickArea prefers a secondary landscape display large enough for all fixtures, so the
// primary display where the user works stays clear. UCU_E2E_ORIGIN="x,y" overrides.
func pickArea() (float64, float64) {
	if v := os.Getenv("UCU_E2E_ORIGIN"); v != "" {
		var x, y float64
		fmt.Sscanf(v, "%f,%f", &x, &y)
		return x, y
	}
	screens, _ := platform.Screens()
	for i, s := range screens {
		if i > 0 && s.W >= 1400 && s.H >= 950 && s.W > s.H {
			return s.X + 10, s.Y + 40
		}
	}
	return screens[0].X + 10, screens[0].Y + 40
}

// buildApp gives this run a fixture app in the work folder. Builds are kept in the user's
// cache folder by the hash of what goes into them, so a fixture compiles once, not on every
// run; each run takes a copy, so every program the tests open has a path in the work folder
// (endProcesses) and a test may change its copy.
func buildApp(name, src string) string {
	app := filepath.Join(work, name+".app")
	if err := os.CopyFS(app, os.DirFS(cachedApp(name, src))); err != nil {
		panic(fmt.Sprintf("copy %s: %v", name, err))
	}
	return app
}

var swiftVersion = sync.OnceValue(func() []byte {
	out, err := exec.Command("swiftc", "--version").Output()
	if err != nil {
		panic(fmt.Sprintf("swiftc --version: %v", err))
	}
	return out
})

// cachedApp is the fixture compiled, with the window code they share, into a minimal app
// bundle. When UCU_E2E_FIXTURES_DIR holds a prebuilt <name>.app (e.g. built on the host
// for a headless VM without Xcode Command Line Tools), that copy is reused directly.
// Otherwise the build is cached in the user's cache folder by source hash.
func cachedApp(name, src string) string {
	if prebuiltDir := os.Getenv("UCU_E2E_FIXTURES_DIR"); prebuiltDir != "" {
		prebuilt := filepath.Join(prebuiltDir, name+".app")
		if info, err := os.Stat(prebuilt); err == nil && info.IsDir() {
			return prebuilt
		}
	}
	fixtures := filepath.Join(root, "test/e2e/fixtures")
	code, err1 := os.ReadFile(filepath.Join(fixtures, src))
	window, err2 := os.ReadFile(filepath.Join(fixtures, "window.swift"))
	if err := errors.Join(err1, err2); err != nil {
		panic(err)
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>%s</string><key>CFBundleIdentifier</key><string>local.ucu.e2e.%s</string>
<key>CFBundleName</key><string>%s</string><key>CFBundlePackageType</key><string>APPL</string>
<key>NSPrincipalClass</key><string>NSApplication</string>
<key>NSAppTransportSecurity</key><dict><key>NSAllowsLocalNetworking</key><true/></dict></dict></plist>`, name, strings.ToLower(name), name)
	h := sha256.New()
	for _, part := range [][]byte{swiftVersion(), code, window, []byte(plist)} {
		fmt.Fprintf(h, "%d\n", len(part))
		h.Write(part)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		panic(err)
	}
	dir := filepath.Join(cache, "ucu-e2e-fixtures")
	app := filepath.Join(dir, fmt.Sprintf("%s-%x.app", name, h.Sum(nil)[:8]))
	if _, err := os.Stat(app); err == nil {
		return app
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		panic(err)
	}
	tmp, err := os.MkdirTemp(dir, ".build-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(tmp)
	built := filepath.Join(tmp, name+".app")
	bin := filepath.Join(built, "Contents/MacOS")
	if err := errors.Join(os.MkdirAll(bin, 0o755), os.WriteFile(filepath.Join(tmp, "main.swift"), code, 0o644),
		os.WriteFile(filepath.Join(built, "Contents/Info.plist"), []byte(plist), 0o644)); err != nil {
		panic(err)
	}
	out, err := exec.Command("swiftc", "-O", filepath.Join(tmp, "main.swift"), filepath.Join(fixtures, "window.swift"),
		"-o", filepath.Join(bin, name)).CombinedOutput()
	if err != nil {
		panic(fmt.Sprintf("swiftc %s: %v\n%s", src, err, out))
	}
	_ = exec.Command("codesign", "-s", "-", "--force", built).Run()
	earlier, _ := filepath.Glob(filepath.Join(dir, name+"-*.app"))
	for _, e := range earlier {
		_ = os.RemoveAll(e)
	}
	if err := os.Rename(built, app); err != nil {
		if _, statErr := os.Stat(app); statErr != nil { // unless another run built it meanwhile
			panic(err)
		}
	}
	return app
}

// frontPID finds the pid in what lsappinfo prints: "pid"=123 once, and among much else
// pid = 123 on macOS 27.2 (2026-12-12).
var frontPID = regexp.MustCompile(`\bpid"?\s*=\s*"?(\d+)`)

// frontApp returns the pid and bundle path of the app in front, read fresh from
// LaunchServices (this process has no AppKit run loop to keep NSWorkspace current).
func frontApp() (int, string) {
	var m [][]byte
	var out []byte
	// No app is in front for a moment after the one that was has ended.
	for end := time.Now().Add(2 * time.Second); m == nil && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		asn, err := exec.Command("lsappinfo", "front").Output()
		if err != nil {
			panic(err)
		}
		out, _ = exec.Command("lsappinfo", "info", "-only", "pid", strings.TrimSpace(string(asn))).Output()
		m = frontPID.FindSubmatch(out)
	}
	if m == nil { // every check that the front stayed would pass, 0 being 0
		panic(fmt.Sprintf("lsappinfo tells no pid: %q", out))
	}
	pid, _ := strconv.Atoi(string(m[1]))
	apps, _ := platform.Apps()
	for _, a := range apps {
		if a.PID == pid {
			return pid, a.Path
		}
	}
	return pid, ""
}

// launch opens an app in the background and waits for its first window. Some apps
// (Chrome) activate themselves on launch; the user's app is then put back in front.
func launch(t *testing.T, appPath, procMatch string, args ...string) (int, platform.Window) {
	t.Helper()
	return launchEnv(t, nil, appPath, procMatch, args...)
}

// launchEnv is launch with environment variables for the app, as NAME=value.
func launchEnv(t *testing.T, env []string, appPath, procMatch string, args ...string) (int, platform.Window) {
	t.Helper()
	userPID, userPath := frontApp()
	defer func() {
		restore := func() {
			if pid, _ := frontApp(); pid != userPID && userPath != "" {
				_ = exec.Command("open", "-a", userPath).Run()
			}
		}
		restore()
		if strings.Contains(appPath, "Chrome") { // it can activate itself again a moment later
			time.Sleep(1500 * time.Millisecond)
			restore()
		}
	}()
	cmd := []string{"-g", "-n"}
	for _, e := range env {
		cmd = append(cmd, "--env", e)
	}
	cmd = append(append(cmd, appPath, "--args"), args...)
	if out, err := exec.Command("open", cmd...).CombinedOutput(); err != nil {
		t.Fatalf("open %s: %v %s", appPath, err, out)
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		out, _ := exec.Command("pgrep", "-n", "-f", procMatch).Output()
		if pid, err := strconv.Atoi(strings.TrimSpace(string(out))); err == nil {
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) }) // the app goes with its test
			for time.Now().Before(deadline) {
				wins, _ := platform.Windows(pid)
				for _, w := range wins {
					if w.Onscreen && w.W > 100 && w.H > 100 {
						time.Sleep(500 * time.Millisecond)
						return pid, w
					}
				}
				time.Sleep(200 * time.Millisecond)
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("%s did not show a window", appPath)
	return 0, platform.Window{}
}

// call runs `ucu call` and returns its output; failures are fatal unless allowed.
func call(t *testing.T, tool string, args map[string]any) string {
	t.Helper()
	b, _ := json.Marshal(args)
	out, err := exec.Command(ucuBin, "call", tool, string(b)).CombinedOutput()
	if err != nil {
		// Without an app list_windows answers with the titles of everything the user has open.
		var wins []byte
		if args["app"] != nil {
			app, _ := json.Marshal(map[string]any{"app": args["app"]})
			wins, _ = exec.Command(ucuBin, "call", "list_windows", string(app)).CombinedOutput()
		}
		t.Fatalf("ucu call %s %s: %v\n%s\n%s", tool, b, err, out, wins)
	}
	return string(out)
}

type element struct {
	ID          int
	Role, Label string
	X, Y        int
}

var elementLine = regexp.MustCompile(`^\s*(\d+) (\S+)(?: "((?:[^"\\]|\\.)*)")?(?: = "(?:[^"\\]|\\.)*")? @(-?\d+),(-?\d+)`)

type state struct {
	text     string
	elements []element
}

func parseState(text string) state {
	s := state{text: text}
	for _, line := range strings.Split(text, "\n") {
		m := elementLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		id, _ := strconv.Atoi(m[1])
		x, _ := strconv.Atoi(m[4])
		y, _ := strconv.Atoi(m[5])
		s.elements = append(s.elements, element{ID: id, Role: m[2], Label: m[3], X: x, Y: y})
	}
	return s
}

func getState(t *testing.T, app string) state {
	t.Helper()
	return parseState(call(t, "get_app_state", map[string]any{"app": app}))
}

func (s state) find(t *testing.T, role, label string) element {
	t.Helper()
	for _, e := range s.elements {
		if e.Role == role && e.Label == label {
			return e
		}
	}
	t.Fatalf("no %s %q in state:\n%s", role, label, s.text)
	return element{}
}

// eventually polls cond for up to 3 s.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func readJSON(path string) map[string]any {
	var m map[string]any
	b, _ := os.ReadFile(path)
	_ = json.Unmarshal(b, &m)
	return m
}

// eventLog collects what the web fixture reports.
type eventLog struct {
	mu   sync.Mutex
	list []map[string]any
}

func (l *eventLog) handler(dir string) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.Dir(dir)))
	mux.Handle("/pages/", http.StripPrefix("/pages/", http.FileServer(http.Dir(filepath.Join(root, "test/pages")))))
	mux.HandleFunc("/log", func(w http.ResponseWriter, r *http.Request) {
		var ev map[string]any
		body, _ := io.ReadAll(r.Body)
		if json.Unmarshal(body, &ev) == nil {
			l.mu.Lock()
			l.list = append(l.list, ev)
			l.mu.Unlock()
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func (l *eventLog) find(host, typ string, match func(map[string]any) bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, ev := range l.list {
		if ev["host"] == host && ev["type"] == typ && ev["trusted"] == true && (match == nil || match(ev)) {
			return true
		}
	}
	return false
}

// values lists a field of a page's events of one type, oldest first: what a page got,
// for a failure to show.
func (l *eventLog) values(host, typ, key string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, ev := range l.list {
		if ev["host"] == host && ev["type"] == typ {
			out = append(out, fmt.Sprintf("%v (trusted %v)", ev[key], ev["trusted"]))
		}
	}
	return out
}

func (l *eventLog) count(host, typ string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, ev := range l.list {
		if ev["host"] == host && ev["type"] == typ {
			n++
		}
	}
	return n
}

var (
	translations     []map[string]string
	translationsOnce sync.Once
)

// uiTexts is a text of UCU's interface in English and in each of its translations: the
// daemon under test speaks the user's language when it runs from UCU.app (UCU_E2E_BIN).
func uiTexts(text string) []string {
	translationsOnce.Do(func() {
		files, _ := filepath.Glob(filepath.Join(root, "packaging/l10n/*.lproj/Localizable.strings"))
		for _, f := range files {
			out, err := exec.Command("plutil", "-convert", "json", "-o", "-", f).Output()
			var table map[string]string
			if err == nil && json.Unmarshal(out, &table) == nil {
				translations = append(translations, table)
			}
		}
	})
	texts := []string{text}
	for _, table := range translations {
		if v, ok := table[text]; ok {
			texts = append(texts, v)
		}
	}
	return texts
}

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

// needsFocus skips tests that take the keyboard from whoever uses the Mac: foreground
// mode, open menus, new browser tabs, and launching Chrome (it activates itself).
func needsFocus(t *testing.T) {
	t.Helper()
	if os.Getenv("UCU_E2E_FOCUS") != "1" {
		t.Skip("takes focus from the user; run with UCU_E2E_FOCUS=1 while nobody uses the Mac")
	}
}

// assertUndisturbed checks the watcher log since `since`: no fixture became the active
// app or took keyboard focus, no fixture window rose above the user's front window, the
// input source, clipboard and active Space never changed, and the real pointer never
// jumped to a point ucu targeted. Under UCU_E2E_STRICT_SENTINEL=1 (isolated VM/unattended
// runs), it also enforces <= 1 px real pointer drift from the starting position and zero
// unexpected popup windows on the user's frontmost app.
func assertUndisturbed(t *testing.T, since time.Time, pids []int, targets [][2]float64) {
	t.Helper()
	b, err := os.ReadFile(watchLog)
	if err != nil {
		t.Fatalf("watch log: %v", err)
	}
	strict := os.Getenv("UCU_E2E_STRICT_SENTINEL") == "1"
	isFixture := map[int]bool{}
	for _, p := range pids {
		isFixture[p] = true
	}
	// The daemon draws the cursor overlay; it must never become active or rise above the user.
	for _, p := range daemonPIDs() {
		isFixture[p] = true
	}
	sinceSec := float64(since.UnixNano()) / 1e9
	var hasStartMouse bool
	var startX, startY float64
	for _, line := range strings.Split(string(b), "\n") {
		var ev struct {
			Ev      string  `json:"ev"`
			T       float64 `json:"t"`
			PID     int     `json:"pid"`
			WID     int     `json:"wid"`
			OverPID int     `json:"over_pid"`
			ID      string  `json:"id"`
			Owner   string  `json:"owner"`
			Title   string  `json:"title"`
			X, Y    float64
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if ev.T < sinceSec {
			if ev.Ev == "start" || ev.Ev == "mouse" {
				hasStartMouse, startX, startY = true, ev.X, ev.Y
			}
			continue
		}
		switch ev.Ev {
		case "activate":
			if isFixture[ev.PID] {
				t.Errorf("fixture pid %d became the active app", ev.PID)
			}
		case "focus":
			if isFixture[ev.PID] {
				t.Errorf("fixture pid %d (%s) took keyboard focus", ev.PID, procName(ev.PID))
			}
		case "zorder":
			if isFixture[ev.PID] && !isFixture[ev.OverPID] {
				t.Errorf("fixture pid %d raised window %d above user app pid %d", ev.PID, ev.WID, ev.OverPID)
			}
		case "input_source":
			t.Errorf("the selected input source changed to %s", ev.ID)
		case "clipboard":
			t.Errorf("the system clipboard changed during background automation")
		case "space":
			t.Errorf("the active desktop Space switched during background automation")
		case "user_popup":
			if strict && !isFixture[ev.PID] {
				t.Errorf("unexpected popup window %d appeared on user app pid %d (owner=%q title=%q)", ev.WID, ev.PID, ev.Owner, ev.Title)
			}
		case "mouse":
			if strict && hasStartMouse && math.Hypot(ev.X-startX, ev.Y-startY) > 1.0 {
				t.Errorf("real pointer drifted %.1f px (from %.0f,%.0f to %.0f,%.0f) under strict sentinel",
					math.Hypot(ev.X-startX, ev.Y-startY), startX, startY, ev.X, ev.Y)
			}
			for _, p := range targets {
				if math.Hypot(ev.X-p[0], ev.Y-p[1]) < 3 {
					t.Errorf("real pointer moved to a targeted point (%.0f,%.0f)", p[0], p[1])
				}
			}
		}
	}
}

// toGlobal converts a state's screenshot pixel back to global points for the pointer check.
func toGlobal(w platform.Window, s state, x, y int) [2]float64 {
	pw, _ := pixelSize(s)
	scale := float64(pw) / w.W
	return [2]float64{w.X + float64(x)/scale, w.Y + float64(y)/scale}
}

// daemonPIDs are the processes of the daemon under test.
func daemonPIDs() []int {
	out, _ := exec.Command("pgrep", "-f", ucuBin+" daemon").Output()
	var pids []int
	for _, f := range strings.Fields(string(out)) {
		if p, err := strconv.Atoi(f); err == nil {
			pids = append(pids, p)
		}
	}
	return pids
}

// pixelSize is the size of a state's screenshot ("… 920x760 px.").
func pixelSize(s state) (int, int) {
	var w, h int
	if i := strings.Index(s.text, " px."); i > 0 {
		fields := strings.Fields(s.text[:i])
		fmt.Sscanf(fields[len(fields)-1], "%dx%d", &w, &h)
	}
	return w, h
}

func procName(pid int) string {
	out, _ := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	return strings.TrimSpace(string(out))
}
