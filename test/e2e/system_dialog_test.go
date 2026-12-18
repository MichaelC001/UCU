//go:build e2e

package e2e

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"ucu/internal/identity"
	"ucu/internal/platform"
)

// restartDaemon gives the next daemon the environment set by the test.
func restartDaemon(t *testing.T) {
	t.Helper()
	if out, err := exec.Command(ucuBin, "stop").CombinedOutput(); err != nil {
		t.Fatalf("stop: %v %s", err, out)
	}
}

// vaultItems names the keychain items of the test daemon's rules.
func vaultItems() []string {
	return []string{identity.KeychainItem("rules", home), identity.KeychainItem("password", home)}
}

func forgetVault(t *testing.T) {
	atEnd(t, func() {
		for _, item := range vaultItems() {
			_ = exec.Command("security", "delete-generic-password", "-s", item, "-a", "ucu").Run()
		}
	})
}

// startDialog runs a program that brings up one of the system's own dialogs, with tag as
// its UCU_TEST_TAG, in a process group of its own. Ending the group ends the dialog's
// requester, which closes the dialog; that happens when the test ends, so a test that
// stops midway leaves no dialog on the screen.
func startDialog(t *testing.T, tag, name string, args ...string) <-chan callResult {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "UCU_TEST_TAG="+tag)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	res := make(chan callResult, 1)
	exited := make(chan struct{})
	go func() {
		err := cmd.Wait()
		res <- callResult{out.String(), err == nil}
		close(exited)
	}()
	atEnd(t, func() {
		select {
		case <-exited:
		default:
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-exited
		}
	})
	return res
}

// standIn is a running stand-in dialog; exited closes when it has ended.
type standIn struct {
	cmd    *exec.Cmd
	exited chan struct{}
}

func (d *standIn) close() {
	_ = d.cmd.Process.Kill()
	<-d.exited
}

// passDialog shows the stand-in for a system password dialog; it takes a known password.
func passDialog(t *testing.T, password, result string, env ...string) *standIn {
	t.Helper()
	bin := filepath.Join(fixtureApp("UcuPassDialog", "passdialog.swift"), "Contents/MacOS/UcuPassDialog")
	_ = os.Remove(result)
	d := &standIn{cmd: exec.Command(bin, password, result), exited: make(chan struct{})}
	d.cmd.Env = append(append(os.Environ(), "UCU_TEST_TAG=conversation-9"), env...)
	if err := d.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = d.cmd.Wait(); close(d.exited) }()
	t.Cleanup(d.close)
	return d
}

func useStandIn(t *testing.T) {
	t.Helper()
	forgetVault(t)
	restartDaemon(t)
	os.Setenv("UCU_SYSTEM_DIALOG_OWNERS", "UcuPassDialog")
	t.Cleanup(func() {
		os.Unsetenv("UCU_SYSTEM_DIALOG_OWNERS")
		restartDaemon(t)
	})
}

func endedAs(t *testing.T, result, want string) {
	t.Helper()
	eventually(t, "dialog "+want, func() bool {
		b, _ := os.ReadFile(result)
		return string(b) == want
	})
}

// The whole way, with a dialog that takes a known password: a wrong one is refused and
// not kept, "always" keeps the right one, the next dialog fills itself and says so, and a
// password that stopped working is dropped and the user asked again.
func TestSystemDialogStandIn(t *testing.T) {
	useStandIn(t)
	result := filepath.Join(work, "pass-result")
	p := newRelay(t)
	p.nextOf(t, "snapshot")

	passDialog(t, "right", result)
	ev := p.nextOf(t, "request.opened")
	req := ev.Request
	if req.Kind != "system_password" || req.Origin.Env["UCU_TEST_TAG"] != "conversation-9" || !strings.Contains(req.Title, "想要进行更改") {
		t.Fatalf("opened: %+v", req)
	}
	if r := p.send(t, map[string]any{"screenshot": req.ID}); !r.OK || len(r.PNG) < 1000 {
		t.Fatalf("screenshot: ok=%v %d bytes, error %q", r.OK, len(r.PNG), r.Error)
	}
	if r := p.answer(t, req.ID, req.action(t, "always"), ""); r.Error != "invalid" {
		t.Fatalf("no password given: %+v", r)
	}
	if r := p.answer(t, req.ID, req.action(t, "always"), "wrong"); !r.OK {
		t.Fatalf("wrong password: %+v", r)
	}
	up := p.refused(t)
	if r := p.answer(t, req.ID, up.action(t, "always"), "right"); !r.OK {
		t.Fatalf("right password: %+v", r)
	}
	endedAs(t, result, "accepted")
	if closed := p.nextOf(t, "request.closed"); closed.Reason != "answered" || closed.Action != "always" {
		t.Fatalf("closed: %+v", closed)
	}

	// Now it fills by itself and tells.
	passDialog(t, "right", result)
	if auto := p.nextOf(t, "request.auto"); auto.Rule != "UcuPassDialog" {
		t.Fatalf("auto: %+v", auto)
	}
	endedAs(t, result, "accepted")

	// The password changed: refused once, the rule is gone and the user is asked.
	passDialog(t, "changed", result)
	ev = p.nextOf(t, "request.opened")
	if !ev.Request.PasswordRejected {
		t.Fatalf("after the rule failed: %+v", ev.Request)
	}
	if r := p.answer(t, ev.Request.ID, ev.Request.action(t, "cancel"), ""); !r.OK {
		t.Fatalf("cancel: %+v", r)
	}
	endedAs(t, result, "cancelled")
	p.nextOf(t, "request.closed")

	passDialog(t, "right", result)
	ev = p.nextOf(t, "request.opened")
	if ev.Request.PasswordRejected {
		t.Fatalf("the rule should be gone: %+v", ev.Request)
	}
	for _, item := range vaultItems() { // with the last rule, nothing is left in the keychain
		if exec.Command("security", "find-generic-password", "-s", item, "-a", "ucu").Run() == nil {
			t.Errorf("%s is still in the keychain", item)
		}
	}
	if r := p.answer(t, ev.Request.ID, ev.Request.passwordAction(t), "right"); !r.OK {
		t.Fatalf("answer: %+v", r)
	}
	endedAs(t, result, "accepted")
}

// A dialog that answers nothing for a while after a password it refused, as on a Mac that is
// very busy, was taken for gone: UCU said it had filled it, and the user was not asked or not
// told that the password was refused (2026-12-13). The password is tried once only: more
// wrong ones could lock the account.
func TestSystemDialogStuck(t *testing.T) {
	useStandIn(t)
	result := filepath.Join(work, "stuck-result")
	p := newRelay(t)
	p.nextOf(t, "snapshot")
	passDialog(t, "right", result)
	req := p.nextOf(t, "request.opened").Request
	if r := p.answer(t, req.ID, req.action(t, "always"), "right"); !r.OK {
		t.Fatalf("right password: %+v", r)
	}
	endedAs(t, result, "accepted")
	p.nextOf(t, "request.closed")

	passDialog(t, "changed", result, "UCU_TEST_STUCK=8")
	if ev := p.nextOf(t, "request.opened"); !ev.Request.PasswordRejected {
		t.Errorf("the request does not say the password was refused: %+v", ev.Request)
	}
	endedAs(t, result, "refused 1")
}

// Disconnecting and reconnecting the requests client while an invalidated stored password is
// being rejected must not auto-fill the same dialog a second time.
func TestSystemDialogReconnectNoRefill(t *testing.T) {
	useStandIn(t)
	result := filepath.Join(work, "reconnect-result")
	p := newRelay(t)
	p.nextOf(t, "snapshot")
	passDialog(t, "right", result)
	req := p.nextOf(t, "request.opened").Request
	if r := p.answer(t, req.ID, req.action(t, "always"), "right"); !r.OK {
		t.Fatalf("right password: %+v", r)
	}
	endedAs(t, result, "accepted")
	p.nextOf(t, "request.closed")

	// Launch a dialog whose password changed and that stays stuck for 4 s after the first refusal.
	d := passDialog(t, "changed", result, "UCU_TEST_STUCK=4")
	endedAs(t, result, "refused 1")

	// Disconnect the only subscriber, wait for the daemon's watcher to forget dialogs, then reconnect.
	_ = p.stdin.Close()
	for range p.events {
	}
	time.Sleep(1500 * time.Millisecond)

	p2 := newRelay(t)
	p2.nextOf(t, "snapshot")
	ev := p2.nextOf(t, "request.opened")
	if !ev.Request.PasswordRejected {
		t.Errorf("reconnected client was not told the password was rejected: %+v", ev.Request)
	}
	endedAs(t, result, "refused 1")
	for _, item := range vaultItems() {
		if exec.Command("security", "find-generic-password", "-s", item, "-a", "ucu").Run() == nil {
			t.Errorf("%s is still in the keychain", item)
		}
	}
	d.close()
}

// A wrong password submitted with "Always Allow" followed immediately by cancelling the
// dialog must not be saved into the keychain.
func TestSystemDialogAlwaysCancelDoesNotSave(t *testing.T) {
	useStandIn(t)
	result := filepath.Join(work, "cancel-result")
	p := newRelay(t)
	p.nextOf(t, "snapshot")

	d := passDialog(t, "right", result)
	req := p.nextOf(t, "request.opened").Request
	ansDone := make(chan relayEvent, 1)
	go func() {
		ansDone <- p.answer(t, req.ID, req.action(t, "always"), "wrong")
	}()
	endedAs(t, result, "refused 1")
	// Cancel/close the dialog 250 ms after refusal (well within the old 2 s poll window).
	time.Sleep(250 * time.Millisecond)
	d.close()
	<-ansDone
	p.nextOf(t, "request.closed")

	for _, item := range vaultItems() {
		if exec.Command("security", "find-generic-password", "-s", item, "-a", "ucu").Run() == nil {
			t.Errorf("wrong password rule %s was saved into the keychain after cancel", item)
		}
	}
	// A subsequent dialog must ask the user rather than auto-filling "wrong".
	d2 := passDialog(t, "right", result)
	ev := p.nextOf(t, "request.opened")
	if ev.Request.PasswordRejected {
		t.Fatalf("unexpected auto-fill of cancelled wrong password: %+v", ev.Request)
	}
	d2.close()
}

// A dialog that cannot be pictured does not say it has a picture, and says so once it can.
func TestSystemDialogPicture(t *testing.T) {
	useStandIn(t)
	result := filepath.Join(work, "picture-result")
	p := newRelay(t)
	p.nextOf(t, "snapshot")
	d := passDialog(t, "right", result, "UCU_TEST_NO_PICTURE=4")
	req := p.nextOf(t, "request.opened").Request
	if req.Screenshot {
		t.Fatalf("offered with a picture it cannot take: %+v", req)
	}
	if up := p.nextOf(t, "request.updated").Request; !up.Screenshot {
		t.Fatalf("not offered with a picture once it could be taken: %+v", up)
	}
	if r := p.send(t, map[string]any{"screenshot": req.ID}); !r.OK || len(r.PNG) < 1000 {
		t.Fatalf("screenshot: ok=%v %d bytes, error %q", r.OK, len(r.PNG), r.Error)
	}
	d.close()
	p.nextOf(t, "request.closed")
}

// A dialog that grows is pictured as it is now: a Touch ID face of System Settings turns
// into a taller password one, and on 2026-11-29 its picture, taken at the old size, was
// refused and the phone showed an empty grey card.
func TestHostedDialogGrows(t *testing.T) {
	useStandIn(t)
	os.Setenv("UCU_HOSTED_DIALOG_OWNERS", "UcuPassDialog")
	defer os.Unsetenv("UCU_HOSTED_DIALOG_OWNERS")
	result := filepath.Join(work, "grow-result")
	p := newRelay(t)
	p.nextOf(t, "snapshot")
	d := passDialog(t, "right", result, "UCU_TEST_NO_ELEMENTS=1", "UCU_TEST_GROW=1")
	req := p.nextOf(t, "request.opened").Request
	if !req.Screenshot {
		t.Fatalf("offered without a picture: %+v", req)
	}
	// It grows after a second; once it is read again, the picture has its new shape.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(250 * time.Millisecond) {
		r := p.send(t, map[string]any{"screenshot": req.ID})
		img, err := png.Decode(bytes.NewReader(r.PNG))
		if r.OK && err == nil && img.Bounds().Dy()*10 >= img.Bounds().Dx()*8 { // 300x208 points before, 300x288 after
			break
		}
		if time.Now().After(deadline) {
			if r.OK && err == nil {
				err = fmt.Errorf("the picture has the dialog's old shape: %v", img.Bounds().Size())
			}
			t.Fatalf("screenshot after growing: %q %v", r.Error, err)
		}
	}
	d.close()
	p.nextOf(t, "request.closed")
}

// A dialog waiting on a desktop the user is not looking at is found and can be answered.
func TestSystemDialogOtherSpace(t *testing.T) {
	useStandIn(t)
	result := filepath.Join(work, "pass-space-result")
	p := newRelay(t)
	p.nextOf(t, "snapshot")
	req, ok := p.dialogOpened(t, passDialog(t, "right", result, "UCU_TEST_OTHER_SPACE=1"))
	if !ok {
		t.Skip("this Mac has no other desktop")
	}
	if r := p.send(t, map[string]any{"screenshot": req.ID}); !r.OK || len(r.PNG) < 1000 {
		t.Errorf("screenshot: %+v", r.Error)
	}
	if r := p.answer(t, req.ID, req.passwordAction(t), "right"); !r.OK {
		t.Fatalf("answer: %+v", r)
	}
	endedAs(t, result, "accepted")
}

// A password dialog with no elements (as in System Settings), on this desktop and on one
// the user is not looking at: read from its picture, answered with real keys.
func TestHostedDialog(t *testing.T) {
	needsFocus(t)
	useStandIn(t)
	os.Setenv("UCU_HOSTED_DIALOG_OWNERS", "UcuPassDialog")
	defer os.Unsetenv("UCU_HOSTED_DIALOG_OWNERS")
	result := filepath.Join(work, "hosted-result")
	p := newRelay(t)
	p.nextOf(t, "snapshot")
	clip := clipboardHash() // the user's clipboard is left as it is, and must stay so
	for _, env := range [][]string{{"UCU_TEST_NO_ELEMENTS=1"}, {"UCU_TEST_NO_ELEMENTS=1", "UCU_TEST_OTHER_SPACE=1"},
		{"UCU_TEST_NO_ELEMENTS=1", "UCU_TEST_USE_PASSWORD=1"}} {
		req, ok := p.dialogOpened(t, passDialog(t, "right", result, env...))
		if !ok {
			t.Logf("%v: this Mac has no other desktop", env)
			continue
		}
		if !strings.Contains(req.Title, "想要进行更改") {
			t.Fatalf("%v opened: %+v", env, req)
		}
		if r := p.send(t, map[string]any{"screenshot": req.ID}); !r.OK || len(r.PNG) < 1000 {
			t.Errorf("%v screenshot: ok=%v %d bytes", env, r.OK, len(r.PNG))
		}
		if r := p.answer(t, req.ID, req.passwordAction(t), "wrong"); !r.OK || r.Notice == "" {
			t.Fatalf("%v wrong password: %+v (want ok=true with notice)", env, r)
		}
		endedAs(t, result, "refused 1")
		// Hosted dialogs expose no explicit rejection signal, so a visible timeout reopens the
		// same card as unknown (PasswordRejected=false) rather than claiming rejection.
		var up *relayRequest
		for {
			if cand := p.nextOf(t, "request.updated").Request; cand.ID == req.ID {
				up = cand
				break
			}
		}
		if up.PasswordRejected {
			t.Fatalf("%v hosted timeout unexpectedly marked PasswordRejected: %+v", env, up)
		}
		if r := p.answer(t, req.ID, up.passwordAction(t), "right"); !r.OK {
			t.Fatalf("%v right password: %+v", env, r)
		}
		endedAs(t, result, "accepted")
		p.nextOf(t, "request.closed")
		if clipboardHash() != clip {
			t.Errorf("%v the clipboard changed: the password may have passed through it", env)
		}
	}
}

// The system's own dialogs. They take focus, and each is tried once with a wrong password.
func TestSystemDialogsReal(t *testing.T) {
	needsFocus(t)
	restartDaemon(t)
	t.Cleanup(func() { restartDaemon(t) })
	p := newRelay(t)
	p.nextOf(t, "snapshot")

	// Authorization: the requester comes from the system's log, its tag from the nearest
	// process in its chain that shows one (macOS hides osascript's own environment).
	spawn := filepath.Join(fixtureApp("UcuSpawn", "spawn.swift"), "Contents/MacOS/UcuSpawn")
	out := startDialog(t, "conversation-real", spawn, "/usr/bin/osascript", "-e", `do shell script "true" with administrator privileges`)
	req := p.nextRequest(t, func(r *relayRequest) bool { return r.Origin.Env["UCU_TEST_TAG"] == "conversation-real" })
	if req.Kind != "system_password" || !hasText(req.Body, "Requested by: %s") {
		t.Fatalf("authorization: %+v", req)
	}
	if r := p.send(t, map[string]any{"screenshot": req.ID}); !r.OK || len(r.PNG) < 1000 {
		t.Errorf("screenshot: %+v", r.Error)
	}
	if r := p.answer(t, req.ID, req.passwordAction(t), "ucu-wrong"); !r.OK {
		t.Fatalf("wrong password: %+v", r)
	}
	up := p.refused(t)
	if r := p.answer(t, req.ID, up.action(t, "cancel"), ""); !r.OK {
		t.Fatalf("cancel: %+v", r)
	}
	if r := <-out; r.ok || !strings.Contains(r.out, "-128") {
		t.Fatalf("osascript: %s", r.out)
	}
	p.nextOf(t, "request.closed")

	// Touch ID: "Use Password" comes first. macOS 27.2's coreautha password face does not
	// expose a button-disable or field-clear rejection signal, so a wrong password resolves
	// as fillUnknown: the reply warns the caller to check the dialog and the card reopens
	// without marking PasswordRejected.
	bin := filepath.Join(fixtureApp("UcuAuthPrompt", "authprompt.swift"), "Contents/MacOS/UcuAuthPrompt")
	out = startDialog(t, "conversation-la", bin)
	req = p.nextRequest(t, func(r *relayRequest) bool { return r.Origin.Env["UCU_TEST_TAG"] == "conversation-la" })
	if req.Kind != "system_biometric" {
		t.Fatalf("Touch ID: %+v", req)
	}
	if r := p.answer(t, req.ID, req.passwordAction(t), "ucu-wrong"); !r.OK || r.Notice == "" {
		t.Fatalf("wrong password: %+v (want ok=true with non-empty notice)", r)
	}
	// answerSystem refreshes the card right before sending the reply, so the reopened
	// request.updated may already be in p.queue (possibly after an earlier screenshot update)
	// or arrive right after. Take the latest update for req.ID without filtering by label change.
	var upTouch *relayRequest
	for len(p.queue) > 0 {
		ev := p.next(t)
		if ev.Type == "request.updated" && ev.Request != nil && ev.Request.ID == req.ID {
			upTouch = ev.Request
		}
	}
	for upTouch == nil {
		cand := p.nextOf(t, "request.updated").Request
		if cand.ID != req.ID {
			continue
		}
		upTouch = cand
	}
	if upTouch.PasswordRejected {
		t.Fatalf("Touch ID unknown outcome unexpectedly marked PasswordRejected: %+v", upTouch)
	}
	if upTouch.passwordAction(t) != "password" {
		t.Fatalf("Touch ID reopened card missing password action: %+v", upTouch.Actions)
	}
	if r := p.answer(t, req.ID, upTouch.action(t, "cancel"), ""); !r.OK {
		t.Fatalf("cancel: %+v", r)
	}
	if r := <-out; !strings.Contains(r.out, "-2") {
		t.Fatalf("after cancel: %s", r.out)
	}
}

// A privacy prompt has no known requester; a notice from the same process ("X quit
// unexpectedly") is not reported. The app has to sit in ~/Applications for tccutil to find
// it, and its answer is reset both ways.
func TestSystemPrivacyReal(t *testing.T) {
	needsFocus(t)
	restartDaemon(t)
	t.Cleanup(func() { restartDaemon(t) })
	const bundle = "local.ucu.e2e.ucuphotosprompt"
	built := fixtureApp("UcuPhotosPrompt", "photosprompt.swift")
	plist := filepath.Join(built, "Contents/Info.plist")
	b, _ := os.ReadFile(plist)
	_ = os.WriteFile(plist, []byte(strings.Replace(string(b), "<key>CFBundleName</key>",
		"<key>NSPhotoLibraryUsageDescription</key><string>UCU 测试</string><key>LSUIElement</key><true/><key>CFBundleName</key>", 1)), 0o644)
	_ = exec.Command("codesign", "-s", "-", "--force", built).Run()
	userHome, _ := os.UserHomeDir()
	app := filepath.Join(userHome, "Applications", "UcuPhotosPrompt.app")
	_ = os.RemoveAll(app)
	if out, err := exec.Command("cp", "-R", built, app).CombinedOutput(); err != nil {
		t.Fatalf("copy: %v %s", err, out)
	}
	lsregister := "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
	_ = exec.Command(lsregister, "-f", app).Run()
	reset := func() { _ = exec.Command("tccutil", "reset", "Photos", bundle).Run() }
	reset()
	atEnd(t, func() {
		endProcesses(app + "/Contents/MacOS/") // its prompt closes with it
		reset()
		_ = exec.Command(lsregister, "-u", app).Run()
		_ = os.RemoveAll(app)
	})
	p := newRelay(t)
	p.nextOf(t, "snapshot")
	result := filepath.Join(work, "photos-result")
	if out, err := exec.Command("open", "-g", "-n", app, "--args", result).CombinedOutput(); err != nil {
		t.Fatalf("open: %v %s", err, out)
	}
	req := p.nextRequest(t, func(r *relayRequest) bool { return strings.Contains(r.Title, "UcuPhotosPrompt") })
	if req.Kind != "system_privacy" || !strings.Contains(req.Title, "照片") && !strings.Contains(req.Title, "Photos") {
		t.Fatalf("privacy: %+v", req)
	}
	// The same process shows other notices ("X quit unexpectedly"); the picture must be this
	// prompt's, whatever else is open.
	if r := p.send(t, map[string]any{"screenshot": req.ID}); !r.OK || len(r.PNG) < 3000 {
		t.Errorf("screenshot: ok=%v %d bytes", r.OK, len(r.PNG))
	} else {
		boxes, _ := platform.OCR(r.PNG)
		var text strings.Builder
		for _, b := range boxes {
			text.WriteString(b.Text)
		}
		if !strings.Contains(text.String(), "UcuPhotosPrompt") {
			t.Errorf("the screenshot is of another window: %q", text.String())
		}
		if dir := os.Getenv("UCU_E2E_SAVE_SHOT"); dir != "" {
			_ = os.WriteFile(filepath.Join(dir, "privacy.png"), r.PNG, 0o600)
		}
	}
	// One card per prompt: the frame that shows the prompt's hidden window is not another.
	for _, ev := range p.queue {
		if ev.Type == "request.opened" && strings.Contains(ev.Request.Title, "UcuPhotosPrompt") {
			t.Errorf("the prompt was reported twice: %s and %s", req.ID, ev.Request.ID)
		}
	}
	if r := p.answer(t, req.ID, req.action(t, "cancel"), ""); !r.OK {
		t.Fatalf("answer: %+v", r)
	}
	eventually(t, "the app hears no", func() bool {
		b, _ := os.ReadFile(result)
		return string(b) == "2" // denied
	})
	if closed := p.nextOf(t, "request.closed"); closed.Reason != "answered" {
		t.Fatalf("closed: %+v", closed)
	}
}
