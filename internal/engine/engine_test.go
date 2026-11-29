package engine

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"ucu/internal/macos"
)

var usKeymap = map[string]KeyStroke{
	"a": {Code: 0}, "A": {Code: 0, Flags: flagShift}, "=": {Code: 24}, "+": {Code: 24, Flags: flagShift},
}

func TestParseKey(t *testing.T) {
	cases := []struct {
		spec  string
		code  int
		flags uint64
	}{
		{"Return", 36, 0},
		{"cmd+a", 0, flagCommand},
		{"cmd+A", 0, flagCommand}, // shortcuts take the key, not the case
		{"A", 0, flagShift},       // a plain capital types shift+a
		{"ctrl+shift+tab", 48, flagControl | flagShift},
		{"cmd++", 24, flagCommand | flagShift}, // "+" is shift+= on US
		{"cmd+=", 24, flagCommand},
		{"left", 123, 0x00a00000},
	}
	for _, c := range cases {
		k, err := ParseKey(c.spec, usKeymap)
		if err != nil {
			t.Fatalf("%s: %v", c.spec, err)
		}
		if k.Code != c.code || k.Flags != c.flags {
			t.Errorf("%s = code %d flags %#x, want %d %#x", c.spec, k.Code, k.Flags, c.code, c.flags)
		}
	}
	for _, bad := range []string{"", "hyper+a", "cmd+é", "notakey"} {
		if _, err := ParseKey(bad, usKeymap); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}

func TestViewRoundTrip(t *testing.T) {
	small := NewView(100, 200, 260, 300)
	if small.Scale != 2 {
		t.Fatalf("small window scale = %v, want 2", small.Scale)
	}
	big := NewView(0, 0, 1710, 1100)
	w, h := big.PixelSize()
	if w > maxLongEdge || w*h > maxPixels+w {
		t.Fatalf("big window screenshot %dx%d exceeds limits", w, h)
	}
	gx, gy := big.ToGlobal(400, 300)
	px, py := big.ToPixel(gx, gy)
	if px != 400 || py != 300 {
		t.Fatalf("round trip = %d,%d", px, py)
	}
	// A w x h screenshot's last pixel is w-1, h-1, as foreground mode takes the window.
	if big.Contains(float64(w), 0) || big.Contains(0, float64(h)) || big.Contains(-1, 0) ||
		!big.Contains(0, 0) || !big.Contains(float64(w)-0.5, float64(h)-0.5) {
		t.Fatal("Contains bounds wrong")
	}
	if math.Abs(big.Scale*1710-float64(w)) > 1 {
		t.Fatal("pixel width does not follow scale")
	}
}

// A zoom keeps to the size models take, enlarges tiny crops, and never makes a side of
// zero pixels (a very flat crop did, and the image failed to encode).
func TestZoomedSize(t *testing.T) {
	for _, c := range [][2]int{{3000, 1}, {1, 3000}, {20, 10}, {4000, 3000}, {1568, 1}} {
		w, h := zoomedSize(c[0], c[1])
		if w < 1 || h < 1 || max(w, h) > maxLongEdge || w*h > maxPixels {
			t.Errorf("%dx%d zooms to %dx%d", c[0], c[1], w, h)
		}
	}
	if w, h := zoomedSize(20, 10); w != 80 || h != 40 {
		t.Errorf("a tiny crop is enlarged 4x: %dx%d", w, h)
	}
}

// Integer arguments take 12 or "12"; null and "" leave them unset.
func TestFlexInt(t *testing.T) {
	for raw, want := range map[string]flexInt{`12`: 12, `"12"`: 12, `null`: 0, `""`: 0} {
		var a struct {
			Element flexInt `json:"element"`
		}
		if err := json.Unmarshal([]byte(`{"element":`+raw+`}`), &a); err != nil || a.Element != want {
			t.Errorf("%s: %d, %v", raw, a.Element, err)
		}
	}
	var f flexInt
	if json.Unmarshal([]byte(`"twelve"`), &f) == nil {
		t.Error("a word is not an id")
	}
}

func TestCompactNodes(t *testing.T) {
	nodes := []macos.Node{
		{ID: 1, Role: "AXOutline", Depth: 0},
		{ID: 2, Role: "AXRow", Depth: 1},
		{ID: 3, Role: "AXCell", Depth: 2},
		{ID: 4, Role: "AXStaticText", Value: "Wi-Fi", Depth: 3},
		{ID: 5, Role: "AXRow", Depth: 1},
		{ID: 6, Role: "AXCell", Depth: 2},
		{ID: 7, Role: "AXStaticText", Value: "App", Depth: 3},
		{ID: 8, Role: "AXCheckBox", Value: 1, Depth: 3, Actions: []string{"Press"}},
	}
	got := compactNodes(nodes)
	var ids []int
	for _, n := range got {
		ids = append(ids, n.ID)
	}
	want := []int{1, 2, 5, 6, 7, 8} // row 2 folds; row 5 keeps its checkbox
	if len(ids) != len(want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("ids = %v, want %v", ids, want)
		}
	}
	if got[1].Label != "Wi-Fi" {
		t.Fatalf("folded label = %q", got[1].Label)
	}
}

func TestHideWrappers(t *testing.T) {
	nodes := []macos.Node{
		{ID: 1, Role: "AXWebArea", Label: "Page", Depth: 0},
		{ID: 2, Role: "AXGroup", Depth: 1},
		{ID: 3, Role: "AXGroup", Depth: 2},
		{ID: 4, Role: "AXLink", Label: "Gmail", Depth: 3},
		{ID: 5, Role: "AXButton", Label: "Go", Depth: 1},
		{ID: 6, Role: "AXScrollArea", Depth: 1, W: 300, H: 300},
	}
	got := hideWrappers(nodes)
	want := map[int]int{1: 0, 4: 1, 5: 1, 6: 1} // id -> depth
	if len(got) != len(want) {
		t.Fatalf("got %d nodes: %+v", len(got), got)
	}
	for _, n := range got {
		if d, ok := want[n.ID]; !ok || d != n.Depth {
			t.Errorf("node %d depth %d, want %v", n.ID, n.Depth, want[n.ID])
		}
	}
}

// After an action the agent is sent the elements that changed, not the whole window again.
func TestChangedElementsListing(t *testing.T) {
	e := &Engine{}
	tg := target{win: macos.Window{ID: 7, Title: "Calc", W: 200, H: 300}, view: NewView(0, 0, 200, 300)}
	nodes := []macos.Node{
		{ID: 1, Role: "AXStaticText", Value: "0", X: 10, Y: 10, W: 50, H: 20},
		{ID: 2, Role: "AXButton", Label: "1", X: 10, Y: 60, W: 40, H: 40},
		{ID: 3, Role: "AXButton", Label: "2", X: 60, Y: 60, W: 40, H: 40},
		{ID: 4, Role: "AXButton", Label: "Clear", X: 110, Y: 60, W: 40, H: 40},
	}
	if _, known := e.diffSince("a", tg.key(), nodes); known {
		t.Fatal("the first look at a window has nothing to compare with")
	}

	after := append([]macos.Node(nil), nodes[:3]...) // the display changed, Clear went away
	after[0].Value = "1"
	if _, known := e.diffSince("b", tg.key(), after); known {
		t.Fatal("another session's first look gets the whole window, whoever read it before")
	}
	d, known := e.diffSince("a", tg.key(), after)
	if !known || !d.touched[1] || len(d.touched) != 1 || len(d.gone) != 1 || !d.brief(len(after)) {
		t.Fatalf("diff: %+v known=%v", d, known)
	}
	text := stateText(tg, &macos.Snapshot{Nodes: after}, shotOmitted, stateExtra{only: d.touched, gone: d.gone, brief: true})
	if !strings.Contains(text, `1 text "1"`) || !strings.Contains(text, "Gone: 4") {
		t.Errorf("the changed element and the gone id must be listed:\n%s", text)
	}
	if strings.Contains(text, `button "2"`) || strings.Contains(text, "Window 7") {
		t.Errorf("unchanged elements and the window header must be left out:\n%s", text)
	}

	if d, _ := e.diffSince("a", tg.key(), after); !d.empty() {
		t.Errorf("the same elements again are no change: %+v", d)
	}
	// Most of a small window changing is sent as the full listing.
	if (uiDiff{touched: map[int]bool{1: true, 2: true, 3: true}}).brief(4) {
		t.Error("a mostly changed window is not brief")
	}
	if got := idRanges([]int{9, 3, 4, 5, 12}); got != "3-5, 9, 12" {
		t.Errorf("idRanges: %q", got)
	}
}

// Clicking into a field, selecting a row and a button turning on are changes: the
// listing shows them (they were reported as "nothing changed").
func TestStatesAreChanges(t *testing.T) {
	field := macos.Node{ID: 1, Role: "AXTextField", X: 10, Y: 10, W: 100, H: 20}
	for name, change := range map[string]func(*macos.Node){
		"focused":  func(n *macos.Node) { n.Focused = true },
		"selected": func(n *macos.Node) { n.Selected = true },
		"disabled": func(n *macos.Node) { n.Disabled = true },
	} {
		after := field
		change(&after)
		if sigOf(after) == sigOf(field) {
			t.Errorf("becoming %s is no change", name)
		}
	}
}

// A full-screen Chrome keeps its tab strip in untitled windows in front of the page.
func TestToolbarStripIsNotTheDefaultWindow(t *testing.T) {
	page := macos.Window{ID: 678, Title: "Docs", X: 0, Y: 88, W: 2048, H: 1064, Onscreen: true}
	strip := macos.Window{ID: 681, X: 0, Y: 41, W: 2048, H: 47, Onscreen: true}
	alert := macos.Window{ID: 700, X: 800, Y: 400, W: 260, H: 120, Onscreen: true}
	all := []macos.Window{strip, alert, page}
	if !toolbarStrip(strip, all) {
		t.Error("the detached toolbar of a full-screen window must be skipped")
	}
	if toolbarStrip(alert, all) || toolbarStrip(page, all) {
		t.Error("an untitled dialog in front, and the page itself, stay eligible")
	}
	if toolbarStrip(strip, []macos.Window{strip}) {
		t.Error("with no content window behind it, the strip is all there is")
	}
}

// A window id is matched exactly before any title, though a window in front has the
// number in its title.
func TestWindowNamedPrefersID(t *testing.T) {
	all := []macos.Window{
		{ID: 31, Title: "Invoice 4512", W: 400, H: 300, Alpha: 1},
		{ID: 4512, Title: "Draft", W: 400, H: 300, Alpha: 1},
	}
	if w, ok := windowNamed(all, "4512"); !ok || w.ID != 4512 {
		t.Errorf("4512 named window %d", w.ID)
	}
	if w, ok := windowNamed(all, "invoice"); !ok || w.ID != 31 {
		t.Errorf("a title fragment named window %d", w.ID)
	}
	if _, ok := windowNamed(all, "Mail"); ok {
		t.Error("nothing is named Mail")
	}
}

// Sites are approved by scheme, host and port; nothing else has a site.
func TestSites(t *testing.T) {
	for raw, want := range map[string]string{
		"https://GitHub.com:443/openai/codex?x=1": "https://github.com",
		"http://localhost:3000/a":                 "http://localhost:3000",
		"https://gist.github.com":                 "https://gist.github.com",
	} {
		if s, ok := siteOf(raw); !ok || s.origin != want {
			t.Errorf("siteOf(%q) = %q, %v", raw, s.origin, ok)
		}
	}
	for _, raw := range []string{"chrome://extensions", "file:///etc/hosts", "about:blank", "chrome-extension://abc/newtab.html", ""} {
		if _, ok := siteOf(raw); ok {
			t.Errorf("%q is not a web site", raw)
		}
	}
	if s, _ := siteOf("https://github.com/a"); s.name() != "github.com" || s.subject().ID != "site:https://github.com" {
		t.Errorf("name and subject: %q %q", s.name(), s.subject().ID)
	}
	if s, _ := siteOf("http://127.0.0.1:8000"); s.name() != "http://127.0.0.1:8000" {
		t.Errorf("a plain http site shows its whole origin: %q", s.name())
	}
	if hostOfFilter(" GitHub.com/openai ") != "github.com" || hostOfFilter("https://github.com/x") != "github.com" || hostOfFilter("") != "" {
		t.Error("hostOfFilter")
	}
}

// A result's gist is its first line and verdict, wherever the verdict is and whatever
// follows it (replay took everything after a verdict on the third line as part of it).
func TestGist(t *testing.T) {
	text := "Pressed Return.\nTip: a note\nResult: confirmed.\nOpened window 9 \"Save\"; pass window=9 to work in it.\n" +
		"App: TextEdit (com.apple.TextEdit, pid 1)\nElements (id role \"label\" = value @center):\n1 button \"OK\" @5,5\n"
	if g := Gist(text, false); g != "Pressed Return. Result: confirmed." {
		t.Errorf("gist %q", g)
	}
	if g := Gist(text, true); g != "Pressed Return. Result: confirmed. Opened window 9 \"Save\"; pass window=9 to work in it." {
		t.Errorf("gist with windows %q", g)
	}
}
