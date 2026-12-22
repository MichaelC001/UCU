package engine

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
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
func (e *Engine) webPage(session string, at browser.At, maxChars int, changesOnly, whole bool) (browser.Page, error) {
	if maxChars <= 0 {
		maxChars = webChars
	}
	maxChars = min(max(maxChars, 1000), webCharsMax)
	return e.webReading(session, at, browser.Reading{Session: session, MaxChars: maxChars, ChangesOnly: changesOnly, Whole: whole})
}

func (e *Engine) webReading(session string, at browser.At, how browser.Reading) (browser.Page, error) {
	for try := 1; ; try++ {
		page, err := e.web(session).Snapshot(at, how)
		if err == nil {
			err = e.readShut(session, at)
		}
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

// readShut is why what was just read at at is not passed on: the user shut agents out of one of
// its sites meanwhile. As after a move to another site, it is read again with the sites there
// are now.
func (e *Engine) readShut(session string, at browser.At) error {
	shut := at.ExpectOrigin != "" && !e.siteAllowed(session, at.ExpectOrigin)
	if shut || slices.ContainsFunc(at.Frames, func(site string) bool { return e.siteRefused(session, site) }) {
		return &browser.Error{Code: browser.OriginChanged, Message: "the user no longer lets agents use a site of this page"}
	}
	return nil
}

const pageUnchanged = "Page unchanged since the last read"

// pageText renders a page for the agent.
func pageText(tab int, page browser.Page, note string) string {
	var b strings.Builder
	if note != "" {
		b.WriteString(note + "\n")
	}
	fmt.Fprintf(&b, "Tab %d: %q — %s\n", tab, clip(page.Title, 80), page.URL)
	if page.Mode == "changes" {
		if page.Truncated || page.Above > 0 || page.Below > 0 {
			fmt.Fprintf(&b, "Only part of the page was compared (%d lines omitted above, %d below). Changes outside it are unknown.\n", page.Above, page.Below)
			if page.Text == "" {
				fmt.Fprintf(&b, "%d previously listed line(s) gone. Scroll or raise max_chars to check the rest.\n", page.Gone)
				return b.String()
			}
		} else {
			switch {
			case page.Text == "" && page.Gone == 0:
				b.WriteString(pageUnchanged + "; element numbers are the same.\n")
				return b.String()
			case page.Text == "":
				fmt.Fprintf(&b, "%d line(s) went away; nothing else changed. Element numbers are the same.\n", page.Gone)
				return b.String()
			}
		}
		fmt.Fprintf(&b, "Changed within the compared lines (%d line(s) went away):\n", page.Gone)
	} else {
		if page.PageHeight > page.ViewportHeight {
			fmt.Fprintf(&b, "Scrolled to %d of %d. ", page.ScrollY, page.PageHeight-page.ViewportHeight)
		}
		if page.Above > 0 {
			fmt.Fprintf(&b, "The page is long: %d line(s) above are left out; scroll up and read again for them. ", page.Above)
		}
		b.WriteString("Elements read `[number] role \"name\" = value`; pass the number as element.\n")
	}
	b.WriteString(page.Text + "\n")
	if page.Below > 0 {
		fmt.Fprintf(&b, "… %d more line(s) below (%d elements). To search for one item: browser_find. To collect or filter all rows across scrolling: one run_script loop (t.rows() + t.scroll(\"down\", 10) until !moved) finishes in a single turn.\n", page.Below, page.BelowElements)
	}
	if page.Truncated {
		b.WriteString("… cut off here; use browser_find, run_script, or raise max_chars.\n")
	}
	if page.Truncated || page.Above > 0 || page.Below > 0 || moreBelow.MatchString(page.Text) {
		b.WriteString(collectHint)
	} else if page.Mode != "changes" && webFormInputs.MatchString(page.Text) && len(webFormInputs.FindAllStringIndex(page.Text, 4)) >= 3 {
		b.WriteString("Tip: To fill multiple fields, submit, and read the confirmation in one turn, one run_script (tab(id)) verifies each field and submits in a single call.\n")
	}
	return b.String()
}

// moreBelow is a region with more below it, as listing.js writes it.
var moreBelow = regexp.MustCompile(`\(scrolls by itself; more [a-z, ]*below`)
var webFormInputs = regexp.MustCompile(`(?m)^\s*\[\d+\] (?:textfield|textarea|popup|checkbox|combobox)\b`)

// collectHint saves the turns an agent spends on scrolling and reading a long list by hand:
// one of 240 rows that loaded more as it was scrolled took three rounds (2026-12-14).
const collectHint = "Tip: browser_find searches a long page in one call; to collect or filter all rows of a scrolling list (and optionally write into another app), one run_script loop (`const seen=new Map(); do{for(const r of t.rows())if(!r.header)seen.set(r.id+\":\"+r.name,r.name)}while(t.scroll(\"down\",10).moved); const out=[...seen.values()].join(\"\\n\")`) finishes in one turn without merging rows that share a first column.\n"
