package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// What opens a folder or document, so the user is asked about that app, and the app is
// known by its windows once it opened it.

// documentApp is the app that opens a folder or document, and the command that does: File
// Explorer for a folder, else what the extension is associated with. A document goes to that
// program by name, or to that store app by the class it registered for the extension: left
// to Windows, one whose extension had a new program to choose from opened nothing but the
// question which to use (2026-12-12). A file with a type but no app of its own, such as a
// script, is opened as itself; one with neither is not opened (NoAppFor).
func documentApp(path string, folder bool) (AppInfo, command, bool) {
	named := func(info AppInfo, run command) (AppInfo, command, bool) {
		info.Document = path
		return info, run, true
	}
	if folder {
		info, _, _ := program(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe"))
		return named(info, command{file: path, minimized: true}) // told not to activate it, Explorer comes forward all the same
	}
	ext := filepath.Ext(path)
	class := documentClass(ext)
	if id := storeAppOf(class); id != "" {
		if a, ok := storeApp(id); ok {
			return named(a.info(), command{file: path, class: class})
		}
	}
	if exe := association(ext, assocExecutable); strings.EqualFold(filepath.Ext(exe), ".exe") {
		if _, err := os.Stat(exe); err == nil {
			info, _, _ := program(exe)
			if strings.Contains(strings.ToLower(exe), `\windowsapps\`) {
				return named(info, command{file: path, class: class})
			}
			return named(info, command{file: exe, params: windows.EscapeArg(path)})
		}
	}
	if !knownType(ext) {
		return AppInfo{}, command{}, false
	}
	info, _, _ := program(path)
	return named(info, command{file: path})
}

// What AssocQueryStringW tells about an extension (ASSOCSTR).
const (
	assocCommand    = 1
	assocExecutable = 2
	assocProgID     = 20
	assocAppID      = 21
)

// documentClass is the class (ProgID) the user's files with this extension open by.
func documentClass(ext string) string {
	if class := association(ext, assocProgID); class != "" {
		return class
	}
	return registryString(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\`+ext+`\UserChoice`, "ProgId")
}

// storeAppOf is the store app a class belongs to, by its entry in the Apps folder, or "".
func storeAppOf(class string) string {
	if class == "" {
		return ""
	}
	return registryString(registry.CLASSES_ROOT, class+`\Application`, "AppUserModelID")
}

// knownType reports whether Windows knows what to do with an extension without asking.
func knownType(ext string) bool {
	return ext != "" && (association(ext, assocCommand) != "" || registryString(registry.CLASSES_ROOT, ext, "") != "")
}

func registryString(root registry.Key, path, name string) string {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue(name)
	return v
}

// NoAppFor says why open_app does not open a file, or "": Windows would ask which app to
// use, in front of everything, and wait there.
func NoAppFor(target string) string {
	t := strings.TrimSpace(target)
	if st, err := os.Stat(t); !filepath.IsAbs(t) || err != nil || st.IsDir() || knownType(filepath.Ext(t)) {
		return ""
	}
	return fmt.Sprintf("no app on this PC is set to open %s, and which one to use is the user's choice. "+
		"Ask them to open the file once themselves, or open an app that reads it and choose the file there", filepath.Base(t))
}

// association is AssocQueryStringW for an extension, "" when there is none.
func association(ext string, what uintptr) string {
	return queryAssociation(ext, what, 0)
}

func queryAssociation(ext string, what, flags uintptr) string {
	const ignoreUnknown = 0x400 // ASSOCF_INIT_IGNOREUNKNOWN: not the program that asks which app to use
	if ext == "" {
		return ""
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if hr, _, _ := procAssocQueryStringW.Call(ignoreUnknown|flags, what, uintptr(unsafe.Pointer(utf16Ptr(ext))), 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); hr != 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

var (
	procILCreateFromPathW          = shell32.NewProc("ILCreateFromPathW")
	procILFree                     = shell32.NewProc("ILFree")
	procSHOpenFolderAndSelectItems = shell32.NewProc("SHOpenFolderAndSelectItems")
)

// ShowInFolder opens the folder a file or folder is in, with it selected, in the File Explorer
// that runs the taskbar: each explorer.exe /select left a process of 80 MB behind after its
// window was closed (2026-12-12). The window stays behind the one in front, unless the user
// just pressed Return, as someone does who types the command themselves (keepBehind).
func ShowInFolder(path string) {
	folder := func(h hwnd) bool { return h.class() == "CabinetWClass" }
	behind := keepBehind(settledForeground(), folder)
	defer behind.end()
	inApartment(func() {
		item, _, _ := procILCreateFromPathW.Call(uintptr(unsafe.Pointer(utf16Ptr(path))))
		if item == 0 {
			return
		}
		defer procILFree.Call(item)
		procSHOpenFolderAndSelectItems.Call(item, 0, 0, 0)
	})
	time.Sleep(1500 * time.Millisecond) // it comes forward twice in the first 0.8 s
}

// shellDisplayName is a file's or folder's name as Explorer shows it: 文档 for Documents on
// a Chinese system.
func shellDisplayName(path string) string {
	var name string
	inApartment(func() {
		var item *comObject
		if failed(callProc(procSHCreateItemFromParsingName, uintptr(unsafe.Pointer(utf16Ptr(path))), 0,
			uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item)))) || item == nil {
			return
		}
		defer item.release()
		name = shellName(item, sigdnNormalDisplay)
	})
	return name
}

// askedWhichApp is Windows' question which app to open a file with, among the windows not in
// before, or 0. EnumWindows leaves it out, as it does the shell's own panels, though it is in
// front (2026-12-12); FindWindowEx goes through every window.
func askedWhichApp(before map[hwnd]bool) hwnd {
	for h := range everyWindow() {
		if !before[h] && h.visible() && strings.EqualFold(filepath.Base(processPath(h.pid())), "openwith.exe") {
			return h
		}
	}
	return 0
}

// everyWindow is all top-level windows, the shell's panels included.
func everyWindow() map[hwnd]bool {
	all := map[hwnd]bool{}
	for h := hwnd(0); ; {
		next, _, _ := procFindWindowExW.Call(0, uintptr(h), 0, 0)
		if h = hwnd(next); h == 0 || all[h] { // a window that went away starts the walk again
			return all
		}
		all[h] = true
	}
}

// closeQuestion closes that question, and ends its program when it stays: OpenWith.exe runs
// for the one question.
func closeQuestion(h hwnd) {
	pid := h.pid()
	postMessage(h, wmClose, 0, 0)
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if !h.valid() || !h.visible() {
			return
		}
	}
	if p, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid)); err == nil {
		_ = windows.TerminateProcess(p, 1)
		windows.CloseHandle(p)
	}
}

// AXWindowDocument uses only the current window. A command line or a list of
// process-wide file handles cannot identify the active tab after a switch.
func AXWindowDocument(pid int, wid uint32) (path string, unverified bool) {
	h, err := windowFor(pid, wid)
	if err != nil || Quiet(pid) {
		return "", true
	}
	title := h.title()
	folder := h.class() == "CabinetWClass"
	if folder {
		if path := documentPath(title); path != "" {
			return path, false
		}
	} else if isExplorer(pid) {
		return "", false
	} else if path := documentPath(strings.TrimSuffix(strings.TrimPrefix(title, "*"), " - Notepad++")); path != "" {
		return path, false
	}
	c, err := automation()
	if err != nil {
		return "", true
	}
	root, err := c.fromWindow(h)
	if err != nil {
		return "", true
	}
	defer root.release()
	req, err := c.cacheRequest(treeScopeSubtree, []int{propControlType, propIsSelected, propHelpText, propName})
	if err != nil {
		return "", true
	}
	defer req.release()
	tree, err := c.cache(root, req)
	if err != nil {
		return "", true
	}
	defer tree.release()
	var selected, ambiguous, hasDocument bool
	var visit func(*comObject)
	visit = func(el *comObject) {
		kind := cachedProp(el, propControlType)
		tab := kind.i4() == ctTabItem
		toolbar := controlRoles[kind.i4()] == "AXToolbar"
		hasDocument = hasDocument || tab || kind.i4() == ctDocument
		kind.clear()
		if folder && toolbar {
			// The address editor can contain a destination the user has not visited.
			name := cachedProp(el, propName)
			address := name.str()
			name.clear()
			if !filepath.IsAbs(address) {
				if i := strings.IndexAny(address, ":："); i >= 0 {
					address = strings.TrimLeft(address[i:], ":： ")
				}
			}
			if candidate := documentPath(address); candidate != "" {
				ambiguous = path != "" && path != candidate
				path = candidate
			}
		}
		if tab && !folder {
			state := cachedProp(el, propIsSelected)
			active := state.boolean()
			state.clear()
			if active {
				ambiguous, selected = selected, true
				for _, prop := range []int{propHelpText, propName} {
					v := cachedProp(el, prop)
					candidate := documentPath(v.str())
					v.clear()
					if candidate != "" && namesFile(title, filepath.Base(candidate)) {
						if path != "" && path != candidate {
							ambiguous = true
						}
						path = candidate
					}
				}
			}
		}
		for _, child := range cachedChildren(el) {
			if !ambiguous {
				visit(child)
			}
			child.release()
		}
	}
	visit(tree)
	if ambiguous || h.title() != title {
		return "", true
	}
	return path, !folder && path == "" && hasDocument
}

func documentPath(text string) string {
	if !filepath.IsAbs(text) || filepath.Clean(text) != text || strings.ContainsAny(text, "\r\n\"<>|*?") {
		return ""
	}
	return text
}
