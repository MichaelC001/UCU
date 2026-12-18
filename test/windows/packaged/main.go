//go:build windows

// Packaged checks UCU as a packaged app starts it, one from the Microsoft Store or an MSIX
// file (Codex's app): Windows keeps apart what such an app and all it starts write under
// AppData and in the registry, and refuses them sockets there. It runs itself as part of an
// installed package and compares what both sides see.
//
//	packaged.exe [-package Microsoft.WindowsNotepad] [-ucu ucu.exe]
//
// It stops UCU and starts it again from either side. To try a real app's own child process,
// run "packaged.exe inside <folder>" from that app's terminal while the other one waits with
// -wait.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	probeKey = `Software\ucu-packaged-probe`
	finished = "report.json"
)

// report is what the side inside the package saw.
type report struct {
	Package  string            // "" when it is not part of one
	Connect  map[string]string // by folder: "" or the error
	Wrote    map[string]string
	Commands []run
}

type run struct {
	Name, Out string
	Code      int
	Took      time.Duration
}

// plan is what the side inside is to do.
type plan struct {
	Folders  map[string]string
	UCU      string
	Commands []command
}

type command struct {
	Name string
	Home string // UCU_HOME, "" for the usual folder
	Args []string
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "inside" {
		inside(os.Args[2])
		return
	}
	pkg := flag.String("package", "Microsoft.WindowsNotepad", "an installed packaged app, by name")
	ucu := flag.String("ucu", filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "UCU", "bin", "ucu.exe"), "the ucu.exe to check")
	wait := flag.Bool("wait", false, "wait for the other side to be started by hand")
	flag.Parse()
	if name := packageOf(windows.CurrentProcess()); name != "" {
		fail("this side must not be part of a package, and is of %s", name)
	}
	home, _ := windows.KnownFolderPath(windows.FOLDERID_Profile, 0)
	dir := filepath.Join(home, ".ucu-packaged")
	must(os.RemoveAll(dir))
	must(os.MkdirAll(dir, 0o700))
	defer os.RemoveAll(dir)
	folders := map[string]string{
		"AppData Roaming": filepath.Join(os.Getenv("APPDATA"), "ucu-probe"),
		"AppData Local":   filepath.Join(os.Getenv("LOCALAPPDATA"), "ucu-probe"),
		"AppData Temp":    filepath.Join(os.Getenv("LOCALAPPDATA"), "Temp", "ucu-probe"),
		"user's folder":   filepath.Join(home, ".ucu-probe"),
	}
	for _, f := range folders {
		must(os.RemoveAll(f))
		must(os.MkdirAll(f, 0o700))
		defer os.RemoveAll(f)
		ln, err := net.Listen("unix", filepath.Join(f, "s"))
		must(err)
		defer ln.Close()
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				c.Close()
			}
		}()
	}
	_ = registry.DeleteKey(registry.CURRENT_USER, probeKey)
	defer registry.DeleteKey(registry.CURRENT_USER, probeKey)

	old := filepath.Join(os.Getenv("APPDATA"), "ucu-packaged") // where UCU kept its data before
	must(os.RemoveAll(old))
	defer os.RemoveAll(old)
	list := []string{"call", "list_apps", "{}"}

	fmt.Println("1. what the package is kept from")
	appDataBlocked := false
	ask(dir, *pkg, *wait, plan{Folders: folders}, func(r report) {
		check("the other side is part of a package", r.Package != "", r.Package)
		for name, f := range folders {
			_, err := os.Stat(filepath.Join(f, "made-inside"))
			fmt.Printf("   %-16s connect: %-40s a file made there is %s\n", name, orOK(r.Connect[name]), map[bool]string{true: "seen", false: "NOT seen"}[err == nil])
		}
		_, err := registry.OpenKey(registry.CURRENT_USER, probeKey, registry.QUERY_VALUE)
		fmt.Printf("   %-16s what is written there is %s\n", "registry", map[bool]string{true: "seen", false: "NOT seen"}[err == nil])
		check("the user's folder works", r.Connect["user's folder"] == "", "")
		appDataBlocked = r.Connect["AppData Roaming"] != ""
	})

	fmt.Println("2. UCU's data under AppData, its daemon started outside: the package is told why it cannot connect")
	if !appDataBlocked {
		fmt.Println("   skip AppData Roaming is not blocked for this package (test with -package OpenAI.Codex)")
	} else {
		outside(*ucu, old, list...)
		ask(dir, *pkg, *wait, plan{UCU: *ucu, Commands: []command{{Name: "list_apps", Home: old, Args: list}}}, func(r report) {
			c := r.Commands[0]
			check("the error says so", c.Code != 0 && strings.Contains(c.Out, "does not let this program connect"), fmt.Sprintf("%s: %s", c.Took.Round(time.Millisecond), c.Out))
		})
		outside(*ucu, old, "stop")
	}

	fmt.Println("3. the package starts UCU")
	outside(*ucu, "", "stop")
	var first string
	ask(dir, *pkg, *wait, plan{UCU: *ucu, Commands: []command{{Name: "list_apps", Args: list}}}, func(r report) {
		c := r.Commands[0]
		check("list_apps from the package", c.Code == 0, fmt.Sprintf("%s: %s", c.Took.Round(time.Millisecond), c.Out))
		first = daemon(home)
	})
	out, err := outside(*ucu, "", list...)
	check("list_apps outside", err == nil, out)
	check("both by one daemon", first != "" && first == daemon(home), first+" / "+daemon(home))

	fmt.Println("4. UCU started outside, then used from the package")
	outside(*ucu, "", "stop")
	outside(*ucu, "", list...)
	first = daemon(home)
	ask(dir, *pkg, *wait, plan{UCU: *ucu, Commands: []command{{Name: "list_apps", Args: list}}}, func(r report) {
		check("list_apps from the package", r.Commands[0].Code == 0, r.Commands[0].Out)
		check("both by one daemon", first == daemon(home), first+" / "+daemon(home))
	})
	if failed {
		os.Exit(1)
	}
}

// daemon tells which process runs UCU, from its lock file, and checks that it belongs to no
// package and that the browsers find the extension's host.
func daemon(home string) string {
	b, err := os.ReadFile(filepath.Join(home, ".ucu", "ucu.lock"))
	if err != nil {
		check("the daemon runs", false, "reading ucu.lock: "+err.Error())
		return ""
	}
	pid := strings.TrimSpace(string(b))
	var n uint32
	fmt.Sscan(pid, &n)
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, n)
	if err != nil {
		check("the daemon runs", false, pid+": "+err.Error())
		return ""
	}
	defer windows.CloseHandle(h)
	name := packageOf(h)
	check("the daemon belongs to no package", name == "", name)
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Google\Chrome\NativeMessagingHosts\com.infinite_explorations.ucu.browser`, registry.QUERY_VALUE)
	check("Chrome finds the extension's host", err == nil, "")
	k.Close()
	return pid
}

// ask has a process of the package carry out p and hands its report to f.
func ask(dir, pkg string, wait bool, p plan, f func(report)) {
	b, _ := json.Marshal(p)
	must(os.WriteFile(filepath.Join(dir, "plan.json"), b, 0o600))
	_ = os.Remove(filepath.Join(dir, finished))
	exe, err := os.Executable()
	must(err)
	if wait {
		fmt.Printf("   now run in the app's terminal: & '%s' inside '%s'\n", exe, dir)
	} else {
		script := fmt.Sprintf(`$ErrorActionPreference='Stop'; $p = @(Get-AppxPackage '%s*')[0]; if (!$p) { throw 'not installed' }
$id = @((Get-AppxPackageManifest $p).Package.Applications.Application)[0].Id
Invoke-CommandInDesktopPackage -PackageFamilyName $p.PackageFamilyName -AppId $id -PreventBreakaway -Command '%s' -Args 'inside "%s"'`, pkg, exe, dir)
		cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`), "-NoProfile", "-Command", script)
		if out, err := cmd.CombinedOutput(); err != nil {
			fail("starting a process in %s: %v\n%s", pkg, err, out)
		}
	}
	limit := 90 * time.Second
	if wait {
		limit = 10 * time.Minute
	}
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if b, err := os.ReadFile(filepath.Join(dir, finished)); err == nil {
			var r report
			must(json.Unmarshal(b, &r))
			f(r)
			return
		}
	}
	fail("the side inside the package did not report")
}

func inside(dir string) {
	b, err := os.ReadFile(filepath.Join(dir, "plan.json"))
	must(err)
	var p plan
	must(json.Unmarshal(b, &p))
	r := report{Package: packageOf(windows.CurrentProcess()), Connect: map[string]string{}, Wrote: map[string]string{}}
	for name, f := range p.Folders {
		c, err := net.DialTimeout("unix", filepath.Join(f, "s"), time.Second)
		if err == nil {
			c.Close()
		}
		r.Connect[name] = text(err)
		r.Wrote[name] = text(os.WriteFile(filepath.Join(f, "made-inside"), nil, 0o600))
	}
	if len(p.Folders) > 0 {
		if k, _, err := registry.CreateKey(registry.CURRENT_USER, probeKey, registry.SET_VALUE); err == nil {
			_ = k.SetStringValue("", "inside")
			k.Close()
		}
	}
	for _, c := range p.Commands {
		start := time.Now()
		cmd := exec.Command(p.UCU, c.Args...)
		cmd.Env = os.Environ()
		if c.Home != "" {
			cmd.Env = append(cmd.Env, "UCU_HOME="+c.Home)
		}
		out, _ := cmd.CombinedOutput()
		r.Commands = append(r.Commands, run{c.Name, short(string(out)), cmd.ProcessState.ExitCode(), time.Since(start)})
	}
	b, _ = json.Marshal(r)
	must(os.WriteFile(filepath.Join(dir, finished+".new"), b, 0o600))
	must(os.Rename(filepath.Join(dir, finished+".new"), filepath.Join(dir, finished)))
}

func outside(ucu, home string, args ...string) (string, error) {
	cmd := exec.Command(ucu, args...)
	cmd.Env = os.Environ()
	if home != "" {
		cmd.Env = append(cmd.Env, "UCU_HOME="+home)
	}
	out, err := cmd.CombinedOutput()
	return short(string(out)), err
}

var getPackageFullName = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetPackageFullName")

// packageOf is the package a process belongs to, "" for none.
func packageOf(h windows.Handle) string {
	var name [256]uint16
	n := uint32(len(name))
	if code, _, _ := getPackageFullName.Call(uintptr(h), uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&name[0]))); code != 0 {
		return ""
	}
	return windows.UTF16ToString(name[:])
}

var failed bool

func check(what string, ok bool, detail string) {
	mark := "ok  "
	if !ok {
		mark, failed = "FAIL", true
	}
	fmt.Printf("   %s %s  %s\n", mark, what, detail)
}

func short(s string) string {
	if s = strings.Join(strings.Fields(s), " "); len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

func text(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func orOK(s string) string {
	if s == "" {
		return "ok"
	}
	if i := strings.LastIndex(s, ": "); i >= 0 {
		s = s[i+2:]
	}
	return s
}

func must(err error) {
	if err != nil {
		fail("%v", err)
	}
}

func fail(format string, args ...any) {
	fmt.Printf("FAIL "+format+"\n", args...)
	os.Exit(1)
}
