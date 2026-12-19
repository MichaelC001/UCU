package daemon

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"time"

	"ucu/internal/fileutil"
	"ucu/internal/update"
	"ucu/internal/version"
)

// updateIdle: an update is installed on its own once no agent has worked for this long, the
// time after which an unused daemon exits anyway. UCU_UPDATE_IDLE (a duration) shortens it
// for trying updates locally.
var updateIdle = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("UCU_UPDATE_IDLE")); err == nil && d > 0 {
		return d
	}
	return idleExit
}()

// startUpdates checks for a new release a minute after starting and then every hour,
// going to the network once a day; a release build only, inside an installed app bundle.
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
			if d.updating.Load() {
				continue
			}
			u.Cleanup()
			if !u.Due() {
				continue
			}
			if err := u.Check(context.Background()); err != nil {
				log.Printf("update: %v", err)
			}
			d.ctl.SetUpdate(u.Ready(), u.Manual())
		}
	}()
}

// updateWhenIdle installs a downloaded update when supported by the platform, no call runs,
// nothing waits for the user and no tool call has ended within updateIdle.
func (d *daemon) updateWhenIdle() bool {
	if d.updater == nil || !d.updater.AutoInstall() || d.updater.Ready() == "" || d.updater.Manual() != "" || d.calls.Load() > 0 || d.ctl.Busy() || (d.eng != nil && d.eng.Recording()) ||
		time.Since(time.Unix(0, d.lastCall.Load())) < updateIdle {
		return false
	}
	return d.installUpdate(true, "")
}

// update starts installing the available update right away. Calls still running fail once
// the daemon stops for the new version.
func (d *daemon) update(wantVersion string) bool {
	return d.installUpdate(false, wantVersion)
}

func (d *daemon) installUpdate(ifIdle bool, wantVersion string) bool {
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
	return d.runInstall(bundle, wantVersion)
}
