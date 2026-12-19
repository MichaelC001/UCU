//go:build windows

package daemon

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"

	"ucu/internal/update"
)

// updateStatus is the doctor's line about updates.
func (d *daemon) updateStatus() string {
	switch {
	case d.updater == nil:
		return "Updates: not checked (not a release build)"
	case d.updating.Load():
		return "Updates: updating to " + d.updater.Ready()
	case d.updater.Ready() != "":
		return "Updates: " + d.updater.Ready() + " available"
	}
	return "Updates: checked daily"
}

// runInstall downloads and verifies the Windows installer on demand, then launches it
// detached into bundle. The installer stops this daemon (failing any in-flight agent calls
// and releasing held keys, matching macOS), replaces the program files while keeping user
// settings in %USERPROFILE%\.ucu, and starts the new UCU.exe.
func (d *daemon) runInstall(bundle, wantVersion string) bool {
	v := wantVersion
	if v == "" {
		v = d.updater.Ready()
	}
	if v == "" {
		return false
	}
	d.ctl.SetUpdateProgress("downloading", "")
	installer, err := d.updater.Download(context.Background(), wantVersion)
	if err != nil {
		log.Printf("update: %v", err)
		switch {
		case errors.Is(err, update.ErrVersionChanged):
			d.ctl.SetUpdateProgress("", "")
			d.ctl.SetUpdate(d.updater.Ready(), d.updater.Manual())
		case errors.Is(err, update.ErrVerify):
			d.ctl.SetUpdateProgress("", "verify")
		default:
			d.ctl.SetUpdateProgress("", "download")
		}
		return false
	}
	d.ctl.SetUpdateProgress("installing", "")
	log.Printf("update: launching installer %s for %s into %s", installer, v, bundle)
	cmd, err := startInstaller(installer, bundle)
	if err != nil {
		log.Printf("update: starting installer: %v", err)
		_ = os.Remove(installer)
		d.ctl.SetUpdateProgress("", "install_start")
		return false
	}
	err = cmd.Wait()
	if d.stopped.Load() {
		return true
	}
	log.Printf("update: installer exited without replacing UCU: %v", err)
	_ = os.Remove(installer)
	d.ctl.SetUpdateProgress("", "install_failed")
	return false
}

// installerCmdLine formats the NSIS command line. NSIS requires /D= to be the last
// argument and unquoted even when targetDir contains spaces.
func installerCmdLine(installer, targetDir string) string {
	base := windows.ComposeCommandLine([]string{installer})
	if targetDir == "" {
		return base
	}
	return base + " /D=" + filepath.Clean(targetDir)
}

func startInstaller(installer, targetDir string) (*exec.Cmd, error) {
	const flags = windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP
	cmdLine := installerCmdLine(installer, targetDir)
	ways := []*syscall.SysProcAttr{
		{CreationFlags: flags | windows.CREATE_BREAKAWAY_FROM_JOB, CmdLine: cmdLine},
	}
	// If this process is in a restricted job that forbids breakaway, launch as a child of
	// the user's desktop shell (Explorer) so exiting UCU cannot terminate the installer.
	// Never fall back to launching inside a restricted job that would kill the installer.
	if shell, err := shellProcess(); err == nil {
		defer windows.CloseHandle(shell)
		ways = append(ways, &syscall.SysProcAttr{CreationFlags: flags, ParentProcess: syscall.Handle(shell), CmdLine: cmdLine})
	}
	env := installerEnv(userEnviron(os.Environ()))
	dir, _ := os.UserHomeDir()
	var lastErr error
	for _, way := range ways {
		cmd := exec.Command(installer)
		cmd.Dir = dir
		cmd.Env = env
		cmd.SysProcAttr = way
		if err := cmd.Start(); err == nil {
			return cmd, nil
		} else {
			lastErr = err
		}
	}
	return nil, lastErr
}

func installerEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); !strings.EqualFold(k, "UCU_RESIDENT") {
			out = append(out, kv)
		}
	}
	return out
}
