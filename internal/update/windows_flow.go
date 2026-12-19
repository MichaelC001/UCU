package update

import (
	"context"
	"debug/pe"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"ucu/internal/fileutil"
)

func windowsAssetName(arch string) string {
	if arch == "" {
		arch = runtime.GOARCH
	}
	return "UCU-Setup-" + arch + ".exe"
}

func (u *Updater) availablePath() string { return filepath.Join(u.dir, "available.json") }

func (u *Updater) installerPath(name string) string { return filepath.Join(u.dir, name) }

func (u *Updater) windowsAsset() string { return windowsAssetName(u.arch) }

func (u *Updater) validateWindowsAvailable(a *availableRelease) error {
	if a == nil {
		return fmt.Errorf("%w: no release metadata", ErrVerify)
	}
	if !Newer(a.Version, u.current) {
		return fmt.Errorf("%w: release %s is not newer than %s", ErrVerify, a.Version, u.current)
	}
	want := u.windowsAsset()
	if a.Name != want {
		return fmt.Errorf("%w: asset %q is not %s", ErrVerify, a.Name, want)
	}
	if err := sameOrSecureScheme(u.feed, a.URL); err != nil {
		return fmt.Errorf("%w: %v", ErrVerify, err)
	}
	if a.Size <= 0 || a.Size > maxDownloadSize {
		return fmt.Errorf("%w: asset size %d is invalid", ErrVerify, a.Size)
	}
	if _, err := parseSHA256Digest(a.Digest); err != nil {
		return fmt.Errorf("%w: %v", ErrVerify, err)
	}
	return nil
}

// initWindows restores a previously discovered newer release and cleans up any stale
// downloaded installers or partial temporary files left in the update directory.
func (u *Updater) initWindows() {
	u.cleanupWindowsFiles()
	b, err := os.ReadFile(u.availablePath())
	if err != nil {
		return
	}
	var avail availableRelease
	if err := json.Unmarshal(b, &avail); err != nil || u.validateWindowsAvailable(&avail) != nil {
		_ = os.Remove(u.availablePath())
		return
	}
	u.ready = avail.Version
	u.available = &avail
}

// cleanupWindowsFiles removes partial downloads and previously downloaded installers.
// A file still held open by an exiting installer is skipped and removed on a later pass.
func (u *Updater) cleanupWindowsFiles() {
	for _, pattern := range []string{"download-*.tmp", "staged-*.tmp", "UCU-Setup-*.exe"} {
		matches, _ := filepath.Glob(filepath.Join(u.dir, pattern))
		for _, p := range matches {
			_ = os.Remove(p)
		}
	}
}

// tryCleanupWindowsFiles removes stale files only when no check or download holds opMu.
func (u *Updater) tryCleanupWindowsFiles() {
	if !u.opMu.TryLock() {
		return
	}
	defer u.opMu.Unlock()
	u.cleanupWindowsFiles()
}

// checkWindows queries the release feed for a newer formal release and saves its metadata
// without downloading the installer. The installer is downloaded only when the user clicks Update.
func (u *Updater) checkWindows(ctx context.Context) error {
	if !u.opMu.TryLock() {
		return nil
	}
	defer u.opMu.Unlock()
	if err := os.MkdirAll(u.dir, 0o700); err != nil {
		return err
	}
	u.cleanupWindowsFiles()
	u.touchChecked()

	var rel release
	if err := u.getJSON(ctx, u.feed, &rel); err != nil {
		return fmt.Errorf("asking for the latest release: %w", err)
	}
	if rel.Draft || rel.Prerelease {
		u.clearWindowsAvailable()
		return nil
	}
	v := strings.TrimPrefix(rel.Tag, "v")
	if !Newer(v, u.current) {
		u.clearWindowsAvailable()
		return nil
	}
	want := u.windowsAsset()
	for _, a := range rel.Assets {
		if a.Name != want {
			continue
		}
		avail := availableRelease{
			Version: v,
			Name:    a.Name,
			URL:     a.URL,
			Size:    a.Size,
			Digest:  a.Digest,
		}
		if err := u.validateWindowsAvailable(&avail); err != nil {
			return fmt.Errorf("release %s %s rejected: %w", v, want, err)
		}
		b, err := json.Marshal(avail)
		if err != nil {
			return err
		}
		if err := fileutil.WriteWhole(u.availablePath(), b); err != nil {
			return err
		}
		u.mu.Lock()
		u.ready = v
		u.available = &avail
		u.mu.Unlock()
		log.Printf("update: %s available (%s)", v, want)
		return nil
	}
	return fmt.Errorf("release %s has no %s", v, want)
}

func (u *Updater) clearWindowsAvailable() {
	u.mu.Lock()
	u.ready = ""
	u.available = nil
	u.mu.Unlock()
	_ = os.Remove(u.availablePath())
}

// downloadWindows downloads the available Windows installer into u.dir, verifies its exact
// size, SHA-256 digest from the GitHub release metadata, and PE executable structure, and
// returns the verified installer path. When wantVersion is non-empty and a concurrent check
// updated the available release to another version, it returns ErrVersionChanged without
// downloading so the UI can refresh and let the user confirm the newer version.
func (u *Updater) downloadWindows(ctx context.Context, wantVersion string) (string, error) {
	u.opMu.Lock()
	defer u.opMu.Unlock()
	u.mu.Lock()
	var avail *availableRelease
	if u.available != nil {
		cp := *u.available
		avail = &cp
	}
	u.mu.Unlock()
	if avail == nil {
		return "", errors.New("no update is available")
	}
	if wantVersion != "" && avail.Version != wantVersion {
		return "", fmt.Errorf("%w: requested %s, available %s", ErrVersionChanged, wantVersion, avail.Version)
	}
	if err := u.validateWindowsAvailable(avail); err != nil {
		return "", err
	}
	if err := os.MkdirAll(u.dir, 0o700); err != nil {
		return "", err
	}
	u.cleanupWindowsFiles()

	staged := filepath.Join(u.dir, "staged-"+avail.Name+".tmp")
	keepStaged := false
	defer func() {
		if !keepStaged {
			_ = os.Remove(staged)
		}
	}()
	if err := u.fetch(ctx, avail.URL, staged, avail.Size, avail.Digest, true); err != nil {
		return "", fmt.Errorf("downloading %s: %w", avail.Version, err)
	}
	if err := verifyPEExecutable(staged); err != nil {
		return "", fmt.Errorf("verifying %s: %w", avail.Version, err)
	}
	dest := u.installerPath(avail.Name)
	_ = os.Remove(dest)
	if err := os.Rename(staged, dest); err != nil {
		return "", err
	}
	keepStaged = true
	log.Printf("update: %s installer downloaded and verified", avail.Version)
	return dest, nil
}

// verifyPEExecutable confirms the downloaded file is a runnable Windows PE executable
// image (not an object file, DLL, or arbitrary bytes with an "MZ" prefix).
func verifyPEExecutable(path string) error {
	f, err := pe.Open(path)
	if err != nil {
		return fmt.Errorf("%w: downloaded file is not a valid Windows executable: %v", ErrVerify, err)
	}
	defer f.Close()
	if f.FileHeader.Characteristics&pe.IMAGE_FILE_EXECUTABLE_IMAGE == 0 ||
		f.FileHeader.Characteristics&pe.IMAGE_FILE_DLL != 0 {
		return fmt.Errorf("%w: downloaded file is not an executable image", ErrVerify)
	}
	if f.OptionalHeader == nil || len(f.Sections) == 0 {
		return fmt.Errorf("%w: downloaded file is missing PE image headers", ErrVerify)
	}
	return nil
}
