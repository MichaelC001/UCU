package browser

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"
	"time"
)

// The user works in one browser while another has the extension too: the tabs of both are
// listed with theirs first, a page opens in the one they used last, or the one that was asked
// for, and neither keeps the other from being used when it does not answer or has gone.
// (0.3.0 before release used only the one that linked first.)
func TestSeveralBrowsers(t *testing.T) {
	linkWait = time.Second
	hub := NewHub()
	hub.Name = func(int) string { return "Chrome" }
	var mu sync.Mutex
	opened := []string{}
	mute := make(chan struct{})
	hang := map[string]bool{}
	browser := func(name string, away int) func() {
		return serveExtension(hub, name, func(command string, args json.RawMessage) map[string]any {
			mu.Lock()
			stuck := hang[name]
			if command == "open" && !stuck {
				opened = append(opened, name)
			}
			mu.Unlock()
			if stuck {
				<-mute
			}
			result := map[string]any{"tabId": 8, "title": name, "groupId": 5}
			if command == "tabs" {
				result = map[string]any{"away": away, "tabs": []any{map[string]any{"tabId": 7, "title": name, "focused": true}}}
			}
			return map[string]any{"ok": true, "result": result}
		}, away)
	}
	closeA := browser("a", 300)
	defer closeA()
	waitLinked(t, hub, 1)
	closeB := browser("b", 0)
	waitLinked(t, hub, 2)

	tabs, silent, err := on(hub).Tabs("s")
	if err != nil || len(silent) > 0 || len(tabs) != 2 || tabs[0].ID == tabs[1].ID {
		t.Fatalf("%+v, %v, %v", tabs, silent, err)
	}
	if a, b := tabs[0], tabs[1]; a.Focused || a.Idle != 300 || a.Browser != "Chrome (profile 1)" || !b.Focused || b.Browser != "Chrome (profile 2)" {
		t.Fatalf("%+v", tabs)
	}
	if _, err := on(hub).Open("https://example.com", Group{Session: "s"}, []string{tabs[0].Who}); err != nil {
		t.Fatal(err)
	}
	if _, err := on(hub).Open("https://example.com", Group{Session: "s"}, nil); err != nil || !slices.Equal(opened, []string{"a", "b"}) {
		t.Fatalf("opened in %v, %v", opened, err)
	}

	mu.Lock()
	hang["b"] = true
	mu.Unlock()
	start := time.Now()
	tabs, silent, err = on(hub).Tabs("s")
	if err != nil || len(tabs) != 1 || tabs[0].Title != "a" || !slices.Equal(silent, []string{"Chrome (profile 2)"}) || time.Since(start) > othersWait+5*time.Second {
		t.Fatalf("with one silent: %+v, %v, %v in %v", tabs, silent, err, time.Since(start))
	}
	close(mute)
	closeB()
	waitLinked(t, hub, 1)
	tabs, silent, err = on(hub).Tabs("s")
	if err != nil || len(tabs) != 1 || len(silent) > 0 || tabs[0].Browser != "" || !tabs[0].Focused {
		t.Fatalf("with one gone: %+v, %v, %v", tabs, silent, err)
	}
	if _, err := on(hub).Open("https://example.com", Group{Session: "s"}, nil); err != nil || opened[len(opened)-1] != "a" {
		t.Fatalf("opened in %v, %v", opened, err)
	}
}

// The browsers are told which of their windows is in front, each only of its own and only
// when that changed: on Windows they do not know, and the page of the wrong one was taken for
// the one the user was looking at (2026-12-14).
func TestBrowsersAreToldWhoIsInFront(t *testing.T) {
	hub := NewHub()
	told := make(chan string, 20)
	link := func(pid int) {
		toExtension, commands := io.Pipe()
		replies, _ := io.Pipe()
		go hub.Serve(json.NewDecoder(replies), commands, pid)
		go func() {
			for dec := json.NewDecoder(toExtension); ; {
				var c struct {
					Command string
					Args    struct{ Title string }
				}
				if dec.Decode(&c) != nil {
					return
				}
				if c.Command == "front" {
					told <- fmt.Sprintf("%d:%s", pid, c.Args.Title)
				}
			}
		}()
	}
	expect := func(want ...string) {
		t.Helper()
		var got []string
		for range want {
			select {
			case s := <-told:
				got = append(got, s)
			case <-time.After(5 * time.Second):
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) || len(told) > 0 {
			t.Fatalf("told %v and %d more, want %v", got, len(told), want)
		}
	}
	link(1)
	link(2)
	for len(hub.all()) != 2 {
		time.Sleep(time.Millisecond)
	}
	hub.Front(1, "A")
	expect("1:A", "2:")
	hub.Front(1, "A")
	hub.Front(2, "B")
	expect("1:", "2:B")
	hub.Front(3, "Notepad")
	expect("2:")
}

// waitLinked waits until n browsers are linked and have said who they are.
func waitLinked(t *testing.T, hub *Hub, n int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); len(hub.all()) != n || len(hub.Browsers()) != n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d browsers linked, want %d", len(hub.Browsers()), n)
		}
	}
}
