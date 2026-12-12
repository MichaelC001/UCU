// Package identity says who UCU is to the system, Chrome and agents: its bundle identifier (also
// the name of its keychain items and, on macOS, its data folder), browser host and extension, and the name
// agents know it by. The values are in identity.env, which the Makefile and scripts read too.
package identity

import (
	"bufio"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

//go:embed identity.env
var file string

var values = load()

func load() map[string]string {
	v := map[string]string{}
	lines := bufio.NewScanner(strings.NewReader(file))
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		v[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	for _, key := range []string{"UCU_BUNDLE_ID", "UCU_BROWSER_HOST", "UCU_EXTENSION_KEY", "UCU_COMMAND", "UCU_TEAM_ID"} {
		if v[key] == "" {
			panic("identity.env has no " + key)
		}
	}
	return v
}

var (
	// BundleID is the app's bundle identifier, and the name of its folder in
	// ~/Library/Application Support and the prefix of its keychain items.
	BundleID = values["UCU_BUNDLE_ID"]
	// BrowserHost is the native messaging host the extension connects to.
	BrowserHost = values["UCU_BROWSER_HOST"]
	// Command is the CLI link's name, the MCP server's name in agents' settings and, with a dot
	// before it, the name of the data folder on Windows.
	Command = values["UCU_COMMAND"]
	// TeamID is the Apple developer team whose Developer ID signs every release.
	TeamID = values["UCU_TEAM_ID"]
	// ExtensionID follows from the extension's public key.
	ExtensionID = extensionID(values["UCU_EXTENSION_KEY"])
)

// KeychainItem names one of UCU's keychain items. A daemon with a folder of its own (UCU_HOME,
// in tests) has items of its own, named after that folder; home is "" for the user's daemon.
func KeychainItem(item, home string) string {
	if home == "" {
		return BundleID + "." + item
	}
	sum := sha256.Sum256([]byte(home))
	return BundleID + "." + item + "." + hex.EncodeToString(sum[:6])
}

// extensionID is Chrome's ID for an extension with this public key: the first 16 bytes of
// the key's SHA-256, each hex digit written as a letter from a to p.
func extensionID(key string) string {
	der, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		panic("UCU_EXTENSION_KEY is not base64: " + err.Error())
	}
	sum := sha256.Sum256(der)
	id := make([]byte, 0, 32)
	for _, b := range sum[:16] {
		id = append(id, 'a'+b>>4, 'a'+b&0xf)
	}
	return string(id)
}
