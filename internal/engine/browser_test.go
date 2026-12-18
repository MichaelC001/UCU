package engine

import "testing"

// An address that stayed in the address field was "confirmed", in a new tab too, whose own
// page came a moment later (Edge and Chrome on Windows, 2026-12-12).
func TestPageShown(t *testing.T) {
	const url = "https://example.com/a"
	for _, c := range []struct {
		what        string
		before, now []string
		want        shownPage
	}{
		{"the page stayed", []string{"https://old.example/"}, []string{"https://old.example/"}, pageOld},
		{"the page came", []string{"https://old.example/"}, []string{"https://example.com/a"}, pageNew},
		{"it sent on to another", []string{"https://old.example/"}, []string{"https://login.example/"}, pageNew},
		{"a new tab shows Chrome's own page", []string{"", "about:blank"}, []string{"chrome://new-tab-page/"}, pageOld},
		{"a new tab shows Edge's own page", []string{"about:blank"}, []string{"https://ntp.msn.com/edge/ntp?locale=zh"}, pageOld},
		{"the page came in a new tab", []string{"", "about:blank"}, []string{"https://login.example/"}, pageNew},
		{"the old page was read late", nil, []string{"https://old.example/"}, pageUntold},
		{"the page asked for, with none told before", nil, []string{"https://www.example.com/a/"}, pageNew},
		{"nothing is told", []string{"https://old.example/"}, []string{""}, pageUntold},
	} {
		if got := pageShown(c.before, c.now, url); got != c.want {
			t.Errorf("%s: %d, want %d", c.what, got, c.want)
		}
	}
}

// Launching Chrome with its extensions URL opened a new tab without navigating to the page.
func TestExtensionPageRequiresExpectedAddress(t *testing.T) {
	const want = "chrome://extensions/"
	for _, wrong := range []string{"", "chrome://newtab/", "chrome://intro/", "chrome://extensions-shortcuts/"} {
		if extensionPageShown(want, []string{wrong}) {
			t.Errorf("reported the extensions page after seeing %q", wrong)
		}
	}
	if !extensionPageShown(want, []string{"chrome://extensions"}) {
		t.Error("did not recognize the extensions page")
	}
}

// Fresh Chrome profiles open a browser welcome page before their normal tabs are available.
func TestBrowserOnboardingOnlyMatchesInternalPages(t *testing.T) {
	for _, page := range []string{"chrome://intro/", "chrome://welcome/", "edge://fre/"} {
		if !browserOnboarding(page) {
			t.Errorf("%s should wait for the user's welcome choice", page)
		}
	}
	for _, page := range []string{"chrome://newtab/", "chrome://extensions/", "https://welcome/"} {
		if browserOnboarding(page) {
			t.Errorf("%s should not be treated as browser onboarding", page)
		}
	}
}
