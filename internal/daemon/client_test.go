package daemon

import (
	"context"
	"encoding/json"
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
