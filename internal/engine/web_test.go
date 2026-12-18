package engine

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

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
	return ctl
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

	// Different drag/press destinations on a risky button produce distinct scopes bound to tab:5.
	elemName = "Send"
	if r := e.webDrag("s2", webDragArgs{TabID: 5, Element: 2, ToElement: 8}); r.IsError {
		t.Fatalf("drag to 8: %s", r.Text)
	}
	if r := e.webDrag("s2", webDragArgs{TabID: 5, Element: 2, ToElement: 9}); r.IsError {
		t.Fatalf("drag to 9: %s", r.Text)
	}
	if len(scopes) != 4 || !slices.Contains(scopes[2].Places, "tab:5") || scopes[2].Key == scopes[3].Key {
		t.Fatalf("drag scopes = %+v, want distinct keys on tab:5", scopes[2:])
	}
}

// Alternating web and desktop operations on the same browser must invalidate each other's
// pending risky approvals in both directions while keeping independent windows/tabs separate.
func TestWebAndDesktopMutationsInvalidateEachOther(t *testing.T) {
	ctl := withRules(t, `{"allow": ["com.google.Chrome", "site:https://mail.example"], "confirm_risky": true}`)
	chrome := platform.App{PID: 500, Name: "Google Chrome", BundleID: "com.google.Chrome", Path: "/Applications/Google Chrome.app"}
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
