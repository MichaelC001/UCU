package engine

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"

	"ucu/internal/control"
)

// site is the unit of approval: approved like an app, in the same list (control.SitePrefix).
type site struct {
	origin string // https://github.com
	host   string // github.com
}

// siteOf parses a URL or origin; only http and https pages have a site. The origin is
// written as the browser writes it, so an address an agent passes and the tab it opens
// are one site: the host in ASCII (Punycode), an IPv6 address in brackets, no default port.
func siteOf(raw string) (site, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return site{}, false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return site{}, false
	}
	host := asciiHost(u.Hostname())
	origin := scheme + "://" + host
	if strings.Contains(host, ":") {
		origin = scheme + "://[" + host + "]"
	}
	if port := u.Port(); port != "" && !(scheme == "http" && port == "80") && !(scheme == "https" && port == "443") {
		origin += ":" + port
	}
	return site{origin: origin, host: host}, true
}

// name is how the site reads in prompts: the host for https, the whole origin otherwise.
func (s site) name() string { return strings.TrimPrefix(s.origin, "https://") }

func (s site) subject() control.Subject {
	return control.Subject{ID: control.SitePrefix + s.origin, Name: s.name(), Icon: "globe"}
}

// errNoSite refuses a page that is not http or https, which has no site to approve.
var errNoSite = errors.New("only http and https pages can be read or operated")

// approveSite asks the user, if they have not decided yet, whether agents may use
// the site. raw is an origin or a full URL; the origin is returned.
func (e *Engine) approveSite(session, raw string) (string, error) {
	s, ok := siteOf(raw)
	if !ok {
		return "", errNoSite
	}
	if e.ctl != nil {
		if err := e.ctl.Approve(session, e.clientOf(session), s.subject()); err != nil {
			return "", err
		}
		e.ctl.Working(session, e.clientOf(session), s.subject(), "browser_")
	}
	return s.origin, nil
}

// siteAllowed reports an approval the user already gave, without asking.
func (e *Engine) siteAllowed(session, origin string) bool {
	return e.ctl == nil || e.ctl.Allowed(session, control.SitePrefix+origin)
}

// hostOfFilter reads what an agent passes as site: "github.com", or a whole URL.
func hostOfFilter(filter string) string {
	filter = strings.ToLower(strings.TrimSpace(filter))
	if filter == "" {
		return ""
	}
	if !strings.Contains(filter, "://") {
		filter = "https://" + filter
	}
	s, _ := siteOf(filter)
	return s.host
}

// asciiHost lowercases a host and writes an IPv6 address in its short form and each label
// with other than ASCII letters in Punycode, as browsers do.
func asciiHost(host string) string {
	host = strings.ToLower(host)
	if strings.Contains(host, ":") {
		if ip, err := netip.ParseAddr(host); err == nil {
			return ip.String()
		}
		return host
	}
	labels := strings.Split(host, ".")
	for i, label := range labels {
		for _, r := range label {
			if r >= 0x80 {
				labels[i] = "xn--" + punycode(label)
				break
			}
		}
	}
	return strings.Join(labels, ".")
}

// punycode encodes a label (RFC 3492).
func punycode(label string) string {
	const (
		base, tmin, tmax, skew, damp = 36, 1, 26, 38, 700
	)
	digit := func(d int) byte {
		if d < 26 {
			return byte('a' + d)
		}
		return byte('0' + d - 26)
	}
	adapt := func(delta, points int, first bool) int {
		if first {
			delta /= damp
		} else {
			delta /= 2
		}
		delta += delta / points
		k := 0
		for delta > (base-tmin)*tmax/2 {
			delta /= base - tmin
			k += base
		}
		return k + (base-tmin+1)*delta/(delta+skew)
	}

	runes := []rune(label)
	var out []byte
	for _, r := range runes {
		if r < 0x80 {
			out = append(out, byte(r))
		}
	}
	basic := len(out)
	if basic > 0 {
		out = append(out, '-')
	}
	n, delta, bias := 0x80, 0, 72
	for done := basic; done < len(runes); {
		next := rune(0x10FFFF + 1)
		for _, r := range runes {
			if int(r) >= n && r < next {
				next = r
			}
		}
		delta += (int(next) - n) * (done + 1)
		n = int(next)
		for _, r := range runes {
			if int(r) < n {
				delta++
				continue
			}
			if int(r) > n {
				continue
			}
			q := delta
			for k := base; ; k += base {
				t := min(max(k-bias, tmin), tmax)
				if q < t {
					break
				}
				out = append(out, digit(t+(q-t)%(base-t)))
				q = (q - t) / (base - t)
			}
			out = append(out, digit(q))
			bias = adapt(delta, done+1, done == basic)
			delta = 0
			done++
		}
		delta++
		n++
	}
	return string(out)
}
