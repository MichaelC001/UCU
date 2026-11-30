package engine

import "testing"

// Sites are approved by scheme, host and port; nothing else has a site. An address reads as
// the same site as the origin Chrome reports for its tab (the wanted origins are what the URL
// standard, which Chrome follows, gives for each address).
func TestSiteOfWritesOriginsAsTheBrowserDoes(t *testing.T) {
	for raw, want := range map[string]string{
		"http://[::1]:8080/x":                     "http://[::1]:8080",
		"http://[0:0:0:0:0:0:0:1]/":               "http://[::1]",
		"http://[::1]:8080":                       "http://[::1]:8080", // a tab's own origin, read back
		"http://EXAMPLE.com:80/":                  "http://example.com",
		"https://example.com:443/a":               "https://example.com",
		"https://a.b:80":                          "https://a.b:80",
		"http://127.0.0.1:5173/":                  "http://127.0.0.1:5173",
		"https://中文.com/a":                        "https://xn--fiq228c.com",
		"https://München.de":                      "https://xn--mnchen-3ya.de",
		"http://例え.テスト":                           "http://xn--r8jz45g.xn--zckzah",
		"https://Ünïcödé-тест.рф":                 "https://xn--ncd--dpa7a2c3b938cpdjc.xn--p1ai",
		"https://xn--fiq228c.com/already":         "https://xn--fiq228c.com",
		"https://GitHub.com:443/openai/codex?x=1": "https://github.com",
	} {
		s, ok := siteOf(raw)
		if !ok || s.origin != want {
			t.Errorf("siteOf(%q) = %q, %v; want %q", raw, s.origin, ok, want)
		}
	}
	for _, raw := range []string{"chrome://settings", "file:///Users/me/a.html", "about:blank", "chrome-extension://abc/newtab.html", ""} {
		if s, ok := siteOf(raw); ok {
			t.Errorf("siteOf(%q) = %q; only http and https pages have a site", raw, s.origin)
		}
	}
	// A site is approved under its name; a plain http one shows its whole origin.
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
