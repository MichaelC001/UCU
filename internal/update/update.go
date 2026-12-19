// Package update keeps a release build of UCU up to date: once a day it asks GitHub for the
// latest release. On macOS it downloads, verifies Developer ID signing and notarization, and
// installs when agents are idle or when requested. On Windows it records the available
// release and downloads, verifies the release's SHA-256 digest, and launches the installer
// only when the user clicks Update.
// How it works and how it was checked: docs/updates.md.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Feed is GitHub's latest-release endpoint for UCU's repository, set at link time by
// scripts/release.sh / make windows-release. A build from source has none and never checks.
// UCU_UPDATE_FEED overrides it, for trying updates from a local feed.
var Feed string

// FeedURL is where this build looks for updates; "" when it does not.
func FeedURL() string {
	if f := os.Getenv("UCU_UPDATE_FEED"); f != "" {
		return f
	}
	return Feed
}

// ErrVerify reports that a release asset failed metadata, size, digest, or binary checks.
var ErrVerify = errors.New("update verification failed")

// ErrVersionChanged reports that a newer release replaced the version the user clicked on
// while an update check was in flight; the UI refreshes so the user confirms the new version.
var ErrVersionChanged = errors.New("a newer update version became available")

const (
	every           = 24 * time.Hour
	maxDownloadSize = 256 << 20
)

// Updater checks, downloads and installs updates.
type Updater struct {
	dir     string
	current string
	running os.FileInfo
	feed    string
	http    *http.Client
	verify  func(app, version string) error // darwin: Verify; tests may put in their own
	arch    string                          // windows: target installer arch (defaults to runtime.GOARCH)

	mu        sync.Mutex
	opMu      sync.Mutex        // serializes check, download, and cleanup so temp files are never removed mid-download
	ready     string            // darwin: version downloaded & verified; windows: version available to download
	available *availableRelease // windows: metadata of the available release asset
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("refusing redirect from HTTPS to HTTP")
			}
			return nil
		},
	}
}

// Ready is the newer version ready to install (macOS) or available to download (Windows);
// "" when none.
func (u *Updater) Ready() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.ready
}

func (u *Updater) checkedPath() string { return filepath.Join(u.dir, "checked") }

func (u *Updater) touchChecked() {
	_ = os.WriteFile(u.checkedPath(), nil, 0o600)
	now := time.Now()
	_ = os.Chtimes(u.checkedPath(), now, now)
}

// Due says a day has passed since the last check.
func (u *Updater) Due() bool {
	info, err := os.Stat(u.checkedPath())
	return err != nil || time.Since(info.ModTime()) >= every
}

// release is the part of GitHub's release object UCU reads.
type release struct {
	Tag        string         `json:"tag_name"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Assets     []releaseAsset `json:"assets"`
}

type releaseAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"` // "sha256:<hex>"
}

// availableRelease is persisted on Windows so the UI keeps showing an available update
// across restarts without re-querying GitHub before the daily check is due again.
type availableRelease struct {
	Version string `json:"version"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Size    int64  `json:"size"`
	Digest  string `json:"digest"`
}

func (u *Updater) getJSON(ctx context.Context, endpoint string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "UCU/"+u.current)
	resp, err := u.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", endpoint, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

// sameOrSecureScheme prevents an HTTPS feed from directing downloads to an insecure URL.
func sameOrSecureScheme(feedURL, assetURL string) error {
	fu, err := url.Parse(feedURL)
	if err != nil || fu.Scheme == "" {
		return fmt.Errorf("invalid feed URL %q", feedURL)
	}
	au, err := url.Parse(assetURL)
	if err != nil || au.Host == "" {
		return fmt.Errorf("invalid download URL %q", assetURL)
	}
	if au.Scheme != "https" && au.Scheme != "http" {
		return fmt.Errorf("unsupported download URL scheme %q", au.Scheme)
	}
	if fu.Scheme == "https" && au.Scheme != "https" {
		return fmt.Errorf("refusing non-HTTPS download URL %q for HTTPS feed", assetURL)
	}
	return nil
}

// parseSHA256Digest validates and returns the 64-character hex digest from "sha256:<hex>".
func parseSHA256Digest(digest string) (string, error) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(digest), "sha256:")
	if !ok || len(raw) != sha256.Size*2 {
		return "", errors.New("missing or malformed SHA-256 digest")
	}
	if _, err := hex.DecodeString(raw); err != nil {
		return "", fmt.Errorf("invalid SHA-256 digest: %w", err)
	}
	return strings.ToLower(raw), nil
}

// fetch downloads assetURL into a temporary file beside path, verifies size and SHA-256,
// and renames it to path only when every check passes. Any failure deletes the temp file.
func (u *Updater) fetch(ctx context.Context, assetURL, path string, size int64, digest string, requireDigest bool) error {
	if err := sameOrSecureScheme(u.feed, assetURL); err != nil {
		return fmt.Errorf("%w: %v", ErrVerify, err)
	}
	wantDigest := ""
	if digest != "" || requireDigest {
		var err error
		wantDigest, err = parseSHA256Digest(digest)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrVerify, err)
		}
	}
	if requireDigest && (size <= 0 || size > maxDownloadSize) {
		return fmt.Errorf("%w: release asset has invalid size %d", ErrVerify, size)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "UCU/"+u.current)
	resp, err := u.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", assetURL, resp.Status)
	}
	f, err := os.CreateTemp(filepath.Dir(path), "download-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmp)
		}
	}()
	limit := int64(maxDownloadSize)
	if size > 0 && size < limit {
		limit = size + 1
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(resp.Body, limit))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if size > 0 && n != size {
		if resp.ContentLength >= 0 && n < resp.ContentLength {
			return fmt.Errorf("got %d bytes of %d", n, size)
		}
		return fmt.Errorf("%w: got %d bytes of %d", ErrVerify, n, size)
	}
	if wantDigest != "" && !strings.EqualFold(wantDigest, hex.EncodeToString(sum.Sum(nil))) {
		return fmt.Errorf("%w: its SHA-256 is not the one the release lists", ErrVerify)
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	keep = true
	return nil
}

// Newer says version a comes after b: dotted numbers compared one by one, a missing part
// counting as 0. A version that is not numbers is never newer.
func Newer(a, b string) bool {
	pa, oka := parse(a)
	pb, okb := parse(b)
	if !oka || !okb {
		return false
	}
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func parse(v string) ([]int, bool) {
	if v == "" {
		return nil, false
	}
	var parts []int
	for _, s := range strings.Split(v, ".") {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return nil, false
		}
		parts = append(parts, n)
	}
	return parts, true
}
