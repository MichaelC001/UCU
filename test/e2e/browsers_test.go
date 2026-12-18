//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Two browsers have the extension and show the same page: what is done in one tab is done in
// its browser, each is called by the name the user gave its profile, a page opens in the
// browser that was named or else in the one with its site open, and when one ends the other
// goes on. Headless: nothing here takes focus.
func TestTwoBrowsers(t *testing.T) {
	for dir, name := range map[string]string{"two-first": "工作", "two-second": "个人"} {
		state := fmt.Sprintf(`{"profile":{"info_cache":{"Default":{"name":%q,"is_using_default_name":false}}}}`, name)
		if err := os.MkdirAll(filepath.Join(work, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, dir, "Local State"), []byte(state), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	first := linkExtension(t, "two-first", "--headless=new", pageURL("127.0.0.1", "signup", "two-first"))
	second := linkExtension(t, "two-second", "--headless=new", pageURL("127.0.0.1", "signup", "two-second"))
	row := func(run string) []string {
		return regexp.MustCompile(`(?m)^tab (\d+): .*` + run + `\b.*\bin ([^,()]+ \((?:工作|个人)\))`).FindStringSubmatch(call(t, "browser_tabs", map[string]any{}))
	}
	eventually(t, "both pages in the list", func() bool { return row("two-first") != nil && row("two-second") != nil })
	list := call(t, "browser_tabs", map[string]any{})
	t.Log(list)
	a, b := row("two-first"), row("two-second")
	if a[1] == b[1] || !strings.HasSuffix(a[2], "(工作)") || !strings.HasSuffix(b[2], "(个人)") || strings.Count(list, "looking at") != 1 {
		t.Fatalf("the two are not told apart:\n%s", list)
	}

	for _, one := range [][]string{a, b} {
		program(t, "", fmt.Sprintf(`tab(%s).fill("姓名", %q)`, one[1], "in "+one[2]))
	}
	inSignup := func(user *devtools, run string) (name string) {
		user.eval(t, fmt.Sprintf(`chrome.tabs.query({}).then((all) => chrome.scripting.executeScript({ target: { tabId: all.find((tab) => tab.url.includes(%q)).id }, func: () => document.querySelector("input").value })).then((r) => r[0].result)`, run), &name)
		return name
	}
	if x, y := inSignup(first, "two-first"), inSignup(second, "two-second"); x != "in "+a[2] || y != "in "+b[2] {
		t.Fatalf("filled in %q and %q", x, y)
	}

	has := func(user *devtools, run string) (n int) {
		user.eval(t, fmt.Sprintf(`chrome.tabs.query({}).then((all) => all.filter((tab) => tab.url.includes(%q)).length)`, run), &n)
		return n
	}
	t.Log(program(t, pageURL("127.0.0.1", "library", "two-named"), `openTab(PAGE, {browser: "个人"}); return tabs()`))
	if has(first, "two-named") != 0 || has(second, "two-named") != 1 {
		t.Fatal("the page did not open in the browser that was named")
	}
	t.Log(call(t, "browser_open", map[string]any{"url": pageURL("127.0.0.1", "library", "two-any")}))
	if has(first, "two-any")+has(second, "two-any") != 1 {
		t.Fatal("a page opens in one browser")
	}
	// A site the user has open in one profile only: the page opens there, where they are signed in.
	second.eval(t, fmt.Sprintf(`chrome.tabs.create({ url: %q, active: false }).then(() => 1)`, pageURL("localhost", "index", "two-site")), nil)
	eventually(t, "the site's page", func() bool { return events.count("two-site", "load") == 1 })
	if out := call(t, "browser_open", map[string]any{"url": pageURL("localhost", "library", "two-there")}); !strings.Contains(out, "(个人), where the user has this site open") {
		t.Errorf("the reply does not say why the page opened there:\n%s", out)
	}
	if has(first, "two-there") != 0 || has(second, "two-there") != 1 {
		t.Fatal("the page did not open where its site is open")
	}
	if out, ok := callMaybe(t, "browser_open", map[string]any{"url": webURL, "browser": "Safari"}); ok || !strings.Contains(out, a[2]) {
		t.Fatalf("a browser that is not connected: %s", out)
	}

	endProcesses(filepath.Join(work, "two-second"))
	start := time.Now()
	eventually(t, "the other browser's tabs alone", func() bool {
		out := call(t, "browser_tabs", map[string]any{})
		return strings.Contains(out, "two-first") && !strings.Contains(out, "two-second") && !strings.Contains(out, "(工作)")
	})
	t.Logf("listed alone after %v", time.Since(start))
	gone, _ := strconv.Atoi(b[1])
	if out, ok := callMaybe(t, "browser_read", map[string]any{"tab_id": gone}); ok || !strings.Contains(out, "no longer connected") {
		t.Fatalf("a tab of the browser that ended: %s", out)
	}
	program(t, "", fmt.Sprintf(`tab(%s).fill("姓名", "周宁")`, a[1]))
	if x := inSignup(first, "two-first"); x != "周宁" {
		t.Fatalf("the browser left is filled in with %q", x)
	}
}
