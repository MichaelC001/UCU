package control

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

// SiteOrigin reads a URL or origin; only http and https pages have a site. The origin is
// written as the browser writes it, so an address an agent passes and the tab it opens
// are one site: the host in ASCII (Punycode) without a trailing dot, an IPv6 address in
// brackets, and no default or leading-zero port.
func SiteOrigin(raw string) (origin, host string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return "", "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", false
	}
	host, ok = asciiHost(u.Hostname())
	if !ok {
		return "", "", false
	}
	origin = scheme + "://" + host
	if strings.Contains(host, ":") {
		origin = scheme + "://[" + host + "]"
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", "", false
		}
		if !(scheme == "http" && n == 80) && !(scheme == "https" && n == 443) {
			origin += ":" + strconv.Itoa(n)
		}
	}
	return origin, host, true
}

// asciiHost lowercases a host, strips a trailing root dot, writes an IPv6 address in its
// short form and converts non-ASCII labels with standard IDNA lookup rules.
func asciiHost(host string) (string, bool) {
	host = strings.ToLower(host)
	if strings.Contains(host, ":") {
		if ip, err := netip.ParseAddr(host); err == nil {
			return ip.String(), true
		}
		return host, true
	}
	ascii, err := idna.Lookup.ToASCII(host)
	if err != nil {
		return "", false
	}
	ascii = strings.TrimSuffix(ascii, ".")
	if ascii == "" || strings.HasSuffix(ascii, ".") {
		return "", false
	}
	return ascii, true
}
