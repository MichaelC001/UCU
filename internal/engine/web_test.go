package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ucu/internal/browser"
	"ucu/internal/control"
	"ucu/internal/platform"
)

// fakeExtension links a hub to answers, the result of each command; what it returns lists
// the commands sent, with their arguments. An answer {"refused": code} is an error.
func fakeExtension(t *testing.T, hub *browser.Hub, answers func(command string) map[string]any) (sent func() []string) {
	t.Helper()
	toExtension, commands := io.Pipe()
	replies, fromExtension := io.Pipe()
	t.Cleanup(func() { _ = fromExtension.Close() })
	go hub.Serve(json.NewDecoder(replies), commands, 0)
	var mu sync.Mutex
	var list []string
	go func() {
		dec := json.NewDecoder(toExtension)
		for {
			var c struct {
				ID, Command string
				Args        json.RawMessage
			}
			if dec.Decode(&c) != nil {
				return
			}
			if c.Command != "hello" {
				mu.Lock()
				list = append(list, c.Command+" "+string(c.Args))
				mu.Unlock()
			}
			reply := map[string]any{"id": c.ID, "ok": true, "result": map[string]any{}}
			if c.Command != "hello" {
				result := answers(c.Command)
				reply["result"], reply["code"], reply["error"] = result, result["refused"], "refused"
				reply["ok"] = result["refused"] == nil
			}
			line, _ := json.Marshal(reply)
			_, _ = fromExtension.Write(append(line, '\n'))
		}
	}()
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(list)
	}
}

// A new tab shows nothing and needs no approval: navigating it expects no site, and the
// page is then read on the site it went to, with the pages embedded there.
func TestWebNavigateFromANewTab(t *testing.T) {
	e := New(nil)
	on := "chrome://newtab/"
	sent := fakeExtension(t, e.Browser, func(command string) map[string]any {
		switch command {
		case "tab":
			if on != "chrome://newtab/" {
				return map[string]any{"tabId": 3, "title": "Example", "url": on, "origin": "https://example.com", "frames": []string{"https://maps.example"}}
			}
			return map[string]any{"tabId": 3, "title": "New Tab", "url": on, "origin": nil}
		case "navigate":
			on = "https://example.com/"
		case "snapshot":
			return map[string]any{"url": "https://example.com/", "title": "Example", "text": "Hello", "mode": "full"}
		}
		return map[string]any{"done": true}
	})

	r := e.webNavigate("s", webNavigateArgs{TabID: 3, URL: "https://example.com/"})
	if r.IsError || !strings.Contains(r.Text, "Hello") {
		t.Fatalf("navigate: %+v", r)
	}
	want := []string{
		`tab {"tabId":3}`,
		`navigate {"tabId":3,"url":"https://example.com/"}`,
		`tab {"tabId":3}`,
		`snapshot {"tabId":3,"expectOrigin":"https://example.com","frames":["https://maps.example"],"session":"s","maxChars":12000,"changesOnly":false}`,
	}
	if got := sent(); !slices.Equal(got, want) {
		t.Errorf("sent\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// withRules are the user's decisions as in config.json.
func withRules(t *testing.T, rules string) *control.Controller {
	t.Helper()
	t.Setenv("UCU_HOME", t.TempDir())
	setRules(t, rules)
	ctl := control.New()
	if err := ctl.Ready(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(ctl.SilentBanners())
	return ctl
}

func rulesJSON(t *testing.T, allow, deny []string, confirmRisky bool) string {
	t.Helper()
	doc := map[string]any{"confirm_risky": confirmRisky}
	if allow != nil {
		doc["allow"] = allow
	}
	if deny != nil {
		doc["deny"] = deny
	}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func setRules(t *testing.T, rules string) {
	if err := os.WriteFile(filepath.Join(control.Home(), "config.json"), []byte(rules), 0o600); err != nil {
		t.Error(err)
	}
}

// An approved page must not lend an agent the site of a page embedded in it: nothing is
// clicked or typed there without that site's own approval, also where it is embedded in one
// the user keeps agents out of, and a page of such a site is not asked for when reading.
func TestEmbeddedSiteNeedsItsOwnApproval(t *testing.T) {
	ctl := withRules(t, `{"allow": ["site:https://shop.example", "site:https://maps.example"], "deny": ["site:https://bank.example"], "confirm_risky": false}`)
	for _, c := range []struct {
		name  string
		chain []string
		acts  bool
	}{
		{"approved", []string{"https://shop.example", "https://maps.example"}, true},
		{"the page's own", []string{"https://shop.example", "https://shop.example"}, true},
		{"refused", []string{"https://shop.example", "https://bank.example"}, false},
		{"approved, inside a refused one", []string{"https://shop.example", "https://bank.example", "https://maps.example"}, false},
		{"no site at all", []string{"https://shop.example", ""}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := New(ctl)
			e.cursor = false
			sent := fakeExtension(t, e.Browser, func(command string) map[string]any {
				switch command {
				case "tab":
					return map[string]any{"tabId": 3, "url": "https://shop.example/", "origin": "https://shop.example", "frames": []string{"https://maps.example", "https://bank.example"}}
				case "frame":
					return map[string]any{"documentId": "D7", "url": c.chain[len(c.chain)-1], "origin": c.chain[len(c.chain)-1], "chain": c.chain}
				case "snapshot":
					return map[string]any{"mode": "full"}
				}
				return map[string]any{"done": true, "same": true}
			})
			click := e.webClick("s", webClickArgs{TabID: 3, Element: 2000001})
			typed := e.webType("s", webTypeArgs{TabID: 3, Element: 2000001, Text: "x"})
			if click.IsError == c.acts || typed.IsError == c.acts {
				t.Errorf("click: %s\ntype: %s", click.Text, typed.Text)
			}
			e.webRead("s", webReadArgs{TabID: 3})
			acted := 0
			for _, line := range sent() {
				command, args, _ := strings.Cut(line, " ")
				if command == "click" || command == "type" || command == "name" {
					acted++
					if !strings.Contains(args, `"documentId":"D7"`) {
						t.Errorf("not bound to the document: %s", line)
					}
				}
				if command == "snapshot" && !strings.Contains(args, `"frames":["https://maps.example"],"kept":["https://bank.example"]`) {
					t.Errorf("a refused site is read: %s", line)
				}
			}
			if acted > 0 != c.acts {
				t.Errorf("sent %q", sent())
			}
		})
	}
}

// The windows Chrome shows a page's dialogs in, as read on macOS (Chrome 154 in Chinese,
// 2026-12-14); other small windows of the browser are none of them.
func TestReadDialog(t *testing.T) {
	const title = "localhost:51474 显示"
	win := platform.Window{Title: title, W: 448, H: 196}
	group := platform.Node{Role: "AXGroup", Label: title}
	text := func(s string) platform.Node { return platform.Node{Role: "AXStaticText", Value: s} }
	button := func(id int, s string, x, y float64) platform.Node {
		return platform.Node{ID: id, Role: "AXButton", Label: s, X: x, Y: y}
	}
	field := platform.Node{ID: 90, Role: "AXTextField", TextInput: true, Label: "Your name?", Value: "Ann"}
	ok, no := button(2, "确定", 792, 324), button(1, "取消", 648, 324)
	if runtime.GOOS == "windows" {
		ok.X, no.X = no.X, ok.X
	}
	for _, c := range []struct {
		kind  string
		nodes []platform.Node
		named bool
	}{
		{"alert", []platform.Node{group, text("Saved"), ok}, true},
		{"confirm", []platform.Node{group, text("Delete?"), no, ok}, true},
		{"prompt", []platform.Node{group, text("Your name?"), field, no, ok}, true},
		{"leave", []platform.Node{text("离开此网站？"), text("系统可能不会保存您所做的更改。"), no, ok}, false},
		{"", []platform.Node{group, text("wants to know your location"), button(3, "始终允许", 600, 250), no, ok, button(4, "x", 700, 324)}, true},
		{"", []platform.Node{text("Download"), ok}, false},
		{"", []platform.Node{{Role: "AXWebArea", Web: true}, text("page"), no, ok}, true},
	} {
		win := win
		if c.kind == "leave" {
			win.Title = "离开此网站？"
		}
		d := readDialog(c.nodes, win, c.named)
		if c.kind == "" {
			if d != nil {
				t.Errorf("taken for a page's dialog: %s", d)
			}
			continue
		}
		if d == nil || d.kind != c.kind || d.accept.ID != 2 || c.kind != "alert" && d.dismiss.ID != 1 {
			t.Errorf("%s read as %+v", c.kind, d)
		}
	}
}

// A call that was cancelled, or whose site the user shut while the name of the button was
// read, clicks nothing after that.
func TestNothingIsClickedOnceTheCallMayNotGoOn(t *testing.T) {
	const allowed = `{"allow": ["site:https://shop.example"], "confirm_risky": false}`
	ctl := withRules(t, allowed)
	for name, stop := range map[string]func(cancel func()){
		"cancelled": func(cancel func()) { cancel() },
		"refused":   func(func()) { setRules(t, `{"deny": ["site:https://shop.example"]}`) },
	} {
		t.Run(name, func(t *testing.T) {
			setRules(t, allowed)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			e := New(ctl).For(ctx, true)
			e.core.cursor = false
			sent := fakeExtension(t, e.Browser, func(command string) map[string]any {
				switch command {
				case "tab":
					return map[string]any{"tabId": 3, "url": "https://shop.example/", "origin": "https://shop.example"}
				case "name":
					stop(cancel)
					return map[string]any{"name": "Next", "url": "https://shop.example/"}
				}
				return map[string]any{"done": true}
			})
			if r := e.webClick("s", webClickArgs{TabID: 3, Element: 1}); !r.IsError {
				t.Errorf("said to be done: %s", r.Text)
			}
			if got := strings.Join(sent(), "\n"); !strings.Contains(got, "name ") || strings.Contains(got, "click ") {
				t.Errorf("sent\n%s", got)
			}
		})
	}
}

// What the user agrees to is what is done: a button that became another one meanwhile is
// asked about by its new name, and Return in a field by the button that sends its form.
func TestConfirmationIsForWhatIsDone(t *testing.T) {
	ctl := withRules(t, `{"allow": ["site:https://shop.example"], "confirm_risky": true}`)
	var asked []string
	defer func(was func(*control.Controller, context.Context, string, string, string, string, string, control.RiskyScope, control.Aside) error) {
		askRisky = was
	}(askRisky)
	askRisky = func(_ *control.Controller, _ context.Context, _, _, _, what, _ string, _ control.RiskyScope, _ control.Aside) error {
		asked = append(asked, what)
		return nil
	}
	e := New(ctl)
	e.cursor = false
	names, clicks := []string{"Next", "Place order"}, 0
	sent := fakeExtension(t, e.Browser, func(command string) map[string]any {
		switch command {
		case "tab":
			return map[string]any{"tabId": 3, "url": "https://shop.example/", "origin": "https://shop.example"}
		case "name":
			return map[string]any{"name": names[min(clicks, 1)], "url": "https://shop.example/", "about": "Order 7", "submit": "Send message"}
		case "click":
			if clicks++; clicks == 1 {
				return map[string]any{"refused": browser.Changed}
			}
		case "snapshot":
			return map[string]any{"mode": "full"}
		}
		return map[string]any{"done": true, "same": true}
	})
	about := func(names ...string) bool { // asked about these, each where it is
		return len(asked) == len(names) && !slices.ContainsFunc(names, func(n string) bool {
			return !strings.HasPrefix(asked[slices.Index(names, n)], "click \""+n+"\", element ")
		})
	}
	if r := e.webClick("s", webClickArgs{TabID: 3, Element: 1}); r.IsError || !about("Place order") {
		t.Errorf("asked %q: %s", asked, r.Text)
	}
	if got := strings.Join(sent(), "\n"); clicks != 2 || !strings.Contains(got, `"expect":{"name":"Place order","url":"https://shop.example/","kind":"","to":"","about":"Order 7","submit":"Send message","submitTo":""}`) {
		t.Errorf("sent\n%s", got)
	}
	asked = nil
	e.webType("s", webTypeArgs{TabID: 3, Element: 2, Text: "x"})
	if len(asked) != 0 {
		t.Errorf("typing alone asked %q", asked)
	}
	e.webType("s", webTypeArgs{TabID: 3, Element: 2, Text: "x", Submit: true})
	if !about("Send message") {
		t.Errorf("Return asked %q", asked)
	}

	// Once the user was asked, another thing in its place is not done, under the same name either.
	asked, names, clicks = nil, []string{"Delete", "Delete"}, 0
	if r := e.webClick("s", webClickArgs{TabID: 3, Element: 1}); !r.IsError || !about("Delete") || clicks != 1 {
		t.Errorf("asked %q, %d clicks sent: %s", asked, clicks, r.Text)
	}
}

// A password is not written again by itself into what its field has become: that may show it.
func TestPasswordIsNotWrittenAgain(t *testing.T) {
	e := New(nil)
	e.cursor = false
	sent := fakeExtension(t, e.Browser, func(command string) map[string]any {
		switch command {
		case "tab":
			return map[string]any{"tabId": 3, "url": "https://shop.example/", "origin": "https://shop.example"}
		case "name":
			return map[string]any{"name": "Password", "kind": "password"}
		}
		return map[string]any{"refused": browser.Changed}
	})
	r := e.webType("s", webTypeArgs{TabID: 3, Element: 1, Text: "tulip-77"})
	if got := strings.Join(sent(), "\n"); !r.IsError || strings.Count(got, "type ") != 1 {
		t.Errorf("%s\nsent\n%s", r.Text, got)
	}
}

// A site the user shuts while something is done is not read after it, and no press through the
// window is let go on.
func TestSiteShutMeanwhile(t *testing.T) {
	const site, bank = "https://shop.example", "https://bank.example"
	ctl := withRules(t, `{"allow": ["site:`+site+`"], "confirm_risky": false}`)
	e := New(ctl)
	e.cursor = false
	during := "click"
	sent := fakeExtension(t, e.Browser, func(command string) map[string]any {
		if command == during {
			setRules(t, `{"allow": ["site:`+site+`"], "deny": ["site:`+bank+`"], "confirm_risky": false}`)
		}
		switch command {
		case "tab":
			return map[string]any{"tabId": 3, "url": site, "origin": site, "frames": []string{bank}}
		case "snapshot":
			return map[string]any{"mode": "full", "text": "Balance"}
		}
		return map[string]any{"done": true}
	})
	for _, during = range []string{"click", "snapshot"} {
		setRules(t, `{"allow": ["site:`+site+`"], "confirm_risky": false}`)
		e.webClick("s", webClickArgs{TabID: 3, Element: 1})
		list := sent()
		if last := list[len(list)-1]; !strings.HasPrefix(last, "snapshot ") || strings.Contains(last, `"frames"`) || !strings.Contains(last, `"kept":["`+bank+`"]`) {
			t.Errorf("shut during the %s: the answer is of %s", during, last)
		}
	}
	at := browser.At{TabID: 3, ExpectOrigin: site, Sites: []string{site, bank}}
	if err := e.web("s").Ready(at); err == nil {
		t.Error("a press in the page of a refused site is let go on")
	}
}

// A click may open a tab on any site: the agent hears of it no more than the list of tabs
// would tell.
func TestOpenedTabTellsNoMoreThanTheList(t *testing.T) {
	ctl := withRules(t, `{"allow": ["site:https://shop.example"], "deny": ["site:https://bank.example"], "confirm_risky": false}`)
	e := New(ctl)
	e.cursor = false
	fakeExtension(t, e.Browser, func(command string) map[string]any {
		switch command {
		case "tab":
			return map[string]any{"tabId": 3, "url": "https://shop.example/", "origin": "https://shop.example"}
		case "click":
			return map[string]any{"opened": []any{
				map[string]any{"tabId": 4, "title": "Ann's account", "url": "https://bank.example/ann", "origin": "https://bank.example"},
				map[string]any{"tabId": 5, "title": "Ann's mail", "url": "https://mail.example/?token=1", "origin": "https://mail.example"},
				map[string]any{"tabId": 6, "title": "Cart", "url": "https://shop.example/cart", "origin": "https://shop.example"},
			}}
		case "snapshot":
			return map[string]any{"mode": "full"}
		}
		return map[string]any{"done": true}
	})
	out := e.webClick("s", webClickArgs{TabID: 3, Element: 1}).Text
	for _, secret := range []string{"Ann", "bank", "mail", "token"} {
		if strings.Contains(out, secret) {
			t.Errorf("%q is told in:\n%s", secret, out)
		}
	}
	for _, want := range []string{"tab 4", "tab 5", "https://shop.example/cart"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

// Two windows of a browser in the same place are told apart by the tab each shows, or not at
// all: the one in front is not taken for the tab's.
func TestWindowOfATabIsNotGuessed(t *testing.T) {
	win := func(id uint32, title string) platform.Window {
		return platform.Window{ID: id, Title: title, W: 1600, H: 900, Onscreen: true}
	}
	front, behind := win(1, "Shop A - Google Chrome"), win(2, "Shop B - Google Chrome")
	toolbar := platform.Window{ID: 3, W: 1600, H: 80}
	for _, c := range []struct {
		name, title string
		wins        []platform.Window
		want        uint32
	}{
		{"one window", "", []platform.Window{behind, toolbar}, 2},
		{"told by the title", "Shop B", []platform.Window{front, behind}, 2},
		{"the same title", "Shop B", []platform.Window{win(1, "Shop B - Google Chrome"), behind}, 0},
		{"neither's title", "Shop C", []platform.Window{front, behind}, 0},
	} {
		if v := matchWindow(c.wins, browser.Rect{W: 1600 / platform.BrowserScale(1), H: 900 / platform.BrowserScale(1), Title: c.title}); v.win.ID != c.want {
			t.Errorf("%s: window %d, want %d", c.name, v.win.ID, c.want)
		}
	}
}

// A dialog that belongs to another window of the browser is neither read nor answered for
// this tab, least of all as the question before leaving it.
func TestDialogOfAnotherWindow(t *testing.T) {
	main := platform.Window{ID: 1, Title: "Shop", W: 900, H: 700, Onscreen: true}
	dialog := func(title string, x float64) platform.Window {
		return platform.Window{ID: 9, Title: title, X: x, Y: 100, W: 448, H: 196, Onscreen: true}
	}
	had := &browserWindows{map[uint32]bool{1: true, 9: true}}
	fresh := &browserWindows{map[uint32]bool{1: true}}
	hosts := []string{"shop.example"}
	for _, c := range []struct {
		name   string
		w      platform.Window
		main   platform.Window
		known  uint32
		before *browserWindows
		want   bool
	}{
		{"the page's", dialog("shop.example says", 200), main, 0, had, true},
		{"another site's, open before", dialog("bank.example says", 200), main, 0, had, false},
		{"no telling when it opened", dialog("bank.example says", 200), main, 0, nil, false},
		{"a site whose name ends alike", dialog("myshop.example says", 200), main, 0, had, false},
		{"before leaving, opened by the action", dialog("", 200), main, 0, fresh, true},
		{"the same site's in another window", dialog("shop.example says", 2000), main, 0, had, false},
		{"window not told apart, open before", dialog("shop.example says", 200), platform.Window{}, 0, had, false},
		{"window not told apart, opened by the action", dialog("shop.example says", 200), platform.Window{}, 0, fresh, true},
		{"found in this tab before", dialog("", 200), main, 9, nil, true},
	} {
		if got := dialogOf(c.w, c.main, hosts, c.known, c.before); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	text := func(s string) platform.Node { return platform.Node{Role: "AXStaticText", Value: s} }
	buttons := []platform.Node{{ID: 1, Role: "AXButton", Label: "Cancel", X: 600, Y: 300}, {ID: 2, Role: "AXButton", Label: "OK", X: 700, Y: 300}}
	if d := readDialog(append([]platform.Node{text("bank.example says"), text("Delete the account?")}, buttons...), dialog("bank.example says", 200), false); d != nil {
		t.Errorf("another site's question is taken for the one before leaving: %s", d)
	}
}

// The dialogs of a page as Chrome 158 in Chinese on Windows listed them (2026-12-14): three
// inside its window, where none was found and each click on them took 45 s, and the question
// before leaving in a window its own window has.
func TestDialogsOfChromeOnWindows(t *testing.T) {
	node := func(id int, role, label string, x float64, depth int) platform.Node {
		return platform.Node{ID: id, Role: role, Label: label, X: x, Y: 360, Depth: depth, Window: 1}
	}
	shown := func(title string, in ...platform.Node) []platform.Node {
		window := node(23, "AXWindow", title, 458, 1)
		window.Key = "42.1.23"
		return append([]platform.Node{node(1, "AXGroup", "诊断页 - Google Chrome", 34, 0), window}, in...)
	}
	field := node(24, "AXTextField", "输入的正文", 512, 2)
	field.TextInput, field.Value, field.Y = true, "原来的值", 290
	ok, cancel := node(25, "AXButton", "确定", 1056, 2), node(26, "AXButton", "取消", 1200, 2)
	for _, c := range []struct {
		kind, text string
		nodes      []platform.Node
	}{
		{"alert", "提示的正文", shown("127.0.0.1:7515 显示", node(24, "AXStaticText", "提示的正文", 512, 2), ok)},
		{"confirm", "确认的正文", shown("127.0.0.1:7515 显示", node(24, "AXStaticText", "确认的正文", 512, 2), ok, cancel)},
		{"prompt", "输入的正文", shown("127.0.0.1:7515 显示", field, ok, cancel)},
	} {
		in := insideDialogs(append(c.nodes, node(30, "AXButton", "关闭", 1716, 1)), 1)
		if len(in) != 1 || !namesHost(in[0].title, []string{"127.0.0.1:7515"}) {
			t.Errorf("%s: found %+v", c.kind, in)
			continue
		}
		d := readDialog(in[0].nodes, platform.Window{ID: 1, Title: in[0].title}, true)
		if d == nil || d.kind != c.kind || d.text != c.text || d.buttons[0] != "确定" {
			t.Errorf("%s read as %+v", c.kind, d)
		} else if runtime.GOOS == "windows" && (d.accept.Label != "确定" || len(d.buttons) == 2 && d.dismiss.Label != "取消") {
			t.Errorf("%s: goes on with %q, not with %q", c.kind, d.accept.Label, d.dismiss.Label)
		}
	}
	leave := platform.Window{ID: 9, Title: "离开此网站？", X: 458, Y: 176, W: 924, H: 316, Onscreen: true, Owner: 1}
	d := readDialog([]platform.Node{node(1, "AXWindow", leave.Title, 458, 0), node(2, "AXStaticText", "系统可能不会保存您所做的更改。", 512, 1),
		node(3, "AXButton", "离开", 1056, 1), node(4, "AXButton", "取消", 1200, 1)}, leave, false)
	if d == nil || d.kind != "leave" || d.buttons[0] != "离开" {
		t.Errorf("the question before leaving read as %+v", d)
	}
}

// An agreement covers the dialog of the very action it was given for, and the session that
// had it: not the next dialog, nor another agent's answer.
func TestDialogInheritsNoAgreement(t *testing.T) {
	t.Cleanup(func() { webDialogs.Delete(3) })
	e := New(nil)
	open := func(id uint32, text string) *dialogError {
		return &dialogError{tab: 3, session: "a", dialog: pageDialog{kind: "confirm", text: text, window: platform.Window{ID: id}}}
	}
	h := e.hold("a", open(7, "Delete it?"), browser.At{TabID: 3}, browser.TabNow{}, webAgreed{true, "Delete"})
	if h.asked != "a" || !h.told["a"] || h.told["b"] {
		t.Errorf("held as %+v", h)
	}
	rememberDialog(open(7, "Delete it?")) // looked at again
	if v, _ := webDialogs.Load(3); v.(*heldDialog).asked != "a" {
		t.Error("the same dialog keeps the agreement")
	}
	rememberDialog(open(8, "Delete what belongs to it, too?"))
	if v, _ := webDialogs.Load(3); v.(*heldDialog).asked != "" {
		t.Error("the next dialog has the agreement of the one before")
	}
	away := open(9, "Ann's account")
	away.elsewhere = true
	r := e.dialogResult("a", e.hold("a", away, browser.At{TabID: 3}, browser.TabNow{}, webAgreed{true, "Delete"}), "The page")
	if strings.Contains(r.Text, "Ann") || !r.IsError {
		t.Errorf("a site not agreed to is quoted: %s", r.Text)
	}
}

// Retrying browser_type(submit=true) with different text on the same tab, URL, field, and
// Send button must produce a different risky confirmation key so an approval for text A
// cannot send text B; long press / drag in a tab also invalidates pending risky approvals.
func TestWebSubmitBindsTextAndPressInvalidatesRisky(t *testing.T) {
	ctl := withRules(t, `{"allow": ["site:https://mail.example"], "confirm_risky": true}`)
	var scopes []control.RiskyScope
	was := askRisky
	t.Cleanup(func() { askRisky = was })
	askRisky = func(_ *control.Controller, _ context.Context, _, _, _, _, _ string, scope control.RiskyScope, _ control.Aside) error {
		scopes = append(scopes, scope)
		return nil
	}
	e := New(ctl)
	e.cursor = false
	elemName := "Message"
	fakeExtension(t, e.Browser, func(command string) map[string]any {
		switch command {
		case "tab":
			return map[string]any{"tabId": 5, "url": "https://mail.example/compose", "origin": "https://mail.example"}
		case "name":
			return map[string]any{"name": elemName, "url": "https://mail.example/compose", "submit": "Send"}
		case "spots":
			return map[string]any{"width": 800, "height": 600, "from": map[string]any{"x": 100, "y": 100}, "to": map[string]any{"x": 200, "y": 200}}
		case "snapshot":
			return map[string]any{"mode": "full"}
		}
		return map[string]any{"done": true, "same": true, "submitted": true}
	})

	if r := e.webType("s1", webTypeArgs{TabID: 5, Element: 2, Text: "message A", Submit: true}); r.IsError {
		t.Fatalf("submit A: %s", r.Text)
	}
	if r := e.webType("s1", webTypeArgs{TabID: 5, Element: 2, Text: "message B", Submit: true}); r.IsError {
		t.Fatalf("submit B: %s", r.Text)
	}
	if len(scopes) != 2 || scopes[0].Key == scopes[1].Key {
		t.Fatalf("different submitted texts shared risky key: %+v", scopes)
	}
	if strings.Contains(scopes[0].Key, "message A") || strings.Contains(scopes[1].Key, "message B") {
		t.Fatalf("raw typed text leaked into risky key: %q", scopes[0].Key)
	}

	// Different drag/press destinations on a risky button produce distinct scopes bound to tab:5
	// for both source and target confirmations.
	elemName = "Send"
	if r := e.webDrag("s2", webDragArgs{TabID: 5, Element: 2, ToElement: 8}); r.IsError {
		t.Fatalf("drag to 8: %s", r.Text)
	}
	if r := e.webDrag("s2", webDragArgs{TabID: 5, Element: 2, ToElement: 9}); r.IsError {
		t.Fatalf("drag to 9: %s", r.Text)
	}
	if len(scopes) != 6 || !slices.Contains(scopes[2].Places, "tab:5") || !slices.Contains(scopes[3].Places, "tab:5") || scopes[2].Key == scopes[4].Key || scopes[3].Key == scopes[5].Key {
		t.Fatalf("drag scopes = %+v, want distinct source and target keys on tab:5", scopes[2:])
	}
}

// Alternating web and desktop operations on the same browser must invalidate each other's
// pending risky approvals in both directions while keeping independent windows/tabs separate.
func TestWebAndDesktopMutationsInvalidateEachOther(t *testing.T) {
	chrome := platform.App{PID: 500, Name: "Google Chrome", BundleID: "com.google.Chrome", Path: "/Applications/Google Chrome.app"}
	ctl := withRules(t, rulesJSON(t, []string{appKey(chrome), "site:https://mail.example"}, nil, true))
	oldBrowserApp := browserAppOf
	browserAppOf = func(*Engine, int) platform.App { return chrome }
	t.Cleanup(func() { browserAppOf = oldBrowserApp })

	var captured []control.RiskyScope
	oldAsk := askRisky
	askRisky = func(_ *control.Controller, _ context.Context, _, _, _, _, _ string, scope control.RiskyScope, _ control.Aside) error {
		captured = append(captured, scope)
		return nil
	}
	t.Cleanup(func() { askRisky = oldAsk })

	e := New(ctl)
	e.cursor = false
	fakeExtension(t, e.Browser, func(command string) map[string]any {
		switch command {
		case "tab":
			return map[string]any{"tabId": 5, "url": "https://mail.example/compose", "origin": "https://mail.example"}
		case "name":
			return map[string]any{"name": "Send", "url": "https://mail.example/compose"}
		case "snapshot":
			return map[string]any{"mode": "full"}
		}
		return map[string]any{"done": true}
	})

	if r := e.webClick("s1", webClickArgs{TabID: 5, Element: 1}); r.IsError {
		t.Fatalf("webClick: %s", r.Text)
	}
	win42 := target{app: chrome, win: platform.Window{ID: 42, Title: "Compose - Google Chrome"}}
	btn := &platform.Node{ID: 14, Window: 42, Role: "AXButton", Label: "Send"}
	if err := e.confirmRisky("s1", win42, "click", "Send", btn, ""); err != nil {
		t.Fatalf("desktop confirmRisky: %v", err)
	}
	if len(captured) != 2 {
		t.Fatalf("captured %d scopes, want 2", len(captured))
	}
	webScope, deskScope := captured[0], captured[1]
	if !slices.Contains(webScope.Places, "tab:5") || !slices.Contains(webScope.Places, desktopOf(chrome)) {
		t.Fatalf("web scope missing desktop crossover place: %+v", webScope.Places)
	}
	if !slices.Contains(deskScope.Places, windowPlace(win42)) || !slices.Contains(deskScope.Places, webOf(chrome)) {
		t.Fatalf("desktop scope missing web crossover place: %+v", deskScope.Places)
	}

	// Verify real InvalidateRisky crossover in both directions:
	// 1. Desktop mutation on Chrome Window 42 invalidates webScope (via desktopOf(chrome)).
	// 2. Web mutation on Chrome Tab 5 invalidates deskScope (via webOf(chrome)).
	// 3. Desktop mutation on Chrome Window 43 does NOT overlap deskScope's Window 42 places.
	win43 := target{app: chrome, win: platform.Window{ID: 43, Title: "Other"}}
	deskMut42 := []string{windowPlace(win42), appPlace(chrome), desktopOf(chrome)}
	deskMut43 := []string{windowPlace(win43), appPlace(chrome), desktopOf(chrome)}
	webMut5 := []string{tabPlace(5), webOf(chrome)}
	webMut6 := []string{tabPlace(6), webOf(chrome)}

	overlaps := func(a, b []string) bool {
		for _, x := range a {
			if slices.Contains(b, x) {
				return true
			}
		}
		return false
	}
	if !overlaps(webScope.Places, deskMut42) {
		t.Error("desktop mutation on Chrome did not invalidate web risky approval")
	}
	if !overlaps(deskScope.Places, webMut5) {
		t.Error("web mutation on Chrome did not invalidate desktop risky approval")
	}
	if overlaps(deskScope.Places, deskMut43) {
		t.Error("desktop mutation on Chrome window 43 falsely invalidated window 42")
	}
	if overlaps(webScope.Places, webMut6) {
		t.Error("web mutation on tab 6 falsely invalidated tab 5")
	}
}

func TestWebDragDestinationAndAncestorPaymentConfirm(t *testing.T) {
	ctl := withRules(t, `{"allow": ["site:https://shop.example"], "confirm_risky": true}`)
	e := New(ctl)
	e.cursor = false
	var titles []string
	origAsk := askRisky
	askRisky = func(_ *control.Controller, _ context.Context, _, _, title, _, _ string, _ control.RiskyScope, _ control.Aside) error {
		titles = append(titles, title)
		return errors.New("cancelled")
	}
	t.Cleanup(func() { askRisky = origAsk })

	calls := 0
	fakeExtension(t, e.Browser, func(command string) map[string]any {
		switch command {
		case "name":
			calls++
			if calls == 1 {
				return map[string]any{"name": "Card 1", "url": "https://shop.example/items"}
			}
			return map[string]any{"name": "Trash", "url": "https://shop.example/items"}
		}
		return map[string]any{"done": true}
	})

	at := browser.At{TabID: 3, ExpectOrigin: "https://shop.example"}
	tab := browser.TabNow{Tab: browser.Tab{ID: 3, URL: "https://shop.example/items", Origin: "https://shop.example"}}
	_, err := e.webConfirmDrag("s", &at, tab, 1, 2, "press:2:0:0:-1")
	if err == nil || len(titles) != 1 || !strings.Contains(titles[0], "Trash") {
		t.Fatalf("expected risky confirmation for drag target only, got err=%v titles=%v", err, titles)
	}

	// Ancestor frame payment URL should be detected even when top and leaf URLs are neutral.
	at.FrameURLs = []string{"https://shop.example/", "https://pay.example/%E6%94%B6%E9%93%B6%E5%8F%B0", "https://widget.example/card"}
	if !control.PaymentPage(at.FrameURLs[1]) {
		t.Fatal("expected percent-encoded Chinese payment ancestor URL to match")
	}
	if !emptyTab("edge://newtab/") || emptyTab("edge://settings/") {
		t.Fatal("emptyTab should match Edge new tab and reject Edge settings")
	}
}

func TestWebTabsAndFramesBlockTrailingDotDeniedSite(t *testing.T) {
	ctl := withRules(t, `{"allow": ["site:*"], "deny": ["site:https://bank.example"]}`)
	e := New(ctl)
	e.cursor = false
	fakeExtension(t, e.Browser, func(command string) map[string]any {
		switch command {
		case "tabs":
			return map[string]any{"tabs": []map[string]any{
				{"tabId": 1, "title": "Secret Bank", "url": "https://bank.example./balance", "origin": "https://bank.example."},
				{"tabId": 2, "title": "Docs", "url": "https://docs.example/page", "origin": "https://docs.example"},
			}}
		case "tab":
			return map[string]any{
				"tabId": 2, "title": "Docs", "url": "https://docs.example/page", "origin": "https://docs.example",
				"frames": []string{"https://bank.example.", "https://widget.example"},
			}
		}
		return map[string]any{"done": true}
	})

	r := e.webTabs("s1", webTabsArgs{})
	if strings.Contains(r.Text, "Secret Bank") || strings.Contains(r.Text, "bank.example") {
		t.Fatalf("denied trailing-dot tab leaked in browser_tabs: %s", r.Text)
	}
	at, _, err := e.tabAt("s1", 2)
	if err != nil {
		t.Fatalf("tabAt: %v", err)
	}
	if !slices.Contains(at.Kept, "https://bank.example.") || slices.Contains(at.Frames, "https://bank.example.") {
		t.Fatalf("denied trailing-dot frame not kept out: kept=%v frames=%v", at.Kept, at.Frames)
	}
}

func TestWebConfirmChecksEveryPaymentPageInChain(t *testing.T) {
	ctl := withRules(t, `{"allow": ["site:*"], "confirm_risky": true}`)
	e := New(ctl)
	e.cursor = false
	// Confirm outer checkout page first so it sits in the 10-minute payment cache.
	sub := ctl.Subscribe(nil)
	defer ctl.Unsubscribe(sub)
	<-sub.C // snapshot

	at := browser.At{
		TabID:        3,
		ExpectOrigin: "https://shop.example",
		FrameURLs:    []string{"https://shop.example/checkout", "https://cashier.other/pay"},
	}
	// Pre-allow outer checkout page via a real ConfirmPayment call answered "allow".
	doneOuter := make(chan error, 1)
	go func() {
		doneOuter <- ctl.ConfirmPayment(context.Background(), "s1", "", "shop.example/checkout", "", webSubjects(at), nil)
	}()
	ev := <-sub.C
	if ev.Type != "request.opened" {
		t.Fatalf("outer event = %+v", ev)
	}
	if err := ctl.Respond(control.Answer{ID: ev.Request.ID, Action: "allow"}); err != nil {
		t.Fatalf("respond outer: %v", err)
	}
	if err := <-doneOuter; err != nil {
		t.Fatalf("outer payment confirm failed: %v", err)
	}
	<-sub.C // request.closed

	// Now webAskVerb across [outer, inner] must still prompt for inner cashier.other/pay.
	doneInner := make(chan error, 1)
	go func() {
		_, err := e.webAskVerb("s1", at, "click", "Continue", "click Continue", "", at.FrameURLs...)
		doneInner <- err
	}()
	select {
	case ev = <-sub.C:
		if ev.Type != "request.opened" || !strings.Contains(ev.Request.Body, "cashier.other/pay") {
			t.Fatalf("expected payment prompt for inner cashier.other/pay, got %+v", ev)
		}
		_ = ctl.Respond(control.Answer{ID: ev.Request.ID, Action: "block"})
		if err := <-doneInner; err == nil {
			t.Fatal("expected inner payment prompt block to return error")
		}
	case err := <-doneInner:
		t.Fatalf("inner payment page was skipped after outer was cached (err=%v)", err)
	}
}

func TestWebDragConfirmsDropPointByOffset(t *testing.T) {
	ctl := withRules(t, `{"allow": ["site:https://shop.example"], "confirm_risky": true}`)
	e := New(ctl)
	e.cursor = false
	var titles []string
	origAsk := askRisky
	askRisky = func(_ *control.Controller, _ context.Context, _, _, title, _, _ string, _ control.RiskyScope, _ control.Aside) error {
		titles = append(titles, title)
		return errors.New("cancelled")
	}
	t.Cleanup(func() { askRisky = origAsk })

	pressed := false
	fakeExtension(t, e.Browser, func(command string) map[string]any {
		switch command {
		case "tab":
			return map[string]any{"tabId": 3, "url": "https://shop.example/board", "origin": "https://shop.example"}
		case "name":
			return map[string]any{"name": "Note 1", "url": "https://shop.example/board", "kind": "div"}
		case "spots":
			return map[string]any{
				"from":   map[string]any{"x": 100, "y": 100},
				"to":     map[string]any{"x": 300, "y": 100},
				"width":  800,
				"height": 600,
				"drop":   map[string]any{"name": "Delete zone", "url": "https://shop.example/board", "kind": "div"},
			}
		case "press":
			pressed = true
			return map[string]any{"done": true}
		}
		return map[string]any{"done": true}
	})

	r := e.webPressIn("s1", 3, webPress{from: 1, dx: 200, dy: 0, mode: modePage, reach: true, verb: "Dragged element 1"})
	if !r.IsError || pressed {
		t.Fatalf("expected offset drag onto Delete zone to be cancelled before press; isError=%v pressed=%v text=%s", r.IsError, pressed, r.Text)
	}
	if len(titles) != 1 || !strings.Contains(titles[0], "Delete zone") {
		t.Fatalf("expected risky confirmation for drop point, got titles=%v", titles)
	}
}

func TestSameDropDetectsRowTargetOrIdentityChange(t *testing.T) {
	rowA, rowB := "Row A", "Row B"
	base := &browser.Subject{
		Name: "Delete", Kind: "button", URL: "https://shop.example/list",
		To: "https://shop.example/del/1", About: &rowA, Submit: "Confirm", SubmitTo: "/del/1",
	}
	same := &browser.Subject{
		Name: "Delete", Kind: "button", URL: "https://shop.example/list",
		To: "https://shop.example/del/1", About: &rowA, Submit: "Confirm", SubmitTo: "/del/1",
	}
	if !sameDrop(base, same) {
		t.Fatal("identical drop subjects should match")
	}
	diffRow := *same
	diffRow.About = &rowB
	if sameDrop(base, &diffRow) {
		t.Fatal("same-name button in another row must not match")
	}
	diffTo := *same
	diffTo.To = "https://shop.example/del/2"
	if sameDrop(base, &diffTo) {
		t.Fatal("same-name button with different target URL must not match")
	}
	diffSubmit := *same
	diffSubmit.SubmitTo = "/del/2"
	if sameDrop(base, &diffSubmit) {
		t.Fatal("same-name button with different submit target must not match")
	}
	base.DropID, same.DropID = 1, 1
	diffID := *same
	diffID.DropID = 2
	if sameDrop(base, &diffID) {
		t.Fatal("different drop element identity must not match even with identical text")
	}
}

// Both window and foreground web drags must re-check the drop target after the final move
// and before releasing the mouse button so reordering a list mid-drag cancels the drop.
func TestWebPressWindowAndForegroundCancelBeforeReleaseWhenDropChanges(t *testing.T) {
	origWin, origApps := findBrowserWindow, findBrowserApps
	origPressWin, origPressFG, origRunFG := pressWindow, pressForeground, runInForeground
	origTakes, origThere, origOwned, origGets, origMove, origMouse, origStays := frontTakes, windowThere, windowOwned, inputGets, placePointer, pointerNow, keyboardStays
	origRisky := askRisky
	t.Cleanup(func() {
		findBrowserWindow, findBrowserApps = origWin, origApps
		pressWindow, pressForeground, runInForeground = origPressWin, origPressFG, origRunFG
		frontTakes, windowThere, windowOwned, inputGets, placePointer, pointerNow, keyboardStays = origTakes, origThere, origOwned, origGets, origMove, origMouse, origStays
		askRisky = origRisky
	})
	runInForeground = func(_ *Engine, _ target, _ [][2]float64, fn func() error) error { return fn() }

	const browserPID = 4242
	win := platform.Window{ID: 77, X: 0, Y: 0, W: 900, H: 700, Onscreen: true}
	findBrowserWindow = func(int, browser.Rect) browserView {
		return browserView{win: win, ext: browser.Rect{X: 0, Y: 0, W: 900, H: 700}, scale: 1}
	}
	findBrowserApps = func() ([]platform.App, error) {
		return []platform.App{{PID: 0, Name: "Chrome"}}, nil
	}
	frontTakes = func(target, float64, float64) bool { return true }
	windowThere = func(float64, float64) uint32 { return win.ID }
	windowOwned = func(int, uint32) bool { return true }
	inputGets = func(uint32) error { return nil }
	var px, py float64
	placePointer = func(x, y float64) { px, py = x, y }
	pointerNow = func() (float64, float64) { return px, py }
	keyboardStays = func(int, uint32) bool { return true }
	askRisky = func(_ *control.Controller, _ context.Context, _, _, _, _, _ string, _ control.RiskyScope, _ control.Aside) error {
		return nil
	}

	for _, mode := range []webMode{modeWindow, modeForeground} {
		t.Run(map[webMode]string{modeWindow: "window", modeForeground: "foreground"}[mode], func(t *testing.T) {
			ctl := withRules(t, `{"allow": ["site:https://shop.example"], "confirm_risky": true}`)
			e := New(ctl)
			e.cursor = false
			e.Browser = browser.NewHub()

			var mu sync.Mutex
			swapped := false
			fakeExtension(t, e.Browser, func(command string) map[string]any {
				switch command {
				case "tab":
					return map[string]any{"tabId": 3, "url": "https://shop.example/list", "origin": "https://shop.example"}
				case "subject":
					return map[string]any{"name": "Card", "url": "https://shop.example/list", "kind": "div"}
				case "show":
					return map[string]any{"before": 0}
				case "showBack":
					return map[string]any{}
				case "spots":
					mu.Lock()
					isSwapped := swapped
					mu.Unlock()
					drop := map[string]any{
						"name": "Delete", "url": "https://shop.example/list", "kind": "button",
						"to": "https://shop.example/del/1", "about": "Row A", "dropId": 1,
					}
					if isSwapped {
						drop = map[string]any{
							"name": "Delete", "url": "https://shop.example/list", "kind": "button",
							"to": "https://shop.example/del/2", "about": "Row B", "dropId": 2,
						}
					}
					return map[string]any{
						"visible": true, "width": 800, "height": 600, "zoom": 1,
						"origin": map[string]any{"x": 0, "y": 100},
						"scale":  map[string]any{"x": 1, "y": 1},
						"window": map[string]any{"x": 0, "y": 0, "w": 900, "h": 700},
						"from":   map[string]any{"x": 100, "y": 100},
						"to":     map[string]any{"x": 300, "y": 100},
						"drop":   drop,
					}
				}
				return map[string]any{"done": true}
			})

			releaseErr := error(nil)
			pressWindow = func(target platform.Target, pts []platform.PathPoint, _ float64, _ int, _ uint64, _ bool) error {
				if err := target.Before(); err != nil {
					return err
				}
				mu.Lock()
				swapped = true
				mu.Unlock()
				if target.BeforeRelease == nil {
					t.Fatal("window drag did not set Target.BeforeRelease")
				}
				if err := target.BeforeRelease(); err != nil {
					releaseErr = err
					return platform.UnwrapRetreat(err)
				}
				return nil
			}
			pressForeground = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
				if err := before(0); err != nil {
					return err
				}
				last := pts[len(pts)-1]
				placePointer(last.X, last.Y)
				mu.Lock()
				swapped = true
				mu.Unlock()
				if err := before(len(pts)); err != nil {
					if !platform.IsRetreat(err) {
						t.Fatalf("foreground release abort must request retreating to start point, got %T: %v", err, err)
					}
					releaseErr = err
					return platform.UnwrapRetreat(err)
				}
				return nil
			}

			r := e.webPressIn("s1", 3, webPress{from: 1, dx: 200, dy: 0, mode: mode, reach: true, verb: "Dragged element 1"})
			if !r.IsError || releaseErr == nil {
				t.Fatalf("expected drag to be cancelled before release when drop target swapped mid-drag; isError=%v releaseErr=%v text=%s", r.IsError, releaseErr, r.Text)
			}
		})
	}
}

// If the user switches windows, moves the mouse, or another window of the same browser
// covers the drop point while a foreground drag waits for the browser's pre-release drop
// check, both release and the outer inForeground cleanup must leave the user's pointer and
// front window untouched, never rewrite the error as keysKept, and report drag cancellation.
func TestWebPressForegroundUserTakeoverDuringReleaseCheck(t *testing.T) {
	origWin, origApps := findBrowserWindow, findBrowserApps
	origPressFG := pressForeground
	origTakes, origThere, origApart, origOwned, origGets, origMove, origMouse, origStays, origInt := frontTakes, windowThere, windowApart, windowOwned, inputGets, placePointer, pointerNow, keyboardStays, interrupted
	origAdmin, origFront, origAct, origKbdIn, origPtIn, origKeysOnly, origKeysKept, origRelMods, origHasKbd, origWarp, origRestore, origGuard, origIdle := fgAdminHolds, fgUserFront, fgActivate, fgKeyboardIn, fgPointIn, fgKeysOnlyTo, fgKeysKept, fgReleaseMods, fgHasKeyboard, fgWarpMouse, fgRestoreAfter, fgGuardFocus, fgWaitIdle
	origActDelay, origSettleDelay := fgActivateDelay, fgSettleDelay
	origRisky := askRisky
	t.Cleanup(func() {
		findBrowserWindow, findBrowserApps = origWin, origApps
		pressForeground = origPressFG
		frontTakes, windowThere, windowApart, windowOwned, inputGets, placePointer, pointerNow, keyboardStays, interrupted = origTakes, origThere, origApart, origOwned, origGets, origMove, origMouse, origStays, origInt
		fgAdminHolds, fgUserFront, fgActivate, fgKeyboardIn, fgPointIn, fgKeysOnlyTo, fgKeysKept, fgReleaseMods, fgHasKeyboard, fgWarpMouse, fgRestoreAfter, fgGuardFocus, fgWaitIdle = origAdmin, origFront, origAct, origKbdIn, origPtIn, origKeysOnly, origKeysKept, origRelMods, origHasKbd, origWarp, origRestore, origGuard, origIdle
		fgActivateDelay, fgSettleDelay = origActDelay, origSettleDelay
		askRisky = origRisky
	})

	const browserPID = 0
	const otherAppPID = 999
	win := platform.Window{ID: 77, X: 0, Y: 0, W: 900, H: 700, Onscreen: true}
	findBrowserWindow = func(int, browser.Rect) browserView {
		return browserView{win: win, ext: browser.Rect{X: 0, Y: 0, W: 900, H: 700}, scale: 1}
	}
	findBrowserApps = func() ([]platform.App, error) {
		return []platform.App{{PID: browserPID, Name: "Chrome"}}, nil
	}
	fgAdminHolds = func() error { return nil }
	fgUserFront = func(int) front { return front{pid: otherAppPID, window: 0} } // macOS always has prev.window == 0
	fgActivate = func(int, uint32) error { return nil }
	fgKeyboardIn = func(int, uint32) bool { return true }
	fgPointIn = func(int, uint32, float64, float64) bool { return true }
	fgKeysKept = func() int { return 0 }
	fgWaitIdle = func(*Engine) error { return nil }
	fgActivateDelay, fgSettleDelay = 0, 0
	windowOwned = func(int, uint32) bool { return true }
	inputGets = func(uint32) error { return nil }
	interrupted = func() bool { return false }
	askRisky = func(_ *control.Controller, _ context.Context, _, _, _, _, _ string, _ control.RiskyScope, _ control.Aside) error {
		return nil
	}

	cases := []struct {
		name             string
		stage            string // "before_press", "before_press_spots", "mid_drag", "release_check"
		switchWin        bool
		moveMouse        bool
		sameBrowserCover bool
		winPointOut      bool
		swapTarget       bool
		spotsErr         bool
	}{
		{"before_press_pointer_moved", "before_press", false, true, false, false, false, false},
		{"before_press_during_spots_ok", "before_press_spots", false, true, false, false, false, false},
		{"before_press_during_spots_error", "before_press_spots", false, true, false, false, false, true},
		{"hold_before_first_move_pointer_moved", "mid_drag", false, true, false, false, false, false},
		{"mid_drag_window_switched", "mid_drag", true, false, false, false, false, false},
		{"mid_drag_other_window_same_app_windows", "mid_drag", false, false, false, true, false, false},
		{"window_switched_drop_changed", "release_check", true, false, false, false, true, false},
		{"window_switched_drop_unchanged", "release_check", true, false, false, false, false, false},
		{"pointer_moved_drop_changed", "release_check", false, true, false, false, true, false},
		{"pointer_moved_drop_unchanged", "release_check", false, true, false, false, false, false},
		{"same_browser_other_window_covered", "release_check", false, false, true, false, false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctl := withRules(t, `{"allow": ["site:https://shop.example"], "confirm_risky": true}`)
			e := New(ctl)
			e.cursor = false
			e.Browser = browser.NewHub()

			var mu sync.Mutex
			px, py := 15.0, 25.0 // user's original pointer before UCU took front
			inFocus := true
			pointInTarget := true
			topWin := win.ID
			inBeforePressSpots := false
			inReleaseCheck := false
			warpCalls, restoreCalls, guardCalls, relModsCalls, keysOnlyEndCalls, showBackCalls := 0, 0, 0, 0, 0, 0

			placePointer = func(x, y float64) {
				mu.Lock()
				px, py = x, y
				mu.Unlock()
			}
			pointerNow = func() (float64, float64) {
				mu.Lock()
				defer mu.Unlock()
				return px, py
			}
			keyboardStays = func(int, uint32) bool {
				mu.Lock()
				defer mu.Unlock()
				return inFocus
			}
			fgHasKeyboard = func(int) bool {
				mu.Lock()
				defer mu.Unlock()
				return inFocus
			}
			frontTakes = func(target, float64, float64) bool {
				mu.Lock()
				defer mu.Unlock()
				return inFocus && pointInTarget
			}
			windowThere = func(float64, float64) uint32 {
				mu.Lock()
				defer mu.Unlock()
				return topWin
			}
			windowApart = func(t target, other uint32) bool {
				if tc.winPointOut {
					return false // mirrors Windows BelongsTo returning true
				}
				return other != t.win.ID
			}
			fgKeysOnlyTo = func(int) func() {
				return func() {
					mu.Lock()
					keysOnlyEndCalls++
					mu.Unlock()
				}
			}
			fgReleaseMods = func() {
				mu.Lock()
				relModsCalls++
				mu.Unlock()
			}
			fgWarpMouse = func(x, y float64) {
				mu.Lock()
				warpCalls++
				px, py = x, y
				mu.Unlock()
			}
			fgRestoreAfter = func(front, target) {
				mu.Lock()
				restoreCalls++
				mu.Unlock()
			}
			fgGuardFocus = func(int, uint32, front, time.Duration, int) {
				mu.Lock()
				guardCalls++
				mu.Unlock()
			}

			fakeExtension(t, e.Browser, func(command string) map[string]any {
				switch command {
				case "tab":
					return map[string]any{"tabId": 3, "url": "https://shop.example/list", "origin": "https://shop.example"}
				case "subject":
					return map[string]any{"name": "Card", "url": "https://shop.example/list", "kind": "div"}
				case "show":
					return map[string]any{"shownBefore": 99}
				case "showBack":
					mu.Lock()
					showBackCalls++
					mu.Unlock()
					return map[string]any{}
				case "spots":
					mu.Lock()
					duringPrePress := inBeforePressSpots
					checking := inReleaseCheck
					if duringPrePress {
						if tc.moveMouse {
							px += 60
							py += 40
						}
						if tc.spotsErr {
							mu.Unlock()
							return map[string]any{"refused": "timeout", "error": "page slow"}
						}
					}
					if checking {
						if tc.switchWin {
							inFocus = false
						}
						if tc.moveMouse {
							px += 60
							py += 40
						}
						if tc.sameBrowserCover {
							topWin = 88 // another window of the same browser covers the drop point
						}
					}
					mu.Unlock()
					drop := map[string]any{
						"name": "Delete", "url": "https://shop.example/list", "kind": "button",
						"to": "https://shop.example/del/1", "about": "Row A", "dropId": 1,
					}
					if checking && tc.swapTarget {
						drop = map[string]any{
							"name": "Delete", "url": "https://shop.example/list", "kind": "button",
							"to": "https://shop.example/del/2", "about": "Row B", "dropId": 2,
						}
					}
					return map[string]any{
						"visible": true, "width": 800, "height": 600, "zoom": 1,
						"origin": map[string]any{"x": 0, "y": 100},
						"scale":  map[string]any{"x": 1, "y": 1},
						"window": map[string]any{"x": 0, "y": 0, "w": 900, "h": 700},
						"from":   map[string]any{"x": 100, "y": 100},
						"to":     map[string]any{"x": 300, "y": 100},
						"drop":   drop,
					}
				}
				return map[string]any{"done": true}
			})

			var releaseErr error
			var userX, userY float64
			pressForeground = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
				switch tc.stage {
				case "before_press":
					mu.Lock()
					px += 50
					py += 30
					mu.Unlock()
					releaseErr = before(0)
					userX, userY = pointerNow()
					return platform.UnwrapRetreat(releaseErr)
				case "before_press_spots":
					mu.Lock()
					inBeforePressSpots = true
					mu.Unlock()
					releaseErr = before(0)
					userX, userY = pointerNow()
					return platform.UnwrapRetreat(releaseErr)
				}
				if err := before(0); err != nil {
					return err
				}
				if tc.stage == "mid_drag" {
					mu.Lock()
					if tc.switchWin {
						inFocus = false
					}
					if tc.moveMouse {
						px += 60
						py += 40
					}
					if tc.winPointOut {
						pointInTarget = false
					}
					mu.Unlock()
					releaseErr = before(1)
					userX, userY = pointerNow()
					return platform.UnwrapRetreat(releaseErr)
				}
				last := pts[len(pts)-1]
				placePointer(last.X, last.Y)
				mu.Lock()
				inReleaseCheck = true
				mu.Unlock()
				releaseErr = before(len(pts))
				userX, userY = pointerNow()
				return platform.UnwrapRetreat(releaseErr)
			}

			r := e.webPressIn("s1", 3, webPress{from: 1, dx: 200, dy: 0, mode: modeForeground, reach: true, verb: "Dragged element 1"})
			if !r.IsError {
				t.Fatalf("expected drag error after takeover; got success: %s", r.Text)
			}
			if !errors.Is(releaseErr, errDragTakeover) {
				t.Fatalf("expected errDragTakeover, got: %T %v", releaseErr, releaseErr)
			}
			if strings.Contains(r.Text, keysKept) {
				t.Fatalf("takeover error must not be rewritten as keysKept; got: %s", r.Text)
			}
			if releaseErr == nil || platform.IsRetreat(releaseErr) {
				t.Fatalf("takeover must abort in place (not Retreat), got: %T %v", releaseErr, releaseErr)
			}
			if warpCalls != 0 {
				t.Fatalf("inForeground warped mouse %d times after takeover (pointer moved from (%g,%g) to (%g,%g))", warpCalls, userX, userY, px, py)
			}
			if restoreCalls != 0 || guardCalls != 0 {
				t.Fatalf("inForeground touched focus after takeover: restoreCalls=%d guardCalls=%d", restoreCalls, guardCalls)
			}
			if showBackCalls != 0 {
				t.Fatalf("expected no ShowBack tab switch after user takeover, got %d calls", showBackCalls)
			}
			if relModsCalls != 1 || keysOnlyEndCalls != 1 {
				t.Fatalf("expected modifiers and key tap cleanup once, got relMods=%d keysOnlyEnd=%d", relModsCalls, keysOnlyEndCalls)
			}
		})
	}
}

// Once a drag has started pressing, a mid-drag target movement ("changed") before release
// must not trigger automatic retries (up to 3x) in page, window or foreground mode.
func TestWebDragDoesNotRetryAfterPressStarted(t *testing.T) {
	origWin, origApps := findBrowserWindow, findBrowserApps
	origPressWin, origPressFG := pressWindow, pressForeground
	origTakes, origThere, origApart, origOwned, origGets, origMove, origMouse, origStays, origInt := frontTakes, windowThere, windowApart, windowOwned, inputGets, placePointer, pointerNow, keyboardStays, interrupted
	origAdmin, origFront, origAct, origKbdIn, origPtIn, origKeysOnly, origKeysKept, origRelMods, origHasKbd, origWarp, origRestore, origGuard, origIdle := fgAdminHolds, fgUserFront, fgActivate, fgKeyboardIn, fgPointIn, fgKeysOnlyTo, fgKeysKept, fgReleaseMods, fgHasKeyboard, fgWarpMouse, fgRestoreAfter, fgGuardFocus, fgWaitIdle
	origActDelay, origSettleDelay := fgActivateDelay, fgSettleDelay
	t.Cleanup(func() {
		findBrowserWindow, findBrowserApps = origWin, origApps
		pressWindow, pressForeground = origPressWin, origPressFG
		frontTakes, windowThere, windowApart, windowOwned, inputGets, placePointer, pointerNow, keyboardStays, interrupted = origTakes, origThere, origApart, origOwned, origGets, origMove, origMouse, origStays, origInt
		fgAdminHolds, fgUserFront, fgActivate, fgKeyboardIn, fgPointIn, fgKeysOnlyTo, fgKeysKept, fgReleaseMods, fgHasKeyboard, fgWarpMouse, fgRestoreAfter, fgGuardFocus, fgWaitIdle = origAdmin, origFront, origAct, origKbdIn, origPtIn, origKeysOnly, origKeysKept, origRelMods, origHasKbd, origWarp, origRestore, origGuard, origIdle
		fgActivateDelay, fgSettleDelay = origActDelay, origSettleDelay
	})

	win := platform.Window{ID: 77, X: 0, Y: 0, W: 900, H: 700, Onscreen: true}
	findBrowserWindow = func(int, browser.Rect) browserView {
		return browserView{win: win, ext: browser.Rect{X: 0, Y: 0, W: 900, H: 700}, scale: 1}
	}
	findBrowserApps = func() ([]platform.App, error) {
		return []platform.App{{PID: 0, Name: "Chrome"}}, nil
	}
	fgAdminHolds = func() error { return nil }
	fgUserFront = func(int) front { return front{pid: 999, window: 0} }
	fgActivate = func(int, uint32) error { return nil }
	fgKeyboardIn = func(int, uint32) bool { return true }
	fgPointIn = func(int, uint32, float64, float64) bool { return true }
	fgKeysOnlyTo = func(int) func() { return func() {} }
	fgKeysKept = func() int { return 0 }
	fgReleaseMods = func() {}
	fgHasKeyboard = func(int) bool { return true }
	fgWarpMouse = func(float64, float64) {}
	fgRestoreAfter = func(front, target) {}
	fgGuardFocus = func(int, uint32, front, time.Duration, int) {}
	fgWaitIdle = func(*Engine) error { return nil }
	fgActivateDelay, fgSettleDelay = 0, 0
	frontTakes = func(target, float64, float64) bool { return true }
	windowThere = func(float64, float64) uint32 { return win.ID }
	windowApart = func(target, uint32) bool { return false }
	windowOwned = func(int, uint32) bool { return true }
	inputGets = func(uint32) error { return nil }
	keyboardStays = func(int, uint32) bool { return true }
	interrupted = func() bool { return false }

	for _, mode := range []webMode{modePage, modeWindow, modeForeground} {
		t.Run(map[webMode]string{modePage: "page", modeWindow: "window", modeForeground: "foreground"}[mode], func(t *testing.T) {
			ctl := withRules(t, `{"allow": ["site:https://shop.example"], "confirm_risky": true}`)
			e := New(ctl)
			e.cursor = false
			e.Browser = browser.NewHub()

			var mu sync.Mutex
			px, py := 10.0, 10.0
			placePointer = func(x, y float64) { mu.Lock(); px, py = x, y; mu.Unlock() }
			pointerNow = func() (float64, float64) { mu.Lock(); defer mu.Unlock(); return px, py }

			pressAttempts := 0
			inRelease := false
			fakeExtension(t, e.Browser, func(command string) map[string]any {
				switch command {
				case "tab":
					return map[string]any{"tabId": 3, "url": "https://shop.example/board", "origin": "https://shop.example"}
				case "subject":
					return map[string]any{"name": "Item", "url": "https://shop.example/board", "kind": "div"}
				case "show":
					mu.Lock()
					inRelease = false
					mu.Unlock()
					return map[string]any{"shownBefore": 0}
				case "showBack":
					return map[string]any{}
				case "press":
					mu.Lock()
					pressAttempts++
					mu.Unlock()
					// pressAlong returns "drag_changed" (not "changed") once mousedown has fired.
					return map[string]any{"refused": "drag_changed", "error": "element 2 moved after drag started"}
				case "spots":
					mu.Lock()
					rel := inRelease
					mu.Unlock()
					if rel {
						return map[string]any{"refused": browser.Changed, "error": "element 2, where the drag was to end, has moved or is gone"}
					}
					return map[string]any{
						"visible": true, "width": 800, "height": 600, "zoom": 1,
						"origin": map[string]any{"x": 0, "y": 100},
						"scale":  map[string]any{"x": 1, "y": 1},
						"window": map[string]any{"x": 0, "y": 0, "w": 900, "h": 700},
						"from":   map[string]any{"x": 100, "y": 100},
						"to":     map[string]any{"x": 300, "y": 100},
						"toMid":  map[string]any{"x": 300, "y": 100},
						"drop":   map[string]any{"name": "Slot", "url": "https://shop.example/board", "kind": "div", "dropId": 1},
					}
				}
				return map[string]any{"done": true}
			})

			pressWindow = func(target platform.Target, _ []platform.PathPoint, _ float64, _ int, _ uint64, _ bool) error {
				mu.Lock()
				pressAttempts++
				inRelease = false
				mu.Unlock()
				if err := target.Before(); err != nil {
					return err
				}
				mu.Lock()
				inRelease = true
				mu.Unlock()
				return platform.UnwrapRetreat(target.BeforeRelease())
			}
			pressForeground = func(pts []platform.PathPoint, _ float64, _ int, _ uint64, before func(int) error) error {
				mu.Lock()
				pressAttempts++
				inRelease = false
				mu.Unlock()
				if err := before(0); err != nil {
					return err
				}
				last := pts[len(pts)-1]
				placePointer(last.X, last.Y)
				mu.Lock()
				inRelease = true
				mu.Unlock()
				return platform.UnwrapRetreat(before(len(pts)))
			}

			r := e.webPressIn("s1", 3, webPress{from: 1, to: 2, mode: mode, reach: true, verb: "Dragged element 1 to element 2"})
			if !r.IsError {
				t.Fatalf("expected drag error when destination shifted before release; got %s", r.Text)
			}
			if pressAttempts != 1 {
				t.Fatalf("drag that already started must not auto-retry; got %d attempts", pressAttempts)
			}
			if strings.Contains(r.Text, "nothing was done") {
				t.Fatalf("error after drag started must not claim nothing was done: %s", r.Text)
			}
		})
	}
}

// If the user begins moving the mouse or switches windows during the post-release settle
// pause of a completed foreground drag, inForeground must skip restoring the old pointer
// and focus without turning the completed drag into an error.
func TestInForegroundSkipsRestoreWhenUserActsDuringSettle(t *testing.T) {
	origTakes, origStays, origInt, origMove, origMouse := frontTakes, keyboardStays, interrupted, placePointer, pointerNow
	origAdmin, origFront, origAct, origKbdIn, origPtIn, origKeysOnly, origKeysKept, origRelMods, origHasKbd, origWarp, origRestore, origGuard, origIdle := fgAdminHolds, fgUserFront, fgActivate, fgKeyboardIn, fgPointIn, fgKeysOnlyTo, fgKeysKept, fgReleaseMods, fgHasKeyboard, fgWarpMouse, fgRestoreAfter, fgGuardFocus, fgWaitIdle
	origActDelay, origSettleDelay := fgActivateDelay, fgSettleDelay
	t.Cleanup(func() {
		frontTakes, keyboardStays, interrupted, placePointer, pointerNow = origTakes, origStays, origInt, origMove, origMouse
		fgAdminHolds, fgUserFront, fgActivate, fgKeyboardIn, fgPointIn, fgKeysOnlyTo, fgKeysKept, fgReleaseMods, fgHasKeyboard, fgWarpMouse, fgRestoreAfter, fgGuardFocus, fgWaitIdle = origAdmin, origFront, origAct, origKbdIn, origPtIn, origKeysOnly, origKeysKept, origRelMods, origHasKbd, origWarp, origRestore, origGuard, origIdle
		fgActivateDelay, fgSettleDelay = origActDelay, origSettleDelay
	})

	for _, kind := range []string{"pointer_moved", "window_switched"} {
		t.Run(kind, func(t *testing.T) {
			var mu sync.Mutex
			px, py := 15.0, 25.0
			inFocus := true
			warpCalls, restoreCalls, guardCalls := 0, 0, 0

			fgAdminHolds = func() error { return nil }
			fgUserFront = func(int) front { return front{pid: 999, window: 0} }
			fgActivate = func(int, uint32) error { return nil }
			fgKeyboardIn = func(int, uint32) bool { return true }
			fgPointIn = func(int, uint32, float64, float64) bool { return true }
			fgKeysKept = func() int { return 0 }
			fgReleaseMods = func() {}
			fgHasKeyboard = func(int) bool { mu.Lock(); defer mu.Unlock(); return inFocus }
			fgWaitIdle = func(*Engine) error { return nil }
			fgActivateDelay = 0
			fgSettleDelay = 20 * time.Millisecond
			interrupted = func() bool { return false }
			keyboardStays = func(int, uint32) bool { mu.Lock(); defer mu.Unlock(); return inFocus }
			pointerNow = func() (float64, float64) { mu.Lock(); defer mu.Unlock(); return px, py }
			fgWarpMouse = func(float64, float64) { mu.Lock(); warpCalls++; mu.Unlock() }
			fgRestoreAfter = func(front, target) { mu.Lock(); restoreCalls++; mu.Unlock() }
			fgGuardFocus = func(int, uint32, front, time.Duration, int) { mu.Lock(); guardCalls++; mu.Unlock() }
			fgKeysOnlyTo = func(int) func() {
				return func() {}
			}

			e := New(nil)
			userActive := false
			tgt := target{app: platform.App{PID: 10, Name: "Chrome"}, win: platform.Window{ID: 77, X: 0, Y: 0, W: 900, H: 700}, userActive: &userActive}
			err := e.inForeground(tgt, [][2]float64{{100, 200}, {300, 200}}, func() error {
				mu.Lock()
				px, py = 300, 200
				mu.Unlock()
				// Simulate user acting during the post-release settle window.
				go func() {
					time.Sleep(5 * time.Millisecond)
					mu.Lock()
					if kind == "pointer_moved" {
						px += 50
					} else {
						inFocus = false
					}
					mu.Unlock()
				}()
				return nil
			})
			if err != nil {
				t.Fatalf("completed drag must stay succeeded when user acts during settle, got: %v", err)
			}
			if !userActive {
				t.Fatal("expected userActive to be set so tab restore is also skipped")
			}
			if warpCalls != 0 || restoreCalls != 0 || guardCalls != 0 {
				t.Fatalf("post-release restore disturbed user during settle: warp=%d restore=%d guard=%d", warpCalls, restoreCalls, guardCalls)
			}
		})
	}
}

// Retrying an offset browser_drag after the user approved the resolved drop target while away
// must consume that drop approval before invalidating tab grants, rather than wiping tab grants
// ahead of webConfirmDrop and prompting repeatedly.
func TestWebDragOffsetLateDropApprovalNotClearedOnRetry(t *testing.T) {
	ctl := withRules(t, `{"allow": ["site:https://shop.example"], "confirm_risky": true}`)
	e := New(ctl)
	e.cursor = false

	var order []string
	origAsk, origInv := askRisky, invalidateRisky
	t.Cleanup(func() { askRisky, invalidateRisky = origAsk, origInv })
	askRisky = func(_ *control.Controller, _ context.Context, _, _, _, _, _ string, scope control.RiskyScope, _ control.Aside) error {
		order = append(order, "ask:"+scope.Key)
		return nil
	}
	invalidateRisky = func(c *control.Controller, places ...string) {
		order = append(order, "invalidate:"+strings.Join(places, ","))
		origInv(c, places...)
	}

	fakeExtension(t, e.Browser, func(command string) map[string]any {
		switch command {
		case "tab":
			return map[string]any{"tabId": 7, "url": "https://shop.example/board", "origin": "https://shop.example"}
		case "name":
			return map[string]any{"name": "Item 1", "url": "https://shop.example/board"}
		case "spots":
			return map[string]any{
				"width": 800, "height": 600, "visible": true,
				"from": map[string]any{"x": 100, "y": 100},
				"to":   map[string]any{"x": 300, "y": 100},
				"drop": map[string]any{"name": "Delete", "url": "https://shop.example/board", "dropId": 42},
			}
		case "press":
			order = append(order, "press")
			return map[string]any{"done": true, "same": true, "dropped": true}
		case "snapshot":
			return map[string]any{"mode": "full"}
		}
		return map[string]any{"done": true}
	})

	if r := e.webDrag("s1", webDragArgs{TabID: 7, Element: 1, DX: 200, DY: 0}); r.IsError {
		t.Fatalf("webDrag failed: %s", r.Text)
	}
	askIdx, invBeforeAsk, invAfterAsk, pressIdx := -1, false, false, -1
	for i, ev := range order {
		switch {
		case strings.HasPrefix(ev, "ask:") && askIdx < 0:
			askIdx = i
		case strings.HasPrefix(ev, "invalidate:"):
			if askIdx < 0 {
				invBeforeAsk = true
			} else if pressIdx < 0 {
				invAfterAsk = true
			}
		case ev == "press" && pressIdx < 0:
			pressIdx = i
		}
	}
	if askIdx < 0 || pressIdx < 0 {
		t.Fatalf("missing ask or press in order: %v", order)
	}
	if invBeforeAsk {
		t.Fatalf("tab risky grants were invalidated BEFORE webConfirmDrop ran (would wipe late drop approval on retry): %v", order)
	}
	if !invAfterAsk {
		t.Fatalf("tab risky grants were not invalidated between webConfirmDrop and press: %v", order)
	}
}

// browser_find and tab keyword lookup respect site approval and privacy boundaries:
// approved tabs resolve without requesting window_titles; denied sites and unapproved
// titles stay hidden and never receive a find command.
func TestWebFindAndTabKeyword(t *testing.T) {
	ctl := withRules(t, `{"allow": ["site:https://shop.example"], "deny": ["site:https://bank.example", "window_titles"], "confirm_risky": false}`)
	e := New(ctl)
	e.cursor = false
	sent := fakeExtension(t, e.Browser, func(command string) map[string]any {
		switch command {
		case "tabs":
			return map[string]any{"tabs": []map[string]any{
				{"tabId": 11, "title": "Orders List", "url": "https://shop.example/orders", "origin": "https://shop.example", "active": false, "focused": false, "idle": 20},
				{"tabId": 12, "title": "Private Bank", "url": "https://bank.example/vault", "origin": "https://bank.example", "active": false, "focused": false, "idle": 10},
				{"tabId": 13, "title": "Secret Notes", "url": "https://notes.example/secret", "origin": "https://notes.example", "active": false, "focused": false, "idle": 5},
				{"tabId": 14, "title": "Shop Home", "url": "https://shop.example/", "origin": "https://shop.example", "active": true, "focused": true, "idle": 0},
			}}
		case "tab":
			return map[string]any{
				"tabId": 11, "title": "Orders List", "url": "https://shop.example/orders",
				"origin": "https://shop.example", "frames": []string{"https://bank.example"},
			}
		case "find":
			return map[string]any{
				"title": "Orders List", "url": "https://shop.example/orders",
				"text": "D1007 Qingdao 322\n  [4] button \"View\"", "matches": 7, "shown": 2, "totalLines": 200,
			}
		}
		return map[string]any{"done": true}
	})

	// 1. Approved tab matches by title/URL keyword without prompting for window_titles.
	r := e.webFind("s1", webFindArgs{Tab: "orders", Text: "Qingdao", Limit: 5})
	if r.IsError || !strings.Contains(r.Text, "Tab 11:") || !strings.Contains(r.Text, "D1007 Qingdao 322") || !strings.Contains(r.Text, "Matched 7 of 200") {
		t.Fatalf("webFind by approved tab keyword failed: %+v", r)
	}
	got := sent()
	foundFind := false
	for _, cmd := range got {
		if strings.HasPrefix(cmd, "find ") {
			foundFind = true
			if !strings.Contains(cmd, `"kept":["https://bank.example"]`) || !strings.Contains(cmd, `"text":"Qingdao"`) {
				t.Errorf("find args missing kept or text: %s", cmd)
			}
		}
	}
	if !foundFind {
		t.Fatalf("expected find command to be sent, got: %v", got)
	}

	// 2. Denied site and unapproved titles are never matched or queried.
	beforeCount := len(sent())
	for _, query := range []string{"Private Bank", "Secret Notes"} {
		r = e.webFind("s1", webFindArgs{Tab: flexTab(query), Text: "vault"})
		if !r.IsError {
			t.Fatalf("expected error for hidden tab %q, got: %+v", query, r)
		}
	}
	for _, cmd := range sent()[beforeCount:] {
		if strings.HasPrefix(cmd, "find ") {
			t.Fatalf("find must not be sent for a denied or unapproved tab: %s", cmd)
		}
	}

	// 3. Active tab resolves directly via tab="active".
	r = e.webFind("s1", webFindArgs{Tab: "active", Text: "Shop"})
	if r.IsError {
		t.Fatalf("webFind tab=active failed: %+v", r)
	}

	// 4. Numeric tab id passed in tab (as int or string) resolves to that tab, while a port
	// number that is not a tab id still falls through to URL matching.
	var a webFindArgs
	if err := json.Unmarshal([]byte(`{"tab": 11, "text": "Qingdao"}`), &a); err != nil {
		t.Fatalf("flexTab numeric unmarshal failed: %v", err)
	}
	if r = e.webFind("s1", a); r.IsError || !strings.Contains(r.Text, "Tab 11:") {
		t.Fatalf("webFind with numeric tab failed: %+v", r)
	}
}

// Mutating actions by tab name must not silently hit another tab of the same title after
// the user switches to it: multiple matches stop and list tab IDs, unless this session has
// read exactly one of them; explicit tab="active" and read-only lookups keep working.
func TestWebMutateDuplicateTabNames(t *testing.T) {
	ctl := withRules(t, `{"allow": ["site:https://shop.example"], "confirm_risky": false}`)
	e := New(ctl)
	e.cursor = false
	focusedID := 11
	sent := fakeExtension(t, e.Browser, func(command string) map[string]any {
		switch command {
		case "tabs":
			return map[string]any{"tabs": []map[string]any{
				{"tabId": 11, "title": "编辑订单", "url": "https://shop.example/order/1", "origin": "https://shop.example", "active": focusedID == 11, "focused": focusedID == 11, "idle": map[bool]int{true: 0, false: 10}[focusedID == 11]},
				{"tabId": 12, "title": "编辑订单", "url": "https://shop.example/order/2", "origin": "https://shop.example", "active": focusedID == 12, "focused": focusedID == 12, "idle": map[bool]int{true: 0, false: 5}[focusedID == 12]},
				{"tabId": 13, "title": "订单汇总", "url": "https://shop.example/summary", "origin": "https://shop.example", "active": false, "focused": false, "idle": 30},
			}}
		case "tab":
			return map[string]any{"tabId": focusedID, "title": "编辑订单", "url": "https://shop.example/order", "origin": "https://shop.example"}
		case "snapshot":
			return map[string]any{"title": "编辑订单", "url": "https://shop.example/order/1", "text": "Order 1", "mode": "full"}
		case "close":
			return map[string]any{"closed": true}
		case "navigate":
			return map[string]any{"url": "https://shop.example/done", "went": true}
		}
		return map[string]any{"done": true}
	})

	// 1. Two tabs share the title and neither has been read in this session: close by name
	// must stop and list both tab IDs instead of closing either one.
	before := len(sent())
	r := e.webClose("s1", webCloseArgs{Tab: "编辑订单"})
	if !r.IsError || !strings.Contains(r.Text, "11") || !strings.Contains(r.Text, "12") {
		t.Fatalf("close by ambiguous title must refuse and list candidate tab IDs, got: %+v", r)
	}
	for _, cmd := range sent()[before:] {
		if strings.HasPrefix(cmd, "close ") {
			t.Fatalf("ambiguous close must not send close command: %s", cmd)
		}
	}

	// 2. Navigate by ambiguous title also stops.
	before = len(sent())
	r = e.webNavigate("s1", webNavigateArgs{Tab: "编辑订单", URL: "https://shop.example/done"})
	if !r.IsError || !strings.Contains(r.Text, "11") || !strings.Contains(r.Text, "12") {
		t.Fatalf("navigate by ambiguous title must refuse and list candidates, got: %+v", r)
	}
	for _, cmd := range sent()[before:] {
		if strings.HasPrefix(cmd, "navigate ") {
			t.Fatalf("ambiguous navigate must not send navigate command: %s", cmd)
		}
	}

	// 3. Unique title match still works directly.
	r = e.webNavigate("s1", webNavigateArgs{Tab: "订单汇总", URL: "https://shop.example/done"})
	if r.IsError {
		t.Fatalf("unique title navigate should succeed, got: %+v", r)
	}

	// 4. Read-only lookup by ambiguous title still works.
	r = e.webRead("s1", webReadArgs{Tab: "编辑订单"})
	if r.IsError {
		t.Fatalf("read-only webRead on ambiguous title should still succeed, got: %+v", r)
	}

	// 5. Session s1 has now read tab 11 (and not 12). Even if the user switches focus to
	// tab 12, mutating by name targets tab 11 (the sole candidate read in this session).
	focusedID = 12
	before = len(sent())
	r = e.webClose("s1", webCloseArgs{Tab: "编辑订单"})
	if r.IsError {
		t.Fatalf("close by title when session read only tab 11 should succeed, got: %+v", r)
	}
	closed11 := false
	for _, cmd := range sent()[before:] {
		if strings.HasPrefix(cmd, "close ") {
			if !strings.Contains(cmd, `"tabId":11`) {
				t.Fatalf("expected close on tab 11, got: %s", cmd)
			}
			closed11 = true
		}
	}
	if !closed11 {
		t.Fatalf("expected close command for tab 11, got: %v", sent()[before:])
	}

	// 6. When a session has read BOTH duplicate tabs, mutating by name must still refuse.
	focusedID = 11
	if r = e.webRead("s2", webReadArgs{Tab: "编辑订单"}); r.IsError {
		t.Fatalf("s2 read tab 11 failed: %+v", r)
	}
	focusedID = 12
	if r = e.webRead("s2", webReadArgs{Tab: "编辑订单"}); r.IsError {
		t.Fatalf("s2 read tab 12 failed: %+v", r)
	}
	r = e.webClose("s2", webCloseArgs{Tab: "编辑订单"})
	if !r.IsError || !strings.Contains(r.Text, "11") || !strings.Contains(r.Text, "12") {
		t.Fatalf("close when session read both candidates must refuse, got: %+v", r)
	}

	// 7. Explicit tab="active" keeps working even with duplicate titles.
	before = len(sent())
	r = e.webClose("s2", webCloseArgs{Tab: "active"})
	if r.IsError {
		t.Fatalf("explicit tab=active should succeed, got: %+v", r)
	}
	closed12 := false
	for _, cmd := range sent()[before:] {
		if strings.HasPrefix(cmd, "close ") && strings.Contains(cmd, `"tabId":12`) {
			closed12 = true
		}
	}
	if !closed12 {
		t.Fatalf("explicit tab=active should close tab 12, got: %v", sent()[before:])
	}
}

// In run_script, duplicate tab titles must still allow non-mutating scroll and hover, and
// re-acquiring the tab by explicit numeric id in the same script must allow mutations.
func TestProgramDuplicateTabScrollAndRebindByID(t *testing.T) {
	ctl := withRules(t, `{"allow": ["site:https://shop.example"], "confirm_risky": false}`)
	e := New(ctl)
	e.cursor = false
	fakeExtension(t, e.Browser, func(command string) map[string]any {
		switch command {
		case "tabs":
			return map[string]any{"tabs": []map[string]any{
				{"tabId": 11, "title": "编辑订单", "url": "https://shop.example/order/1", "origin": "https://shop.example", "active": true, "focused": true, "idle": 0},
				{"tabId": 12, "title": "编辑订单", "url": "https://shop.example/order/2", "origin": "https://shop.example", "active": false, "focused": false, "idle": 5},
			}}
		case "tab":
			return map[string]any{"tabId": 11, "title": "编辑订单", "url": "https://shop.example/order/1", "origin": "https://shop.example"}
		case "elements":
			return map[string]any{"title": "编辑订单", "url": "https://shop.example/order/1", "items": []map[string]any{
				{"id": 1, "role": "button", "name": "详情", "x": 10, "y": 10, "w": 40, "h": 20},
			}}
		case "scroll":
			return map[string]any{"done": true, "moved": true, "up": false, "down": true}
		case "hover":
			return map[string]any{"done": true}
		case "close":
			return map[string]any{"closed": true}
		}
		return map[string]any{"done": true}
	})

	// 1. Scroll and hover on an ambiguous named tab must succeed; close on that same handle
	// must refuse; re-acquiring by numeric id in the same script must allow close.
	res := e.Call("s-prog", "test", "run_script", json.RawMessage(`{"code":"const a = tab(\"编辑订单\"); const sc = a.scroll(\"down\", 1); a.hover(\"详情\"); let refused = \"\"; try { a.close(); } catch (e) { refused = e.message; } tab(11).close(); return { moved: sc.moved, refused };"}`))
	if res.IsError {
		t.Fatalf("program failed unexpectedly: %+v", res)
	}
	if !strings.Contains(res.Text, `"moved":true`) || !strings.Contains(res.Text, "2 tabs match") {
		t.Fatalf("expected scroll/hover/tab(11).close to work while a.close refused, got:\n%s", res.Text)
	}
}
