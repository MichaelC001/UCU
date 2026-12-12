package control

import (
	"cmp"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"ucu/internal/agents"
	"ucu/internal/l10n"
	"ucu/internal/macos"
	"ucu/internal/version"
)

// status is what the menu bar item, its panel and the window show. The native side reads
// it in one place (internal/macos/ui_state.m), by these JSON names.
type status struct {
	Paused               bool           `json:"paused"`
	Shortcut             string         `json:"shortcut"`
	Shortcuts            [][2]string    `json:"shortcuts"` // the choices: value, title
	Confirm              bool           `json:"confirm"`
	Approvals            []approval     `json:"approvals"`
	AllSites             bool           `json:"all_sites"` // every site allowed without asking
	Activity             []activity     `json:"activity"`
	Rules                []ruleRow      `json:"rules"`
	NeedsInputMonitoring bool           `json:"needs_input_monitoring"`
	Integrations         []agents.Agent `json:"integrations"`
	Version              string         `json:"version"`
	Update               string         `json:"update"` // a newer version ready to install
}

// approval is an app, site or whole domain agents may always or never operate.
type approval struct {
	Label  string `json:"label"`
	Key    string `json:"key"`
	Allow  bool   `json:"allow"`
	Domain string `json:"domain,omitempty"` // a site's: what "whole domain" covers, or covers already
}

// ruleRow is a password dialog filled in without asking.
type ruleRow struct {
	Label string `json:"label"`
	Key   string `json:"key"`
}

// push sends the current state to the menu bar item. Only copying the state holds c.mu:
// naming apps, reading the keychain and the agents' settings can be slow, and pausing,
// answers and approvals wait for c.mu. Pushes take turns, so the last state shown is the
// latest.
func (c *Controller) push() {
	c.pushMu.Lock()
	defer c.pushMu.Unlock()
	c.mu.Lock()
	cfg, paused, activities, names, rules, update := c.cfg.clone(), c.paused, c.activities(), maps.Clone(c.names), c.ruleRows(), c.update
	c.mu.Unlock()
	approvals := []approval{} // an empty list, never null
	for _, list := range []struct {
		ids   []string
		allow bool
	}{{cfg.Allow, true}, {cfg.Deny, false}} {
		for _, id := range list.ids {
			if id == AllSites {
				continue
			}
			domain := wholeDomain(id)
			if domain == "" {
				domain = registrable(siteHost(id))
			}
			approvals = append(approvals, approval{label(id, names), id, list.allow, domain})
		}
	}
	// Websites of one domain together, the whole domain first.
	slices.SortStableFunc(approvals, func(a, b approval) int {
		whole := func(x approval) int {
			if wholeDomain(x.Key) != "" {
				return 0
			}
			return 1
		}
		return cmp.Or(strings.Compare(a.Domain, b.Domain), cmp.Compare(whole(a), whole(b)), strings.Compare(a.Label, b.Label))
	})
	macos.StatusUpdate(status{
		Paused: paused, Shortcut: cfg.PauseShortcut, Shortcuts: shortcuts, Confirm: cfg.confirmRisky(),
		Approvals: approvals, AllSites: slices.Contains(cfg.Allow, AllSites), Activity: activities, Rules: rules,
		NeedsInputMonitoring: !macos.InputMonitoringGranted(), Integrations: agents.List(false), Version: version.Version,
		Update: update,
	})
}

// label names an app or site in the lists of the menu and window, by the names agents
// used for it when known.
func label(id string, names map[string]string) string {
	switch {
	case id == "*":
		return l10n.T("All Apps")
	case id == Desktop.ID:
		return Desktop.Name
	case wholeDomain(id) != "":
		return wholeDomain(id)
	case strings.HasPrefix(id, SitePrefix):
		return strings.TrimPrefix(strings.TrimPrefix(id, SitePrefix), "https://")
	case names[id] != "":
		return names[id]
	}
	return macos.AppNameForBundle(id)
}

// statusAction applies a choice from the menu bar item.
func (c *Controller) statusAction(action, arg string) {
	switch action {
	case "pause", "resume":
		c.SetPaused(action == "pause")
		return
	case "quit":
		if c.hooks.Quit != nil {
			c.hooks.Quit()
		}
		return
	case "opened":
		if c.hooks.Opened != nil {
			c.hooks.Opened()
		}
		return
	case "update_now":
		if c.hooks.UpdateNow != nil {
			go c.hooks.UpdateNow()
		}
		return
	case "refresh": // the window came forward: agents' settings may have changed since
		agents.List(true)
		c.push()
		return
	case "skip_prompts": // "on" or "off"
		if err := agents.SkipPrompts(arg == "on"); err != nil {
			log.Printf("changing Codex's settings: %v", err)
		}
		agents.List(true)
		c.push()
		return
	case "connect": // may wait seconds on another agent's command line: not ahead of a pause
		go func() {
			if err := agents.Connect(arg); err != nil {
				log.Printf("connecting %s: %v", arg, err)
			}
			agents.List(true)
			c.push()
		}()
		return
	case "rule_remove":
		c.mu.Lock()
		c.removeRule(arg)
		c.mu.Unlock()
		c.push()
		return
	case "input_monitoring_watch":
		go func() { // install the shortcut as soon as the user grants access
			for i := 0; i < 60 && !c.installShortcut(); i++ {
				time.Sleep(3 * time.Second)
			}
			c.push()
		}()
		return
	}
	c.mu.Lock()
	c.reload()
	next := c.cfg.clone()
	switch action {
	case "shortcut":
		next.PauseShortcut = arg
	case "confirm":
		on := arg == "on"
		next.ConfirmRisky = &on
	case "allow", "deny": // arg is a bundle id or "site:<origin>"
		next.decide(arg, action == "allow")
	case "add_site": // an id siteInput gave
		next.addSite(arg)
	case "whole_domain": // a site's id, or a whole domain's
		next.toggleDomain(arg)
	case "all_sites": // "on" or "off"; the decisions about single sites stay
		if arg == "on" {
			next.decide(AllSites, true)
		} else {
			next.forget(AllSites)
		}
	case "revoke": // one or more, a line each
		for _, id := range strings.Split(arg, "\n") {
			next.forget(id)
		}
	}
	if err := c.saveConfig(next); err != nil {
		log.Printf("saving settings: %v", err)
	}
	c.mu.Unlock()
	c.installShortcut()
	c.push()
}

// SetUpdate shows that a newer version is ready to install ("" when none).
func (c *Controller) SetUpdate(version string) {
	c.mu.Lock()
	changed := c.update != version
	c.update = version
	c.mu.Unlock()
	if changed {
		c.push()
	}
}

// Busy says something waits for the user: an approval, a confirmation, a system dialog.
func (c *Controller) Busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.waiting) > 0
}

// siteInput reads a website typed in the window (Config.siteInput), against the settings
// as they are now.
func (c *Controller) siteInput(text string) (id string, existing bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reload()
	return c.cfg.siteInput(text)
}
