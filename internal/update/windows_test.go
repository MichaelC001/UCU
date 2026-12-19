package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func sha256Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// minimalPE builds a valid minimal PE32 executable image (DOS header -> PE\0\0 -> COFF
// FileHeader with IMAGE_FILE_EXECUTABLE_IMAGE -> PE32 OptionalHeader -> 1 section header)
// plus an arbitrary trailing payload, matching NSIS's layout.
func minimalPE(payload []byte) []byte {
	const (
		peOffset   = 0x40
		coffSize   = 20
		optSize    = 224 // sizeof(pe.OptionalHeader32)
		sectSize   = 40  // sizeof(pe.SectionHeader32)
		headerSize = peOffset + 4 + coffSize + optSize + sectSize
	)
	buf := make([]byte, headerSize)
	buf[0], buf[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], peOffset)
	copy(buf[peOffset:peOffset+4], []byte{'P', 'E', 0, 0})
	coff := buf[peOffset+4:]
	binary.LittleEndian.PutUint16(coff[0:2], 0x014c) // IMAGE_FILE_MACHINE_I386
	binary.LittleEndian.PutUint16(coff[2:4], 1)      // NumberOfSections
	binary.LittleEndian.PutUint16(coff[16:18], optSize)
	binary.LittleEndian.PutUint16(coff[18:20], 0x0002) // IMAGE_FILE_EXECUTABLE_IMAGE
	opt := buf[peOffset+4+coffSize:]
	binary.LittleEndian.PutUint16(opt[0:2], 0x010b) // PE32 magic
	binary.LittleEndian.PutUint32(opt[92:96], 16)   // NumberOfRvaAndSizes (16 * 8 = 128 bytes)
	sect := buf[peOffset+4+coffSize+optSize:]
	copy(sect[0:5], ".text")
	return append(buf, payload...)
}

// headerOnlyPE builds a PE with only a COFF header (no executable flag or optional header),
// which pe.Open parses as an object-like header but is not a runnable Windows executable.
func headerOnlyPE(payload []byte) []byte {
	const peOffset = 0x40
	buf := make([]byte, peOffset+4+20)
	buf[0], buf[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], peOffset)
	copy(buf[peOffset:peOffset+4], []byte{'P', 'E', 0, 0})
	binary.LittleEndian.PutUint16(buf[peOffset+4:peOffset+6], 0x014c)
	return append(buf, payload...)
}

func newTestWindowsUpdater(dir, current, feed string) *Updater {
	u := &Updater{
		dir:     dir,
		current: current,
		feed:    feed,
		http:    newHTTPClient(),
		arch:    "amd64",
	}
	u.initWindows()
	return u
}

func assertNoInstallerOrTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".tmp") || strings.HasSuffix(name, ".exe") {
			t.Fatalf("leftover download/installer file %q in %s", name, dir)
		}
	}
}

// Guards on-demand Windows updates: checking GitHub records the newer formal release without
// pre-downloading the installer, persists across restarts, and ignores drafts/prereleases.
func TestWindowsCheckRecordsMetadataWithoutDownloading(t *testing.T) {
	payload := minimalPE(bytes.Repeat([]byte("installer"), 64))
	var downloads atomic.Int32
	var releaseObj map[string]any

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(releaseObj)
	})
	mux.HandleFunc("/UCU-Setup-amd64.exe", func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		_, _ = w.Write(payload)
	})

	dir := t.TempDir()
	releaseObj = map[string]any{
		"tag_name":   "v0.4.2",
		"draft":      false,
		"prerelease": false,
		"assets": []map[string]any{
			{"name": "UCU.zip", "browser_download_url": srv.URL + "/UCU.zip", "size": 100, "digest": sha256Digest([]byte("mac"))},
			{"name": "UCU-Setup-amd64.exe", "browser_download_url": srv.URL + "/UCU-Setup-amd64.exe", "size": len(payload), "digest": sha256Digest(payload)},
		},
	}

	u := newTestWindowsUpdater(dir, "0.4.1", srv.URL+"/latest")
	if err := u.checkWindows(context.Background()); err != nil {
		t.Fatalf("checkWindows: %v", err)
	}
	if u.Ready() != "0.4.2" {
		t.Fatalf("Ready = %q, want 0.4.2", u.Ready())
	}
	if downloads.Load() != 0 {
		t.Fatalf("checkWindows downloaded the installer %d times, want 0", downloads.Load())
	}
	assertNoInstallerOrTempFiles(t, dir)

	// Restarting UCU restores the notification without re-querying GitHub.
	restarted := newTestWindowsUpdater(dir, "0.4.1", srv.URL+"/latest")
	if restarted.Ready() != "0.4.2" {
		t.Fatalf("after restart Ready = %q, want 0.4.2", restarted.Ready())
	}

	// Prereleases and drafts are not advertised.
	releaseObj["prerelease"] = true
	if err := u.checkWindows(context.Background()); err != nil {
		t.Fatalf("checkWindows prerelease: %v", err)
	}
	if u.Ready() != "" {
		t.Fatalf("prerelease was advertised: Ready = %q", u.Ready())
	}

	// An asset without a valid SHA-256 digest is rejected at check time.
	releaseObj["prerelease"] = false
	releaseObj["assets"] = []map[string]any{
		{"name": "UCU-Setup-amd64.exe", "browser_download_url": srv.URL + "/UCU-Setup-amd64.exe", "size": len(payload), "digest": ""},
	}
	if err := u.checkWindows(context.Background()); !errors.Is(err, ErrVerify) {
		t.Fatalf("missing digest checkWindows = %v, want ErrVerify", err)
	}
	if u.Ready() != "" {
		t.Fatalf("release without digest was advertised: Ready = %q", u.Ready())
	}
}

// Guards against running a corrupted, tampered, truncated, non-PE, or insecurely fetched
// Windows installer, and guarantees no partial files are left behind on failure.
func TestWindowsDownloadRejectsBadInstallerAndLeavesNoPartialFile(t *testing.T) {
	validPayload := minimalPE(bytes.Repeat([]byte("good-installer"), 128))
	tamperedPayload := minimalPE(bytes.Repeat([]byte("evil-installer"), 128))
	nonPEPayload := []byte("<html>not an executable</html>")
	fakeMZPayload := append([]byte("MZ"), bytes.Repeat([]byte("not-a-real-pe"), 16)...)
	objPEPayload := headerOnlyPE(bytes.Repeat([]byte("object"), 16))

	cases := []struct {
		name       string
		served     []byte
		advertised []byte
		status     int
		wantErr    bool
		wantVerify bool
	}{
		{
			name:       "wrong SHA-256 digest",
			served:     tamperedPayload,
			advertised: validPayload,
			status:     http.StatusOK,
			wantErr:    true,
			wantVerify: true,
		},
		{
			name:       "truncated download",
			served:     validPayload[:64],
			advertised: validPayload,
			status:     http.StatusOK,
			wantErr:    true,
			wantVerify: true,
		},
		{
			name:       "server error",
			served:     nil,
			advertised: validPayload,
			status:     http.StatusInternalServerError,
			wantErr:    true,
			wantVerify: false,
		},
		{
			name:       "non-PE file even with matching digest",
			served:     nonPEPayload,
			advertised: nonPEPayload,
			status:     http.StatusOK,
			wantErr:    true,
			wantVerify: true,
		},
		{
			name:       "two-byte MZ prefix without PE header is rejected",
			served:     fakeMZPayload,
			advertised: fakeMZPayload,
			status:     http.StatusOK,
			wantErr:    true,
			wantVerify: true,
		},
		{
			name:       "COFF header without executable optional header is rejected",
			served:     objPEPayload,
			advertised: objPEPayload,
			status:     http.StatusOK,
			wantErr:    true,
			wantVerify: true,
		},
		{
			name:       "valid PE installer passes verification",
			served:     validPayload,
			advertised: validPayload,
			status:     http.StatusOK,
			wantErr:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)

			mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"tag_name": "v0.4.2",
					"assets": []map[string]any{{
						"name":                 "UCU-Setup-amd64.exe",
						"browser_download_url": srv.URL + "/UCU-Setup-amd64.exe",
						"size":                 len(tc.advertised),
						"digest":               sha256Digest(tc.advertised),
					}},
				})
			})
			mux.HandleFunc("/UCU-Setup-amd64.exe", func(w http.ResponseWriter, r *http.Request) {
				if tc.status != http.StatusOK {
					http.Error(w, "boom", tc.status)
					return
				}
				_, _ = w.Write(tc.served)
			})

			dir := t.TempDir()
			u := newTestWindowsUpdater(dir, "0.4.1", srv.URL+"/latest")
			if err := u.checkWindows(context.Background()); err != nil {
				t.Fatalf("checkWindows: %v", err)
			}
			path, err := u.downloadWindows(context.Background(), "0.4.2")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("downloadWindows succeeded with path %q, want error", path)
				}
				if tc.wantVerify && !errors.Is(err, ErrVerify) {
					t.Fatalf("downloadWindows error = %v, want ErrVerify", err)
				}
				if !tc.wantVerify && errors.Is(err, ErrVerify) {
					t.Fatalf("downloadWindows error = %v, should be download error rather than ErrVerify", err)
				}
				assertNoInstallerOrTempFiles(t, dir)
				return
			}
			if err != nil {
				t.Fatalf("downloadWindows: %v", err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("reading verified installer: %v", err)
			}
			if !bytes.Equal(got, validPayload) {
				t.Fatal("verified installer contents differ from release asset")
			}
			matches, _ := filepath.Glob(filepath.Join(dir, "*.tmp"))
			if len(matches) != 0 {
				t.Fatalf("temp files left behind: %v", matches)
			}
		})
	}

	t.Run("HTTPS feed refuses HTTP asset URL", func(t *testing.T) {
		u := newTestWindowsUpdater(t.TempDir(), "0.4.1", "https://api.github.com/repos/example/UCU/releases/latest")
		u.available = &availableRelease{
			Version: "0.4.2",
			Name:    "UCU-Setup-amd64.exe",
			URL:     "http://example.com/UCU-Setup-amd64.exe",
			Size:    int64(len(validPayload)),
			Digest:  sha256Digest(validPayload),
		}
		if _, err := u.downloadWindows(context.Background(), "0.4.2"); !errors.Is(err, ErrVerify) {
			t.Fatalf("expected ErrVerify for HTTP asset URL on HTTPS feed, got %v", err)
		}
	})
}

// Guards against a periodic check or cleanup deleting temp files of an active download.
func TestWindowsCleanupAndCheckSkipActiveDownload(t *testing.T) {
	payload := minimalPE(bytes.Repeat([]byte("chunk"), 64))
	started := make(chan struct{})
	release := make(chan struct{})

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v0.4.2",
			"assets": []map[string]any{{
				"name":                 "UCU-Setup-amd64.exe",
				"browser_download_url": srv.URL + "/UCU-Setup-amd64.exe",
				"size":                 len(payload),
				"digest":               sha256Digest(payload),
			}},
		})
	})
	mux.HandleFunc("/UCU-Setup-amd64.exe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload[:32])
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(started)
		<-release
		_, _ = w.Write(payload[32:])
	})

	u := newTestWindowsUpdater(t.TempDir(), "0.4.1", srv.URL+"/latest")
	if err := u.checkWindows(context.Background()); err != nil {
		t.Fatalf("checkWindows: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := u.downloadWindows(context.Background(), "0.4.2")
		done <- err
	}()
	<-started
	u.tryCleanupWindowsFiles()
	if err := u.checkWindows(context.Background()); err != nil {
		t.Fatalf("concurrent checkWindows returned error: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("downloadWindows failed after concurrent cleanup/check: %v", err)
	}
}

// Guards settings preservation and post-upgrade cleanup: updating leaves config and agent
// files in the parent data directory untouched, and starting the new version clears the
// update badge and removes downloaded installers.
func TestWindowsUpdatePreservesSiblingSettingsAndCleansUpAfterUpgrade(t *testing.T) {
	home := t.TempDir()
	configBytes := []byte("{\n  \"pause_shortcut\": \"esc2\",\n  \"allow\": [\"notepad.exe\", \"site:https://example.com\"],\n  \"deny\": [\"calc.exe\"]\n}\n")
	codexBytes := []byte("{\"disabled\":true}\n")
	configPath := filepath.Join(home, "config.json")
	codexPath := filepath.Join(home, "codex-integration.json")
	if err := os.WriteFile(configPath, configBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexPath, codexBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	payload := minimalPE(bytes.Repeat([]byte("v042"), 64))
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v0.4.2",
			"assets": []map[string]any{{
				"name":                 "UCU-Setup-amd64.exe",
				"browser_download_url": srv.URL + "/UCU-Setup-amd64.exe",
				"size":                 len(payload),
				"digest":               sha256Digest(payload),
			}},
		})
	})
	mux.HandleFunc("/UCU-Setup-amd64.exe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	})

	updateDir := filepath.Join(home, "update")
	old := newTestWindowsUpdater(updateDir, "0.4.1", srv.URL+"/latest")
	if err := old.checkWindows(context.Background()); err != nil {
		t.Fatalf("checkWindows: %v", err)
	}
	if _, err := old.downloadWindows(context.Background(), "0.4.2"); err != nil {
		t.Fatalf("downloadWindows: %v", err)
	}

	// Simulate starting the newly installed 0.4.2 version against the same data directory.
	upgraded := newTestWindowsUpdater(updateDir, "0.4.2", srv.URL+"/latest")
	if upgraded.Ready() != "" {
		t.Fatalf("after upgrading to 0.4.2, Ready = %q, want empty", upgraded.Ready())
	}
	assertNoInstallerOrTempFiles(t, updateDir)
	if _, err := os.Stat(upgraded.availablePath()); !os.IsNotExist(err) {
		t.Fatal("available.json was not removed after upgrade")
	}

	gotConfig, err := os.ReadFile(configPath)
	if err != nil || !bytes.Equal(gotConfig, configBytes) {
		t.Fatalf("config.json changed across update: err=%v got=%q", err, gotConfig)
	}
	gotCodex, err := os.ReadFile(codexPath)
	if err != nil || !bytes.Equal(gotCodex, codexBytes) {
		t.Fatalf("codex-integration.json changed across update: err=%v got=%q", err, gotCodex)
	}
}

// Guards against installing a different version than the one the user clicked when a
// background check discovers a newer release while the click waits for opMu.
func TestWindowsDownloadRefusesMismatchedVersionAfterConcurrentCheck(t *testing.T) {
	payload42 := minimalPE(bytes.Repeat([]byte("v042"), 64))
	payload43 := minimalPE(bytes.Repeat([]byte("v043"), 64))
	var downloads atomic.Int32
	checkStarted := make(chan struct{})
	releaseCheck := make(chan struct{})
	var serve43 atomic.Bool

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		if serve43.Load() {
			close(checkStarted)
			<-releaseCheck
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.4.3",
				"assets": []map[string]any{{
					"name":                 "UCU-Setup-amd64.exe",
					"browser_download_url": srv.URL + "/UCU-Setup-amd64.exe",
					"size":                 len(payload43),
					"digest":               sha256Digest(payload43),
				}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v0.4.2",
			"assets": []map[string]any{{
				"name":                 "UCU-Setup-amd64.exe",
				"browser_download_url": srv.URL + "/UCU-Setup-amd64.exe",
				"size":                 len(payload42),
				"digest":               sha256Digest(payload42),
			}},
		})
	})
	mux.HandleFunc("/UCU-Setup-amd64.exe", func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		_, _ = w.Write(payload43)
	})

	u := newTestWindowsUpdater(t.TempDir(), "0.4.1", srv.URL+"/latest")
	if err := u.checkWindows(context.Background()); err != nil || u.Ready() != "0.4.2" {
		t.Fatalf("initial checkWindows = %v, Ready = %q", err, u.Ready())
	}

	serve43.Store(true)
	checkDone := make(chan error, 1)
	go func() { checkDone <- u.checkWindows(context.Background()) }()
	<-checkStarted

	dlDone := make(chan error, 1)
	go func() {
		_, err := u.downloadWindows(context.Background(), "0.4.2")
		dlDone <- err
	}()
	close(releaseCheck)

	if err := <-checkDone; err != nil {
		t.Fatalf("second checkWindows: %v", err)
	}
	if err := <-dlDone; !errors.Is(err, ErrVersionChanged) {
		t.Fatalf("downloadWindows(0.4.2) = %v, want ErrVersionChanged", err)
	}
	if downloads.Load() != 0 {
		t.Fatalf("downloaded %d times despite version mismatch, want 0", downloads.Load())
	}
	if u.Ready() != "0.4.3" {
		t.Fatalf("Ready = %q, want 0.4.3", u.Ready())
	}
}
