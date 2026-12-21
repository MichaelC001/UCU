package engine

import (
	"testing"
	"time"

	"ucu/internal/platform"
)

// A window's title given as the app stands for its app. A wrong guess would have the user
// asked about, and the agent work in, an app nobody named.
func TestWindowTitleAsApp(t *testing.T) {
	open0, w0 := titleApps, windowsOf
	t.Cleanup(func() { titleApps, windowsOf = open0, w0 })
	win := func(id uint32, title string) platform.Window {
		return platform.Window{ID: id, Title: title, W: 400, H: 300, Alpha: 1}
	}
	titleApps = func() ([]platform.App, error) {
		return []platform.App{{PID: 10}, {PID: 20}, {PID: 30}, {PID: 40}, {PID: 50}}, nil
	}
	windowsOf = func(pid int) ([]platform.Window, error) {
		if pid == 50 {
			t.Fatal("read titles of a denied app")
		}
		return map[int][]platform.Window{
			10: {win(1, "Invoices 2026"), win(2, "Invoices")},
			20: {win(3, "Invoices – Mail"), win(4, "Draft")},
			30: {win(5, "Draft")},
			40: {{ID: 6, Title: "Hidden helper", W: 1, H: 1, Alpha: 1}},
			50: {win(7, "Private")},
		}[pid], nil
	}
	for _, c := range []struct {
		title  string
		byPart bool
		pid    int
		window uint32
	}{
		{"invoices", true, 10, 2}, // the whole title before a part of another
		{"Invoices – M", true, 20, 3},
		{"Invoices – M", false, 0, 0}, // no action goes by a part
		{"Invoice", true, 0, 0},       // two apps
		{"Draft", true, 0, 0},
		{"Hidden helper", true, 0, 0},
		{"Nothing", true, 0, 0}, {"Private", true, 0, 0},
	} {
		if pid, window := windowCalled(c.title, c.byPart, func(a platform.App) bool { return a.PID != 50 }); pid != c.pid || window != c.window {
			t.Errorf("%q (part %v): app %d window %d, want %d and %d", c.title, c.byPart, pid, window, c.pid, c.window)
		}
	}
}

// A program no longer waits out the time after each step, so it has to see that a window is
// still changing: the row it reads then may be another a moment later, and the click lands there.
func TestReadWaitsForAWindowStillChanging(t *testing.T) {
	w := inFakeWindow(t, list("Ann", "Bob")...)
	at, _ := seeTarget("", "", false)
	p := &program{actedAt: time.Now()}
	w.nodes = list("Bob") // Ann's row is on its way out
	first := true
	see := seeNodes
	seeNodes = func(t target) (*platform.Snapshot, error) {
		snap, err := see(t)
		if first {
			w.nodes, first = list("Cid", "Bob"), false
		}
		return snap, err
	}
	nodes, err := p.read(at, lookArgs{})
	if err != nil || len(nodes) != len(list("Cid", "Bob")) {
		t.Fatalf("read %d elements (%v), not those it settled on", len(nodes), err)
	}
	if time.Since(p.actedAt) < settleTime {
		t.Error("it did not wait for the window to settle")
	}

	// For the next action, one that stays as the last one left it is taken at once.
	w.nodes = list("Ann")
	snap, _ := seeNodes(at)
	p = &program{seeks: true, after: listingOf(snap.Nodes), actedAt: time.Now()}
	before := w.reads
	if _, err := p.read(at, lookArgs{}); err != nil || w.reads != before+1 {
		t.Errorf("read %d times (%v)", w.reads-before, err)
	}
}

func TestReadBeforeDecidingWaitsForDelayedRows(t *testing.T) {
	w := inFakeWindow(t, list("Ann")...)
	at, _ := seeTarget("", "", true)
	prev := seeNodes

	p := &program{actedAt: time.Now()}
	seeNodes = func(at target) (*platform.Snapshot, error) {
		if time.Since(p.actedAt) > 85*time.Millisecond {
			w.nodes = list("Bob")
		}
		return prev(at)
	}
	if _, err := p.read(at, lookArgs{}); err != nil || p.rows[10].texts[0] != "Bob" {
		t.Fatalf("acted on old row: %+v %v", p.rows[10], err)
	}
}

func TestLargeWindowIsNotAChange(t *testing.T) {
	nodes := make([]platform.Node, 600)
	for i := range nodes {
		nodes[i] = platform.Node{ID: i + 1, Role: "AXStaticText", Label: "Row"}
	}
	inFakeWindow(t, nodes...)
	at, _ := seeTarget("", "", true)
	p := &program{}
	p.read(at, lookArgs{})
	w0 := windowsOf
	defer func() { windowsOf = w0 }()
	windowsOf = func(int) ([]platform.Window, error) { return nil, nil }
	snapshot, _ := seeNodes(at)
	snapshot.Nodes = snapshot.Nodes[:maxNodes]
	snapshot.Truncated = true
	if p.justRead(at) != nil {
		t.Fatal("reused a listing larger than the observation limit")
	}
	all, _ := seeNodes(at)
	before := &probe{nodes: listingOf(all.Nodes)}
	if s, did := before.verdict(snapshot, nil, ""); did != nil && *did {
		t.Fatal(s)
	}
	// Two listings cut off at the same length tell what changed between them.
	snapshot.Nodes = append([]platform.Node{}, snapshot.Nodes...)
	before = &probe{nodes: listingOf(snapshot.Nodes)}
	snapshot.Nodes[0].Label = "Changed"
	if s, did := before.verdict(snapshot, nil, ""); did == nil || !*did {
		t.Fatal(s)
	}
}

// Inside a batch, consecutive steps on the same window reuse the just-observed element list
// instead of walking the accessibility tree twice in a row.
func TestBatchProbeCacheReusesSnapshot(t *testing.T) {
	nodes := list("Name", "Email")
	e := New(nil)
	at := target{app: platform.App{PID: 42}, win: platform.Window{ID: 7, W: 400, H: 300}}
	b := e.forBatch()

	if b.batchProbe.get(at.key()) != nil {
		t.Fatal("expected empty cache initially")
	}
	// Simulate the previous step's after-observation populating the cache.
	b.batchProbe.put(at.key(), &platform.Snapshot{Nodes: nodes})

	cached := b.batchProbe.get(at.key())
	if cached == nil {
		t.Fatal("expected batchProbeCache hit for same window")
	}
	p2 := b.takeProbe(at, 0, 0, false, false, cached)
	if p2 == nil || len(p2.nodes) != len(nodes) {
		t.Fatalf("cached takeProbe mismatch: %+v", p2)
	}

	// Different window bypasses the cache.
	other := at
	other.win.ID++
	if b.batchProbe.get(other.key()) != nil {
		t.Fatal("expected cache miss for different window")
	}

	// Expired entry is not reused.
	b.batchProbe.at = time.Now().Add(-time.Second)
	if b.batchProbe.get(at.key()) != nil {
		t.Fatal("expected cache miss after TTL expiry")
	}
}

// Standard ARIA role names written in turn-1 run_script programs match UCU's mapped roles.
func TestRoleFitsARIASynonyms(t *testing.T) {
	tf := platform.Node{Role: "AXTextField", Web: true}
	ta := platform.Node{Role: "AXTextArea", Web: true}
	pp := platform.Node{Role: "AXPopUpButton", Web: true}
	btn := platform.Node{Role: "AXButton", Web: true}
	for _, c := range []struct {
		want string
		node platform.Node
		ok   bool
	}{
		{"textbox", tf, true},
		{"textbox", ta, true},
		{"textbox", btn, false},
		{"searchbox", tf, true},
		{"searchbox", ta, false},
		{"select", pp, true},
		{"combobox", pp, true},
		{"select", tf, false},
	} {
		if got := roleFits(c.want, c.node, false); got != c.ok {
			t.Errorf("roleFits(%q, %s) = %v, want %v", c.want, c.node.Role, got, c.ok)
		}
	}
}
