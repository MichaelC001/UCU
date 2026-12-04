package control

import (
	"net"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"

	"ucu/internal/l10n"
)

// Besides one site ("site:https://docs.github.com"), a decision can cover a whole domain,
// "site:*.github.com": github.com and every name under it, on any scheme and port. In the
// allow list, AllSites lets agents use every site without asking. A denial wins over all
// of them: a site denied stays denied under an allowed domain or with every site allowed.

// AllSites allows every site.
const AllSites = SitePrefix + "*"

const domainPrefix = SitePrefix + "*."

// siteHost is the host of a site's id ("docs.github.com"), "" for anything else.
func siteHost(id string) string {
	origin, ok := strings.CutPrefix(id, SitePrefix)
	if !ok {
		return ""
	}
	u, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// registrable is the domain one owner registered, by the public suffix list: docs.github.com
// is github.com's, while alice.github.io is its own, as every name under github.io (or
// co.uk) belongs to someone else. "" for an address, a single name like localhost, or a
// public suffix itself.
func registrable(host string) string {
	if host == "" || net.ParseIP(host) != nil {
		return ""
	}
	d, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return ""
	}
	return d
}

// wholeDomain is the domain a "whole domain" entry covers, "" when id is not one. An entry
// written by hand for a public suffix ("site:*.github.io") covers nothing.
func wholeDomain(id string) string {
	d, ok := strings.CutPrefix(id, domainPrefix)
	if !ok || registrable(d) != d {
		return ""
	}
	return d
}

// under reports whether site id is in domain d: d itself or a name ending in ".d", so
// evil-github.com is not github.com's.
func under(id, d string) bool {
	host := siteHost(id)
	return host == d || strings.HasSuffix(host, "."+d)
}

// covers reports whether list decides id: id itself, or for a site, its whole domain.
func covers(list []string, id string) bool {
	if slices.Contains(list, id) {
		return true
	}
	if !strings.HasPrefix(id, SitePrefix) || wholeDomain(id) != "" {
		return false
	}
	return slices.ContainsFunc(list, func(e string) bool {
		d := wholeDomain(e)
		return d != "" && under(id, d)
	})
}

// toggleDomain turns the decision about a site into the same one about its whole domain,
// or a whole domain's back into one about the domain's own site.
func (c *Config) toggleDomain(id string) {
	allow := slices.Contains(c.Allow, id)
	if !allow && !slices.Contains(c.Deny, id) {
		return
	}
	if d := wholeDomain(id); d != "" {
		c.forget(id)
		c.decide(SitePrefix+"https://"+d, allow)
		return
	}
	if d := registrable(siteHost(id)); d != "" {
		c.decideDomain(d, allow)
	}
}

// decideDomain decides about the whole of domain d. Decisions under it that this one
// repeats or overrides go: the same decision, and every allowance when it denies. Denials
// under an allowed domain stay, since they still apply.
func (c *Config) decideDomain(d string, allow bool) {
	inside := func(x string) bool { return under(x, d) || wholeDomain(x) == d }
	c.Allow = slices.DeleteFunc(c.Allow, inside)
	if !allow {
		c.Deny = slices.DeleteFunc(c.Deny, inside)
	}
	c.decide(domainPrefix+d, allow)
}

// addSite allows a site, or a whole domain, the user added in the window.
func (c *Config) addSite(id string) {
	if d := wholeDomain(id); d != "" {
		c.decideDomain(d, true)
	} else if strings.HasPrefix(id, SitePrefix) {
		c.decide(id, true)
	}
}

// siteInput reads a website the user typed in the window: an address, a domain, or
// "*.example.com" for a whole domain. It gives the entry for it, or the entry already in
// the list that decides it (the site itself, or its whole domain), so the window selects
// that one instead of adding a twin; or why it cannot be added.
func (c *Config) siteInput(text string) (id string, existing bool, problem string) {
	text = strings.TrimSpace(text)
	if d, ok := strings.CutPrefix(text, "*."); ok {
		_, host, ok := SiteOrigin("https://" + d)
		switch {
		case !ok || !strings.Contains(host, "."):
			return "", false, l10n.T("Enter a website address or domain")
		case registrable(host) == "":
			return "", false, l10n.F("Websites under %s belong to different owners", host)
		case registrable(host) != host:
			return "", false, l10n.F("Enter the whole domain as *.%s", registrable(host))
		}
		id = domainPrefix + host
	} else {
		raw := text
		if !strings.Contains(raw, "://") {
			raw = "https://" + raw
		}
		if scheme, _, ok := strings.Cut(text, "://"); ok && !strings.EqualFold(scheme, "http") && !strings.EqualFold(scheme, "https") {
			return "", false, l10n.T("Only http and https websites")
		}
		origin, host, ok := SiteOrigin(raw)
		if !ok || strings.ContainsAny(text, " \t") || !(strings.Contains(host, ".") || strings.Contains(host, ":") || host == "localhost") {
			return "", false, l10n.T("Enter a website address or domain")
		}
		id = SitePrefix + origin
	}
	for _, list := range [][]string{c.Allow, c.Deny} {
		if slices.Contains(list, id) {
			return id, true, ""
		}
		for _, e := range list {
			if d := wholeDomain(e); d != "" && under(id, d) {
				return e, true, ""
			}
		}
	}
	return id, false, ""
}
