package browser

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// InstallTarget identifies a supported browser and its default profile directory.
type InstallTarget struct {
	App, Page, Profiles string
}

// HasExtension reads only the extension's registration. Chromium puts it in either
// preferences file, including when it is disabled. Unpacked extensions need not have
// an Extensions/<id> directory.
func (t InstallTarget) HasExtension() bool {
	if t.Profiles == "" {
		return false
	}
	profiles, err := os.ReadDir(t.Profiles)
	if err != nil {
		return false
	}
	for _, profile := range profiles {
		if name := profile.Name(); name != "Default" && !strings.HasPrefix(name, "Profile ") {
			continue
		}
		for _, file := range []string{"Preferences", "Secure Preferences"} {
			data, err := os.ReadFile(filepath.Join(t.Profiles, profile.Name(), file))
			if err != nil {
				continue
			}
			var prefs struct {
				Extensions struct{ Settings map[string]json.RawMessage }
			}
			if json.Unmarshal(data, &prefs) == nil {
				if entry := prefs.Extensions.Settings[ExtensionID]; len(entry) > 0 && entry[0] == '{' {
					return true
				}
			}
		}
	}
	return false
}

// SetupLink is a browser process that answered the version handshake.
type SetupLink struct {
	PID         int
	NeedsReload bool
}

func (h *Hub) SetupLinks() []SetupLink {
	var found []SetupLink
	for _, l := range h.all() {
		if _, ok := l.known(); ok && (l.ready || l.needsReload) {
			found = append(found, SetupLink{PID: l.pid, NeedsReload: l.needsReload})
		}
	}
	return found
}

// TryExtensionReload repeats the version handshake, which asks a running extension to
// check the manifest on disk. Chromium must handle disabled or unloaded copies itself.
func (h *Hub) TryExtensionReload(ctx context.Context, matches func(int) bool) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	links := h.all()
	var stale []*link
	for _, l := range links {
		if _, ok := l.known(); ok && l.needsReload && matches(l.pid) {
			stale = append(stale, l)
		}
	}
	_, _, _ = ask[map[string]any](Calls{hub: h, ctx: ctx}, stale, "hello", func(*link) any {
		return map[string]string{"build": h.build}
	})
}
