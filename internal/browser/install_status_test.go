package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUnpackedExtensionRegistration(t *testing.T) {
	target := InstallTarget{Profiles: t.TempDir()}
	profile := filepath.Join(target.Profiles, "Profile 2")
	if err := os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(file, id string) {
		t.Helper()
		data := fmt.Sprintf(`{"extensions":{"settings":{%q:{"location":4,"state":0,"disable_reasons":[1],"path":"/test/ucu"}}}}`, id)
		if err := os.WriteFile(filepath.Join(profile, file), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("Preferences", "anotherextension")
	if target.HasExtension() {
		t.Fatal("another extension was recognized as UCU")
	}
	write("Secure Preferences", ExtensionID)
	if !target.HasExtension() {
		t.Fatal("disabled unpacked UCU was not recognized")
	}
}

func TestSetupWaitsForExtensionVersionAndRequestsReload(t *testing.T) {
	h := NewHub()
	h.WatchExtension(t.TempDir(), "current", func(bool) {})
	ext, daemon := net.Pipe()
	defer ext.Close()
	defer daemon.Close()
	_ = ext.SetDeadline(time.Now().Add(4 * time.Second))
	go h.Serve(json.NewDecoder(daemon), daemon, 12)
	if links := h.SetupLinks(); len(links) != 0 {
		t.Fatalf("unfinished connection was counted: %v", links)
	}
	dec := json.NewDecoder(ext)
	var first request
	if err := dec.Decode(&first); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(ext, "{\"id\":%q,\"ok\":true,\"result\":{\"instance\":\"test\",\"build\":\"old\"}}\n", first.ID); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) && len(h.SetupLinks()) == 0 {
		time.Sleep(time.Millisecond)
	}
	if links := h.SetupLinks(); len(links) != 1 || links[0] != (SetupLink{PID: 12, NeedsReload: true}) {
		t.Fatalf("incorrect status: %v", links)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.TryExtensionReload(context.Background(), func(pid int) bool { return pid == 12 })
	}()
	var next struct {
		ID, Command string
		Args        struct{ Build string }
	}
	if err := dec.Decode(&next); err != nil || next.Command != "hello" || next.Args.Build != "current" {
		t.Fatalf("refresh did not send a version handshake: %+v, %v", next, err)
	}
	_, _ = fmt.Fprintf(ext, "{\"id\":%q,\"ok\":true,\"result\":{}}\n", next.ID)
	<-done
}
