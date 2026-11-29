package engine

import (
	"errors"
	"fmt"
	"strings"

	"ucu/internal/browser"
)

// Reading a tab's page: the extension's snapshot (page.js) and how it reads for the agent.

const (
	webChars    = 12000
	webCharsMax = 60000
)

// webPage reads the page of a tab on the site at expects. The page may navigate between
// the check and the read; the page script then refuses, and the check runs again for the
// site it is on now.
func (e *Engine) webPage(session string, at browser.At, maxChars int, changesOnly bool) (browser.Page, error) {
	if maxChars <= 0 {
		maxChars = webChars
	}
	maxChars = min(max(maxChars, 1000), webCharsMax)
	for try := 1; ; try++ {
		page, err := e.Browser.Snapshot(at, session, maxChars, changesOnly)
		if browser.Code(err) != browser.OriginChanged {
			return page, err
		}
		if try == 3 {
			return browser.Page{}, errors.New("the page kept navigating; read it again in a moment")
		}
		if at, _, err = e.tabAt(session, at.TabID); err != nil {
			return browser.Page{}, err
		}
	}
}

// pageText renders a page for the agent.
func pageText(tab int, page browser.Page, note string) string {
	var b strings.Builder
	if note != "" {
		b.WriteString(note + "\n")
	}
	fmt.Fprintf(&b, "Tab %d: %q — %s\n", tab, clip(page.Title, 80), page.URL)
	if page.Mode == "changes" {
		switch {
		case page.Text == "" && page.Gone == 0:
			b.WriteString("Page unchanged since the last read; element numbers are the same.\n")
			return b.String()
		case page.Text == "":
			fmt.Fprintf(&b, "%d line(s) went away; nothing else changed. Element numbers are the same.\n", page.Gone)
			return b.String()
		}
		fmt.Fprintf(&b, "Changed (other lines and element numbers are as before; %d line(s) went away):\n", page.Gone)
	} else {
		if page.PageHeight > page.ViewportHeight {
			fmt.Fprintf(&b, "Scrolled to %d of %d. ", page.ScrollY, page.PageHeight-page.ViewportHeight)
		}
		if page.Above > 0 {
			fmt.Fprintf(&b, "The page is long: %d line(s) above the viewport are left out; scroll up and read again for them. ", page.Above)
		}
		b.WriteString("Elements read `[number] role \"name\" = value`; pass the number as element.\n")
	}
	b.WriteString(page.Text + "\n")
	if page.Truncated {
		b.WriteString("… cut off here; scroll down and read again, or raise max_chars.\n")
	}
	return b.String()
}
