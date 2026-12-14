// Apiscan tells which Windows programs in a folder use the calls by which a program could
// notice that it is operated: accessibility, the origin of input, screen capture, and the
// list of windows and processes. It only reads the files. "imports" is a call the program
// is linked to; "names" is the name somewhere in the file, as a call looked up at run time
// has it.
//
//	apiscan.exe folder...
package main

import (
	"bytes"
	"debug/pe"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var calls = [][2]string{
	{"accessibility", "UiaReturnRawElementProvider UiaClientsAreListening UiaRaiseAutomationEvent UiaHostProviderFromHwnd LresultFromObject CreateStdAccessibleObject NotifyWinEvent IsWinEventHookInstalled SetWinEventHook"},
	{"origin of input", "GetCurrentInputMessageSource GetMessageExtraInfo SetWindowsHookExW SetWindowsHookExA RegisterRawInputDevices GetRawInputData GetAsyncKeyState GetKeyboardState GetLastInputInfo GetCursorPos InSendMessageEx BlockInput"},
	{"capture", "SetWindowDisplayAffinity GetWindowDisplayAffinity GraphicsCaptureSession PrintWindow"},
	{"windows and processes", "EnumWindows FindWindowW FindWindowExW GetWindowThreadProcessId CreateToolhelp32Snapshot Process32NextW EnumProcesses K32EnumProcesses NtQuerySystemInformation QueryFullProcessImageNameW EnumProcessModules"},
	{"debugging and injection", "IsDebuggerPresent CheckRemoteDebuggerPresent NtQueryInformationProcess LdrRegisterDllNotification SetProcessMitigationPolicy"},
	{"words", "UIAutomation uiautomation screenreader QAccessible anti_scrn_rcd LLMHF_INJECTED injected RPA robot automation.exe"},
}

func main() {
	for _, root := range os.Args[1:] {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if ext := strings.ToLower(filepath.Ext(path)); err != nil || d.IsDir() || ext != ".exe" && ext != ".dll" {
				return nil
			}
			scan(path)
			return nil
		})
	}
}

func scan(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		fmt.Println(path, err)
		return
	}
	var imported []string
	if f, err := pe.NewFile(bytes.NewReader(b)); err == nil {
		syms, _ := f.ImportedSymbols() // "EnumWindows:USER32.dll"
		for _, s := range syms {
			name, _, _ := strings.Cut(s, ":")
			imported = append(imported, name)
		}
	}
	fmt.Printf("\n== %s (%d KB)\n", path, len(b)/1024)
	for _, group := range calls {
		var in, named []string
		for _, name := range strings.Fields(group[1]) {
			if slices.Contains(imported, name) {
				in = append(in, name)
			} else if n := bytes.Count(b, []byte(name)) + bytes.Count(b, wide(name)); n > 0 {
				named = append(named, fmt.Sprintf("%s×%d", name, n))
			}
		}
		if len(in)+len(named) > 0 {
			fmt.Printf("  %s: imports %s; names %s\n", group[0], strings.Join(in, " "), strings.Join(named, " "))
		}
	}
}

func wide(s string) []byte {
	out := make([]byte, 0, 2*len(s))
	for i := range len(s) {
		out = append(out, s[i], 0)
	}
	return out
}
