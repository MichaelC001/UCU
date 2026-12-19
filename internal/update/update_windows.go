//go:build windows

package update

import (
	"context"
	"runtime"
)

// New returns the updater of a Windows release build that has a feed, or nil.
func New(dir, current string) *Updater {
	feed := FeedURL()
	if feed == "" {
		return nil
	}
	u := &Updater{
		dir:     dir,
		current: current,
		feed:    feed,
		http:    newHTTPClient(),
		arch:    runtime.GOARCH,
	}
	u.initWindows()
	return u
}

// AutoInstall reports false on Windows: updates download and install only when the user clicks Update.
func (u *Updater) AutoInstall() bool { return false }

// Manual is unused on Windows (macOS recovery/read-only bundle messages).
func (u *Updater) Manual() string { return "" }

// Check queries the feed for a newer formal release without downloading the installer.
func (u *Updater) Check(ctx context.Context) error { return u.checkWindows(ctx) }

// Download fetches and verifies the available Windows installer and returns its path.
func (u *Updater) Download(ctx context.Context, wantVersion string) (string, error) {
	return u.downloadWindows(ctx, wantVersion)
}

// Cleanup removes any leftover temporary files or previously downloaded installers when no
// check or download is in progress.
func (u *Updater) Cleanup() { u.tryCleanupWindowsFiles() }
