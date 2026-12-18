package daemon

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"ucu/internal/fileutil"
)

// launch starts the daemon of the program exe: UCU.exe, whose name and icon Windows shows for
// the tray icon and the windows.
func launch(exe string, env map[string]string) error {
	program := fileutil.WindowProgram(exe)
	if err := startChild(program, env); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return fmt.Errorf("UCU is not at %s any more: it was uninstalled or moved", program)
}

// tryLock takes the lock file without waiting.
// lockOffset places the mandatory Win32 byte-range lock past the PID written at offset 0
// so other processes (such as packaged.exe or diagnostics) can still read ucu.lock while
// the daemon holds the exclusive lock (Windows 11, 2026-12-18).
const lockOffset = 0x10000

func tryLock(f *os.File) bool {
	ol := windows.Overlapped{Offset: lockOffset}
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol) == nil
}

func unlock(f *os.File) {
	ol := windows.Overlapped{Offset: lockOffset}
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &ol)
}

// redirectStd sends standard output and error, crash output included, to f.
func redirectStd(f *os.File) {
	_ = windows.SetStdHandle(windows.STD_OUTPUT_HANDLE, windows.Handle(f.Fd()))
	_ = windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd()))
	os.Stdout, os.Stderr = f, f
	log.SetOutput(f) // the logger kept the stderr it started with
}

// startDetached starts the daemon without a console and outside the job of whatever
// started this process (an agent's terminal ends its job's processes when it closes). A job
// that does not allow leaving keeps it. HideWindow stays off: Windows applies it to the
// first window the daemon shows, so opening UCU brought an invisible window to the front
// (2026-12-12).
//
// What a packaged app starts belongs to the package: Windows puts what it writes under
// AppData and in the registry where only that app sees it, so Chrome would not find the
// extension's host. There the daemon is started as a child of the shell, outside the package.
func startDetached(cmd *exec.Cmd) error {
	const flags = windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP
	ways := []*syscall.SysProcAttr{{CreationFlags: flags | windows.CREATE_BREAKAWAY_FROM_JOB}, {CreationFlags: flags}}
	if packageName() != "" {
		if shell, err := shellProcess(); err == nil {
			defer windows.CloseHandle(shell)
			ways = append([]*syscall.SysProcAttr{{CreationFlags: flags, ParentProcess: syscall.Handle(shell)}}, ways...)
		}
	}
	first, env, err := *cmd, userEnviron(cmd.Env), error(nil)
	for _, way := range ways {
		try := exec.Command(first.Path, first.Args[1:]...)
		try.Env, try.SysProcAttr = env, way
		if err = try.Start(); err == nil {
			*cmd = *try
			return nil
		}
	}
	return err
}

// userEnviron is the environment Windows gives the user's programs, with the settings for UCU
// in env. An agent may start its tools with a few names only: Codex's desktop app left out
// APPDATA and USERPROFILE in "Work" (2026-12-12), and the daemon serves every agent.
func userEnviron(env []string) []string {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, &token); err != nil {
		return env
	}
	defer token.Close()
	own, err := token.Environ(false)
	if err != nil {
		return env
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "UCU_") || strings.HasPrefix(kv, "GORACE=") {
			own = append(own, kv)
		}
	}
	return own
}

// shellProcess opens the shell of the user's session (File Explorer), to start a process as
// its child, which takes its rights.
func shellProcess() (windows.Handle, error) {
	win := windows.GetShellWindow()
	if win == 0 {
		return 0, errors.New("no shell is running")
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(win, &pid); err != nil {
		return 0, err
	}
	return windows.OpenProcess(windows.PROCESS_CREATE_PROCESS|windows.PROCESS_DUP_HANDLE, false, pid)
}

var procGetCurrentPackageFullName = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCurrentPackageFullName")

// packageName is the packaged app (from the Microsoft Store or an MSIX file) this process
// runs as part of, "" for none: such an app's child processes are part of it too.
func packageName() string {
	var name [256]uint16
	n := uint32(len(name))
	if code, _, _ := procGetCurrentPackageFullName.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&name[0]))); code != 0 {
		return ""
	}
	return windows.UTF16ToString(name[:])
}

// barred reports an error by which a confined program is refused a connection: a packaged
// app's got "invalid argument" for a socket under AppData (Windows 11 23H2, 2026-12-12).
func barred(err error) bool {
	return errors.Is(err, windows.WSAEINVAL) || errors.Is(err, windows.WSAEACCES)
}

// socketPeerPID is the process at the other end of a unix socket (SIO_AF_UNIX_GETPEERPID).
func socketPeerPID(fd uintptr) int {
	const sioAFUnixGetPeerPID = 0x58000100
	var pid uint32
	var n uint32
	if windows.WSAIoctl(windows.Handle(fd), sioAFUnixGetPeerPID, nil, 0, (*byte)(unsafe.Pointer(&pid)), 4, &n, nil, 0) != nil {
		return 0
	}
	return int(pid)
}
