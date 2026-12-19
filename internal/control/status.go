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
	"ucu/internal/platform"
	"ucu/internal/version"
)

// status is what the menu bar item, its panel and the window show. The native side reads
// it in one place (internal/platform/ui_state.m), by these JSON names.
type status struct {
	Paused               bool                   `json:"paused"`
	Shortcut             string                 `json:"shortcut"`
	Shortcuts            [][2]string            `json:"shortcuts"` // the choices: value, title
	Confirm              bool                   `json:"confirm"`
	Approvals            []approval             `json:"approvals"`
	AllSites             bool                   `json:"all_sites"` // every site allowed without asking
	Activity             []activity             `json:"activity"`
	Rules                []ruleRow              `json:"rules"`
	NeedsInputMonitoring bool                   `json:"needs_input_monitoring"`
	Integrations         []agents.Agent         `json:"integrations"`
	Version              string                 `json:"version"`
	Extension            platform.ExtensionView `json:"extension"`
	ExtensionOutdated    bool                   `json:"extensionOutdated"`
	ManualUpdate         string                 `json:"manualUpdate"`
	Update               string                 `json:"update"` // a newer version ready to install
	UpdateState          string                 `json:"updateState,omitempty"`
	UpdateError          string                 `json:"updateError,omitempty"`
}

// approval is an app, site, whole domain, the screen or window titles, always or never allowed.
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

// push sends the current state to the menu bar item. Copying the state holds c.mu briefly
// (c.ruleRows reads the keychain only on first load); naming apps and reading agents'
// settings happen outside c.mu so pausing, answers and approvals are not delayed. Pushes
// take turns, so the last state shown is the latest.
func (c *Controller) push() {
	c.pushMu.Lock()
	defer c.pushMu.Unlock()
	c.mu.Lock()
	stale, extension := c.extensionOutdated, c.extensionView
	cfg, paused, activities, names, rules, update, manual, updateState, updateError := c.cfg.clone(), c.paused, c.activities(), maps.Clone(c.names), c.ruleRows(), c.update, c.manualUpdate, c.updateState, c.updateError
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
	platform.StatusUpdate(status{
		Paused: paused, Shortcut: cfg.PauseShortcut, Shortcuts: shortcuts, Confirm: cfg.confirmRisky(),
		Approvals: approvals, AllSites: slices.Contains(cfg.Allow, AllSites), Activity: activities, Rules: rules,
		NeedsInputMonitoring: !platform.InputMonitoringGranted(), Integrations: agents.List(), Version: version.Version,
		Update: update, ManualUpdate: manual, UpdateState: updateState, UpdateError: updateError, ExtensionOutdated: stale, Extension: extension,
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
	case id == WindowTitles.ID:
		return WindowTitles.Name
	case wholeDomain(id) != "":
		return wholeDomain(id)
	case strings.HasPrefix(id, SitePrefix):
		return strings.TrimPrefix(strings.TrimPrefix(id, SitePrefix), "https://")
	case names[id] != "":
		return names[id]
	}
	return platform.AppNameForIdentity(id)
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
			go c.hooks.UpdateNow(arg)
		}
		return
	case "extension_setup":
		if c.hooks.ExtensionSetup != nil {
			go c.hooks.ExtensionSetup(arg)
		}
		return
	case "connect": // may wait seconds on another agent's command line: not ahead of a pause
		go func() {
			if err := agents.Connect(arg, c.push); err != nil {
				log.Printf("connecting %s: %v", arg, err)
			}
			if arg == "codex" {
				if err := c.syncCodexIntegration(); err != nil {
					log.Printf("setting up Codex desktop: %v", err)
				}
			}
		}()
		return
	case "agents_shown": // the window opened
		go agents.Look(c.push)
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
	case "allow", "deny": // arg is an app's identity or "site:<origin>"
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

func (c *Controller) SetExtensionOutdated(stale bool) {
	c.mu.Lock()
	changed := c.extensionOutdated != stale
	c.extensionOutdated = stale
	c.mu.Unlock()
	if changed {
		go c.push()
	}
}

// SetUpdate shows that a newer version is ready to install ("" when none).
func (c *Controller) SetUpdate(version, manual string) {
	c.mu.Lock()
	versionChanged := c.update != version
	changed := versionChanged || c.manualUpdate != manual
	if versionChanged {
		c.updateError = ""
	}
	c.manualUpdate = manual
	c.update = version
	c.mu.Unlock()
	if changed {
		c.push()
	}
}

// SetUpdateProgress updates the in-progress state ("downloading", "installing") and any
// honest failure kind ("download", "verify", "install") for on-demand updates.
func (c *Controller) SetUpdateProgress(state, errKind string) {
	c.mu.Lock()
	changed := c.updateState != state || c.updateError != errKind
	c.updateState = state
	c.updateError = errKind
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

func (c *Controller) SetExtensionView(view platform.ExtensionView) {
	c.mu.Lock()
	changed := c.extensionView != view
	c.extensionView = view
	c.mu.Unlock()
	if changed {
		c.push()
	}
}
