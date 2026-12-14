package platform

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Start menu's apps are the items of the Apps folder, named as the Start menu shows
// them in the system's language: "计算器" is the store Calculator, CalculatorApp.exe,
// which no program path or file name gives (2026-12-12).

var (
	procSHCreateItemFromParsingName = shell32.NewProc("SHCreateItemFromParsingName")
	procCoTaskMemFree               = ole32.NewProc("CoTaskMemFree")
	procCoUninitialize              = ole32.NewProc("CoUninitialize")

	iidShellItem      = mustGUID("43826d1e-e718-42ee-bc55-a1e261c37bfe")
	iidShellItem2     = mustGUID("7e9fb0d3-919f-4307-ab2e-9b1860310c93")
	iidEnumShellItems = mustGUID("70629033-e363-4a28-a567-0db78006e6d7")
	bhidEnumItems     = mustGUID("94f60519-2850-4924-aa5a-d15e84868039")

	pkeyLinkTargetParsingPath = propertyKey{mustGUID("b9b4b3fc-2b51-4a42-b5d8-324146afcf25"), 2}
	pkeyLinkArguments         = propertyKey{mustGUID("436f2667-14e2-4feb-b30a-146c53b5b674"), 100}
	pkeyPackageInstallPath    = propertyKey{mustGUID("9f4c2855-9f79-4b39-a8d0-e1d42de1d5f3"), 15}
)

type propertyKey struct {
	fmtid windows.GUID
	pid   uint32
}

const (
	sigdnNormalDisplay         = 0
	sigdnParentRelativeParsing = 0x80018001
)

type startApp struct {
	name string // as the Start menu shows it
	id   string // its entry in the Apps folder: an AppUserModelID or a program's path
	path string // its program, where the entry tells it

	arguments bool // the entry starts the program with arguments, to do one thing
}

func (a startApp) info() AppInfo {
	id := strings.ToLower(a.id)
	if a.path != "" {
		id = strings.ToLower(filepath.Base(a.path))
	}
	return AppInfo{BundleID: id, Name: a.name, Path: a.path}
}

// open is what starts the app as the Start menu does, a store app included.
func (a startApp) open() string { return `shell:AppsFolder\` + a.id }

var startCache struct {
	sync.Mutex
	at   time.Time
	apps []startApp
}

// startApps lists the Start menu's apps, read again after half a minute.
func startApps() []startApp {
	startCache.Lock()
	defer startCache.Unlock()
	if time.Since(startCache.at) > 30*time.Second {
		inApartment(func() { startCache.apps = readStartApps() })
		startCache.at = time.Now()
	}
	return startCache.apps
}

// inApartment runs f on a thread of its own in a single-threaded apartment, which the
// shell's folders are made for. The thread ends with it, still locked.
func inApartment(f func()) {
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer close(done)
		procCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
		defer procCoUninitialize.Call()
		f()
	}()
	<-done
}

func readStartApps() []startApp {
	var folder *comObject
	if failed(callProc(procSHCreateItemFromParsingName, uintptr(unsafe.Pointer(utf16Ptr("shell:AppsFolder"))), 0,
		uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&folder)))) || folder == nil {
		return nil
	}
	defer folder.release()
	var items *comObject
	if failed(folder.call(3, 0, uintptr(unsafe.Pointer(&bhidEnumItems)), uintptr(unsafe.Pointer(&iidEnumShellItems)),
		uintptr(unsafe.Pointer(&items)))) || items == nil { // BindToHandler
		return nil
	}
	defer items.release()
	var out []startApp
	for {
		var item *comObject
		var n uint32
		if items.call(3, 1, uintptr(unsafe.Pointer(&item)), uintptr(unsafe.Pointer(&n))) != 0 || n == 0 || item == nil { // Next
			break
		}
		a := startApp{name: shellName(item, sigdnNormalDisplay), id: shellName(item, sigdnParentRelativeParsing)}
		if it2 := item.queryInterface(&iidShellItem2); it2 != nil {
			if a.path = shellString(it2, &pkeyLinkTargetParsingPath); !filepath.IsAbs(a.path) { // a folder of the shell's own
				a.path = packagedProgram(shellString(it2, &pkeyPackageInstallPath), a.id)
			}
			if strings.EqualFold(a.id, "Microsoft.Windows.Explorer") { // its entry is the shell's own
				a.path = filepath.Join(os.Getenv("SystemRoot"), "explorer.exe")
			}
			a.arguments = shellString(it2, &pkeyLinkArguments) != ""
			it2.release()
		}
		item.release()
		if a.name != "" && a.id != "" {
			out = append(out, a)
		}
	}
	return out
}

// callProc calls a function that returns an HRESULT.
//
//go:uintptrescapes
func callProc(p *windows.LazyProc, args ...uintptr) uintptr {
	r, _, _ := p.Call(args...)
	return r
}

// shellName is IShellItem::GetDisplayName.
func shellName(item *comObject, sigdn uintptr) string {
	var s *uint16
	if failed(item.call(5, sigdn, uintptr(unsafe.Pointer(&s)))) || s == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(s)))
	return windows.UTF16PtrToString(s)
}

// shellString is IShellItem2::GetString.
func shellString(item *comObject, key *propertyKey) string {
	var s *uint16
	if failed(item.call(17, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&s)))) || s == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(s)))
	return windows.UTF16PtrToString(s)
}

// packagedProgram is the program of a store app, from its package's manifest.
func packagedProgram(dir, aumid string) string {
	_, appID, ok := strings.Cut(aumid, "!")
	if dir == "" || !ok {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, "AppxManifest.xml"))
	if err != nil {
		return ""
	}
	var m struct {
		Apps []struct {
			ID         string `xml:"Id,attr"`
			Executable string `xml:"Executable,attr"`
		} `xml:"Applications>Application"`
	}
	if xml.Unmarshal(b, &m) != nil {
		return ""
	}
	for _, a := range m.Apps {
		if strings.EqualFold(a.ID, appID) && a.Executable != "" {
			return filepath.Join(dir, a.Executable)
		}
	}
	return ""
}

// findStartApp finds an app of the Start menu by its name, entry or program file name,
// then by another name of the same program (CalledAs, packageName), then by the start of
// its name; a loose match must be the only one.
func findStartApp(target string) (startApp, bool) {
	want := strings.ToLower(target)
	exe := programFile(target)
	apps := startApps()
	called, _ := CalledAs(target)
	for i, pred := range []func(a startApp) bool{
		func(a startApp) bool {
			return strings.ToLower(a.name) == want || strings.ToLower(a.id) == want ||
				a.path != "" && strings.ToLower(filepath.Base(a.path)) == exe
		},
		func(a startApp) bool {
			names := []string{a.name, packageName(a.id)}
			if a.path != "" && !a.arguments {
				names = append(names, filepath.Base(a.path))
			}
			return called(names)
		},
		func(a startApp) bool { return strings.HasPrefix(strings.ToLower(a.name), want) },
	} {
		var found []startApp
		for _, a := range apps {
			if pred(a) {
				found = append(found, a)
			}
		}
		if len(found) > 0 && (i == 0 || len(found) == 1) {
			return found[0], true
		}
	}
	return startApp{}, false
}

// storeApp is the store app with this entry in the Apps folder. It need not be in the Start
// menu: what opens pictures was not, and a "Photos" of OneDrive's there was taken for it,
// so the user was asked about the wrong app, and before that about the file (2026-12-12).
func storeApp(id string) (startApp, bool) {
	for _, a := range startApps() {
		if strings.EqualFold(a.id, id) {
			return a, true
		}
	}
	path := packagedProgram(packageFolder(id), id)
	if path == "" {
		return startApp{}, false
	}
	return startApp{name: UserName(path, fileDescription(path)), id: id, path: path}, true
}

// packageName is the name a store app's package gives it, in lower case, without the
// publisher and a "Windows" in front: "calculator" for
// Microsoft.WindowsCalculator_8wekyb3d8bbwe!App, so an English name finds an app the Start
// menu shows in another language. Part of an entry is not enough: "Settings" opened WSL's
// settings (2026-12-12).
func packageName(id string) string {
	pkg, _, packaged := strings.Cut(id, "!")
	if !packaged {
		return ""
	}
	pkg, _, _ = strings.Cut(pkg, "_")
	name := strings.ToLower(pkg[strings.LastIndex(pkg, ".")+1:])
	if rest := strings.TrimPrefix(name, "windows"); rest != "" {
		name = rest
	}
	return name
}
