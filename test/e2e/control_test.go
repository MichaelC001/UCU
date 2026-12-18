//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"ucu/internal/identity"
)

// allowAll is the test daemon's settings: no prompts unless a test replaces them.
const allowAll = `{"allow":["*"]}`

// callAs runs a tool as another client in a session of its own, so the approval prompt applies.
func callAs(client, session, tool string, args map[string]any) (string, bool) {
	b, _ := jsonMarshal(args)
	cmd := exec.Command(ucuBin, "call", tool, string(b))
	cmd.Env = append(os.Environ(), "UCU_CLIENT="+client, "UCU_SESSION="+session)
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

// answer presses a button on the test daemon's prompt panel and returns the panel's text.
// The button is named in English and found in whichever language the panel shows.
func answer(t *testing.T, button string) string {
	t.Helper()
	var pid int
	var err error
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		var b []byte
		if b, err = os.ReadFile(filepath.Join(home, "ucu.lock")); err == nil {
			// ucu.lock is kept on disk after `ucu stop`, so skip a stale PID left by an
			// earlier test's stopped daemon and wait until the new daemon is actually running.
			if p, perr := strconv.Atoi(strings.TrimSpace(string(b))); perr == nil && p > 0 && syscall.Kill(p, 0) == nil {
				pid = p
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon pid: %v", err)
		}
	}
	press := filepath.Join(fixtureApp("UcuPress", "press.swift"), "Contents/MacOS/UcuPress")
	titles := strings.Join(uiTexts(button), "|")
	out, err := exec.Command(press, strconv.Itoa(pid), titles, strings.Join(uiTexts("More Options"), "|"), "15").CombinedOutput()
	if err != nil {
		t.Fatalf("pressing %q on the prompt: %v %s", button, err, out)
	}
	return string(out)
}

type callResult struct {
	out string
	ok  bool
}

func async(f func() (string, bool)) <-chan callResult {
	ch := make(chan callResult, 1)
	go func() { out, ok := f(); ch <- callResult{out, ok} }()
	return ch
}

func TestApproval(t *testing.T) {
	_, pid, _ := launchNotes(t)
	since := time.Now()
	state := map[string]any{"app": strconv.Itoa(pid), "screenshot": false}
	cfgPath := filepath.Join(home, "config.json")
	reset := func() { _ = os.WriteFile(cfgPath, []byte("{}"), 0o600) } // the daemon reads it on every call
	reset()
	t.Cleanup(func() { _ = os.WriteFile(cfgPath, []byte(allowAll), 0o600) })
	quick := func(client, session string) (string, bool) { // must not wait for a prompt
		start := time.Now()
		out, ok := callAs(client, session, "get_app_state", state)
		if time.Since(start) > 5*time.Second {
			t.Fatalf("%s prompted: %s", client, out)
		}
		return out, ok
	}

	res := async(func() (string, bool) { return callAs("approval-deny", "s1", "get_app_state", state) })
	if text := answer(t, "Don’t Allow"); !strings.Contains(text, "approval-deny") || !strings.Contains(text, "EvalNotes") {
		t.Errorf("prompt text:\n%s", text)
	}
	if r := <-res; r.ok || !strings.Contains(r.out, "declined") {
		t.Fatalf("declined call: %s", r.out)
	}
	if out, ok := quick("approval-deny", "s1"); ok || !strings.Contains(out, "declined") {
		t.Fatalf("a declined app must not be asked again in the session: %s", out)
	}

	res = async(func() (string, bool) { return callAs("approval-always", "s2", "get_app_state", state) })
	answer(t, "Always Allow")
	if r := <-res; !r.ok {
		t.Fatalf("allowed call: %s", r.out)
	}
	if allow := fmt.Sprint(readJSON(cfgPath)["allow"]); allow != "[local.ucu.e2e.evalnotes]" {
		t.Fatalf("approval not saved: %s", allow)
	}
	if out, ok := quick("approval-other", "s3"); !ok {
		t.Fatalf("an always-allowed app must be allowed for every agent: %s", out)
	}

	reset()
	res = async(func() (string, bool) { return callAs("approval-never", "s4", "get_app_state", state) })
	answer(t, "Always Deny")
	if r := <-res; r.ok || !strings.Contains(r.out, "does not let agents") {
		t.Fatalf("always-denied call: %s", r.out)
	}
	if out, ok := quick("approval-other", "s5"); ok || !strings.Contains(out, "does not let agents") {
		t.Fatalf("an always-denied app must be denied for every agent: %s", out)
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}

// Asked which windows are open, an agent has the user asked once for all titles, and not at
// all for their number. The consent covers titles only, and none of an app the user denied.
func TestWindowTitles(t *testing.T) {
	_, notes, _ := launchNotes(t)
	_, calc, _ := launchCalc(t, originX+480, originY)
	since := time.Now()
	cfgPath := filepath.Join(home, "config.json")
	_ = os.WriteFile(cfgPath, []byte(`{"deny":["local.ucu.e2e.evalcalc"]}`), 0o600)
	t.Cleanup(func() { _ = os.WriteFile(cfgPath, []byte(allowAll), 0o600) })
	// The lists hold the user's own windows too, so a failure shows only the fixtures' lines.
	ours := func(list string) string {
		var out []string
		for _, l := range strings.Split(list, "\n") {
			if strings.Contains(l, "Eval") {
				out = append(out, l)
			}
		}
		return strings.Join(out, "\n")
	}
	notesLine := fmt.Sprintf("EvalNotes (local.ucu.e2e.evalnotes, pid %d): 1 window", notes)
	calcLine := fmt.Sprintf("EvalCalc (local.ucu.e2e.evalcalc, pid %d): 1 window", calc)

	start := time.Now()
	out, ok := callAs("titles", "t1", "list_apps", nil)
	if !ok || time.Since(start) > 5*time.Second {
		t.Fatalf("list_apps prompted or failed after %v", time.Since(start))
	}
	if got := ours(out); got != calcLine+"\n"+notesLine {
		t.Errorf("list_apps:\n%s", got)
	}

	res := async(func() (string, bool) { return callAs("titles", "t1", "list_windows", nil) })
	if text := answer(t, "Allow for This Session"); !hasText(text, "If you allow it, it can see which windows each app has open, but not what is in them.") {
		t.Errorf("prompt text:\n%s", text)
	}
	r := <-res
	got := strings.Split(ours(r.out), "\n")
	if !r.ok || len(got) != 3 || got[0] != calcLine+", titles withheld: the user does not let agents use this app" ||
		got[1] != notesLine || !strings.HasSuffix(got[2], `"EvalNotes" visible`) {
		t.Errorf("list_windows: %v\n%s", r.ok, strings.Join(got, "\n"))
	}

	res = async(func() (string, bool) {
		return callAs("titles", "t1", "get_app_state", map[string]any{"app": strconv.Itoa(notes), "screenshot": false})
	})
	answer(t, "Don’t Allow")
	if r := <-res; r.ok || !strings.Contains(r.out, "declined") {
		t.Errorf("reading an app after consent to the titles: %v", r.ok)
	}
	assertUndisturbed(t, since, []int{notes, calc}, nil)
}

// A connected program sees who asks, and its answer counts; the Mac's panel closes with it.
func TestRelayAnswer(t *testing.T) {
	os.Setenv("UCU_CALL_WAIT", "5s") // how long a call nobody answers waits, 45 s by default
	restartDaemon(t)
	t.Cleanup(func() {
		os.Unsetenv("UCU_CALL_WAIT")
		restartDaemon(t)
	})
	_, pid, _ := launchNotes(t)
	state := map[string]any{"app": strconv.Itoa(pid), "screenshot": false}
	cfgPath := filepath.Join(home, "config.json")
	_ = os.WriteFile(cfgPath, []byte("{}"), 0o600)
	t.Cleanup(func() { _ = os.WriteFile(cfgPath, []byte(allowAll), 0o600) })
	p := newRelay(t)
	if snap := p.next(t); snap.Type != "snapshot" {
		t.Fatalf("first event: %+v", snap)
	}

	os.Setenv("UCU_TEST_TAG", "conversation-1")
	defer os.Unsetenv("UCU_TEST_TAG")
	res := async(func() (string, bool) { return callAs("relay-agent", "p1", "get_app_state", state) })
	ev := p.nextOf(t, "request.opened")
	if ev.Request.Kind != "app_access" || ev.Request.Origin.Env["UCU_TEST_TAG"] != "conversation-1" ||
		!strings.Contains(ev.Request.Title, "relay-agent") || len(ev.Request.Actions) != 4 {
		t.Fatalf("opened: %+v", ev.Request)
	}
	if r := p.answer(t, ev.Request.ID, "no-such-button", ""); r.Error != "invalid" {
		t.Fatalf("an unknown button: %+v", r)
	}
	if r := p.answer(t, ev.Request.ID, "allow_always", ""); !r.OK {
		t.Fatalf("the answer: %+v", r)
	}
	if closed := p.nextOf(t, "request.closed"); closed.ID != ev.Request.ID || closed.Reason != "answered" || closed.Action != "allow_always" || !*closed.CallWaiting {
		t.Fatalf("closed: %+v", closed)
	}
	if r := <-res; !r.ok {
		t.Fatalf("the call after the answer: %s", r.out)
	}
	if allow := fmt.Sprint(readJSON(cfgPath)["allow"]); allow != "[local.ucu.e2e.evalnotes]" {
		t.Fatalf("not saved: %s", allow)
	}

	// Nobody answers yet: the call returns, and the answer waits for its next call.
	_ = os.WriteFile(cfgPath, []byte("{}"), 0o600)
	start := time.Now()
	out, ok := callAs("relay-agent", "p3", "get_app_state", state)
	if ok || !strings.Contains(out, "waiting for the user") || time.Since(start) > time.Minute {
		t.Fatalf("a call nobody answers: %v %s", time.Since(start), out)
	}
	ev = p.nextOf(t, "request.opened")
	if r := p.answer(t, ev.Request.ID, "allow_session", ""); !r.OK {
		t.Fatalf("the late answer: %+v", r)
	}
	if closed := p.nextOf(t, "request.closed"); closed.Action != "allow_session" || *closed.CallWaiting {
		t.Fatalf("nobody was waiting for the late answer: %+v", closed)
	}
	if out, ok := callAs("relay-agent", "p3", "get_app_state", state); !ok {
		t.Fatalf("the next call after the answer: %s", out)
	}
}

// Answered on the Mac: the connected program hears it is over.
func TestRelayHearsMacAnswer(t *testing.T) {
	_, pid, _ := launchNotes(t)
	state := map[string]any{"app": strconv.Itoa(pid), "screenshot": false}
	cfgPath := filepath.Join(home, "config.json")
	_ = os.WriteFile(cfgPath, []byte("{}"), 0o600)
	t.Cleanup(func() { _ = os.WriteFile(cfgPath, []byte(allowAll), 0o600) })
	p := newRelay(t)
	p.nextOf(t, "snapshot")
	res := async(func() (string, bool) { return callAs("relay-agent", "p2", "get_app_state", state) })
	p.nextOf(t, "request.opened")
	answer(t, "Don’t Allow")
	if closed := p.nextOf(t, "request.closed"); closed.Reason != "answered_on_mac" || closed.Action != "deny" || !*closed.CallWaiting {
		t.Fatalf("closed: %+v", closed)
	}
	if r := <-res; r.ok || !strings.Contains(r.out, "declined") {
		t.Fatalf("declined on the Mac: %s", r.out)
	}
}

// A step handed to the user can be cancelled from outside; Done stays at the Mac.
func TestRelayHandOff(t *testing.T) {
	p := newRelay(t)
	p.nextOf(t, "snapshot")
	res := async(func() (string, bool) {
		return callMaybe(t, "ask_user", map[string]any{"message": "请在测试窗口输入密码"})
	})
	req := p.nextOf(t, "request.opened").Request
	if req.Kind != "ask_user" || len(req.Actions) != 1 || !hasText(req.Body, "This step has to be done on the Mac.") {
		t.Fatalf("opened: %+v", req)
	}
	if r := p.answer(t, req.ID, req.action(t, "cancel"), ""); !r.OK {
		t.Fatalf("cancel: %+v", r)
	}
	if closed := p.nextOf(t, "request.closed"); closed.Action != "cancel" || !*closed.CallWaiting {
		t.Fatalf("closed: %+v", closed)
	}
	if r := <-res; r.ok || !strings.Contains(r.out, "cancelled") {
		t.Fatalf("after cancelling: %s", r.out)
	}
}

func TestConfirmAndHandOff(t *testing.T) {
	// Pre-build UcuPress before starting the 2-second countdown banner so cold swiftc
	// compilation does not outlast the countdown when TestConfirmAndHandOff runs first.
	fixtureApp("UcuPress", "press.swift")
	statePath, pid, _ := launchNotes(t)
	since := time.Now()
	app := strconv.Itoa(pid)
	del := map[string]any{"app": app, "path": "Fixture > Delete Item", "screenshot": false}

	res := async(func() (string, bool) { return callMaybe(t, "invoke_menu", del) })
	if text := answer(t, "Cancel"); !strings.Contains(text, "Delete Item") {
		t.Errorf("confirmation text:\n%s", text)
	}
	if r := <-res; r.ok || !strings.Contains(r.out, "cancelled") {
		t.Fatalf("cancelled action: %s", r.out)
	}
	if v := readJSON(statePath)["count"]; v != float64(0) {
		t.Fatalf("a cancelled action ran: count=%v", v)
	}
	start := time.Now()
	call(t, "invoke_menu", del) // nobody answers: it runs when the countdown ends
	if time.Since(start) < 2*time.Second {
		t.Errorf("risky action ran before the countdown ended")
	}
	eventually(t, "action after countdown", eq(statePath, "count", -1))

	res = async(func() (string, bool) {
		return callMaybe(t, "ask_user", map[string]any{"app": app, "message": "请在测试窗口输入密码", "screenshot": false})
	})
	if text := answer(t, "Done"); !strings.Contains(text, "请在测试窗口输入密码") {
		t.Errorf("hand-off text:\n%s", text)
	}
	if r := <-res; !r.ok || !strings.Contains(r.out, "The user finished") {
		t.Fatalf("hand-off: %s", r.out)
	}

	if out, err := exec.Command(ucuBin, "pause").CombinedOutput(); err != nil {
		t.Fatalf("pause: %v %s", err, out)
	}
	out, ok := callMaybe(t, "get_app_state", map[string]any{"app": app, "screenshot": false})
	_ = exec.Command(ucuBin, "resume").Run()
	if ok || !strings.Contains(out, "paused by the user") {
		t.Fatalf("call while paused: %s", out)
	}
	call(t, "get_app_state", map[string]any{"app": app, "screenshot": false})
	assertUndisturbed(t, since, []int{pid}, nil)
}

// The pause shortcut takes real key presses, so the fixture is brought forward for them.
func TestPauseShortcut(t *testing.T) {
	needsFocus(t)
	_, pid, _ := launchNotes(t)
	app := strconv.Itoa(pid)
	call(t, "get_app_state", map[string]any{"app": app, "screenshot": false}) // daemon running
	userPID, userPath := frontApp()
	atEnd(t, func() { // the user's own UCU heard the keys too
		_ = exec.Command(ucuBin, "resume").Run()
		resumeUsersUCU()
	})
	esc := filepath.Join(fixtureApp("UcuEsc", "esc.swift"), "Contents/MacOS/UcuEsc")
	if out, err := exec.Command(esc).CombinedOutput(); err != nil {
		t.Fatalf("esc: %v %s", err, out)
	}
	if now, _ := frontApp(); now != userPID && userPath != "" {
		_ = exec.Command("open", "-a", userPath).Run()
	}
	out, ok := callMaybe(t, "get_app_state", map[string]any{"app": app, "screenshot": false})
	if ok || !strings.Contains(out, "paused by the user") {
		t.Fatalf("Escape three times did not pause agents: %s", out)
	}
}

// Calls on different apps run in parallel; calls on one app take turns.
func TestParallel(t *testing.T) {
	_, notes, _ := launchNotes(t)
	_, calc, _ := launchCalc(t, originX+480, originY)
	held := async(func() (string, bool) { // the countdown keeps the notes app busy for 2 s
		return callMaybe(t, "invoke_menu", map[string]any{"app": strconv.Itoa(notes), "path": "Fixture > Delete Item", "screenshot": false})
	})
	time.Sleep(500 * time.Millisecond)
	start := time.Now()
	call(t, "get_app_state", map[string]any{"app": strconv.Itoa(calc), "screenshot": false})
	other := time.Since(start)
	start = time.Now()
	call(t, "get_app_state", map[string]any{"app": strconv.Itoa(notes), "screenshot": false})
	same := time.Since(start)
	if r := <-held; !r.ok {
		t.Fatalf("held call: %s", r.out)
	}
	if other > 1200*time.Millisecond {
		t.Errorf("a call on another app waited %v for the busy app", other)
	}
	if same < 700*time.Millisecond {
		t.Errorf("a call on the busy app did not wait its turn (%v)", same)
	}
}

// resumeUsersUCU: the user's own UCU (if installed and running) also heard the shortcut.
// It is resumed through the exact running daemon's binary so it matches that daemon
// without replacing it, even when the user installed UCU.app without linking the CLI.
func resumeUsersUCU() {
	home, _ := os.UserHomeDir()
	config, _ := os.UserConfigDir()
	dir := filepath.Join(config, identity.BundleID)
	if _, err := os.Stat(filepath.Join(dir, "ucu.sock")); err != nil {
		return
	}
	var bin string
	if b, err := os.ReadFile(filepath.Join(dir, "ucu.lock")); err == nil {
		if pid := strings.TrimSpace(string(b)); pid != "" {
			if out, err := exec.Command("ps", "-p", pid, "-o", "comm=").Output(); err == nil {
				if p := strings.TrimSpace(string(out)); p != "" {
					if _, err := os.Stat(p); err == nil {
						bin = p
					}
				}
			}
		}
	}
	if bin == "" {
		for _, cand := range []string{
			"/Applications/UCU.app/Contents/MacOS/ucu",
			filepath.Join(home, "Applications", "UCU.app", "Contents", "MacOS", "ucu"),
			filepath.Join(home, ".local", "bin", identity.Command),
		} {
			if _, err := os.Stat(cand); err == nil {
				bin = cand
				break
			}
		}
	}
	if bin == "" {
		return
	}
	cmd := exec.Command(bin, "resume")
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "UCU_HOME=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	_ = cmd.Run()
}
