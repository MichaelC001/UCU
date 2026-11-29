package browser

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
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
// each command, by its name and arguments as sent. The returned function unlinks it.
func serveExtension(hub *Hub, answer func(command string, args json.RawMessage) map[string]any) func() {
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
			reply := answer(c.Command, c.Args)
			reply["id"] = c.ID
			line, _ := json.Marshal(reply)
			_, _ = fromExtension.Write(append(line, '\n'))
		}
	}()
	return func() { fromExtension.Close() }
}

// The hub sends a command down the link and hands back the extension's reply; errors
// keep the extension's code, which the engine acts on (origin_changed).
func TestHubCallsTheExtension(t *testing.T) {
	linkWait = 50 * time.Millisecond
	hub := NewHub()
	if _, err := hub.Tabs("s", nil); Code(err) != "no_extension" {
		t.Fatalf("no extension linked: %v", err)
	}
	defer serveExtension(hub, func(command string, args json.RawMessage) map[string]any {
		if command == "snapshot" {
			return map[string]any{"ok": false, "code": OriginChanged, "error": "the tab moved"}
		}
		var at At
		_ = json.Unmarshal(args, &at)
		return map[string]any{"ok": true, "result": map[string]any{"tabId": at.TabID, "url": "https://example.com/"}}
	})()

	if got, err := hub.Tab(7); err != nil || got.ID != 7 || got.URL != "https://example.com/" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := hub.Snapshot(At{TabID: 7, ExpectOrigin: "https://example.com"}, "s", 1000, false); Code(err) != OriginChanged {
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
	defer serveExtension(hub, func(command string, args json.RawMessage) map[string]any {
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

	tabs, err := hub.Tabs("s1", nil)
	if err != nil || len(tabs) != 1 || tabs[0].ID != 4 || tabs[0].Origin != "" || !tabs[0].Focused || tabs[0].Group != "" {
		t.Fatalf("tabs: %+v, %v", tabs, err)
	}
	if err := hub.Navigate(At{TabID: 4}, "https://example.com/"); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Type(At{TabID: 4, ExpectOrigin: "https://example.com"}, 9, "hi", true, Group{Session: "s1", Title: "Codex", Color: "blue"}); err != nil {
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

// A reply that comes in on a new link for a command sent on the old one (the extension or
// the daemon reconnected while the command ran) is not taken for the new link's reply.
func TestHubDropsRepliesMeantForAnotherLink(t *testing.T) {
	linkWait = time.Second
	hub := NewHub()
	type command struct {
		ID string `json:"id"`
	}

	toOld, oldCommands := io.Pipe()
	oldReplies, fromOld := io.Pipe()
	go hub.Serve(json.NewDecoder(oldReplies), oldCommands, 0)
	stale := make(chan string, 1)
	go func() { // takes one command and goes away without answering
		var c command
		_ = json.NewDecoder(toOld).Decode(&c)
		stale <- c.ID
		fromOld.Close()
	}()
	if _, err := hub.Tab(1); Code(err) != "no_extension" {
		t.Fatalf("the link went away: %v", err)
	}
	old := <-stale

	toNew, newCommands := io.Pipe()
	newReplies, fromNew := io.Pipe()
	defer fromNew.Close()
	go hub.Serve(json.NewDecoder(newReplies), newCommands, 0)
	go func() {
		var c command
		_ = json.NewDecoder(toNew).Decode(&c)
		for _, answer := range []map[string]any{
			{"id": old, "ok": true, "result": map[string]any{"title": "old"}},
			{"id": c.ID, "ok": true, "result": map[string]any{"title": "new"}},
		} {
			line, _ := json.Marshal(answer)
			_, _ = fromNew.Write(append(line, '\n'))
		}
	}()
	if got, err := hub.Tab(1); err != nil || got.Title != "new" {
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
			if _, err := hub.Tab(1); err == nil {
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

func TestInstallCopiesTheExtensionAndCanSkipChrome(t *testing.T) {
	home := t.TempDir()
	dir, err := Install(home, "../../integrations/chrome", "/Applications/UCU.app/Contents/MacOS/ucu", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"manifest.json", "_locales/en/messages.json"} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Fatalf("the extension must be copied to %s whole: %v", dir, err)
		}
	}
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
