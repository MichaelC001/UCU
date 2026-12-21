package engine

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"ucu/internal/platform"
)

//go:embed testdata/page.html
var testPage []byte

//go:embed testdata/modifier-selection.html
var modifierSelectionPage []byte

// pageEvents is what the pages report: the page's name, the event and its value.
type pageEvents struct {
	sync.Mutex
	all []pageEvent
}

type pageEvent struct{ Page, Event, Value string }

func (p *pageEvents) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/nothing" { // the browser keeps the page it shows
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.URL.Path == "/event" {
		b, _ := io.ReadAll(r.Body)
		var ev pageEvent
		_ = json.Unmarshal(b, &ev)
		p.add(ev)
		return
	}
	if mail := r.URL.Query().Get("mail"); mail != "" {
		p.add(pageEvent{r.URL.Query().Get("w"), "sent", mail})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.URL.Path == "/modifier-selection" {
		_, _ = w.Write(modifierSelectionPage)
		return
	}
	_, _ = w.Write(testPage)
}

func (p *pageEvents) add(ev pageEvent) {
	p.Lock()
	defer p.Unlock()
	p.all = append(p.all, ev)
}

func (p *pageEvents) got(want pageEvent) bool {
	return within(3*time.Second, func() bool {
		p.Lock()
		defer p.Unlock()
		for _, ev := range p.all {
			if ev == want {
				return true
			}
		}
		return false
	})
}

// last is the newest value of an event of a page, once it is what was expected or 3 s went by.
func (p *pageEvents) last(page, event, want string) (value string) {
	within(3*time.Second, func() bool {
		p.Lock()
		defer p.Unlock()
		for _, ev := range p.all {
			if ev.Page == page && ev.Event == event {
				value = ev.Value
			}
		}
		return value == want
	})
	return value
}

// twoWindows is the installed Chrome, with a profile of its own and signed in nowhere: one
// window for the agent, and one in front that stands for the user's.
type twoWindows struct {
	pid         int
	agent, user uint32
	events      *pageEvents
	address     string // of the test page
}

func startChrome(t *testing.T) twoWindows {
	t.Helper()
	return startChromeAt(t, "/")
}

func startChromeAt(t *testing.T, path string) twoWindows {
	t.Helper()
	info, found := platform.FindApp("chrome.exe")
	if !found {
		t.Skip("Chrome is not installed")
	}
	events := &pageEvents{}
	srv := httptest.NewServer(events)
	t.Cleanup(srv.Close)
	profile := t.TempDir()
	start := func(args ...string) *exec.Cmd {
		cmd := exec.Command(info.Path, append([]string{"--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check", "--disable-sync"}, args...)...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return cmd
	}
	chrome := start("--window-position=60,60", "--window-size=900,760", srv.URL+path+"?w=Agent")
	t.Cleanup(func() { _ = chrome.Process.Kill(); _ = chrome.Wait(); time.Sleep(time.Second) })
	// The page's window may be another process's than the one started: on 2026-12-13 none of
	// that one's showed it within 20 s, while a Chrome window of another came. Found by title.
	pid := 0
	window := func(title string) (id uint32) {
		within(20*time.Second, func() bool {
			all, _ := platform.OpenWindows()
			for owner, wins := range all {
				for _, w := range wins {
					if strings.Contains(w.Title, "ucu "+title) && (pid == 0 || owner == pid) {
						id, pid = w.ID, owner
					}
				}
			}
			return id != 0
		})
		if id == 0 {
			own, _ := platform.Windows(chrome.Process.Pid)
			t.Fatalf("no Chrome window %q; the process started, %d, has %+v", title, chrome.Process.Pid, own)
		}
		return id
	}
	two := twoWindows{events: events, address: srv.URL}
	two.agent = window("Agent")
	two.pid = pid
	if pid != chrome.Process.Pid { // ended by its windows, as the process may be another's
		t.Logf("the page is in process %d, not in %d that was started", pid, chrome.Process.Pid)
		t.Cleanup(func() {
			for _, w := range []uint32{two.agent, two.user} {
				_ = platform.AXWindow(pid, w, "close", 0, 0, 0, 0)
			}
			time.Sleep(time.Second)
		})
	}
	// Of two starts, one showed no page to the first look (Edge on Windows, 2026-12-12).
	if snap, err := platform.AXSnapshot(pid, two.agent, maxNodes, 0, 0); err != nil || !platform.HasPage(snap.Nodes) {
		t.Errorf("the first look after the start found no page (%v)", err)
		// What tells a browser that is slow from one that never lists its page (round 57).
		began, came := time.Now(), false
		for !came && time.Since(began) < 20*time.Second {
			time.Sleep(time.Second)
			snap, err = platform.AXSnapshot(pid, two.agent, maxNodes, 0, 0)
			came = err == nil && platform.HasPage(snap.Nodes)
		}
		t.Logf("the page came: %v, %.0f s later; other Chrome processes run: %v", came, time.Since(began).Seconds(), pid != chrome.Process.Pid)
		logTree(t, pid, two.agent)
	}
	_ = start("--new-window", srv.URL+path+"?w=User").Wait()
	two.user = window("User")
	time.Sleep(2 * time.Second)
	return two
}

// bringFront puts a window in front, standing down any background focus watch on its pid
// first so an earlier background action does not immediately send the window back.
func bringFront(t *testing.T, pid int, w uint32) {
	t.Helper()
	standDown(pid)
	_ = platform.Activate(pid, w)
	if !within(3*time.Second, func() bool { return platform.KeyboardWindow() == w }) {
		t.Fatalf("window 0x%x (pid %d) did not come to the front; foreground is now 0x%x", w, pid, platform.KeyboardWindow())
	}
}

// With the user in one window of Chrome and the agent in another, a click brought the
// agent's window forward 9 times of 12, and once a window had been in front and given back,
// every key typed after was lost (2026-12-12).
func TestChromeBesideTheUser(t *testing.T) {
	e, call := testEngine(t)
	other := startForm(t)
	two := startChrome(t)
	pid, agent, user, events := two.pid, two.agent, two.user, two.events
	do := func(tool string, args map[string]any) string {
		t.Helper()
		return call(tool, onWindow(pid, agent, args))
	}
	want := func(event, value string) {
		t.Helper()
		if !events.got(pageEvent{"Agent", event, value}) {
			events.Lock()
			t.Errorf("the page did not get %s %q; it got %v", event, value, events.all)
			events.Unlock()
		}
	}

	// The user in the other window of Chrome: none of this needs the focus.
	bringFront(t, pid, user)
	fronts, stop := watchFront()
	do("click", map[string]any{"target": "Count up"})
	want("count", "1")
	do("click", map[string]any{"target": "Count up"})
	want("count", "2")
	do("type_text", map[string]any{"target": "Name field", "text": "陈默然"})
	want("name", "陈默然")
	do("click", map[string]any{"target": "Take part"})
	want("part", "true")
	do("type_text", map[string]any{"target": "Mail field", "text": "a@example.com"})
	do("click", map[string]any{"target": "Go on"})
	want("sent", "a@example.com")
	stop()
	neverInFront(t, *fronts, agent)

	// What needs it takes the front for a moment while nobody is at the keyboard, and gives
	// it back. Letters, digits and shifted keys must carry their physical KeyboardEvent.code.
	do("set_value", map[string]any{"target": "City", "value": "上海"})
	want("city", "上海")
	do("click", map[string]any{"target": "Name field", "foreground": true})
	do("press_key", map[string]any{"key": "End"})
	want("key", "End")
	want("code", "End")
	do("press_key", map[string]any{"key": "j 7 shift+k"})
	for _, key := range []string{"j", "7", "shift+K"} {
		want("key", key)
	}
	for _, code := range []string{"KeyJ", "Digit7", "shift+KeyK"} {
		want("code", code)
	}
	if !within(2*time.Second, func() bool { return platform.KeyboardWindow() == user }) {
		t.Error("the user's window of Chrome is not back in front")
	}

	// The user in another app. In front once and given back, the page still gets its keys.
	bringFront(t, other.pid, other.window)
	do("click", map[string]any{"target": "Name field", "foreground": true})
	if !within(2*time.Second, func() bool { return platform.KeyboardWindow() == other.window }) {
		t.Fatal("the user's app is not back in front")
	}
	fronts, stop = watchFront()
	do("press_key", map[string]any{"key": "Home"})
	want("key", "Home")
	// Text for a field that has the keyboard takes the place of what is selected in it, and a
	// field that keeps all it held is told of (VS Code, 2026-12-12).
	do("press_key", map[string]any{"key": "ctrl+a"})
	do("type_text", map[string]any{"target": "Name field", "text": "all new"})
	want("name", "all new")
	if said := do("type_text", map[string]any{"target": "Name field", "text": " too"}); !strings.Contains(said, `it now reads "all new too"`) {
		t.Errorf("text added to a field is reported as: %s", said)
	}
	do("type_text", map[string]any{"target": "Note field", "text": "one\ntwo\nthree"})
	want("note", "one\ntwo\nthree")
	// Two lines typed in the middle of a text: the second went after all of it (2026-12-12).
	do("press_key", map[string]any{"key": "ctrl+Home End"})
	do("type_text", map[string]any{"text": "1\n2"})
	want("note", "one1\n2\ntwo\nthree")
	// With Pinyin on, a letter pressed began a word of it (2026-12-13).
	do("click", map[string]any{"target": "Name field"})
	do("press_key", map[string]any{"key": "ctrl+a j 7 shift+k , shift+1 n i"})
	want("name", "j7K,!ni")
	do("set_value", map[string]any{"target": "Day", "value": "2026-12-25"})
	want("day", "2026-12-25")
	do("press_key", map[string]any{"key": "ctrl+l"})
	time.Sleep(300 * time.Millisecond)
	do("type_text", map[string]any{"text": "typed-into-address"})
	if f := platform.AXFocused(pid, agent); f == nil || f.Web || !strings.Contains(fmt.Sprint(f.Value), "typed-into-address") {
		t.Errorf("after ctrl+l the text is not in the address field: %+v", f)
	}
	do("press_key", map[string]any{"key": "Escape Escape"})

	// A click in the page takes the keyboard from the address field. No field has it then:
	// nothing is typed, and the agent is told; the text went into the address field, and from
	// there to the search engine (2026-12-12).
	do("click", map[string]any{"target": "Leave"})
	want("left", "")
	raw, _ := json.Marshal(onWindow(pid, agent, map[string]any{"text": "nowhere"}))
	if r := e.Call("test", "test", "type_text", raw); !r.IsError || !strings.Contains(r.Text, "nothing was typed") {
		t.Errorf("text with no field to go to: %s", r.Text)
	}
	do("press_key", map[string]any{"key": "Down"})
	want("key", "ArrowDown")
	// A page's shortcuts got keys without a name, which did nothing but have it write the same
	// text anew, and were "confirmed" (2026-12-12).
	if said := do("press_key", map[string]any{"key": "x"}); strings.Contains(said, "Result: confirmed") {
		t.Errorf("a key the page does nothing with is reported as: %s", said)
	}
	if said := do("press_key", map[string]any{"key": "j"}); !strings.Contains(said, "Result: confirmed") {
		t.Errorf("a key that moved to the next row is reported as: %s", said)
	}
	do("press_key", map[string]any{"key": "j 7 shift+k"})
	for _, key := range []string{"j", "7", "shift+K"} {
		want("key", key)
	}
	for _, code := range []string{"KeyJ", "Digit7", "shift+KeyK"} {
		want("code", code)
	}
	stop()
	neverInFront(t, *fronts, agent)
	if len(*fronts) > 1 {
		t.Errorf("the front changed: %v", *fronts)
	}
	do("click", map[string]any{"target": "Name field"})
	do("press_key", map[string]any{"key": "ctrl+a n i shift+k 7", "foreground": true})
	want("name", "niK7")

	// Sent back from the front, a window has nothing with the keyboard: an address was written
	// and not gone to, and reported as gone to (2026-12-12).
	do("click", map[string]any{"target": "Name field", "foreground": true})
	if !within(2*time.Second, func() bool { return platform.KeyboardWindow() == other.window }) {
		t.Fatal("the user's app is not back in front")
	}
	fronts, stop = watchFront()
	do("open_url", map[string]any{"url": two.address + "/?w=Agent&n=2"})
	want("opened", "2")
	if said := do("open_url", map[string]any{"url": two.address + "/nothing"}); !strings.Contains(said, "not confirmed") {
		t.Errorf("an address that brings no page is reported as: %s", said)
	}
	stop()
	neverInFront(t, *fronts, agent)
}

// Text for an editor in the window behind went into the window of the same browser the user
// was typing in, and an address or a new tab for it came to nothing, "confirmed" (Edge and
// Chrome on Windows, 2026-12-12). While the user types, what needs the front is refused and
// the rest is done without them noticing; once they pause it is done in front, and the front
// given back; and text never follows them into the window they go to.
func TestEditorBehindTheUser(t *testing.T) {
	e, call := testEngine(t)
	two := startChrome(t)
	on := func(window uint32, tool string, args map[string]any) string {
		t.Helper()
		return call(tool, onWindow(two.pid, window, args))
	}
	refused := func(tool string, args map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(onWindow(two.pid, two.agent, args))
		r := e.Call("test", "test", tool, raw)
		t.Logf("%s: %s", tool, r.Text)
		if !r.IsError || !strings.Contains(r.Text, "the user is in another window of this browser") {
			t.Errorf("%s needs the front, and was not refused while the user typed", tool)
		}
	}
	// What each window holds, as its page tells.
	holds := func(page, event, want string) {
		t.Helper()
		if got := two.events.last(page, event, want); got != want {
			t.Errorf("%s of the window %s holds %q, want %q", event, page, got, want)
		}
	}
	on(two.user, "click", map[string]any{"target": "Note field", "foreground": true})
	bringFront(t, two.pid, two.user)

	fronts, stop := watchFront()
	end := startTyping(two.pid, "the user types on ")
	time.Sleep(time.Second)
	refused("type_text", map[string]any{"target": "Editor", "text": "for the editor"})
	refused("press_key", map[string]any{"key": "j"})
	refused("open_url", map[string]any{"url": two.address + "/?w=Agent&n=2"})
	refused("open_url", map[string]any{"url": two.address + "/?w=Agent&n=3", "new_tab": true})
	on(two.agent, "click", map[string]any{"target": "Count up"})
	on(two.agent, "type_text", map[string]any{"target": "Name field", "text": "陈默然"})
	typed := end()
	stop()
	neverInFront(t, *fronts, two.agent)
	holds("User", "note", typed)
	holds("Agent", "count", "1")
	holds("Agent", "name", "陈默然")
	holds("Agent", "editor", "")
	holds("Agent", "opened", "null") // the first page, and no other

	// The user pauses: done in front, and given back.
	given := func() {
		t.Helper()
		if !within(2*time.Second, func() bool { return platform.KeyboardWindow() == two.user }) {
			t.Error("the user's window is not back in front")
		}
		holds("User", "note", typed)
	}
	on(two.agent, "type_text", map[string]any{"target": "Editor", "text": "for the editor"})
	holds("Agent", "editor", "for the editor")
	given()
	on(two.agent, "open_url", map[string]any{"url": two.address + "/?w=Agent&n=2"})
	holds("Agent", "opened", "2")
	given()
	on(two.agent, "open_url", map[string]any{"url": two.address + "/?w=Agent&n=3", "new_tab": true})
	holds("Agent", "opened", "3")
	given()

	// The user goes back to their window in the middle of it.
	went := make(chan bool)
	go func() {
		within(10*time.Second, func() bool { return platform.KeyboardWindow() == two.agent })
		time.Sleep(700 * time.Millisecond)
		went <- platform.Activate(two.pid, two.user) == nil
	}()
	raw, _ := json.Marshal(onWindow(two.pid, two.agent, map[string]any{"target": "Editor", "text": strings.Repeat("long ", 300)}))
	r := e.Call("test", "test", "type_text", raw)
	t.Logf("type_text: %s", r.Text)
	if !<-went {
		t.Fatal("the window that stands for the user's did not come to the front")
	}
	if !r.IsError || !strings.Contains(r.Text, "characters were typed") {
		t.Error("typing went on after the user had gone to their window, or does not tell how far it got")
	}
	time.Sleep(time.Second)
	given()
}

// A page may move the focus on as its field gets it: what was typed went into the field with
// the labels around it, as "confirmed". And text for a disabled field was "typed" while
// nothing was written (2026-12-13).
func TestChromeFieldsThatRefuse(t *testing.T) {
	e, call := testEngine(t)
	front := startForm(t)
	web := startChrome(t)
	bringFront(t, front.pid, front.window)
	typeInto := func(field, text string) Result {
		t.Helper()
		raw, _ := json.Marshal(onWindow(web.pid, web.agent, map[string]any{"target": field, "text": text}))
		r := e.Call("test", "test", "type_text", raw)
		t.Logf("%s: %s", field, r.Text)
		return r
	}
	for _, c := range []struct{ text, all string }{{"甲乙丙", "甲乙丙"}, {"丁", "甲乙丙丁"}} {
		r := typeInto("Restless field", c.text)
		if got := web.events.last("Agent", "restless", c.all); !r.IsError && got != c.all {
			t.Errorf("reported as typed, and the field holds %q instead of %q", got, c.all)
		} else if r.IsError && got == c.all {
			t.Errorf("reported as failed, and the field holds %q", got)
		}
	}
	if r := typeInto("Closed field", "戊"); !r.IsError || !strings.Contains(r.Text, "disabled") {
		t.Error("typing into a disabled field did not say so")
	}
	if got := web.events.last("Agent", "name", "-"); got != "" {
		t.Errorf("the field the page moved the focus to got %q", got)
	}
	call("type_text", onWindow(web.pid, web.agent, map[string]any{"target": "Name field", "text": "己"}))
	if got := web.events.last("Agent", "name", "己"); got != "己" {
		t.Errorf("the next field holds %q", got)
	}
}
