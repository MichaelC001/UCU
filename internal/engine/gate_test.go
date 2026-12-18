package engine

import (
	"context"
	"encoding/json"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"ucu/internal/control"
	"ucu/internal/platform"
)

// A call runs on the very app that was approved: Finder by its bundle id, whatever the
// agent called it, or by the pid it gave. An app that cannot be told is refused, not let
// through to a looser match later.
func TestSubjectPinsTheApp(t *testing.T) {
	finder, err := resolveApp("com.apple.finder")
	if err != nil {
		t.Skip("Finder is not running")
	}
	for spec, want := range map[string]string{"finder": "com.apple.finder", strconv.Itoa(finder.PID): strconv.Itoa(finder.PID)} {
		args, _ := json.Marshal(map[string]any{"app": spec, "window": "x"})
		s, pin, ok, err := subjectOf(byApp, args)
		if !ok || err != nil || s.ID != "com.apple.finder" || pin != want {
			t.Errorf("%s: %+v %q %v %v", spec, s, pin, ok, err)
		}
		var run map[string]string
		_ = json.Unmarshal(withApp(args, pin), &run)
		if run["app"] != want || run["window"] != "x" {
			t.Errorf("%s runs with %v", spec, run)
		}
	}
	if _, found := platform.FindApp("no such app 2026"); found {
		t.Skip("an app has that name")
	}
	if _, _, ok, err := subjectOf(byApp, json.RawMessage(`{"app":"no such app 2026"}`)); ok || err == nil {
		t.Errorf("an app nobody can tell was let through")
	}
}

// Every app's window titles at once need the user's consent too: without an app named, the
// call must not pass as one that touches no app's content.
func TestAllWindowTitlesAreAsked(t *testing.T) {
	how := toolsByName["list_windows"].admitBy
	for _, args := range []string{`{}`, `{"app":" "}`} {
		if s, _, ok, err := subjectOf(how, json.RawMessage(args)); !ok || err != nil || s.ID != control.WindowTitles.ID {
			t.Errorf("%s: %+v %v %v", args, s, ok, err)
		}
	}
	if s, _, _, _ := subjectOf(how, json.RawMessage(`{"app":"com.apple.finder"}`)); s.ID == control.WindowTitles.ID {
		t.Errorf("an app's windows asked for as every app's titles")
	}
}

func TestUnknownURLHandler(t *testing.T) {
	if _, _, _, err := subjectOf(byAppOrBrowser, json.RawMessage(`{"url":"ucu-test-unregistered://example"}`)); err == nil {
		t.Fatal("unknown handler treated as browser")
	}
}

func TestOpenURLRejectsControlCharacters(t *testing.T) {
	e := New(nil)
	for _, address := range []string{
		"java\tscript://example.invalid",
		"\x01javascript://example.invalid",
		"https://example.invalid/\n",
		"example.invalid/\u0085",
	} {
		args, err := json.Marshal(map[string]string{"app": "Chrome", "url": address})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.admit("test", "test", toolsByName["open_url"], args); err == nil {
			t.Errorf("accepted %q", address)
		}
	}
}

func TestApplicationLinkApproval(t *testing.T) {
	address := "x-apple.systempreferences:com.apple.preference.general"
	if runtime.GOOS == "windows" {
		address = "ms-settings:display"
	}
	info, ok := platform.URLHandler(address)
	if !ok {
		t.Fatalf("system settings has no registered handler for %q", address)
	}
	id := platform.Identity(info.BundleID, info.Path)
	ctl, rules := ruled(t)
	e := New(ctl)
	for _, app := range []string{"", "unrelated-browser"} {
		args, _ := json.Marshal(map[string]string{"url": address, "app": app})
		allow, _ := json.Marshal(map[string][]string{"allow": {id}})
		rules(string(allow))
		key, run, err := e.admit("test", "test", toolsByName["open_url"], args)
		if err != nil || key != id {
			t.Fatalf("handler = %q, want %q: %v", key, id, err)
		}
		var next urlArgs
		if json.Unmarshal(run, &next) != nil || next.URL != address || next.App != "" || next.Through {
			t.Fatalf("not handed to the system: %s", run)
		}
		deny, _ := json.Marshal(map[string][]string{"allow": {"*"}, "deny": {id}})
		rules(string(deny))
		if _, _, err := e.admit("test", "test", toolsByName["open_url"], args); err == nil {
			t.Fatal("denied handler was allowed")
		}
	}
}

func TestOpenLocalFileInBrowser(t *testing.T) {
	spec := "com.apple.safari"
	if runtime.GOOS == "windows" {
		spec = "msedge.exe"
	}
	info, ok := platform.FindApp(spec)
	if !ok {
		t.Fatalf("cannot find %s", spec)
	}
	ctl, rules := ruled(t)
	e := New(ctl)
	id := platform.Identity(info.BundleID, info.Path)
	for _, address := range []string{"file:///local/report.html", "FiLe:/local/report.pdf"} {
		args, _ := json.Marshal(map[string]any{"url": address, "app": spec, "through_extension": true})
		deny, _ := json.Marshal(map[string][]string{"allow": {"*"}, "deny": {id}})
		rules(string(deny))
		if _, _, err := e.admit("test", "test", toolsByName["open_url"], args); err == nil {
			t.Fatal("denied browser was allowed")
		}
		allow, _ := json.Marshal(map[string][]string{"allow": {id}})
		rules(string(allow))
		key, run, err := e.admit("test", "test", toolsByName["open_url"], args)
		if err != nil || key != id {
			t.Fatalf("browser = %q, want %q: %v", key, id, err)
		}
		var next urlArgs
		if json.Unmarshal(run, &next) != nil || next.App == "" || next.Through || withScheme(next.URL) != address {
			t.Fatalf("file did not go directly to the browser: %s", run)
		}
		if next.App != info.Path {
			app, err := resolveApp(next.App)
			if err != nil || appKey(app) != id {
				t.Fatalf("opened by %q instead of %q", next.App, id)
			}
		}
	}
}

func TestOpenURLRejectsLocalFilesWithoutBrowser(t *testing.T) {
	other := "com.apple.finder"
	if runtime.GOOS == "windows" {
		other = "explorer.exe"
	}
	e := New(nil)
	for _, address := range []string{
		"file:///local/example.txt",
		"FiLe:/local/example.txt",
		" file:example.txt",
		"file://localhost/local/example.txt",
	} {
		for _, app := range []string{"", other} {
			args, _ := json.Marshal(map[string]string{"app": app, "url": address})
			if _, _, err := e.admit("test", "test", toolsByName["open_url"], args); err == nil || !strings.Contains(err.Error(), "browser") {
				t.Errorf("local file %q (app %q) was not refused without a browser: %v", address, app, err)
			}
		}
	}
}

// Approving "Send" for one email while away must not match a "Send" button in another email
// window, another button in the same window, or the same window after its title changes.
func TestDesktopRiskyConfirmScopesEachTarget(t *testing.T) {
	ctl, rules := ruled(t)
	rules(`{"allow":["*"]}`)
	e := New(ctl)
	var scopes []control.RiskyScope
	was := askRisky
	t.Cleanup(func() { askRisky = was })
	askRisky = func(_ *control.Controller, _ context.Context, _, _, _, _, _ string, scope control.RiskyScope, _ control.Aside) error {
		scopes = append(scopes, scope)
		return nil
	}
	app := platform.App{PID: 100, Name: "Mail", BundleID: "com.apple.mail", Path: "/System/Applications/Mail.app"}
	winA := target{app: app, win: platform.Window{ID: 101, Title: "Draft A"}}
	winARenamed := target{app: app, win: platform.Window{ID: 101, Title: "Draft B"}}
	winB := target{app: app, win: platform.Window{ID: 102, Title: "Draft B"}}
	btn1 := &platform.Node{ID: 14, Window: 101, Role: "AXButton", Label: "Send"}
	btn2 := &platform.Node{ID: 29, Window: 101, Role: "AXButton", Label: "Send"}
	btnB := &platform.Node{ID: 58, Window: 102, Role: "AXButton", Label: "Send"}

	for _, call := range []struct {
		t    target
		node *platform.Node
	}{
		{winA, btn1},
		{winB, btnB},
		{winA, btn2},
		{winARenamed, btn1},
	} {
		if err := e.confirmRisky("s1", call.t, "click", "Send", call.node, ""); err != nil {
			t.Fatal(err)
		}
	}
	wantSubject := appKey(app)
	seen := map[string]bool{}
	for i, s := range scopes {
		if len(s.Subjects) != 1 || s.Subjects[0] != wantSubject {
			t.Errorf("call %d subjects = %v, want [%s]", i, s.Subjects, wantSubject)
		}
		if len(s.Places) == 0 || s.Key == "" {
			t.Errorf("call %d empty scope: %+v", i, s)
		}
		if seen[s.Key] {
			t.Fatalf("call %d collided with an earlier confirmation key: %q", i, s.Key)
		}
		seen[s.Key] = true
	}
	if scopes[0].Places[0] == scopes[1].Places[0] {
		t.Errorf("different windows shared place %q", scopes[0].Places[0])
	}
}
