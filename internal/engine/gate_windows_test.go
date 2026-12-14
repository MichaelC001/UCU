package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"ucu/internal/control"
)

// The user's decision about a program is not one about every program with its file name:
// allowing a test program named weixin.exe opened WeChat without asking (2026-12-12).
func TestDecisionIsNotAboutTheFileName(t *testing.T) {
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	var subjects [2]control.Subject
	var calls [2]json.RawMessage
	for i := range calls {
		path := filepath.Join(t.TempDir(), "same.exe")
		if err := os.WriteFile(path, self, 0o755); err != nil {
			t.Fatal(err)
		}
		calls[i], _ = json.Marshal(map[string]string{"app": path})
		s, pin, ok, err := subjectOf(byApp, calls[i])
		if !ok || err != nil || pin != path {
			t.Fatalf("%s: %+v, pinned to %q, %v %v", path, s, pin, ok, err)
		}
		subjects[i] = s
	}
	home := t.TempDir()
	t.Setenv("UCU_HOME", home)
	settings, _ := json.Marshal(map[string][]string{"allow": {"*"}, "deny": {subjects[0].ID}})
	if err := os.WriteFile(filepath.Join(home, "config.json"), settings, 0o600); err != nil {
		t.Fatal(err)
	}
	e := New(control.New())
	for i, refused := range []bool{true, false} {
		if _, _, err := e.admit("test", "test", ToolSpec{admitBy: byApp}, calls[i]); (err != nil) != refused {
			t.Errorf("program %d, with the other's decision %q: %v", i+1, subjects[0].ID, err)
		}
	}
}
