package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ucu/internal/fileutil"
	"ucu/internal/update"
	"ucu/internal/version"
)

// updateIdle: an update is installed on its own once no agent has worked for this long, the
// time after which an unused daemon exits anyway. UCU_UPDATE_IDLE (a duration) shortens it
// for trying updates on this Mac.
var updateIdle = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("UCU_UPDATE_IDLE")); err == nil && d > 0 {
		return d
	}
	return idleExit
}()

// takeOver: how long the new version has to answer before the old one is put back.
const takeOver = 20 * time.Second

// startUpdates checks for a new release a minute after starting and then every hour,
// going to the network once a day; a release build only, in UCU.app.
func (d *daemon) startUpdates() {
	if os.Getenv("UCU_HOME") != "" && os.Getenv("UCU_UPDATE_FEED") == "" {
		return // a test daemon
	}
	exe, err := fileutil.Executable()
	if err != nil {
		return
	}
	if _, inApp := fileutil.AppBundle(exe); !inApp {
		return
	}
	u := update.New(filepath.Join(Dir(), "update"), version.Version)
	if u == nil {
		return
	}
	d.updater = u
	d.ctl.SetUpdate(u.Ready(), u.Manual())
	go func() {
		for time.Sleep(time.Minute); ; time.Sleep(time.Hour) {
			if !u.Due() || d.updating.Load() {
				continue
			}
			if err := u.Check(context.Background()); err != nil {
				log.Printf("update: %v", err)
			}
			d.ctl.SetUpdate(u.Ready(), u.Manual())
		}
	}()
}

// updateStatus is the doctor's line about updates.
func (d *daemon) updateStatus() string {
	switch {
	case d.updater == nil:
		return "Updates: not checked (not a release build)"
	case d.updater.Manual() == "recovery":
		return "Updates: previous app retained as .UCU-update.app beside UCU.app"
	case d.updater.Manual() != "":
		return "Updates: install manually; see the daemon log for details"
	case d.updater.Ready() != "":
		return "Updates: " + d.updater.Ready() + " downloaded, installed when agents are idle"
	}
	return "Updates: checked daily"
}

// updateWhenIdle installs a downloaded update when no call runs, nothing waits for the
// user and no tool call has ended within updateIdle. It reports whether this daemon handed over.
func (d *daemon) updateWhenIdle() bool {
	if d.updater == nil || d.updater.Ready() == "" || d.updater.Manual() != "" || d.calls.Load() > 0 || d.ctl.Busy() || (d.eng != nil && d.eng.Recording()) ||
		time.Since(time.Unix(0, d.lastCall.Load())) < updateIdle {
		return false
	}
	return d.installUpdate(true)
}

// update installs the downloaded version in place of this UCU.app and hands over to it; the
// new daemon stays in the menu bar if this one did. Calls still running fail (the user
// asked for it now, or nothing runs). If anything fails, this version keeps running.
func (d *daemon) update() bool {
	return d.installUpdate(false)
}

func (d *daemon) installUpdate(ifIdle bool) bool {
	if d.updater == nil {
		return false
	}
	d.updateMu.Lock()
	if d.updating.Load() || (ifIdle && d.eng != nil && d.eng.Recording()) {
		d.updateMu.Unlock()
		return false
	}
	d.updating.Store(true)
	d.updateMu.Unlock()
	defer d.updating.Store(false)
	exe, err := fileutil.Executable()
	if err != nil {
		return false
	}
	bundle, _ := fileutil.AppBundle(exe)
	v := d.updater.Ready()
	log.Printf("update: installing %s in place of %s", v, bundle)
	err = d.updater.Install(bundle, func() error { return d.handOver(v) })
	if err != nil {
		log.Printf("update: %v", err)
		d.ctl.SetUpdate(d.updater.Ready(), d.updater.Manual())
		return false
	}
	log.Printf("update: %s took over, exiting", v)
	d.stop()
	return true
}

// handOver lets the app now at this daemon's path take its place: it stops listening, gives
// up the lock, starts the new daemon and waits for it to answer as version v. If it does
// not, the new process is ended and this daemon takes the lock and socket back.
func (d *daemon) handOver(v string) error {
	_ = d.ln.Close()
	unlock(d.lock)
	err := spawn(d.resident.Load())
	if err == nil {
		err = waitFor(v)
	}
	if err == nil {
		return nil
	}
	if pid := lockHolder(); pid > 0 && pid != os.Getpid() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill() // the process the new daemon wrote in the lock
		}
	}
	if !d.takeLock() {
		return fmt.Errorf("%w; and the lock could not be taken back", err)
	}
	if lerr := d.listen(); lerr != nil {
		return fmt.Errorf("%w; and the socket could not be opened again: %v", err, lerr)
	}
	go d.accept()
	return err
}

// waitFor waits until the daemon at the socket answers as version v.
func waitFor(v string) error {
	for deadline := time.Now().Add(takeOver); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		conn, err := net.DialTimeout("unix", SocketPath(), time.Second)
		if err != nil {
			continue
		}
		_ = conn.SetDeadline(time.Now().Add(handshake))
		var hello Response
		if json.NewEncoder(conn).Encode(Request{Op: "hello"}) == nil && json.NewDecoder(conn).Decode(&hello) == nil &&
			strings.HasPrefix(hello.Version, v+" ") {
			conn.Close()
			return nil
		}
		conn.Close()
	}
	return errors.New("the new version did not answer")
}

// lockHolder is the process that wrote itself into the lock file.
func lockHolder() int {
	b, err := os.ReadFile(filepath.Join(Dir(), lockName))
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid
}
