package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"ucu/internal/engine"
	"ucu/internal/version"
)

// fakeDaemon answers hello on a socket of its own; serve handles every later request.
// Answering hello keeps the client from starting a real daemon.
func fakeDaemon(t *testing.T, serve func(req Request, reply func(Response))) {
	t.Helper()
	dir, err := os.MkdirTemp("", "u") // short: a socket path is limited to 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("UCU_HOME", dir)
	ln, err := net.Listen("unix", SocketPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
				var mu sync.Mutex
				reply := func(r Response) { mu.Lock(); defer mu.Unlock(); _ = enc.Encode(r) }
				for {
					var req Request
					if dec.Decode(&req) != nil {
						return
					}
					if req.Op == "hello" {
						reply(Response{Version: version.Identity()})
						continue
					}
					serve(req, reply)
				}
			}()
		}
	}()
}

// Calls of one client share its connection, and a slow one holds up none of the others.
func TestCallsRunSideBySide(t *testing.T) {
	release := make(chan struct{})
	fakeDaemon(t, func(req Request, reply func(Response)) {
		go func() {
			if req.Tool == "wait_for" {
				<-release
			}
			reply(Response{Seq: req.Seq, Result: &engine.Result{Text: req.Tool}})
		}()
	})
	var c Client
	defer c.Close()
	slow := make(chan string, 1)
	go func() {
		r, err := c.Call(context.Background(), "s", "test", "wait_for", nil)
		if err != nil {
			t.Error(err)
		}
		slow <- r.Text
	}()
	time.Sleep(50 * time.Millisecond) // the slow call goes first
	r, err := c.Call(context.Background(), "s", "test", "click", nil)
	if err != nil || r.Text != "click" {
		t.Fatalf("the quick call got %q, %v", r.Text, err)
	}
	close(release)
	if got := <-slow; got != "wait_for" {
		t.Fatalf("the slow call got %q", got)
	}
}

// When the daemon goes away, the calls waiting on it fail instead of hanging, and a
// closed client sends nothing more.
func TestCallsFailWhenTheConnectionEnds(t *testing.T) {
	var conns sync.WaitGroup
	conns.Add(1)
	fakeDaemon(t, func(req Request, reply func(Response)) {
		conns.Done()
		select {} // never answers
	})
	var c Client
	failed := make(chan error, 1)
	go func() {
		_, err := c.Call(context.Background(), "s", "test", "ask_user", nil)
		failed <- err
	}()
	conns.Wait()
	c.Close()
	select {
	case err := <-failed:
		if err == nil {
			t.Fatal("the call succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the call still waits after the connection closed")
	}
	if _, err := c.Call(context.Background(), "s", "test", "click", nil); err == nil {
		t.Fatal("a closed client sent a call")
	}
}

// A fault inside a tool fails that call; the daemon and its other sessions carry on.
func TestCallSurvivesAFault(t *testing.T) {
	var broken *engine.Engine // any call on it faults
	r := runTool(context.Background(), broken, Request{Session: "s", Tool: "list_apps"})
	if !r.IsError {
		t.Fatalf("got %+v", r)
	}
}

// A request the daemon does not know is refused, not run as a tool call.
func TestUnknownRequestIsRefused(t *testing.T) {
	var d daemon
	if resp := d.answer(Request{Op: "record_strat"}, nil); resp.Error == "" || resp.Result != nil {
		t.Fatalf("got %+v", resp)
	}
}

// Codex's app confines what it starts: UCU ran, could not be reached, and the agent was told
// that it had not started (Windows, 2026-12-12).
func TestUnreachableDaemonIsNotCalledStopped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not refuse a socket by its file's mode; test/windows/packaged checks it there")
	}
	fakeDaemon(t, nil)
	lock, err := os.Create(filepath.Join(Dir(), lockName))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if !tryLock(lock) {
		t.Fatal("the lock is free")
	}
	if err := os.Chmod(SocketPath(), 0); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, _, _, err := connect(); err == nil || !strings.Contains(err.Error(), "does not let this program connect") || time.Since(start) > 2*time.Second {
		t.Errorf("after %s: %v", time.Since(start), err)
	}
}

// Guards ucu stop: if a hung daemon still holds ucu.lock without answering on the socket,
// Stop must report an error instead of letting the installer overwrite a locked daemon.
func TestStopFailsWhenLockStillHeld(t *testing.T) {
	dir, err := os.MkdirTemp("", "us")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("UCU_HOME", dir)
	oldWait := stopWait
	stopWait = 200 * time.Millisecond
	t.Cleanup(func() { stopWait = oldWait })

	lock, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if !tryLock(lock) {
		t.Fatal("could not acquire test lock")
	}
	var c Client
	if err := c.Stop(); err == nil {
		t.Fatal("Stop succeeded while ucu.lock was still held")
	}
	unlock(lock)
	if err := c.Stop(); err != nil {
		t.Fatalf("Stop failed after lock was released: %v", err)
	}
}

// Regression test for auto-update compatibility: an older MCP/CLI client that stays running
// after the daemon updates omits any image-format capability declaration and labels every
// returned screenshot as image/png. The daemon must return lossless PNG to such requests,
// never JPEG.
func TestOldClientWithoutImageFormatsGetsPNG(t *testing.T) {
	eng := engine.New(nil)
	// Build a large (>200 KB) photo-like PNG that "auto" mode compresses to JPEG.
	raw := makeLargePhotoPNG(t, 800, 600)
	if engine.IsJPEG(raw) {
		t.Fatal("test fixture must be PNG")
	}
	attachFakeBrowserShot(t, eng, raw)

	// Simulate an older client (pre-0.5.0) sending a JSON Request without imageFormats.
	var oldReq Request
	if err := json.Unmarshal([]byte(`{"session":"old-mcp","client":"codex","tool":"browser_read","args":{"tab_id":1,"screenshot":true},"holds":true}`), &oldReq); err != nil {
		t.Fatal(err)
	}
	r := runTool(context.Background(), eng, oldReq)
	if r.IsError || len(r.Images) != 1 {
		t.Fatalf("unexpected result: isError=%v images=%d text=%s", r.IsError, len(r.Images), r.Text)
	}
	if engine.IsJPEG(r.Images[0]) {
		t.Fatalf("old client without imageFormats declaration received JPEG (%d bytes) instead of PNG", len(r.Images[0]))
	}

	// A new client that declares ImageFormats=true receives JPEG for the same large photo.
	newReq := oldReq
	newReq.ImageFormats = true
	r2 := runTool(context.Background(), eng, newReq)
	if r2.IsError || len(r2.Images) != 1 {
		t.Fatalf("unexpected result for new client: isError=%v images=%d text=%s", r2.IsError, len(r2.Images), r2.Text)
	}
	if !engine.IsJPEG(r2.Images[0]) {
		t.Fatalf("client declaring imageFormats=true should receive JPEG for large photo PNG (%d bytes)", len(raw))
	}

	// Verify Client.Call transmits ImageFormats on the wire only when opted in.
	var got []bool
	fakeDaemon(t, func(req Request, reply func(Response)) {
		got = append(got, req.ImageFormats)
		reply(Response{Seq: req.Seq, Result: &engine.Result{Text: "ok"}})
	})
	var legacyClient Client
	defer legacyClient.Close()
	if _, err := legacyClient.Call(context.Background(), "s", "test", "list_apps", nil); err != nil {
		t.Fatal(err)
	}
	modernClient := Client{ImageFormats: true}
	defer modernClient.Close()
	if _, err := modernClient.Call(context.Background(), "s", "test", "list_apps", nil); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] || !got[1] {
		t.Fatalf("wire ImageFormats flags = %v, want [false true]", got)
	}
}

func makeLargePhotoPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	var seed uint32 = 0x12345678
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			seed = seed*1664525 + 1013904223
			grain := int((seed >> 24) & 7)
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x*255/max(1, w) + grain) % 256),
				G: uint8((y*255/max(1, h) + grain) % 256),
				B: uint8(((x+y)*255/max(1, w+h) + grain) % 256),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func attachFakeBrowserShot(t *testing.T, eng *engine.Engine, shot []byte) {
	t.Helper()
	toExt, commands := io.Pipe()
	replies, fromExt := io.Pipe()
	t.Cleanup(func() { _ = fromExt.Close() })
	go eng.Browser.Serve(json.NewDecoder(replies), commands, 0)
	go func() {
		dec := json.NewDecoder(toExt)
		for {
			var c struct {
				ID, Command string
			}
			if dec.Decode(&c) != nil {
				return
			}
			var res map[string]any
			switch c.Command {
			case "hello":
				res = map[string]any{}
			case "tab":
				res = map[string]any{"tabId": 1, "windowId": 1, "active": true, "title": "Photo", "url": "https://example.com/", "origin": "https://example.com"}
			case "capture":
				res = map[string]any{"image": shot, "width": 800, "height": 600}
			case "snapshot":
				res = map[string]any{"url": "https://example.com/", "title": "Photo", "text": "Hello", "mode": "full"}
			default:
				res = map[string]any{"done": true}
			}
			line, _ := json.Marshal(map[string]any{"id": c.ID, "ok": true, "result": res})
			_, _ = fromExt.Write(append(line, '\n'))
		}
	}()
	// Wait briefly for the hub's initial hello handshake to mark the link connected.
	for deadline := time.Now().Add(2 * time.Second); !eng.Browser.Connected() && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
	}
}
