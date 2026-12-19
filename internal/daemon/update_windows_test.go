//go:build windows

package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ucu/internal/update"
)

// Guards NSIS /D= formatting: /D= must be the last parameter and unquoted even with spaces.
func TestInstallerCmdLine(t *testing.T) {
	got := installerCmdLine(`C:\Users\Jane Doe\.ucu\update\UCU-Setup-amd64.exe`, `C:\Users\Jane Doe\AppData\Local\Programs\UCU\`)
	want := `"C:\Users\Jane Doe\.ucu\update\UCU-Setup-amd64.exe" /D=C:\Users\Jane Doe\AppData\Local\Programs\UCU`
	if got != want {
		t.Fatalf("installerCmdLine = %q, want %q", got, want)
	}
}

// Guards Windows non-auto-install rule: an idle daemon must never download or install updates on its own.
func TestWindowsUpdateNeverAutoInstallsWhenIdle(t *testing.T) {
	payload := []byte("MZfake-installer")
	sum := sha256.Sum256(payload)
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
				"digest":               "sha256:" + hex.EncodeToString(sum[:]),
			}},
		})
	})
	t.Setenv("UCU_UPDATE_FEED", srv.URL+"/latest")
	u := update.New(t.TempDir(), "0.4.1")
	if err := u.Check(context.Background()); err != nil || u.Ready() != "0.4.2" {
		t.Fatalf("Check = %v, Ready = %q", err, u.Ready())
	}
	d := &daemon{updater: u}
	d.lastCall.Store(time.Now().Add(-2 * time.Hour).UnixNano())
	if d.updateWhenIdle() {
		t.Fatal("Windows daemon attempted to auto-install update when idle")
	}
}

func TestInstallerEnvStripsResident(t *testing.T) {
	got := installerEnv([]string{"PATH=C:\\Windows", "UCU_RESIDENT=1", "UCU_HOME=C:\\tmp\\u", "UCU_UPDATE_FEED=http://127.0.0.1:1234/latest"})
	joined := strings.Join(got, "\n")
	if strings.Contains(joined, "UCU_RESIDENT") {
		t.Fatalf("UCU_RESIDENT was not stripped: %v", got)
	}
	if !strings.Contains(joined, "UCU_HOME=C:\\tmp\\u") || !strings.Contains(joined, "UCU_UPDATE_FEED=http://127.0.0.1:1234/latest") {
		t.Fatalf("test env vars were lost: %v", got)
	}
}
