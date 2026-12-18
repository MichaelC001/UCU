package platform

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// BrowserDataDir is the folder of the browser process pid's profiles: the one it was started
// with, or its own under the user's local app data. "" for a browser not known here.
func BrowserDataDir(pid int) string {
	if dir := userDataDir(processArgs(pid)); dir != "" {
		return dir
	}
	app, ok := AppByPID(pid)
	if !ok {
		return ""
	}
	path := strings.ToLower(app.Path)
	for _, b := range []struct{ in, dir string }{
		{`\google\chrome sxs\`, `Google\Chrome SxS`},
		{`\google\chrome beta\`, `Google\Chrome Beta`},
		{`\google\chrome dev\`, `Google\Chrome Dev`},
		{`\google\chrome\`, `Google\Chrome`},
		{`\microsoft\edge\`, `Microsoft\Edge`},
	} {
		if strings.Contains(path, b.in) {
			return filepath.Join(os.Getenv("LOCALAPPDATA"), b.dir, "User Data")
		}
	}
	return ""
}

// processArgs is the command line of another process of this user, split as the C runtime
// does (ProcessCommandLineInformation, Windows 8.1 and later).
func processArgs(pid int) []string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(h)
	const processCommandLineInformation = 60
	buf := make([]byte, 64*1024)
	var n uint32
	if err := windows.NtQueryInformationProcess(h, processCommandLineInformation, unsafe.Pointer(&buf[0]), uint32(len(buf)), &n); err != nil {
		return nil
	}
	line := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0])).String()
	args, err := windows.DecomposeCommandLine(line)
	if err != nil || len(args) == 0 {
		return nil
	}
	return args[1:]
}
