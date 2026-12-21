//go:build e2e

package e2e

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func launchHover(t *testing.T) (string, int) {
	app := fixtureApp("EvalHover", "hover.swift")
	statePath := filepath.Join(work, fmt.Sprintf("hover-%d.json", time.Now().UnixNano()))
	pid, _ := launch(t, app, app+"/Contents/MacOS/EvalHover "+statePath, statePath,
		ftoa(originX), ftoa(originY), "420", "240")
	return statePath, pid
}

// TestBackgroundHoverAX verifies that macOS hover prefers AXShowAlternateUI in the
// background (including walking up ancestors from a child label), exposes ShowAlternateUI
// in element listings, collapses the previous element via AXShowDefaultUI on the next
// hover, and leaves focus and real pointer completely undisturbed.
func TestBackgroundHoverAX(t *testing.T) {
	statePath, pid := launchHover(t)
	since := time.Now()
	app := strconv.Itoa(pid)

	st := getState(t, app)
	if !strings.Contains(st.text, "ShowAlternateUI") {
		t.Fatalf("expected ShowAlternateUI action to be visible in element listing:\n%s", st.text)
	}
	if strings.Contains(st.text, "Reveal A") {
		t.Fatalf("Reveal A should be hidden before hover:\n%s", st.text)
	}

	// Hover the child text label inside Card Alpha; AXHover must walk up to Card Alpha.
	alphaLabel := st.find(t, "text", "Alpha Row")
	out := call(t, "hover", map[string]any{"app": app, "element": alphaLabel.ID})
	if !strings.Contains(out, "in the background via accessibility") {
		t.Fatalf("expected background AX hover, got:\n%s", out)
	}
	eventually(t, "Card Alpha expanded", eq(statePath, "expandedA", true))

	st2 := getState(t, app)
	btnA := st2.find(t, "button", "Reveal A")
	call(t, "click", map[string]any{"app": app, "element": btnA.ID})
	eventually(t, "Reveal A clicked in background", eq(statePath, "clicksA", 1))

	// Hover Card Beta: Card Alpha should receive AXShowDefaultUI and collapse while Card Beta expands.
	betaLabel := st2.find(t, "text", "Beta Row")
	out2 := call(t, "hover", map[string]any{"app": app, "element": betaLabel.ID})
	if !strings.Contains(out2, "in the background via accessibility") {
		t.Fatalf("expected second background AX hover, got:\n%s", out2)
	}
	eventually(t, "Card Alpha collapsed", eq(statePath, "expandedA", false))
	eventually(t, "Card Beta expanded", eq(statePath, "expandedB", true))

	st3 := getState(t, app)
	btnB := st3.find(t, "button", "Reveal B")
	call(t, "click", map[string]any{"app": app, "element": btnB.ID})
	eventually(t, "Reveal B clicked in background", eq(statePath, "clicksB", 1))

	assertUndisturbed(t, since, []int{pid}, nil)
}
