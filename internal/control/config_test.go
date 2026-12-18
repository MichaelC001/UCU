package control

import (
	"os"
	"slices"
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

// A whole domain is the one an owner registered: it never reaches across a public suffix
// (github.io, co.uk) to other owners' sites, nor to a look-alike name; a denial wins over a
// whole domain and over every site allowed; and turning every site off again leaves the
// sites allowed one by one.
func TestSiteDomains(t *testing.T) {
	t.Setenv("UCU_HOME", t.TempDir())
	c := &Controller{}
	c.reload()
	next := c.cfg.clone()
	next.decide("site:https://docs.example.com", true)
	next.decide("site:https://api.example.com", true)
	next.decide("site:https://admin.example.com", false)
	next.decide("site:https://alice.github.io", true)
	next.decide("site:https://shop.example.co.uk", true)
	next.decide("site:https://kept.example.org", true)
	next.decide("site:https://blocked.example.net", false)
	if err := c.saveConfig(next); err != nil {
		t.Fatal(err)
	}
	c.statusAction("whole_domain", "site:https://docs.example.com")
	c.statusAction("whole_domain", "site:https://alice.github.io")
	c.statusAction("whole_domain", "site:https://shop.example.co.uk")
	c.reload()
	for id, want := range map[string]bool{
		"site:https://example.com":           true,
		"site:http://new.example.com:8080":   true,
		"site:https://admin.example.com":     false, // denied before, under the allowed domain
		"site:https://evil-example.com":      false,
		"site:https://example.com.evil.test": false,
		"site:https://bob.github.io":         false,
		"site:https://x.alice.github.io":     true,
		"site:https://other.co.uk":           false,
		"site:https://www.example.co.uk":     true,
	} {
		if c.cfg.allowed(id) != want {
			t.Errorf("%s allowed: %v, want %v; %+v", id, !want, want, c.cfg)
		}
	}
	if slices.Contains(c.cfg.Allow, "site:https://api.example.com") {
		t.Errorf("the domain left a site it covers in the list: %v", c.cfg.Allow)
	}

	c.statusAction("all_sites", "on")
	c.reload()
	if !c.cfg.allowed("site:https://anything.test") || c.cfg.allowed("site:https://blocked.example.net") || c.cfg.allowed("com.example.app") {
		t.Errorf("with every site allowed: %+v", c.cfg)
	}
	c.statusAction("all_sites", "off")
	c.reload()
	if c.cfg.allowed("site:https://anything.test") || !c.cfg.allowed("site:https://kept.example.org") {
		t.Errorf("after turning every site off: %+v", c.cfg)
	}

	c.statusAction("whole_domain", "site:*.example.com")
	c.reload()
	if !c.cfg.allowed("site:https://example.com") || c.cfg.allowed("site:https://docs.example.com") {
		t.Errorf("the whole domain back to its own site: %+v", c.cfg)
	}

	// Written by hand, a whole public suffix covers nothing.
	hand := c.cfg.clone()
	hand.decide("site:*.github.io", true)
	if hand.allowed("site:https://carol.github.io") {
		t.Error("an entry for all of github.io allowed someone's site")
	}
}

// A website typed in the window becomes the same entry an agent's request makes, never a
// whole public suffix; one already listed, by itself or its whole domain, is found instead
// of added twice.
func TestSiteInput(t *testing.T) {
	var c Config
	c.decide("site:https://kept.example.org", true)
	c.decide("site:*.example.com", false)
	for text, want := range map[string]string{
		"Docs.Example.net/path?q=1":    "site:https://docs.example.net",
		"https://shop.example.net:443": "site:https://shop.example.net",
		"http://localhost:3000":        "site:http://localhost:3000",
		"例子.example.net":               "site:https://xn--fsqu00a.example.net",
		"*.example.net":                "site:*.example.net",
		"kept.example.org":             "site:https://kept.example.org", // listed
		"https://a.b.example.com":      "site:*.example.com",            // listed by its whole domain
		"*.github.io":                  "",
		"*.co.uk":                      "",
		"*.docs.example.net":           "",
		"ftp://files.example.net":      "",
		"not a site":                   "",
		"example":                      "",
	} {
		id, existing := c.siteInput(text)
		if id != want {
			t.Errorf("%q: %q; want %q", text, id, want)
		}
		if existing != (want == "site:https://kept.example.org" || want == "site:*.example.com") {
			t.Errorf("%q: listed %v", text, existing)
		}
	}
	c.decide("site:https://a.example.net", true)
	c.decide("site:https://b.example.net", false)
	c.addSite("site:*.example.net")
	if !c.allowed("site:https://c.example.net") || !c.denied("site:https://b.example.net") || slices.Contains(c.Allow, "site:https://a.example.net") {
		t.Errorf("adding a whole domain: %+v", c)
	}
}

func TestSiteInputFindsLegacyTrailingDotDenialAndPrefersDeny(t *testing.T) {
	c := Config{
		Allow: []string{"site:*.example.org", "site:https://both.example.net"},
		Deny:  []string{"site:https://bank.example.org.", "site:https://both.example.net.", "site:https://solo.example."},
	}
	// A legacy trailing-dot denial (alone or under an allowed whole domain) must be recognized
	// as existing and selected with denials taking precedence, never treated as new.
	if id, existing := c.siteInput("solo.example"); !existing || id != "site:https://solo.example." {
		t.Fatalf("solo legacy dotted denial: got (%q, %v), want (%q, true)", id, existing, "site:https://solo.example.")
	}
	if id, existing := c.siteInput("bank.example.org"); !existing || id != "site:https://bank.example.org." {
		t.Fatalf("legacy dotted denial: got (%q, %v), want (%q, true)", id, existing, "site:https://bank.example.org.")
	}
	if id, existing := c.siteInput("both.example.net"); !existing || id != "site:https://both.example.net." {
		t.Fatalf("denial vs allow precedence: got (%q, %v), want (%q, true)", id, existing, "site:https://both.example.net.")
	}
	c.addSite("site:https://solo.example")
	if !c.denied("site:https://solo.example") || c.allowed("site:https://solo.example") {
		t.Fatalf("addSite must not overwrite an existing legacy trailing-dot denial: %+v", c)
	}
}

func TestDenyAllOverridesExistingGrants(t *testing.T) {
	c := Config{Allow: []string{"app", AllSites}}
	c.decide("*", false)
	for _, id := range []string{"app", "other", "site:https://example.com"} {
		if c.allowed(id) || !c.denied(id) {
			t.Errorf("still accessible: %s", id)
		}
	}
	c.forget("*")
	if !c.allowed("app") || c.allowed("other") {
		t.Fatal("lost individual grants")
	}
}

func TestSiteOriginCanonicalAndDomainToggle(t *testing.T) {
	for raw, want := range map[string]string{
		"https://mail.example.com./":         "https://mail.example.com",
		"https://mail.example.com:0443/path": "https://mail.example.com",
		"http://mail.example.com:0080/":      "http://mail.example.com",
		"https://mail.example.com:08443/":    "https://mail.example.com:8443",
		"https://例子.example.com./":           "https://xn--fsqu00a.example.com",
		"https://[2001:db8:0:0::1]:0443/":    "https://[2001:db8::1]",
		"https://mail.example.com:0/":        "",
		"https://mail.example.com:99999/":    "",
		"https://mail.example.com../":        "",
	} {
		got, _, ok := SiteOrigin(raw)
		if want == "" {
			if ok {
				t.Errorf("SiteOrigin(%q) = %q, want invalid", raw, got)
			}
			continue
		}
		if !ok || got != want {
			t.Errorf("SiteOrigin(%q) = (%q, %v), want %q", raw, got, ok, want)
		}
	}

	var c Config
	c.decide("site:*.example.com", true)
	c.decide("site:https://example.com", false)
	c.toggleDomain("site:*.example.com")
	if !c.denied("site:https://example.com") || c.allowed("site:https://example.com") {
		t.Fatalf("narrowing whole domain flipped main site denial: %+v", c)
	}
}
