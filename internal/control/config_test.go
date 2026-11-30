package control

import (
	"os"
	"testing"
)

// A settings file broken by hand keeps the decisions made before it broke, and is not
// written over until it is fixed.
func TestBrokenSettingsKept(t *testing.T) {
	t.Setenv("UCU_HOME", t.TempDir())
	write := func(text string) {
		if err := os.WriteFile(configPath(), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"deny": ["com.example.denied"]}`)
	c := &Controller{}
	c.reload()
	broken := `{"deny": ["com.example.denied"],}`
	write(broken)
	c.reload()
	if !c.cfg.denied("com.example.denied") {
		t.Fatal("the decisions made before the file broke were dropped")
	}
	next := c.cfg.clone()
	next.decide("com.example.other", true)
	if c.saveConfig(next) == nil {
		t.Error("saved over a broken file")
	}
	if b, _ := os.ReadFile(configPath()); string(b) != broken {
		t.Errorf("the file changed: %s", b)
	}
	write(`{"allow": ["com.example.fixed"]}`)
	c.reload()
	if !c.cfg.allowed("com.example.fixed") || c.cfg.denied("com.example.denied") {
		t.Errorf("the fixed file was not read: %+v", c.cfg)
	}
	if err := c.saveConfig(c.cfg.clone()); err != nil {
		t.Errorf("saving once fixed: %v", err)
	}
}

// Deleting several apps and sites from the window at once withdraws each decision, allowed
// or denied, as removing one does, and leaves the others.
func TestRevokeSeveral(t *testing.T) {
	t.Setenv("UCU_HOME", t.TempDir())
	c := &Controller{}
	c.reload()
	next := c.cfg.clone()
	next.decide("com.example.kept", true)
	next.decide("com.example.allowed", true)
	next.decide("site:https://denied.example.com", false)
	if err := c.saveConfig(next); err != nil {
		t.Fatal(err)
	}
	c.statusAction("revoke", "com.example.allowed\nsite:https://denied.example.com")
	c.reload()
	if c.cfg.allowed("com.example.allowed") || c.cfg.denied("site:https://denied.example.com") || !c.cfg.allowed("com.example.kept") {
		t.Errorf("after deleting two: %+v", c.cfg)
	}
}
