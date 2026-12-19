//go:build darwin

package update

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"ucu/internal/identity"
)

// Verify keeps a downloaded app only if it is UCU at the version the release names, signed
// with the Developer ID of UCU's team and notarized by Apple. Each check failing has its own
// error, written to the daemon's log.
func Verify(app, version string) error {
	id, err := plistValue(app, "CFBundleIdentifier")
	if err != nil {
		return fmt.Errorf("not an app: %w", err)
	}
	if id != identity.BundleID {
		return fmt.Errorf("its bundle identifier is %s, not %s", id, identity.BundleID)
	}
	if v, err := bundleVersion(app); err != nil || v != version {
		return fmt.Errorf("its version is %q, not the release's %s", v, version)
	}
	// The Developer ID leaf certificate (1.2.840.113635.100.6.1.13) under Apple's Developer ID
	// intermediate (…6.2.6), with the team as its organizational unit.
	signed := fmt.Sprintf(`anchor apple generic and identifier "%s" and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = "%s"`,
		identity.BundleID, identity.TeamID)
	if err := codesign(app, signed); err != nil {
		return fmt.Errorf("it is not signed with the Developer ID of team %s: %w", identity.TeamID, err)
	}
	if err := codesign(app, "notarized"); err != nil {
		return fmt.Errorf("it is not notarized: %w", err)
	}
	return nil
}

// codesign checks the app's signature, every file it seals, and the requirement.
func codesign(app, requirement string) error {
	out, err := exec.Command("/usr/bin/codesign", "--verify", "--deep", "--strict", "-R="+requirement, app).CombinedOutput()
	if err != nil {
		return errors.New(strings.TrimSpace(string(out)))
	}
	return nil
}

func bundleVersion(app string) (string, error) { return plistValue(app, "CFBundleShortVersionString") }

func plistValue(app, key string) (string, error) {
	out, err := exec.Command("/usr/bin/plutil", "-extract", key, "raw", "-o", "-", filepath.Join(app, "Contents", "Info.plist")).Output()
	if err != nil {
		return "", fmt.Errorf("no %s in its Info.plist", key)
	}
	return strings.TrimSpace(string(out)), nil
}
