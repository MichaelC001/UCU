package browser

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestFramesRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	message := []byte(`{"id":"1","ok":true,"result":{"title":"订单"}}`)
	if err := WriteFrame(&buf, message); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFrame(&buf)
	if err != nil || !bytes.Equal(got, message) {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := ReadFrame(&buf); err != io.EOF {
		t.Fatalf("an empty stream ends the host: %v", err)
	}
}

// serveExtension links a stand-in for the extension to hub: answer gives the reply to
// each command, by its name and arguments as sent, name is the browser profile. The returned function unlinks it.
func serveExtension(hub *Hub, name string, answer func(command string, args json.RawMessage) map[string]any, away ...int) func() {
	toExtension, commands := io.Pipe()
	replies, fromExtension := io.Pipe()
	go hub.Serve(json.NewDecoder(replies), commands, 0)
	go func() {
		dec := json.NewDecoder(toExtension)
		for {
			var c struct {
				ID      string          `json:"id"`
				Command string          `json:"command"`
				Args    json.RawMessage `json:"args"`
			}
			if dec.Decode(&c) != nil {
				return
			}
			if c.Command == "hello" {
				_, _ = fmt.Fprintf(fromExtension, `{"id":%q,"ok":true,"result":{"instance":%q,"away":%d}}`+"\n", c.ID, name, append(away, -1)[0])
				continue
			}
			reply := answer(c.Command, c.Args)
			reply["id"] = c.ID
			line, _ := json.Marshal(reply)
			_, _ = fromExtension.Write(append(line, '\n'))
		}
	}()
	return func() { fromExtension.Close() }
}

// on is the hub as a call that nothing ends reaches it.
func on(hub *Hub) Calls { return hub.For(context.Background(), nil, nil) }

// The hub sends a command down the link and hands back the extension's reply; errors
// keep the extension's code, which the engine acts on (origin_changed).
func TestHubCallsTheExtension(t *testing.T) {
	linkWait = 50 * time.Millisecond
	hub := NewHub()
	if _, _, err := on(hub).Tabs("s"); Code(err) != "no_extension" {
		t.Fatalf("no extension linked: %v", err)
	}
	hub.Expect()
	defer serveExtension(hub, "a", func(command string, args json.RawMessage) map[string]any {
		if command == "snapshot" {
			return map[string]any{"ok": false, "code": OriginChanged, "error": "the tab moved"}
		}
		var at At
		_ = json.Unmarshal(args, &at)
		return map[string]any{"ok": true, "result": map[string]any{"tabId": at.TabID, "url": "https://example.com/"}}
	})()

	if got, err := on(hub).Tab(7); err != nil || got.ID != 7 || got.URL != "https://example.com/" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := on(hub).Snapshot(At{TabID: 7, ExpectOrigin: "https://example.com"}, Reading{Session: "s", MaxChars: 1000}); Code(err) != OriginChanged {
		t.Fatalf("the extension's error code must survive: %v", err)
	}
}

// Commands go out under the names background.js reads them by, a tab on no site without
// an origin to expect, and replies read back into their types (null as nothing).
func TestCommandsAsTheExtensionReadsThem(t *testing.T) {
	linkWait = time.Second
	hub := NewHub()
	var mu sync.Mutex
	sent := map[string]string{}
	defer serveExtension(hub, "a", func(command string, args json.RawMessage) map[string]any {
		mu.Lock()
		sent[command] = string(args)
		mu.Unlock()
		if command == "tabs" {
			return map[string]any{"ok": true, "result": map[string]any{"tabs": []any{map[string]any{
				"tabId": 4, "title": "New Tab", "url": "chrome://newtab/", "origin": nil, "focused": true, "group": nil, "ownGroup": false,
			}}}}
		}
		return map[string]any{"ok": true, "result": map[string]any{"done": true}}
	})()

	tabs, _, err := on(hub).Tabs("s1")
	if err != nil || len(tabs) != 1 || tabs[0].ID != 4 || tabs[0].Origin != "" || !tabs[0].Focused || tabs[0].Group != "" {
		t.Fatalf("tabs: %+v, %v", tabs, err)
	}
	if _, err := on(hub).Navigate(At{TabID: 4}, "https://example.com/"); err != nil {
		t.Fatal(err)
	}
	if _, err := on(hub).Type(At{TabID: 4, ExpectOrigin: "https://example.com"}, 9, "hi", true, 0, Group{Session: "s1", Title: "Codex", Color: "blue"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for command, want := range map[string]string{
		"tabs":     `{"session":"s1","groupId":null}`,
		"navigate": `{"tabId":4,"url":"https://example.com/"}`,
		"type":     `{"tabId":4,"expectOrigin":"https://example.com","element":9,"text":"hi","submit":true,"group":{"session":"s1","title":"Codex","color":"blue","id":null}}`,
	} {
		if sent[command] != want {
			t.Errorf("%s sent %s; want %s", command, sent[command], want)
		}
	}
}

// afterHello answers the hub's first command, which asks for the profile, and returns the id
// of the one after it.
func afterHello(commands *json.Decoder, replies io.Writer) string {
	var c struct{ ID, Command string }
	_ = commands.Decode(&c)
	if c.Command == "hello" {
		_, _ = fmt.Fprintf(replies, `{"id":%q,"ok":true,"result":{"instance":"a"}}`+"\n", c.ID)
		_ = commands.Decode(&c)
	}
	return c.ID
}

// A reply that comes in on a new link for a command sent on the old one (the extension or
// the daemon reconnected while the command ran) is not taken for the new link's reply.
func TestHubDropsRepliesMeantForAnotherLink(t *testing.T) {
	linkWait = time.Second
	hub := NewHub()
	toOld, oldCommands := io.Pipe()
	oldReplies, fromOld := io.Pipe()
	go hub.Serve(json.NewDecoder(oldReplies), oldCommands, 0)
	stale := make(chan string, 1)
	go func() { // takes one command and goes away without answering
		c := afterHello(json.NewDecoder(toOld), fromOld)
		stale <- c
		fromOld.Close()
	}()
	if _, err := on(hub).Tab(1); Code(err) != "no_extension" {
		t.Fatalf("the link went away: %v", err)
	}
	old := <-stale

	toNew, newCommands := io.Pipe()
	newReplies, fromNew := io.Pipe()
	defer fromNew.Close()
	go hub.Serve(json.NewDecoder(newReplies), newCommands, 0)
	go func() {
		c := afterHello(json.NewDecoder(toNew), fromNew)
		for _, answer := range []map[string]any{
			{"id": old, "ok": true, "result": map[string]any{"title": "old"}},
			{"id": c, "ok": true, "result": map[string]any{"title": "new"}},
		} {
			line, _ := json.Marshal(answer)
			_, _ = fromNew.Write(append(line, '\n'))
		}
	}()
	if got, err := on(hub).Tab(1); err != nil || got.Title != "new" {
		t.Fatalf("got %+v, %v; the late reply of the old link must be dropped", got, err)
	}
}

// An extension that stops reading holds no call past its time, the one waiting its turn
// to write included, and its link is dropped.
func TestHubCallsEndInTimeWhenTheLinkStopsReading(t *testing.T) {
	linkWait, callTimeout = time.Second, 200*time.Millisecond
	defer func() { callTimeout = 45 * time.Second }()
	hub := NewHub()
	daemonEnd, extensionEnd := net.Pipe() // nothing reads extensionEnd
	defer extensionEnd.Close()
	go hub.Serve(json.NewDecoder(daemonEnd), daemonEnd, 0)

	start := time.Now()
	var calls sync.WaitGroup
	for range 2 {
		calls.Go(func() {
			if _, err := on(hub).Tab(1); err == nil {
				t.Error("a call on a link that reads nothing cannot succeed")
			}
		})
	}
	calls.Wait()
	if waited := time.Since(start); waited > 3*callTimeout {
		t.Errorf("the calls took %s; their time is %s", waited, callTimeout)
	}
	for deadline := time.Now().Add(time.Second); hub.Connected(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the link that took no command is still in use")
		}
	}
}

// Chrome lets the host talk only to the extension its registration names.
func TestHostManifest(t *testing.T) {
	hosts := t.TempDir()
	if err := WriteHostManifest(hosts, "/x/ucu"); err != nil {
		t.Fatal(err)
	}
	manifest, _ := os.ReadFile(filepath.Join(hosts, HostName+".json"))
	if !strings.Contains(string(manifest), "chrome-extension://"+ExtensionID+"/") || !strings.Contains(string(manifest), `"/x/ucu"`) {
		t.Fatalf("host manifest: %s", manifest)
	}
}

// The extension's folder is synced whole: its _locales subfolder comes along (Chrome will
// not load an extension that names a default language without it), changed files are
// rewritten, and what the build no longer ships is removed.
func TestSyncDirCopiesFoldersAndRemovesWhatIsGone(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	write := func(root, rel, text string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(src, "manifest.json", "new")
	write(src, "_locales/en/messages.json", "en")
	write(src, "_locales/zh_CN/messages.json", "zh")
	write(dst, "manifest.json", "old")
	write(dst, "gone.js", "x")
	write(dst, "_locales/fr/messages.json", "fr")
	write(dst, "old/deep/file", "x")

	if err := syncDir(src, dst); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{"manifest.json": "new", "_locales/en/messages.json": "en", "_locales/zh_CN/messages.json": "zh"} {
		if got, err := os.ReadFile(filepath.Join(dst, rel)); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", rel, got, err, want)
		}
	}
	for _, rel := range []string{"gone.js", "_locales/fr", "old"} {
		if _, err := os.Stat(filepath.Join(dst, rel)); !os.IsNotExist(err) {
			t.Errorf("%s should be removed: %v", rel, err)
		}
	}
}

// A click that opens a dialog gets no answer until the dialog has one: the wait ends with
// what holds it up, and the click's own answer, with the tabs it opened, is not lost.
func TestHeldCommandIsAnsweredLater(t *testing.T) {
	hub := NewHub()
	toExtension, commands := io.Pipe()
	replies, fromExtension := io.Pipe()
	defer fromExtension.Close()
	go hub.Serve(json.NewDecoder(replies), commands, 0)
	got := make(chan string, 1)
	go func() {
		commands := json.NewDecoder(toExtension)
		got <- afterHello(commands, fromExtension)
		_, _ = io.Copy(io.Discard, toExtension)
	}()
	open := errors.New("a dialog is open")
	_, err := hub.For(context.Background(), nil, func(at At, _ string, _ time.Duration) error {
		if at.TabID != 5 {
			t.Errorf("asked about tab %d", at.TabID)
		}
		return open
	}).Click(At{TabID: 5}, 1, false, 0, Group{})
	var held *Held
	if !errors.As(err, &held) || !errors.Is(err, open) {
		t.Fatalf("the click returned %v", err)
	}
	var acted Answer
	if done, _ := held.Wait(10*time.Millisecond, &acted); done {
		t.Fatal("answered before the extension did")
	}
	_, _ = fmt.Fprintf(fromExtension, `{"id":%q,"ok":true,"result":{"opened":[{"tabId":8}]}}`+"\n", <-got)
	if done, err := held.Wait(5*time.Second, &acted); !done || err != nil || len(acted.Opened) != 1 || acted.Opened[0].ID != 8 {
		t.Errorf("%v %v %+v", done, err, acted)
	}
}

// A tab chosen in one browser is worked in there or not at all: when that browser's extension
// goes away, the other one's tab of the same number, perhaps of another account, is not it.
func TestTabStaysWithItsBrowser(t *testing.T) {
	linkWait = 50 * time.Millisecond
	hub := NewHub()
	var mu sync.Mutex
	clicked := map[string]string{}
	browser := func(name string) func() {
		return serveExtension(hub, name, func(command string, args json.RawMessage) map[string]any {
			switch command {
			case "tabs":
				return map[string]any{"ok": true, "result": map[string]any{"tabs": []any{map[string]any{"tabId": 7, "title": name}}}}
			case "click":
				mu.Lock()
				clicked[name] += string(args)
				mu.Unlock()
			}
			return map[string]any{"ok": true, "result": map[string]any{"tabId": 7, "title": name}}
		})
	}
	click := func(tab int) error {
		_, err := on(hub).Click(At{TabID: tab}, 1, false, 0, Group{})
		return err
	}
	closeA := browser("a")
	tabsA, _, err := on(hub).Tabs("s")
	if err != nil {
		t.Fatal(err)
	}
	defer browser("b")()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		hub.mu.Lock()
		n := len(hub.links)
		hub.mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the second browser did not link")
		}
	}
	if err := click(tabsA[0].ID); err != nil || !strings.Contains(clicked["a"], `"tabId":7`) {
		t.Fatalf("%v, clicked %v", err, clicked)
	}
	closeA()
	for ; ; time.Sleep(5 * time.Millisecond) {
		hub.mu.Lock()
		n := len(hub.links)
		hub.mu.Unlock()
		if n == 1 {
			break
		}
	}
	if err := click(tabsA[0].ID); Code(err) != "no_browser" || clicked["b"] != "" {
		t.Fatalf("%v, clicked %v", err, clicked)
	}
	tabsB, _, err := on(hub).Tabs("s")
	if err != nil || tabsB[0].ID == tabsA[0].ID {
		t.Fatalf("the other browser's tab is given out as %v, %v", tabsB, err)
	}
	if err := click(tabsB[0].ID); err != nil || !strings.Contains(clicked["b"], `"tabId":7`) {
		t.Fatalf("%v, clicked %v", err, clicked)
	}
	defer browser("a")() // its extension was only reloaded
	for deadline := time.Now().Add(5 * time.Second); click(tabsA[0].ID) != nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the tab is not found again in its browser")
		}
	}
}

// A call given up while the browser has its command tells the browser to leave it, and the
// agent that it may have been done.
func TestCancelReachesTheBrowser(t *testing.T) {
	linkWait = time.Second
	hub := NewHub()
	ctx, cancel := context.WithCancel(context.Background())
	left := make(chan string, 1)
	toExtension, commands := io.Pipe()
	replies, fromExtension := io.Pipe()
	defer fromExtension.Close()
	go hub.Serve(json.NewDecoder(replies), commands, 0)
	go func() {
		dec := json.NewDecoder(toExtension)
		id := afterHello(dec, fromExtension)
		cancel()
		var c struct {
			Command string
			Args    struct{ Call string }
		}
		for dec.Decode(&c) == nil && c.Command == "hello" { // it may come after the click
		}
		left <- fmt.Sprint(c.Command, " ", c.Args.Call == id)
	}()
	_, err := hub.For(ctx, nil, nil).Click(At{TabID: 5}, 1, false, 0, Group{})
	if Code(err) != "unknown" {
		t.Errorf("the click returned %v", err)
	}
	select {
	case got := <-left:
		if got != "cancel true" {
			t.Errorf("sent %s", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("the browser was not told")
	}
	if _, err := hub.For(ctx, nil, nil).Click(At{TabID: 5}, 1, false, 0, Group{}); Code(err) != "stopped" {
		t.Errorf("a command of a call that has ended: %v", err)
	}
}

// The daemon may end, or start anew, with a press under way. Chrome keeps the host and the
// extension linked then: the host has to tell the extension to stop.
func TestHostStopsTheExtensionWhenTheDaemonEnds(t *testing.T) {
	dir, err := os.MkdirTemp("", "ucu") // a socket's path has to be short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "s")
	daemon, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	chromeOut, hostIn := io.Pipe()
	hostOut, toChrome := io.Pipe()
	defer hostIn.Close()
	go RunHost(socket, []byte(`{"op":"browser_link"}`), chromeOut, toChrome)
	conn, err := daemon.Accept()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(conn, `{"id":"1","command":"press"}`+"\n")
	if frame, err := ReadFrame(hostOut); err != nil || !strings.Contains(string(frame), "press") {
		t.Fatalf("relayed %s, %v", frame, err)
	}
	conn.Close()
	daemon.Close()
	got := make(chan string, 1)
	go func() {
		frame, _ := ReadFrame(hostOut)
		got <- string(frame)
	}()
	select {
	case frame := <-got:
		if !strings.Contains(frame, `"command":"cancel"`) || !strings.Contains(frame, `"all":true`) {
			t.Errorf("sent %s", frame)
		}
	case <-time.After(5 * time.Second):
		t.Error("the extension was not told")
	}
}

func TestOldExtensionReply(t *testing.T) {
	for _, command := range []string{"elements", "name"} {
		var r reply
		if err := json.Unmarshal([]byte(fmt.Sprintf(`{"id":"1","ok":false,"code":"unknown_command","error":"unknown command %s"}`, command)), &r); err != nil {
			t.Fatal(err)
		}
		if err := r.read(command, nil); Code(err) != "unknown_command" || !strings.Contains(err.Error(), "reload UCU") {
			t.Errorf("no recovery instructions: %v", err)
		}
	}
}

func TestDisabledExtensionUpdate(t *testing.T) {
	home := t.TempDir()
	status := make(chan bool, 4)
	start := func() *Hub {
		h := NewHub()
		h.WatchExtension(home, "new", func(stale bool) { status <- stale })
		return h
	}
	h := start()
	handshake := func(build string) {
		t.Helper()
		ext, host := net.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.Serve(json.NewDecoder(host), host, 1)
		}()
		defer host.Close()
		defer ext.Close()
		ext.SetDeadline(time.Now().Add(3 * time.Second))
		// Drain through the trailing newline so the synchronous net.Pipe write in link.send completes.
		line, err := bufio.NewReader(ext).ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var req request
		if err := json.Unmarshal(line, &req); err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(ext, `{"id":%q,"ok":true,"result":{"instance":"test","build":%q,"away":0}}`+"\n", req.ID, build); err != nil {
			t.Fatal(err)
		}
		select {
		case stale := <-status:
			if stale != (build != "new") {
				t.Fatalf("stale=%t for %q", stale, build)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no extension status")
		}
		ext.Close()
		<-done
	}
	handshake("old")
	select {
	case <-status:
		t.Fatal("lost the reload notice when the outdated extension disconnected")
	default:
	}
	h = start()
	select {
	case stale := <-status:
		if !stale {
			t.Fatal("notice cleared before the extension reconnected")
		}
	default:
		t.Fatal("no notice after a daemon restart")
	}
	handshake("new")
	start()
	select {
	case <-status:
		t.Fatal("notice returned after a successful update")
	default:
	}
}

func TestUnusedProfileNoticeExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		home := t.TempDir()
		h := NewHub()
		shown := false
		h.WatchExtension(home, "new", func(on bool) { shown = on })
		h.extensionStatus("unused", true)
		time.Sleep(5 * 24 * time.Hour)
		h.extensionStatus("other", true)
		time.Sleep(3 * 24 * time.Hour)
		synctest.Wait()
		if !shown {
			t.Fatal("the second profile still needs to reload")
		}
		h.extensionStatus("other", false)
		if shown {
			t.Fatal("an unused profile keeps the notice on after seven days")
		}
		NewHub().WatchExtension(home, "new", func(on bool) { shown = on })
		if shown {
			t.Fatal("an expired notice returned on restart")
		}
		h.extensionStatus("last", true)
		time.Sleep(8 * 24 * time.Hour)
		synctest.Wait()
		if shown {
			t.Fatal("the notice stayed on without any further connections")
		}
	})
}
