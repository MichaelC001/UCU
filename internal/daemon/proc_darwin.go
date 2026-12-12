package daemon

import (
	"errors"
	"os"
	"os/exec"
	"syscall"

	"ucu/internal/fileutil"
	"ucu/internal/platform"
)

// launch starts the daemon of the program exe. Inside UCU.app it is started through
// LaunchServices, so macOS attributes its privacy grants to UCU.app; a bare binary (a
// development build) runs it as a child, inheriting the grants of the app that started the
// chain (terminal, agent app).
func launch(exe string, env map[string]string) error {
	if bundle, ok := fileutil.AppBundle(exe); ok {
		return platform.LaunchAppWith(bundle, []string{"daemon"}, env)
	}
	return startChild(exe, env)
}

// packageName: macOS has no packages that confine what they start.
func packageName() string { return "" }

// barred reports an error by which a sandbox refuses a connection.
func barred(err error) bool { return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) }

// tryLock takes the lock file without waiting.
func tryLock(f *os.File) bool {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

func unlock(f *os.File) { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }

// redirectStd sends standard output and error, crash output included, to f.
func redirectStd(f *os.File) {
	_ = syscall.Dup2(int(f.Fd()), 1)
	_ = syscall.Dup2(int(f.Fd()), 2)
	_ = f.Close() // the log goes on through stderr
}

// startDetached starts the daemon in a session of its own, so it outlives the terminal.
func startDetached(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// socketPeerPID is the process at the other end of a unix socket.
func socketPeerPID(fd uintptr) int {
	const solLocal, localPeerPID = 0, 2 // <sys/un.h>
	pid, _ := syscall.GetsockoptInt(int(fd), solLocal, localPeerPID)
	return pid
}
