package engine

import (
	"errors"
	"strings"
	"time"

	"ucu/internal/control"
)

// site is the unit of approval: approved like an app, in the same list (control.SitePrefix).
type site struct {
	origin string // https://github.com
	host   string // github.com
}

// siteOf parses a URL or origin; only http and https pages have a site.
func siteOf(raw string) (site, bool) {
	origin, host, ok := control.SiteOrigin(raw)
	return site{origin: origin, host: host}, ok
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
	return e.approve(session, raw, false)
}

// approveFound is approveSite for a site the agent did not name itself: that the tab it was
// told of is on it, say. The user is asked for the site by name; what the agent hears of a no
// does not name it.
func (e *Engine) approveFound(session, raw string) (string, error) {
	return e.approve(session, raw, true)
}

func (e *Engine) approve(session, raw string, unnamed bool) (string, error) {
	s, ok := siteOf(raw)
	if !ok {
		return "", errNoSite
	}
	if e.ctl != nil {
		start := time.Now()
		err := e.ctl.Approve(e.ctx, session, e.clientOf(session), s.subject())
		if err != nil && unnamed && strings.Contains(err.Error(), s.name()) {
			err = errors.New(strings.ReplaceAll(err.Error(), s.name(), "the site this tab is on"))
		}
		if err := e.heard(start, err); err != nil {
			return "", err
		}
		e.ctl.Working(session, e.clientOf(session), s.subject(), "browser_")
	}
	return s.origin, nil
}

// siteAllowed reports an approval the user already gave, without asking.
func (e *Engine) siteAllowed(session, origin string) bool {
	if s, ok := siteOf(origin); ok {
		origin = s.origin
	}
	return e.ctl == nil || e.ctl.Allowed(session, control.SitePrefix+origin)
}

// siteRefused reports that the user keeps agents, or this session, out of a site.
func (e *Engine) siteRefused(session, origin string) bool {
	if s, ok := siteOf(origin); ok {
		origin = s.origin
	}
	return e.ctl != nil && e.ctl.Refused(session, control.SitePrefix+origin)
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
