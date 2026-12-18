package browser

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"ucu/internal/fileutil"
)

// Where the extension runs, in what agents read.
const (
	browsers       = "Chrome or Edge"
	extensionsPage = "chrome://extensions or edge://extensions"
	developerMode  = "Developer mode (in Edge on the left, in a narrow window behind the menu button at the top left)"
)

// hostKeys are where Chrome and Edge look up native messaging hosts for the user.
var hostKeys = []string{
	`Software\Google\Chrome\NativeMessagingHosts\`,
	`Software\Microsoft\Edge\NativeMessagingHosts\`,
}

// register tells Chrome and Edge which program is the extension's native messaging host:
// the manifest goes in UCU's folder, and each browser's key in the registry points at it.
func register(home, host string, _ bool) error {
	dir := filepath.Join(home, "native-host")
	if err := WriteHostManifest(dir, host); err != nil {
		return err
	}
	manifest := filepath.Join(dir, HostName+".json")
	for _, k := range hostKeys {
		key, _, err := registry.CreateKey(registry.CURRENT_USER, k+HostName, registry.SET_VALUE)
		if err != nil {
			return err
		}
		err = key.SetStringValue("", manifest)
		key.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

var procGetWindowThreadProcessId = windows.NewLazySystemDLL("user32.dll").NewProc("GetWindowThreadProcessId")

// BrowserPID is the browser that started this process as the extension's host. Chrome
// starts hosts through cmd.exe and names its window in --parent-window, which is 0 when the
// extension's service worker connects: then the browser is cmd.exe's parent (Chrome 158,
// 2026-12-12).
func BrowserPID(args []string) int {
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "--parent-window="); ok {
			if h, err := strconv.ParseUint(v, 10, 64); err == nil && h != 0 {
				var pid uint32
				procGetWindowThreadProcessId.Call(uintptr(h), uintptr(unsafe.Pointer(&pid)))
				if pid != 0 {
					return int(pid)
				}
			}
		}
	}
	pid := os.Getppid()
	if exe, parent := processEntry(pid); strings.EqualFold(exe, "cmd.exe") && parent != 0 {
		return parent
	}
	return pid
}

// processEntry is a process's program file name and its parent.
func processEntry(pid int) (string, int) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return "", 0
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if int(e.ProcessID) == pid {
			return windows.UTF16ToString(e.ExeFile[:]), int(e.ParentProcessID)
		}
	}
	return "", 0
}

// BundledExtension is where this build keeps the extension: beside UCU.exe.
func BundledExtension(exe string) string {
	dir, _ := fileutil.AppBundle(exe)
	return filepath.Join(dir, "chrome-extension")
}

const browserWithoutExtension = ". You can also continue without installing the extension by using UCU desktop tools to operate the browser window directly."

func InstallTargets() []InstallTarget {
	chrome, edge := "", ""
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		chrome = filepath.Join(base, "Google", "Chrome", "User Data")
		edge = filepath.Join(base, "Microsoft", "Edge", "User Data")
	}
	return []InstallTarget{
		{App: "chrome.exe", Page: "chrome://extensions/", Profiles: chrome},
		{App: "msedge.exe", Page: "edge://extensions/", Profiles: edge},
	}
}
