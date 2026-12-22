// Package daemon runs the shared engine process and connects clients to it.
//
// One daemon per user owns accessibility, capture, input and the cursor overlay, so any
// number of MCP sessions and CLI calls share element ids and never interleave events.
// It listens on a unix socket in UCU's own directory and exits when idle.
package daemon

import (
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"ucu/internal/browser"
	"ucu/internal/control"
	"ucu/internal/engine"
	"ucu/internal/fileutil"
	"ucu/internal/journal"
	"ucu/internal/platform"
	"ucu/internal/update"
	"ucu/internal/version"
)

const idleExit = 30 * time.Minute

// Request is one message from a client.
type Request struct {
	// Op names a request; a tool call has none. "hello", "doctor", "pause", "resume",
	// "setup", "show", "shutdown", "record_start", "record_stop", "locate",
	// "requests.answer", "requests.screenshot"; "requests.subscribe" and "browser_link"
	// turn the connection into an event stream and the extension's link. "cancel" says the
	// agent stopped waiting for the call numbered Seq, and gets no response.
	Op      string          `json:"op,omitempty"`
	Session string          `json:"session,omitempty"`
	Client  string          `json:"client,omitempty"` // the program behind the call, named in prompts
	Name    string          `json:"name,omitempty"`   // record_start
	Mark    *engine.Mark    `json:"mark,omitempty"`   // locate
	PID     int             `json:"pid,omitempty"`    // browser_link: the browser process
	Tool    string          `json:"tool,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
	// Seq numbers the requests of a connection; tool calls run side by side and each
	// response carries the number of its request.
	Seq uint64 `json:"seq,omitempty"`
	// Holds: the connection carries the session for the session's whole life (an MCP
	// server), so the session ends when the connection closes.
	Holds bool `json:"holds,omitempty"`
	// ImageFormats: the client detects returned image formats (PNG vs JPEG) instead of
	// labeling every screenshot as PNG. Clients that omit it always receive PNG.
	ImageFormats bool `json:"imageFormats,omitempty"`

	OriginEnv []string        `json:"originEnv,omitempty"` // requests.subscribe
	Answer    *control.Answer `json:"answer,omitempty"`    // requests.answer
	ID        string          `json:"id,omitempty"`        // requests.screenshot
}

// Response answers one Request.
type Response struct {
	Version  string         `json:"version"`
	Seq      uint64         `json:"seq,omitempty"`
	Result   *engine.Result `json:"result,omitempty"`
	Info     string         `json:"info,omitempty"`
	Resident bool           `json:"resident,omitempty"` // opened by the user: stays in the menu bar
	Error     string         `json:"error,omitempty"`     // the request failed
	Action    string         `json:"action,omitempty"`    // requests.answer: the button that took effect
	SaveError string         `json:"saveError,omitempty"` // requests.answer: why a permanent choice was not saved
	Notice    string         `json:"notice,omitempty"`    // requests.answer: advisory message (e.g. unverified dialog outcome)
	PNG       []byte         `json:"png,omitempty"`       // requests.screenshot
	Found    map[string]any `json:"found,omitempty"`    // locate: where the marked element is now
}

// Dir is where the socket, lock and log live. Not the cache directory: a cleaning tool that
// empties it takes the lock and socket from a running daemon, and the next client starts a
// second one. UCU_HOME gives tests a daemon of their own.
func Dir() string { return control.Home() }

// SocketPath is the daemon's socket, which clients and the browser extension's native
// messaging host connect to.
func SocketPath() string { return filepath.Join(Dir(), "ucu.sock") }

// lockName is the file the running daemon holds a lock on.
const lockName = "ucu.lock"

func quitPath() string { return filepath.Join(Dir(), "quit") }

// QuitByUser reports that the user quit UCU from the menu bar and has not opened it since.
func QuitByUser() bool {
	_, err := os.Stat(quitPath())
	return err == nil
}

// InstallExtension puts the browser extension shipped in UCU.app where Chrome loads it
// from, and registers UCU's command line with Chrome as the extension's host. A daemon with a
// directory of its own (UCU_HOME, tests) leaves Chrome's settings alone.
func InstallExtension() (string, error) {
	exe, err := fileutil.Executable()
	if err != nil {
		return "", err
	}
	bundled := browser.BundledExtension(exe)
	return browser.Install(control.Home(), bundled, fileutil.CommandLine(exe), os.Getenv("UCU_HOME") == "")
}

// LogPath is the action log: one line per tool call.
func LogPath() string { return filepath.Join(Dir(), "actions.jsonl") }

// recordings is the folder recordings are saved in.
func recordings() string { return filepath.Join(control.Home(), "recordings") }

// ErrRunning: another daemon holds the lock for this directory.
var ErrRunning = errors.New("another ucu daemon is already running")

// daemon is the running daemon: its engine and controls, and what keeps it running.
type daemon struct {
	eng *engine.Engine
	ctl *control.Controller
	ln  net.Listener
	// lock is held while this is the directory's daemon; kept here, the file stays open.
	lock *os.File
	// updater downloads and installs new releases; nil in a build from source.
	updater      *update.Updater
	updateMu     sync.Mutex // coordinates starting an update with starting a recording
	updating     atomic.Bool
	browserSetup browserSetup
	// calls counts tool calls running now; lastCall is when the last one ended (Unix
	// nanoseconds): agents are idle from then, whatever else asks the daemon (doctor, a
	// subscriber's answers).
	calls    atomic.Int32
	lastCall atomic.Int64
	// resident: the user opened UCU.app, so the daemon stays instead of exiting when idle.
	resident atomic.Bool
	// agents counts open connections that called a tool. An MCP session keeps its
	// connection for the whole conversation, so the daemon (and what the user allowed for
	// that session) stays until it ends.
	agents atomic.Int32
	// subscribers counts programs following what waits for the user; they keep the daemon.
	subscribers atomic.Int32
	last        atomic.Int64 // when a client last did something (Unix nanoseconds)
	stopping    sync.Once
	stopped     atomic.Bool
}

// Serve runs the daemon. It must be called on the main OS thread, which it gives to AppKit.
// app is set when the user opened UCU.app itself: it shows its window and stays running
// instead of exiting when idle.
func Serve(app bool) error {
	d := &daemon{}
	d.resident.Store(app || os.Getenv("UCU_RESIDENT") == "1") // a replaced resident daemon passes this on
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return err
	}
	var err error
	if d.lock, err = os.OpenFile(filepath.Join(Dir(), lockName), os.O_CREATE|os.O_RDWR, 0o600); err != nil {
		return err
	}
	if !d.takeLock() {
		return ErrRunning
	}
	redirectOutput(filepath.Join(Dir(), "daemon.log")) // only now: it may clear the log of a running daemon
	if err := d.listen(); err != nil {
		return err
	}

	_ = os.Remove(quitPath())
	platform.InitApp(Dir())
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		log.Printf("%v, exiting", <-signals)
		d.stop()
	}()
	platform.SetQuietApps(engine.QuietApps)
	d.ctl = control.New()
	d.eng = engine.New(d.ctl)
	d.ctl.Start(control.Hooks{
		RealInput:      d.eng.RealInputToDialog,
		Opened:         func() { d.resident.Store(true) },
		ExtensionSetup: d.browserSetupAction,
		UpdateNow:      func(version string) { d.update(version) },
		Quit: func() {
			_ = os.WriteFile(quitPath(), nil, 0o600) // the user's choice: a subscriber does not start it again
			d.stop()
		},
	})
	d.eng.Browser.WatchExtension(control.Home(), version.Build, d.ctl.SetExtensionOutdated)
	d.ctl.OnPause(d.cancelBrowserSetup)
	// Before any call is answered: nothing else writes these files.
	if err := journal.RemoveOldKeys(journal.LogFiles(LogPath()), recordings(), filepath.Join(Dir(), "keys-removed")); err != nil {
		log.Printf("typed keys are still in older logs or recordings, and the next start tries again: %v", err)
	}
	d.eng.Journal = journal.Open(LogPath())
	if d.eng.CursorEnabled() {
		platform.OverlayStart()
	}
	d.touch()
	d.lastCall.Store(time.Now().UnixNano())
	// UCU.app shows its window when opened by the user, and on its own when it lacks the
	// permissions it needs (first launch), asking for each one in turn.
	if exe, err := fileutil.Executable(); err == nil && (app || os.Getenv("UCU_HOME") == "") {
		if _, inApp := fileutil.AppBundle(exe); app || (inApp && !platform.EssentialPermissions()) {
			platform.ShowMainWindow(!platform.EssentialPermissions() || !platform.InputMonitoringGranted())
		}
	}
	go d.exitWhenIdle()
	if _, err := InstallExtension(); err != nil {
		log.Printf("browser extension: %v", err)
	}
	go d.accept()
	go d.watchExtensionView()
	go func() { // the first text recognition of a new build takes about a minute
		start := time.Now()
		platform.WarmOCR()
		log.Printf("text recognition ready after %s", time.Since(start).Round(time.Second))
	}()
	log.Printf("ucu %s daemon listening on %s", version.Identity(), SocketPath())
	if p := packageName(); p != "" {
		log.Printf("running as part of the packaged app %s: what it writes to the registry stays in that app", p)
	}
	go tellFront(d.eng.Browser)
	d.startUpdates()
	platform.RunApp() // returns only through stop, which exits the process
	return nil
}

// takeLock makes this the directory's daemon. A daemon that was just told to stop may still
// hold the lock for a moment.
func (d *daemon) takeLock() bool {
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if tryLock(d.lock) {
			_ = d.lock.Truncate(0)
			_, _ = d.lock.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0) // who holds the lock
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// listen opens the socket clients connect to.
func (d *daemon) listen() error {
	_ = os.Remove(SocketPath())
	ln, err := net.Listen("unix", SocketPath())
	if err != nil {
		return err
	}
	_ = os.Chmod(SocketPath(), 0o600)
	d.ln = ln
	return nil
}

// touch notes that a client did something: the daemon is idle only from its last request.
func (d *daemon) touch() { d.last.Store(time.Now().UnixNano()) }

// exitWhenIdle ends a daemon that nobody opened once no agent or subscriber has been
// connected for idleExit. Before that, a downloaded update is installed once no agent has
// worked for as long.
func (d *daemon) exitWhenIdle() {
	for range time.Tick(time.Minute) {
		if d.updateWhenIdle() {
			return
		}
		if !d.resident.Load() && !d.updating.Load() && d.agents.Load() == 0 && d.subscribers.Load() == 0 && (d.eng == nil || !d.eng.Recording()) && time.Since(time.Unix(0, d.last.Load())) > idleExit {
			log.Printf("idle for %s, exiting", idleExit)
			d.stop()
			return
		}
	}
}

func (d *daemon) accept() {
	for {
		conn, err := d.ln.Accept()
		if err != nil {
			return
		}
		go d.serve(conn)
	}
}

// stop ends the daemon, however it was asked to. Stopping AppKit exits the process
// without returning from its main loop, so what has to happen on the way out is done
// first: no new connections (closing the listener removes the socket) and no window left
// believing it is the key window.
func (d *daemon) stop() {
	d.stopping.Do(func() {
		d.stopped.Store(true)
		d.cancelBrowserSetup()
		_ = d.ln.Close()
		platform.KeyReleaseAll()
		platform.StopApp()
	})
}

// redirectOutput sends the daemon's log and any crash output to a file: started through
// LaunchServices it has no terminal. The file is cleared once it passes 1 MB.
func redirectOutput(path string) {
	if info, err := os.Stat(path); err == nil && info.Size() > 1<<20 {
		_ = os.Remove(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	redirectStd(f)
}
