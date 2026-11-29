//go:build e2e

package e2e

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// Overview and scope, OCR, minimized windows, and the desktop listing.
func TestPerception(t *testing.T) {
	statePath, pid, _ := launchNotes(t)
	since := time.Now()
	app := strconv.Itoa(pid)

	overview := call(t, "get_app_state", map[string]any{"app": app, "overview": true, "screenshot": false})
	if !strings.Contains(overview, `button "Add"`) {
		t.Fatalf("overview lacks the top-level button:\n%s", overview)
	}
	st := parseState(call(t, "get_app_state", map[string]any{"app": app, "screenshot": false}))
	area := st.find(t, "scrollarea", "")
	scoped := call(t, "get_app_state", map[string]any{"app": app, "scope": area.ID, "screenshot": false})
	if !strings.Contains(scoped, `textarea "Body"`) || strings.Contains(scoped, `button "Add"`) {
		t.Fatalf("scope did not narrow to the scroll area:\n%s", scoped)
	}

	ocr := call(t, "get_app_state", map[string]any{"app": app, "ocr": true, "screenshot": false})
	if !strings.Contains(ocr, `ocr "Add"`) {
		t.Fatalf("OCR did not find the button title:\n%s", ocr)
	}

	call(t, "manage_window", map[string]any{"app": app, "action": "minimize", "screenshot": false})
	if s := call(t, "get_app_state", map[string]any{"app": app}); !strings.Contains(s, "minimized") {
		t.Fatalf("state does not report the minimized window:\n%s", s)
	}
	call(t, "click", map[string]any{"app": app, "element": st.find(t, "button", "Add").ID, "screenshot": false})
	eventually(t, "a click on a minimized window's button", eq(statePath, "count", 1))
	call(t, "manage_window", map[string]any{"app": app, "action": "unminimize", "screenshot": false})

	desk := call(t, "get_desktop_state", map[string]any{"screenshot": false})
	if !strings.Contains(desk, "Dock:") || !strings.Contains(desk, "Menu bar status items:") {
		t.Fatalf("desktop state:\n%s", desk)
	}
	assertUndisturbed(t, since, []int{pid}, nil)
}
