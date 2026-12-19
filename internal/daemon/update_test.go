package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"ucu/internal/engine"
)

func TestRecordStartRefusedWhileUpdating(t *testing.T) {
	t.Setenv("UCU_HOME", t.TempDir())
	d := &daemon{eng: engine.New(nil)}
	d.updating.Store(true)
	resp := d.answer(Request{Op: "record_start", Name: "demo"}, nil)
	if resp.Error == "" {
		t.Fatalf("record_start succeeded during update: %+v", resp)
	}
	if d.eng.Recording() {
		t.Fatal("recording became active while update was in progress")
	}
}

// Guards the in-place install marker: fresh markers pause client respawns, stale markers do not wedge reconnects.
func TestInstallMarkerFreshness(t *testing.T) {
	marker := filepath.Join(t.TempDir(), ".updating")
	if installInProgress(marker) {
		t.Fatal("missing marker reported in progress")
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !installInProgress(marker) {
		t.Fatal("fresh marker was not detected")
	}
	old := time.Now().Add(-installMarkerAge - time.Minute)
	if err := os.Chtimes(marker, old, old); err != nil {
		t.Fatal(err)
	}
	if installInProgress(marker) {
		t.Fatal("stale marker wedged installInProgress")
	}
	// Locating .updating must work even while UCU.exe and bin/ucu.exe are moved aside.
	root := t.TempDir()
	want := filepath.Join(root, ".updating")
	if got := installMarkerForExe(filepath.Join(root, "UCU.exe")); got != want {
		t.Fatalf("installMarkerForExe(UCU.exe) = %q, want %q", got, want)
	}
	if got := installMarkerForExe(filepath.Join(root, "bin", "ucu.exe")); got != want {
		t.Fatalf("installMarkerForExe(bin/ucu.exe) = %q, want %q", got, want)
	}
}
