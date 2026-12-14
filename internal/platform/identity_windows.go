package platform

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Who an app is, for the user's decisions about it. Its program's file name does not say:
// allowing a test program named weixin.exe also allowed WeChat (2026-12-12), and unrelated
// programs share names such as setup.exe and update.exe. The path alone asks again after
// every update that moves the program to a new folder.

const (
	storeIdentity  = "store:"  // and the package's family name
	signedIdentity = "signed:" // and the signer's name, "/" and the program's file name
)

// Identity is what decisions about an app are kept under: a store app's package family; a
// program with a valid signature by its signer and file name; any other, and what comes
// with Windows, by its path. id is for a Start menu entry that names no program.
func Identity(id, path string) string {
	if path == "" {
		if aumid, _, packaged := strings.Cut(id, "!"); packaged {
			return storeIdentity + strings.ToLower(aumid)
		}
		return strings.ToLower(id)
	}
	st, err := os.Stat(path)
	if err != nil {
		return strings.ToLower(path)
	}
	identities.Lock()
	defer identities.Unlock()
	if known, ok := identities.of[path]; ok && known.size == st.Size() && known.mod.Equal(st.ModTime()) {
		return known.id
	}
	known := identity{st.Size(), st.ModTime(), identify(finalPath(path))}
	identities.of[path] = known
	return known.id
}

type identity struct {
	size int64
	mod  time.Time
	id   string
}

// Checking a signature reads the whole file.
var identities = struct {
	sync.Mutex
	of map[string]identity
}{of: map[string]identity{}}

func identify(path string) string {
	lower := strings.ToLower(path)
	if under(lower, os.Getenv("SystemRoot")) {
		return lower
	}
	if family := packageFamily(path); family != "" {
		return storeIdentity + strings.ToLower(family)
	}
	if by := signer(path); by != "" {
		return signedIdentity + by + "/" + filepath.Base(lower)
	}
	return lower
}

func under(lowerPath, dir string) bool {
	return dir != "" && strings.HasPrefix(lowerPath, strings.ToLower(strings.TrimRight(dir, `\`))+`\`)
}

// finalPath is a file's own path, without the links and short names on the way to it.
func finalPath(path string) string {
	h, err := windows.CreateFile(utf16Ptr(path), 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return path
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err != nil || int(n) >= len(buf) {
		return path
	}
	final := windows.UTF16ToString(buf[:n])
	if share, ok := strings.CutPrefix(final, `\\?\UNC\`); ok {
		return `\\` + share
	}
	return strings.TrimPrefix(final, `\\?\`)
}

var procGetPackagePathByFullName = kernel32.NewProc("GetPackagePathByFullName")

// packageFamily is the family name of the store app a program belongs to, or "". Windows
// confirms the folder is that package's: anyone can make one that looks like it.
func packageFamily(path string) string {
	const folder = `\windowsapps\`
	i := strings.Index(strings.ToLower(path), folder)
	if i < 0 {
		return ""
	}
	root, rest := path[:i+len(folder)], path[i+len(folder):]
	full, _, _ := strings.Cut(rest, `\`)
	parts := strings.Split(full, "_") // name_version_architecture_resource_publisher
	if len(parts) != 5 {
		return ""
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if r, _, _ := procGetPackagePathByFullName.Call(uintptr(unsafe.Pointer(utf16Ptr(full))), uintptr(unsafe.Pointer(&n)),
		uintptr(unsafe.Pointer(&buf[0]))); r != 0 || !strings.EqualFold(windows.UTF16ToString(buf), root+full) {
		return ""
	}
	return parts[0] + "_" + parts[4]
}

var procGetPackagesByPackageFamily = kernel32.NewProc("GetPackagesByPackageFamily")

// packageFolder is where the package of a store app's entry is installed for the user, or "".
func packageFolder(id string) string {
	family, _, _ := strings.Cut(id, "!")
	var count, size uint32
	ask := func(names **uint16, buf *uint16) bool {
		const tooSmall = 122 // ERROR_INSUFFICIENT_BUFFER, the answer to a question for the size
		r, _, _ := procGetPackagesByPackageFamily.Call(uintptr(unsafe.Pointer(utf16Ptr(family))), uintptr(unsafe.Pointer(&count)),
			uintptr(unsafe.Pointer(names)), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(buf)))
		return r == 0 || buf == nil && r == tooSmall
	}
	if !ask(nil, nil) || count == 0 || size == 0 {
		return ""
	}
	names, text := make([]*uint16, count), make([]uint16, size)
	if !ask(&names[0], &text[0]) || count == 0 {
		return ""
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if r, _, _ := procGetPackagePathByFullName.Call(uintptr(unsafe.Pointer(names[0])), uintptr(unsafe.Pointer(&n)),
		uintptr(unsafe.Pointer(&buf[0]))); r != 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

var (
	wintrust                           = windows.NewLazySystemDLL("wintrust.dll")
	procWTHelperProvDataFromStateData  = wintrust.NewProc("WTHelperProvDataFromStateData")
	procWTHelperGetProvSignerFromChain = wintrust.NewProc("WTHelperGetProvSignerFromChain")
	procWTHelperGetProvCertFromChain   = wintrust.NewProc("WTHelperGetProvCertFromChain")
)

// signer is who signed a program, as Windows names the verified publisher, or "" when it
// has no signature of its own that Windows trusts. Nothing is looked up on the network.
func signer(path string) string {
	file := windows.WinTrustFileInfo{FilePath: utf16Ptr(path)}
	file.Size = uint32(unsafe.Sizeof(file))
	data := windows.WinTrustData{
		UIChoice: windows.WTD_UI_NONE, RevocationChecks: windows.WTD_REVOKE_NONE,
		UnionChoice: windows.WTD_CHOICE_FILE, FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file),
		StateAction: windows.WTD_STATEACTION_VERIFY,
		ProvFlags:   windows.WTD_REVOCATION_CHECK_NONE | windows.WTD_CACHE_ONLY_URL_RETRIEVAL,
	}
	data.Size = uint32(unsafe.Sizeof(data))
	verify := func() error {
		return windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	}
	trusted := verify() == nil
	defer func() {
		data.StateAction = windows.WTD_STATEACTION_CLOSE
		_ = verify()
	}()
	if !trusted {
		return ""
	}
	prov, _, _ := procWTHelperProvDataFromStateData.Call(uintptr(data.StateData))
	if prov == 0 {
		return ""
	}
	first, _, _ := procWTHelperGetProvSignerFromChain.Call(prov, 0, 0, 0)
	if first == 0 {
		return ""
	}
	var cert *struct { // CRYPT_PROVIDER_CERT
		size    uint32
		context *windows.CertContext
	}
	r, _, _ := procWTHelperGetProvCertFromChain.Call(first, 0)
	*(*uintptr)(unsafe.Pointer(&cert)) = r
	if cert == nil || cert.context == nil {
		return ""
	}
	var name [256]uint16
	windows.CertGetNameString(cert.context, windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, nil, &name[0], uint32(len(name)))
	return windows.UTF16ToString(name[:])
}

// identified is the app an identity stands for, as far as it is still on this PC.
func identified(id string) (AppInfo, bool) {
	is := func(info AppInfo) bool { return Identity(info.BundleID, info.Path) == id }
	if family, ok := strings.CutPrefix(id, storeIdentity); ok {
		for _, a := range startApps() {
			if aumid, _, packaged := strings.Cut(a.id, "!"); packaged && strings.EqualFold(aumid, family) {
				return a.info(), true
			}
		}
		return AppInfo{}, false
	}
	signed, ok := strings.CutPrefix(id, signedIdentity)
	if !ok {
		if _, err := os.Stat(id); err != nil {
			return AppInfo{}, false
		}
		info, _, _ := program(id)
		return info, true
	}
	exe := signed[strings.LastIndex(signed, "/")+1:]
	if info, ok := FindApp(exe); ok && is(info) {
		return info, true
	}
	for _, a := range startApps() {
		if strings.EqualFold(filepath.Base(a.path), exe) && is(a.info()) {
			return a.info(), true
		}
	}
	return AppInfo{}, false
}

// AppNameForIdentity names the app an identity stands for.
func AppNameForIdentity(id string) string {
	if info, ok := identified(id); ok {
		return UserName(info.Path, info.Name)
	}
	if i := strings.LastIndexAny(id, `/\`); i >= 0 {
		return strings.TrimSuffix(id[i+1:], ".exe")
	}
	return strings.TrimPrefix(id, storeIdentity)
}

var userNames sync.Map // program path -> name

// UserName is what the user calls a program: its name in the Start menu, in the system's
// language ("微信"), where its version information has another (name: "Weixin").
func UserName(path, name string) string {
	if path == "" {
		return name
	}
	if known, ok := userNames.Load(path); ok {
		return known.(string)
	}
	called := ""
	for _, a := range startApps() {
		// An entry with arguments is something the program opens: IDLE is pythonw.exe.
		if a.arguments || !strings.EqualFold(a.path, path) {
			continue
		}
		if called != "" && called != a.name {
			called = ""
			break
		}
		called = a.name
	}
	if called == "" {
		called = name
	}
	userNames.Store(path, called)
	return called
}

// programNames are the names the system has for a program: the Start menu's, and the
// description in its version information, not the product name, which its helpers share.
func programNames(path string) []string {
	return []string{UserName(path, fileDescription(path)), fileDescription(path)}
}
