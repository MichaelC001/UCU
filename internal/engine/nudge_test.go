package engine

import (
	"strings"
	"testing"
	"time"
)

func TestNudgeTracker(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	n := newNudgeTracker()
	n.now = func() time.Time { return now }

	// First single step: no nudge yet.
	if got := n.note("s1", "click", false); got != "" {
		t.Fatalf("step 1 should not nudge, got %q", got)
	}
	// Read-only calls do not break or advance the streak.
	if got := n.note("s1", "get_app_state", false); got != "" {
		t.Fatalf("read-only should not nudge, got %q", got)
	}
	// Failed steps do not advance or nudge.
	if got := n.note("s1", "type_text", true); got != "" {
		t.Fatalf("failed step should not nudge, got %q", got)
	}
	// Second single step triggers a desktop nudge.
	if got := n.note("s1", "type_text", false); !strings.Contains(got, "run_script") || !strings.Contains(got, "batch") {
		t.Fatalf("step 2 should nudge, got %q", got)
	}
	// Steps 3 and 4 stay quiet; step 5 repeats.
	if got := n.note("s1", "press_key", false); got != "" {
		t.Fatalf("step 3 should not nudge, got %q", got)
	}
	if got := n.note("s1", "click", false); got != "" {
		t.Fatalf("step 4 should not nudge, got %q", got)
	}
	if got := n.note("s1", "browser_click", false); !strings.Contains(got, "tab(...)") {
		t.Fatalf("step 5 on web should suggest tab(...), got %q", got)
	}
	// Using batch or run_script resets the streak.
	if got := n.note("s1", "run_script", false); got != "" {
		t.Fatalf("run_script should not nudge, got %q", got)
	}
	if got := n.note("s1", "click", false); got != "" {
		t.Fatalf("first step after reset should not nudge, got %q", got)
	}
	// Gap > 60s resets the streak.
	now = now.Add(61 * time.Second)
	if got := n.note("s1", "click", false); got != "" {
		t.Fatalf("first step after 60s gap should not nudge, got %q", got)
	}
	// Drop clears the session.
	n.drop("s1")
	if got := n.note("s1", "click", false); got != "" {
		t.Fatalf("first step after drop should not nudge, got %q", got)
	}
}

func TestGuidesAndHelpExamples(t *testing.T) {
	if len(Guides) < 4 {
		t.Fatalf("expected at least 4 guides, got %d", len(Guides))
	}
	for _, g := range Guides {
		got, ok := GuideByURI(g.URI)
		if !ok || got.Content == "" {
			t.Errorf("guide %s missing or empty", g.URI)
		}
	}
	if h := programHelp("examples"); !strings.Contains(h, "app(") || !strings.Contains(h, "tab(") {
		t.Fatalf("help(\"examples\") missing run_script examples: %q", h)
	}
}
