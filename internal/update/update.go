// Package update keeps a release build of UCU up to date: once a day it asks GitHub for the
// latest release, downloads a newer one in the background, keeps it only if it is signed by
// UCU's team for UCU's bundle and notarized, and swaps it in for the running app when asked
// (the daemon asks when no agent is working, or when the user clicks Update Now).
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
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Feed is GitHub's latest-release endpoint for UCU's repository, set at link time by
// scripts/release.sh. A build from source has none and never checks. UCU_UPDATE_FEED
// overrides it, for trying updates from a feed on this Mac.
var Feed string

// FeedURL is where this build looks for updates; "" when it does not.
func FeedURL() string {
	if f := os.Getenv("UCU_UPDATE_FEED"); f != "" {
		return f
	}
	return Feed
}

const (
	every   = 24 * time.Hour
	appName = "UCU.app"
	asset   = "UCU.zip"
)

// Updater checks, downloads and installs updates. Its folder holds when it last checked,
// the version that failed to take over (never installed again on its own), and the
// downloaded app once it passed every check.
type Updater struct {
	dir     string
	current string
	running os.FileInfo
	feed    string
	http    *http.Client
	verify  func(app, version string) error // Verify; tests put in their own

	mu    sync.Mutex
	ready string // the version of the app waiting in dir, checked
}

// New returns the updater of a build that has a feed, or nil. An app downloaded before is
// checked again and kept only while it is newer than this build.
func New(dir, current string) *Updater {
	feed := FeedURL()
	if feed == "" {
		return nil
	}
	u := &Updater{dir: dir, current: current, feed: feed, http: &http.Client{Timeout: 10 * time.Minute}, verify: Verify}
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

// Ready is the version downloaded and checked, waiting to be installed; "" when none.
func (u *Updater) Ready() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.ready
}

func (u *Updater) staged() string      { return filepath.Join(u.dir, appName) }
func (u *Updater) checkedPath() string { return filepath.Join(u.dir, "checked") }
func (u *Updater) manualPath() string  { return filepath.Join(u.dir, "manual") }
func (u *Updater) requireManual(version, reason string) {
	_ = os.WriteFile(u.manualPath(), []byte(version+"\n"+reason), 0600)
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

// Due says a day has passed since the last check.
func (u *Updater) Due() bool {
	info, err := os.Stat(u.checkedPath())
	return err != nil || time.Since(info.ModTime()) >= every
}

// release is the part of GitHub's release object UCU reads.
type release struct {
	Tag    string `json:"tag_name"`
	Assets []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"` // "sha256:<hex>"
	} `json:"assets"`
}

// Check asks the feed for the latest release and downloads it when it is newer than this
// build and than what is already waiting. A download that fails a check is deleted, and
// the error says which check.
func (u *Updater) Check(ctx context.Context) error {
	if err := os.MkdirAll(u.dir, 0o700); err != nil {
		return err
	}
	_ = os.WriteFile(u.checkedPath(), nil, 0o600)
	now := time.Now()
	_ = os.Chtimes(u.checkedPath(), now, now)

	var rel release
	if err := u.getJSON(ctx, u.feed, &rel); err != nil {
		return fmt.Errorf("asking for the latest release: %w", err)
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

func (u *Updater) getJSON(ctx context.Context, url string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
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
		return fmt.Errorf("%s answered %s", url, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

// download fetches the release's zip, unpacks it and keeps the app if it passes Verify.
func (u *Updater) download(ctx context.Context, v, url string, size int64, digest string) error {
	zip := filepath.Join(u.dir, "download.zip")
	unpacked := filepath.Join(u.dir, "unpacked")
	defer os.Remove(zip)
	defer os.RemoveAll(unpacked)
	if err := u.fetch(ctx, url, zip, size, digest); err != nil {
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

func (u *Updater) fetch(ctx context.Context, url, path string, size int64, digest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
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
		return fmt.Errorf("%s answered %s", url, resp.Status)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(resp.Body, 256<<20))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if size > 0 && n != size {
		return fmt.Errorf("got %d bytes of %d", n, size)
	}
	if want, ok := strings.CutPrefix(digest, "sha256:"); ok && !strings.EqualFold(want, hex.EncodeToString(sum.Sum(nil))) {
		return errors.New("its SHA-256 is not the one the release lists")
	}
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
