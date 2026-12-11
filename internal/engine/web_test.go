package engine

import (
	"encoding/json"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	"ucu/internal/browser"
)

// A new tab shows nothing and needs no approval: navigating it expects no site, and the
// page is then read on the site it went to.
func TestWebNavigateFromANewTab(t *testing.T) {
	e := &Engine{core: &core{Browser: browser.NewHub()}}
	toExtension, commands := io.Pipe()
	replies, fromExtension := io.Pipe()
	defer fromExtension.Close()
	go e.Browser.Serve(json.NewDecoder(replies), commands, 0)
	var mu sync.Mutex
	var sent []string
	go func() { // the extension
		dec := json.NewDecoder(toExtension)
		for {
			var c struct {
				ID, Command string
				Args        json.RawMessage
			}
			if dec.Decode(&c) != nil {
				return
			}
			mu.Lock()
			sent = append(sent, c.Command+" "+string(c.Args))
			mu.Unlock()
			result := map[string]any{"done": true}
			switch c.Command {
			case "tab":
				result = map[string]any{"tabId": 3, "title": "New Tab", "url": "chrome://newtab/", "origin": nil}
			case "snapshot":
				result = map[string]any{"url": "https://example.com/", "title": "Example", "text": "Hello", "mode": "full"}
			}
			line, _ := json.Marshal(map[string]any{"id": c.ID, "ok": true, "result": result})
			_, _ = fromExtension.Write(append(line, '\n'))
		}
	}()

	r := e.webNavigate("s", webNavigateArgs{TabID: 3, URL: "https://example.com/"})
	if r.IsError || !strings.Contains(r.Text, "Hello") {
		t.Fatalf("navigate: %+v", r)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{
		`tab {"tabId":3}`,
		`navigate {"tabId":3,"url":"https://example.com/"}`,
		`snapshot {"tabId":3,"expectOrigin":"https://example.com","session":"s","maxChars":12000,"changesOnly":false}`,
	}
	if !slices.Equal(sent, want) {
		t.Errorf("sent\n%s\nwant\n%s", strings.Join(sent, "\n"), strings.Join(want, "\n"))
	}
}
