// Package control holds what the user decides about agents: which apps and sites they may
// operate, pausing, and confirmation before risky actions. Settings live in a JSON file
// the menu bar item edits; the file can also be edited by hand.
package control

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"ucu/internal/fileutil"
	"ucu/internal/identity"
	"ucu/internal/l10n"
	"ucu/internal/platform"
)

// Config is the settings file.
type Config struct {
	// Windows only: disable Codex Desktop's built-in computer-use plugin while Codex is
	// connected; setting this to false also restores UCU's managed Codex entries (including
	// default approval rules).
	DisableCodexDesktopComputerUse *bool  `json:"disable_codex_desktop_computer_use,omitempty"`
	PauseShortcut                  string `json:"pause_shortcut"`          // esc3, esc2, ctrl+opt+cmd+p, off
	ConfirmRisky                   *bool  `json:"confirm_risky,omitempty"` // default true
	// Apps (platform.Identity), sites ("site:<origin>"), "desktop" and "window_titles", decided for every agent:
	// keeping agents apart is no protection, since one can ask another to do it.
	// A site's decision can cover its whole domain (sites.go).
	Allow []string `json:"allow,omitempty"` // "*" allows everything: every app, the entire screen, all window titles and every site
	Deny  []string `json:"deny,omitempty"`  // wins over every allowance
	// Optional screenshot encoding defaults for returned images (OCR always uses lossless PNG).
	ScreenshotFormat  string `json:"screenshot_format,omitempty"`  // "", "png", "jpeg", "auto"
	ScreenshotQuality int    `json:"screenshot_quality,omitempty"` // 1-100, default 85
}

// ScreenshotOptions returns the configured default screenshot format and JPEG quality.
func (c *Controller) ScreenshotOptions() (string, int) {
	if c == nil {
		return "", 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.ScreenshotFormat, c.cfg.ScreenshotQuality
}

// shortcuts are the pause shortcut choices shown in the menu bar. Windows has Win in
// place of Command.
var shortcuts = [][2]string{
	{"esc3", l10n.T("Esc Three Times")},
	{"esc2", l10n.T("Esc Twice")},
	{"ctrl+opt+cmd+p", platform.PauseKeys},
	{"off", l10n.T("Off")},
}

// Home is UCU_HOME when set (tests use their own), else UCU's folder (platform.DataDir).
func Home() string {
	if h := os.Getenv("UCU_HOME"); h != "" {
		return h
	}
	if dir, err := platform.DataDir(); err == nil {
		return dir
	}
	return filepath.Join(os.TempDir(), identity.BundleID)
}

func configPath() string { return filepath.Join(Home(), "config.json") }

// loadConfig reads the settings file. One that does not parse is an error, never empty
// settings: those would drop every decision, and the next change would write them over it.
func loadConfig() (Config, error) {
	var c Config
	b, err := os.ReadFile(configPath())
	switch {
	case err == nil:
		err = json.Unmarshal(b, &c)
	case os.IsNotExist(err):
		err = nil
	}
	if c.PauseShortcut == "" {
		c.PauseShortcut = "esc3"
	}
	return c, err
}

// stamp tells a changed file from the one read before.
type stamp struct {
	size int64
	mod  time.Time
}

func configStamp() stamp {
	fi, err := os.Stat(configPath())
	if err != nil {
		return stamp{}
	}
	return stamp{fi.Size(), fi.ModTime()}
}

// reload reads the settings again when the file changed, as by hand. A file that does not
// parse leaves the settings as they last were, and they are not saved over it until it is
// fixed. c.mu is held.
func (c *Controller) reload() {
	now := configStamp()
	if c.cfgRead && now == c.cfgStamp {
		return
	}
	c.cfgRead, c.cfgStamp = true, now
	cfg, err := loadConfig()
	if err != nil {
		if c.cfgErr == nil {
			log.Printf("%s does not parse, so the last settings that did stay in use and nothing is saved over it: %v", configPath(), err)
		}
		c.cfgErr = err
		return
	}
	c.cfg, c.cfgErr = cfg, nil
	c.settle()
}

// saveConfig makes next the settings, in the file first. c.mu is held.
func (c *Controller) saveConfig(next Config) error {
	if c.cfgErr != nil {
		return fmt.Errorf("%s does not parse; fix it first: %w", configPath(), c.cfgErr)
	}
	if err := next.save(); err != nil {
		return err
	}
	c.cfg, c.cfgStamp = next, configStamp()
	c.settle()
	return nil
}

// clone is a copy whose lists can change without changing c's.
func (c Config) clone() Config {
	c.Allow, c.Deny = slices.Clone(c.Allow), slices.Clone(c.Deny)
	return c
}

func (c Config) save() error {
	if err := os.MkdirAll(Home(), 0o700); err != nil {
		return err
	}
	sort.Strings(c.Allow)
	sort.Strings(c.Deny)
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return fileutil.WriteWhole(configPath(), append(b, '\n'))
}

func (c Config) confirmRisky() bool { return c.ConfirmRisky == nil || *c.ConfirmRisky }

func (c Config) allowed(id string) bool {
	if c.denied(id) {
		return false
	}
	return covers(c.Allow, id) || slices.Contains(c.Allow, "*") ||
		strings.HasPrefix(id, SitePrefix) && slices.Contains(c.Allow, AllSites)
}

func (c Config) denied(id string) bool { return slices.Contains(c.Deny, "*") || covers(c.Deny, id) }

// decide sets what every agent may do with id from now on.
func (c *Config) decide(id string, allow bool) {
	id = canonicalID(id)
	c.forget(id)
	if allow {
		c.Allow = append(c.Allow, id)
	} else {
		c.Deny = append(c.Deny, id)
	}
}

// forget drops the decision about id, so agents ask again.
func (c *Config) forget(id string) {
	want := canonicalID(id)
	drop := func(ids []string) []string {
		return slices.DeleteFunc(ids, func(x string) bool { return canonicalID(x) == want })
	}
	c.Allow, c.Deny = drop(c.Allow), drop(c.Deny)
}
