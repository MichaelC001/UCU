//go:build darwin

package update

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	appName = "UCU.app"
	asset   = "UCU.zip"
)

// New returns the updater of a build that has a feed, or nil. An app downloaded before is
// checked again and kept only while it is newer than this build.
func New(dir, current string) *Updater {
	feed := FeedURL()
	if feed == "" {
		return nil
	}
	u := &Updater{dir: dir, current: current, feed: feed, http: newHTTPClient(), verify: Verify}
	if exe, err := os.Executable(); err == nil {
		u.running, _ = os.Stat(exe)
	}
	staged := u.staged()
	if v, err := bundleVersion(staged); err == nil && Newer(v, current) && v != u.failed() {
		if err := u.verify(staged, v); err == nil {
			u.ready = v
		} else {
			log.Printf("update: the downloaded %s no longer passes: %v", v, err)
		}
	}
	if u.ready == "" {
		_ = os.RemoveAll(staged)
	}
	return u
}

// AutoInstall reports that macOS installs verified updates when agents are idle.
func (u *Updater) AutoInstall() bool { return true }

// Cleanup is a no-op on macOS; install.go removes staged files once the new version takes over.
func (u *Updater) Cleanup() {}

func (u *Updater) staged() string      { return filepath.Join(u.dir, appName) }
func (u *Updater) manualPath() string  { return filepath.Join(u.dir, "manual") }
func (u *Updater) requireManual(version, reason string) {
	_ = os.WriteFile(u.manualPath(), []byte(version+"\n"+reason), 0o600)
}

// Manual tells the UI why automatic installation of this version has stopped.
func (u *Updater) Manual() string {
	v := u.Ready()
	if v == "" {
		return ""
	}
	b, _ := os.ReadFile(u.manualPath())
	if version, reason, _ := strings.Cut(string(b), "\n"); version == v {
		return reason
	}
	return ""
}

func (u *Updater) failedPath() string { return filepath.Join(u.dir, "failed") }

func (u *Updater) failed() string {
	b, _ := os.ReadFile(u.failedPath())
	return strings.TrimSpace(string(b))
}

// Check asks the feed for the latest release and downloads it when it is newer than this
// build and than what is already waiting. A download that fails a check is deleted, and
// the error says which check.
func (u *Updater) Check(ctx context.Context) error {
	if err := os.MkdirAll(u.dir, 0o700); err != nil {
		return err
	}
	u.touchChecked()

	var rel release
	if err := u.getJSON(ctx, u.feed, &rel); err != nil {
		return fmt.Errorf("asking for the latest release: %w", err)
	}
	if rel.Draft || rel.Prerelease {
		return nil
	}
	v := strings.TrimPrefix(rel.Tag, "v")
	if !Newer(v, u.current) || v == u.Ready() || v == u.failed() {
		return nil
	}
	for _, a := range rel.Assets {
		if a.Name == asset {
			return u.download(ctx, v, a.URL, a.Size, a.Digest)
		}
	}
	return fmt.Errorf("release %s has no %s", v, asset)
}

// download fetches the release's zip, unpacks it and keeps the app if it passes Verify.
func (u *Updater) download(ctx context.Context, v, url string, size int64, digest string) error {
	zip := filepath.Join(u.dir, "download.zip")
	unpacked := filepath.Join(u.dir, "unpacked")
	defer os.Remove(zip)
	defer os.RemoveAll(unpacked)
	if err := u.fetch(ctx, url, zip, size, digest, false); err != nil {
		return fmt.Errorf("downloading %s: %w", v, err)
	}
	_ = os.RemoveAll(unpacked)
	if out, err := exec.Command("/usr/bin/ditto", "-x", "-k", zip, unpacked).CombinedOutput(); err != nil {
		return fmt.Errorf("unpacking %s: %v: %s", v, err, strings.TrimSpace(string(out)))
	}
	app := filepath.Join(unpacked, appName)
	if err := u.verify(app, v); err != nil {
		return fmt.Errorf("the download of %s was dropped: %w", v, err)
	}
	_ = os.RemoveAll(u.staged())
	if err := os.Rename(app, u.staged()); err != nil {
		return err
	}
	u.mu.Lock()
	u.ready = v
	u.mu.Unlock()
	log.Printf("update: %s downloaded and checked", v)
	return nil
}
