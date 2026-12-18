package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"ucu/internal/fileutil"
)

// shellExecuteInfo is SHELLEXECUTEINFOW.
type shellExecuteInfo struct {
	size       uint32
	mask       uint32
	hwnd       uintptr
	verb       *uint16
	file       *uint16
	parameters *uint16
	directory  *uint16
	show       int32
	instApp    uintptr
	idList     uintptr
	class      *uint16
	keyClass   uintptr
	hotKey     uint32
	iconOrMon  uintptr
	process    windows.Handle
}

const (
	seeMaskClassName      = 0x00000001
	seeMaskNoCloseProcess = 0x00000040
	seeMaskNoAsync        = 0x00000100
	seeMaskFlagNoUI       = 0x00000400
	swShowNoActivate      = 4
	swShowMinNoActive     = 7
)

// asked are the files UCU opened that the administrator prompt is up for: Windows returns
// from opening one only once the user has answered, for up to two minutes on the secure
// desktop and for as long as it takes on the ordinary one (2026-12-12).
var asked struct {
	sync.Mutex
	files []string
}

// askedFor names the programs UCU opened that wait for the administrator prompt.
func askedFor() string {
	asked.Lock()
	defer asked.Unlock()
	var names []string
	for _, f := range asked.files {
		names = append(names, filepath.Base(f))
	}
	return strings.Join(names, ", ")
}

func errAsked(file string) error {
	return fmt.Errorf("%s needs administrator permission: %s. Ask the user to look at the PC; "+
		"if they allow it the app opens, as administrator, and UCU cannot operate it", filepath.Base(file), askingAdmin)
}

// sameAskedFile compares two targets as Windows resolves them, ignoring path
// casing and separator differences so opening the same program twice never
// stacks a second administrator prompt.
func sameAskedFile(a, b string) bool {
	norm := func(s string) string {
		s = strings.TrimSpace(s)
		if filepath.IsAbs(s) {
			s = filepath.Clean(s)
		}
		return s
	}
	return strings.EqualFold(norm(a), norm(b))
}

var (
	shellExec            = shellExecute
	consentCheckInterval = 300 * time.Millisecond
)

// shellOpen opens a file, program or address the way Explorer would, without activating
// what it opens; it returns the started process, or 0 when an existing one took it over.
// The agent is told of an administrator prompt instead of waiting for its answer, and
// opening the program again then shows no second one.
func shellOpen(run command) (int, error) {
	file := run.file
	asked.Lock()
	again := slices.ContainsFunc(asked.files, func(f string) bool { return sameAskedFile(f, file) })
	asked.Unlock()
	if again {
		return 0, errAsked(file)
	}
	beforeConsent := consentPIDs()
	type opened struct {
		pid int
		err error
	}
	done := make(chan opened, 1)
	go func() {
		var o opened
		open := func() { o.pid, o.err = shellExec(run) }
		if run.class != "" {
			inApartment(open) // what opens a store app's class is a COM object
		} else {
			open()
		}
		done <- o
	}()
	for asking := 0; ; {
		select {
		case o := <-done:
			return o.pid, o.err
		case <-time.After(consentCheckInterval):
			if !newConsent(beforeConsent) {
				asking = 0
			} else if asking++; asking > 3 { // not just an app that Windows starts without asking
				asked.Lock()
				if !slices.ContainsFunc(asked.files, func(f string) bool { return sameAskedFile(f, file) }) {
					asked.files = append(asked.files, file)
				}
				asked.Unlock()
				go func() {
					<-done
					asked.Lock()
					defer asked.Unlock()
					asked.files = slices.DeleteFunc(asked.files, func(f string) bool { return sameAskedFile(f, file) })
				}()
				return 0, errAsked(file)
			}
		}
	}
}

func shellExecute(run command) (int, error) {
	file := run.file
	if strings.HasPrefix(file, appsFolder) && openBeside(file) {
		return 0, nil
	}
	info := shellExecuteInfo{mask: seeMaskNoCloseProcess | seeMaskFlagNoUI, file: utf16Ptr(file), show: swShowNoActivate}
	info.size = uint32(unsafe.Sizeof(info))
	if run.params != "" {
		info.parameters = utf16Ptr(run.params)
	}
	if run.minimized {
		info.show = swShowMinNoActive
	}
	if run.class != "" {
		info.class = utf16Ptr(run.class)
		info.mask |= seeMaskClassName | seeMaskNoAsync // the thread that asks ends with the call
	}
	if r, _, err := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return 0, fmt.Errorf("%s needs administrator permission, and the user refused it", filepath.Base(file))
		}
		return 0, fmt.Errorf("could not open %s: %v", file, err)
	}
	if info.process == 0 {
		return 0, nil
	}
	defer windows.CloseHandle(info.process)
	pid, err := windows.GetProcessId(info.process)
	if err != nil {
		return 0, nil
	}
	return int(pid), nil
}

// StoreCommand is the argument that has the ucu program open a store app and end.
const StoreCommand = "open-store-app"

// StoreHelper is set in programs that answer to StoreCommand.
var StoreHelper bool

const appsFolder = `shell:AppsFolder\`

// OpenStoreApp is what that program does.
func OpenStoreApp(entry string) (err error) {
	if !strings.HasPrefix(entry, appsFolder) {
		return errors.New("not a store app")
	}
	inApartment(func() {
		info := shellExecuteInfo{mask: seeMaskFlagNoUI | seeMaskNoAsync, file: utf16Ptr(entry), show: swShowNoActivate}
		info.size = uint32(unsafe.Sizeof(info))
		if r, _, e := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
			err = e
		}
	})
	return err
}

// openBeside opens a store app from a program of its own, and reports whether it did. The
// process whose window the user clicked last may come to the front, and passes that on to
// what it opens: after a click on UCU's banner, Calculator came forward each time
// (2026-12-13). A new process has no such right.
func openBeside(entry string) bool {
	exe, err := fileutil.Executable()
	if err != nil || !StoreHelper {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, StoreCommand, entry)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if err := cmd.Run(); err != nil {
		debugf("opening %s beside: %v", entry, err)
		return false
	}
	return true
}

// FindApp looks up an app by name, program file name or path: a running one first, then
// the programs Windows registers under App Paths, the search path, and the Start menu.
func FindApp(target string) (AppInfo, bool) {
	info, _, ok := findApp(target)
	return info, ok
}

// command is what to open: a program, a Start menu entry or a document, with the class to
// open it by when that is a store app's.
//
// A store app is given a document through its class alone, as Explorer's "Open with" does.
// The interface for opening a file in a store app (IApplicationActivationManager::
// ActivateForFile) refuses the desktop programs among them (0x80270254), and Windows then
// takes the app for damaged and registers it again, ending it wherever it runs: the user's
// Notepad was closed with nine tabs (2026-12-12).
type command struct {
	file, params, class string
	minimized           bool // start it as a button on the taskbar, for LaunchApp to show
}

// program is the app a program file is, and what starts it.
func program(path string) (AppInfo, command, bool) {
	// calc.exe only starts the store's Calculator, and Windows 11 starts the store's Notepad
	// for notepad.exe: asked about under its own name, the user was asked again for the app
	// it started (2026-12-12).
	if a, ok := storeVersion(path); ok {
		return a.info(), command{file: a.open()}, true
	}
	return AppInfo{BundleID: strings.ToLower(filepath.Base(path)), Name: fileDescription(path), Path: path}, command{file: path}, true
}

// storeVersion is the store app a program file belongs to, or the one that starts in its
// place when the file is one of Windows' own or a store app's alias.
func storeVersion(path string) (startApp, bool) {
	lower := strings.ToLower(path)
	exe := filepath.Base(lower)
	stub := under(lower, os.Getenv("SystemRoot")) || under(lower, os.Getenv("LOCALAPPDATA")+`\Microsoft\WindowsApps`)
	if stub && exe == "calc.exe" {
		exe = "calculatorapp.exe"
	}
	for _, a := range startApps() {
		if !strings.Contains(a.id, "!") || a.path == "" {
			continue
		}
		if strings.EqualFold(a.path, path) || stub && strings.ToLower(filepath.Base(a.path)) == exe {
			return a, true
		}
	}
	return startApp{}, false
}

// findApp also gives the command that starts the app, or opens the document in it.
func findApp(target string) (AppInfo, command, bool) {
	t := strings.TrimSpace(target)
	if t == "" {
		return AppInfo{}, command{}, false
	}
	if filepath.IsAbs(t) {
		t = filepath.Clean(t) // with backslashes, which not every program it is handed to does without
		st, err := os.Stat(t)
		switch {
		case err != nil:
			return AppInfo{}, command{}, false
		case st.IsDir() || !strings.EqualFold(filepath.Ext(t), ".exe"):
			return documentApp(t, st.IsDir())
		}
		return program(t)
	}
	if a, ok := runningApp(t); ok {
		return program(a.Path)
	}
	exe := programFile(t)
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		k, err := registry.OpenKey(root, `Software\Microsoft\Windows\CurrentVersion\App Paths\`+exe, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		path, _, err := k.GetStringValue("")
		k.Close()
		if err == nil && path != "" {
			return program(strings.Trim(path, `"`))
		}
	}
	if path, err := exec.LookPath(exe); err == nil {
		if abs, err := filepath.Abs(path); err == nil {
			return program(abs)
		}
	}
	if a, ok := findStartApp(t); ok {
		return a.info(), command{file: a.open()}, true
	}
	return AppInfo{}, command{}, false
}

// runningApp is the running app with this pid, name or program file name.
func runningApp(name string) (App, bool) {
	if pid, err := strconv.Atoi(name); err == nil {
		return AppByPID(pid)
	}
	exe := programFile(name)
	apps, _ := Apps()
	for _, a := range apps {
		if strings.EqualFold(a.Name, name) || a.BundleID == exe {
			return a, true
		}
	}
	return App{}, false
}

// programFile is a name as a program's file name, in lower case.
func programFile(name string) string {
	exe := strings.ToLower(name)
	if !strings.HasSuffix(exe, ".exe") {
		exe += ".exe"
	}
	return exe
}

// URLHandler returns the app that opens url by default.
func URLHandler(url string) (AppInfo, bool) {
	scheme, _, ok := strings.Cut(url, ":")
	if !ok {
		return AppInfo{}, false
	}
	const protocol = 0x1000 // ASSOCF_IS_PROTOCOL
	if id := queryAssociation(scheme, assocAppID, protocol); strings.Contains(id, "!") {
		if a, ok := storeApp(id); ok {
			return a.info(), true
		}
	}
	exe := queryAssociation(scheme, assocExecutable, protocol)
	if !strings.EqualFold(filepath.Ext(exe), ".exe") {
		return AppInfo{}, false
	}
	return FindApp(exe)
}

// LaunchApp starts an app by name, program file or path, or opens a folder or document in
// its app, without activating it. Some programs hand over to another process at once
// (Notepad on Windows 11 starts the store app; a folder opens in the Explorer that runs the
// taskbar), so the app is the process that shows a new window of that program, or brings one
// forward; window tells that window where the process had others. An app already running is
// not started again, as on macOS.
func LaunchApp(target string) (pid int, window uint32, err error) {
	if a, ok := runningApp(strings.TrimSpace(target)); ok {
		return a.PID, 0, nil
	}
	info, run, ok := findApp(target)
	if !ok {
		return 0, 0, fmt.Errorf("no app named %q", target)
	}
	return launch(info, run)
}

// launchWatch holds the pre-launch desktop snapshot and window ownership rules used while
// waiting for a newly started app or opened document to present its window.
type launchWatch struct {
	info     AppInfo
	run      command
	document string
	folderAs string // lowercase Explorer display name when opening a folder
	exe      string
	before   map[hwnd]bool
	front    hwnd
	had      map[int]bool
	frames   map[hwnd]bool
	ran      map[int]bool
}

func newLaunchWatch(info AppInfo, run command) *launchWatch {
	document := ""
	if info.Document != "" && info.Document != info.Path {
		document = filepath.Base(info.Document)
	}
	folderAs := ""
	if run.minimized {
		folderAs = strings.ToLower(shellDisplayName(info.Document))
	}
	before, front := shownWindows(), settledForeground()
	had := map[int]bool{}
	frames := map[hwnd]bool{}
	for h := range before {
		if appWindow(h) {
			had[ownerPID(h)] = true
			frames[h] = h.class() == storeFrame
		}
	}
	exe := filepath.Base(info.Path)
	return &launchWatch{
		info:     info,
		run:      run,
		document: document,
		folderAs: folderAs,
		exe:      exe,
		before:   before,
		front:    front,
		had:      had,
		frames:   frames,
		ran:      processesOf(exe),
	}
}

func (w *launchWatch) matchesDocument(h hwnd) bool {
	if w.run.minimized { // a folder, which Explorer may show under another name, and with "and 1 more tab"
		title := strings.ToLower(h.title())
		return strings.Contains(title, strings.ToLower(w.document)) || w.folderAs != "" && strings.Contains(title, w.folderAs)
	}
	return namesFile(h.title(), filepath.Base(w.info.Document))
}

// belongsToApp reports whether h is a window that belongs to the launched app or document.
// A store app shows in a window of ApplicationFrameHost rather than its own process.
func (w *launchWatch) belongsToApp(h hwnd) bool {
	if h.class() == storeFrame && !w.before[h] || w.info.Document != "" && w.matchesDocument(h) {
		return true
	}
	a := appFor(ownerPID(h), 0)
	return a.BundleID == w.info.BundleID || strings.EqualFold(a.Name, w.info.Name)
}

func (w *launchWatch) finishWindow(h hwnd) (int, uint32, error) {
	if w.run.minimized && h.iconic() {
		if w.front != 0 {
			procAllowSetForegroundWindow.Call(uintptr(w.front.pid()))
		}
		procShowWindow.Call(uintptr(h), swShowNoActivate)
		if user := w.front.rootOwner(); user != 0 && user.exStyle()&wsExTopmost == 0 { // behind what the user works in
			procSetWindowPos.Call(uintptr(h), uintptr(user), 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		}
	}
	if pid := ownerPID(h); !w.had[pid] && w.document == "" {
		return pid, 0, nil
	}
	return ownerPID(h), uint32(h), nil
}

// newProcess returns the PID of a newly spawned process for the target executable, or 0.
func (w *launchWatch) newProcess() int {
	for pid := range processesOf(w.exe) {
		if !w.ran[pid] {
			return pid
		}
	}
	return 0
}

func (w *launchWatch) keepWaiting(start time.Time, stuck bool) bool {
	switch since := time.Since(start); {
	case since < 5*time.Second || stuck && since < 12*time.Second:
		return true
	case since < 8*time.Second: // with none of its processes running nothing is to come: a file whose type has no working app took 8.6 s (2026-12-12)
		return w.document == "" || !strings.EqualFold(filepath.Ext(w.exe), ".exe") || len(processesOf(w.exe)) > 0
	case since < 20*time.Second:
		return w.document != "" && w.newProcess() != 0
	}
	return false
}

// findNewStoreFrame checks newly created ApplicationFrameHost windows for a launched store app.
func (w *launchWatch) findNewStoreFrame() (pid int, stuck bool) {
	for _, h := range storeFrames() {
		if w.frames[h] {
			continue
		}
		if ownerPID(h) == h.pid() {
			stuck = true
		} else if w.document == "" {
			return ownerPID(h), false
		}
	}
	return 0, stuck
}

func (w *launchWatch) scanWindows(behind *launchFront, start time.Time, unnamed *hwnd, came *time.Time) (int, uint32, bool) {
	for _, h := range enumWindows() {
		isNew := !w.before[h] || behind.took(h)
		switch {
		case !appWindow(h):
		case h.class() == storeFrame && ownerPID(h) == h.pid(): // the app is not in it yet
		case w.info.Document == "":
			if isNew && w.belongsToApp(h) {
				pid, win, _ := w.finishWindow(h)
				return pid, win, true
			}
		case w.matchesDocument(h):
			// One that was there has it open already once the app shows no other for it.
			if isNew || w.belongsToApp(h) && time.Since(start) > 1200*time.Millisecond {
				pid, win, _ := w.finishWindow(h)
				return pid, win, true
			}
		case !w.before[h] && w.belongsToApp(h) && *unnamed == 0:
			*unnamed, *came = h, time.Now()
		}
	}
	return 0, 0, false
}

func launch(info AppInfo, run command) (pid int, window uint32, err error) {
	// A document is open once a window names it. Another window of the app may hold what the
	// user has open: Notepad's came back by itself, and its tabs were read to the agent in
	// place of the file's (2026-12-12).
	w := newLaunchWatch(info, run)
	store := strings.HasPrefix(run.file, appsFolder)
	var behind *launchFront
	keepAfter := false
	if store && w.front != 0 {
		var end func()
		behind, end = keepStoreAppBehind(w.front, w.belongsToApp)
		defer end()
	} else {
		// Hand any foreground-activation permission held by UCU back to the user's app so
		// ShellExecuteExW does not pass it on to the launched program (e.g. File Explorer).
		if w.front != 0 {
			procAllowSetForegroundWindow.Call(uintptr(w.front.pid()))
		}
		behind = keepBehind(w.front, w.belongsToApp)
		defer func() {
			if keepAfter {
				// Keep the 5 ms launch watch briefly after restoring a minimized folder window
				// so File Explorer's delayed activation does not slip through before guardFocus.
				time.AfterFunc(400*time.Millisecond, behind.end)
				return
			}
			behind.end()
		}()
	}
	unasked := everyWindow()
	if pid, err = shellOpen(run); err != nil {
		return 0, 0, err
	}
	start := time.Now()
	stuck := false     // a new store app frame without the app in it
	var unnamed hwnd   // a window of the app that came, and does not name the document
	var came time.Time // and when
	for ; w.keepWaiting(start, stuck); time.Sleep(150 * time.Millisecond) {
		stuck = false
		if pid != 0 && !w.had[pid] && w.document == "" && len(appWindows(pid)) > 0 {
			return pid, 0, nil
		}
		// A store app shows in a new frame of ApplicationFrameHost, which names the app's
		// process once its content is in (calc.exe starts the store Calculator).
		if storePID, frameStuck := w.findNewStoreFrame(); storePID != 0 {
			return storePID, 0, nil
		} else {
			stuck = frameStuck
		}
		if info.Document != "" {
			if h := askedWhichApp(unasked); h != 0 {
				closeQuestion(h)
				if now := foregroundWindow(); w.front != 0 && now != w.front {
					forceForeground(w.front)
				}
				return 0, 0, fmt.Errorf("Windows asked which app should open %s, which is the user's choice; the question was closed. "+
					"Ask them to open the file once themselves, or work on it another way", filepath.Base(info.Document))
			}
		}
		if gotPID, gotWin, ok := w.scanWindows(behind, start, &unnamed, &came); ok {
			keepAfter = run.minimized && !store
			return gotPID, gotWin, nil
		}
		if unnamed != 0 && time.Since(came) > 4*time.Second {
			break
		}
	}
	if unnamed != 0 {
		debugf("unnamed window %x class=%s title=%q pid=%d for %s", unnamed, unnamed.class(), unnamed.title(), ownerPID(unnamed), w.document)
		_, _, _ = w.finishWindow(unnamed) // a folder's, still minimized
		return 0, 0, fmt.Errorf("%s was told to open %s, and a window of it came that does not name the file, "+
			"so whether it is open is not known. list_windows tells the titles of its windows", info.Name, filepath.Base(info.Document))
	}
	if stuck {
		// Calculator stayed so, all its threads suspended, however it was started, until
		// someone used this computer's mouse or keyboard; brought forward, it stayed so
		// too (2026-12-12, Windows 11 23H2).
		// The process is left as it is: Windows makes it, and gives whoever asked no handle to
		// it, so nothing tells for certain which one this start made.
		return 0, 0, fmt.Errorf("Windows showed %s's frame but kept the app suspended at its splash screen. It may go on once the user moves the mouse: "+
			"look for its window with list_windows before opening it again", info.Name)
	}
	if w.document != "" {
		if pid := w.newProcess(); pid != 0 {
			return 0, 0, fmt.Errorf("%s (pid %d) started to open %s and has not shown its window yet. "+
				"Opening it again would open it twice: look for its window in a few seconds with list_windows", info.Name, pid, w.document)
		}
		return 0, 0, fmt.Errorf("%s was told to open %s, but showed no window for it", info.Name, w.document)
	}
	if pid != 0 {
		return pid, 0, nil
	}
	return 0, 0, errors.New("the app started but showed no window")
}

const storeFrame = "ApplicationFrameWindow"

// storeFrames lists the frames ApplicationFrameHost shows store apps in.
func storeFrames() []hwnd {
	var out []hwnd
	for _, h := range enumWindows() {
		if appWindow(h) && h.class() == storeFrame {
			out = append(out, h)
		}
	}
	return out
}

// OpenURL opens a URL with an app (empty = the default one) without activating it and
// returns the app's pid, or 0 when it is not known.
func OpenURL(url, app string) (int, error) {
	if strings.ContainsRune(url, '"') || strings.IndexFunc(url, unicode.IsControl) >= 0 {
		return 0, errors.New("URL contains a quote or control character; percent-encode it first")
	}
	run := command{file: url}
	var info AppInfo
	var ok bool
	if app != "" {
		info, ok = FindApp(app)
		if !ok {
			return 0, fmt.Errorf("no app named %q", app)
		}
		run = command{file: info.Path, params: `"` + url + `"`}
	}
	pid, err := shellOpen(run)
	if err != nil {
		return 0, err
	}
	time.Sleep(800 * time.Millisecond)
	if app == "" {
		if pid != 0 && processPath(pid) != "" {
			return pid, nil
		}
		info, ok = URLHandler(url)
		if !ok {
			return 0, nil
		}
	}
	if apps, err := Apps(); err == nil {
		for _, a := range apps {
			if Identity(a.BundleID, a.Path) == Identity(info.BundleID, info.Path) {
				return a.PID, nil
			}
		}
	}
	return 0, nil
}
