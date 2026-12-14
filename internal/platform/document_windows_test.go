package platform

import (
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// UCU opened a text file, and Windows registered Notepad again, for which it ended the one
// the user had open with nine tabs (2026-12-12). Two pictures are opened one after the other
// in Paint, and in the app open_app uses for them, left alone when they run already: what
// showed the first keeps running, and Windows registers no app again.
func TestDocumentsLeaveStoreAppsRunning(t *testing.T) {
	for _, ext := range []string{".txt", ".png", ".jpg", ".pdf"} {
		class := documentClass(ext)
		t.Logf("%s opens by %q, of %q, program %q", ext, class, storeAppOf(class), association(ext, assocExecutable))
	}
	debugging = true
	defer func() { debugging = false }()
	tried := 0
	try := func(with func(path string) (AppInfo, command, bool)) {
		info, run, ok := with(newPicture(t, "ucu one.png"))
		if !ok {
			t.Errorf("nothing opens a picture: %+v", info)
			return
		}
		if strings.EqualFold(info.Path, info.Document) {
			t.Errorf("the user would be asked about the file, not an app: %+v", info)
		}
		if a, running := runningApp(info.Name); running {
			t.Logf("%s is open already (pid %d) and left alone", info.Name, a.PID)
			return
		}
		tried++
		t.Run(info.Name, func(t *testing.T) {
			t.Logf("by class %q, file %q, of %+v", run.class, run.file, info)
			closeAfter(t, info)
			front := foregroundWindow()
			stopWatch := make(chan struct{})
			doneWatch := make(chan struct{})
			var awayMax time.Duration
			var awayCount int
			go func() {
				defer close(doneWatch)
				var awayAt time.Time
				for {
					select {
					case <-stopWatch:
						if !awayAt.IsZero() {
							if d := time.Since(awayAt); d > awayMax {
								awayMax = d
							}
						}
						return
					default:
					}
					now := foregroundWindow()
					if front != 0 && now.rootOwner() != front.rootOwner() {
						if awayAt.IsZero() {
							awayAt = time.Now()
							awayCount++
							t.Logf("front left %x(%s) -> %x(%s %q)", front, front.class(), now, now.class(), now.title())
						}
					} else if !awayAt.IsZero() {
						d := time.Since(awayAt)
						t.Logf("front returned after %v", d)
						if d > awayMax {
							awayMax = d
						}
						awayAt = time.Time{}
					}
					time.Sleep(2 * time.Millisecond)
				}
			}()
			start := time.Now()
			first := openPicture(t, with, "ucu one.png")
			openPicture(t, with, "ucu two.png")
			close(stopWatch)
			<-doneWatch
			if awayMax > 100*time.Millisecond {
				t.Errorf("user window left the front %d time(s), longest %v", awayCount, awayMax)
			}
			time.Sleep(3 * time.Second) // it came 0.1 s after the call, and took 2.8 s
			if first != 0 {
				if e, _ := windows.WaitForSingleObject(first, 0); e != uint32(windows.WAIT_TIMEOUT) {
					t.Error("the app that showed the first picture was ended")
				}
			}
			if again := registeredAgain(t, start); again != "" {
				t.Errorf("Windows registered an app again:\n%s", again)
			}
		})
	}
	for _, class := range classesOffered(t, ".png") {
		if app, ok := findStartApp(storeAppOf(class)); ok && strings.HasPrefix(app.id, "Microsoft.Paint_") {
			try(func(path string) (AppInfo, command, bool) {
				info := app.info()
				info.Document = path
				return info, command{file: path, class: class}, true
			})
			break
		}
	}
	try(func(path string) (AppInfo, command, bool) { return documentApp(path, false) })
	if tried == 0 {
		t.Skip("what opens a picture runs already")
	}
}

// "ucu extension" shows the extension's folder, and each time left an explorer.exe of 80 MB
// behind (2026-12-12).
func TestShowInFolderLeavesNoProcess(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "ucu shown", "ucu folder")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	front, ran := foregroundWindow(), len(processesOf("explorer.exe"))
	for range 2 {
		ShowInFolder(folder)
		var shown hwnd
		for end := time.Now().Add(10 * time.Second); shown == 0 && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			for _, h := range enumWindows() {
				if h.class() == "CabinetWClass" && strings.Contains(h.title(), "ucu shown") {
					shown = h
				}
			}
		}
		if shown == 0 {
			t.Fatal("no window shows the folder")
		}
		if now := foregroundWindow(); now != front {
			t.Errorf("%s %q is in front now", now.class(), now.title())
		}
		time.Sleep(time.Second)
		selected := false
		if snap, err := AXSnapshot(shown.pid(), uint32(shown), 2000, 0, 0); err == nil {
			for _, n := range snap.Nodes {
				selected = selected || n.Selected && n.Label == "ucu folder"
			}
		}
		if !selected {
			t.Error("the folder is not selected")
		}
		postMessage(shown, wmClose, 0, 0)
		time.Sleep(2 * time.Second)
	}
	if now := len(processesOf("explorer.exe")); now != ran {
		t.Errorf("%d explorer.exe run now, %d before", now, ran)
	}
}

func newPicture(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, image.NewGray(image.Rect(0, 0, 200, 200))); err != nil {
		t.Fatal(err)
	}
	return path
}

// openPicture opens a new picture, and returns the process that shows it.
func openPicture(t *testing.T, with func(path string) (AppInfo, command, bool), name string) windows.Handle {
	t.Helper()
	info, run, _ := with(newPicture(t, name))
	start := time.Now()
	pid, window, err := launch(info, run)
	t.Logf("%s: pid %d, window %d %q, %v, %v", name, pid, window, hwnd(window).title(), time.Since(start), err)
	if err != nil {
		t.Error(err)
		return 0
	}
	p, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Error(err)
		return 0
	}
	t.Cleanup(func() { windows.CloseHandle(p) })
	return p
}

// closeAfter closes what the test opened in an app: the windows that name its pictures, and
// the processes started since.
func closeAfter(t *testing.T, app AppInfo) {
	t.TempDir() // asked for first, the folder of the pictures goes last
	program := filepath.Base(app.Path)
	ran := processesOf(program)
	t.Cleanup(func() {
		for _, h := range enumWindows() {
			if namesFile(h.title(), "ucu one.png") || namesFile(h.title(), "ucu two.png") {
				postMessage(h, wmClose, 0, 0)
			}
		}
		time.Sleep(2 * time.Second)
		for pid := range processesOf(program) {
			if ran[pid] {
				continue
			}
			if p, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid)); err == nil {
				t.Logf("%s, process %d, stayed and was ended", app.Name, pid)
				_ = windows.TerminateProcess(p, 1)
				windows.CloseHandle(p)
			}
		}
		time.Sleep(time.Second)
	})
}

// classesOffered are the classes that registered for an extension.
func classesOffered(t *testing.T, ext string) []string {
	k, err := registry.OpenKey(registry.CLASSES_ROOT, ext+`\OpenWithProgids`, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	names, err := k.ReadValueNames(0)
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// registeredAgain is what Windows logged since start about deploying apps (event 603, the
// start of one), which opening a document is no reason for. Looked through for the name of
// the repair, as Event Viewer shows it, the raw log passed two repairs of Paint (2026-12-12).
func registeredAgain(t *testing.T, start time.Time) string {
	t.Helper()
	out, err := exec.Command("wevtutil", "qe", "Microsoft-Windows-AppXDeploymentServer/Operational", "/rd:true", "/c:20", "/f:xml",
		"/q:*[System[(EventID=603) and TimeCreated[@SystemTime>='"+start.UTC().Format("2006-01-02T15:04:05.000Z")+"']]]").CombinedOutput()
	if err != nil {
		t.Errorf("reading Windows' log of app deployments: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}
