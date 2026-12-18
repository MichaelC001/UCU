package engine

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"ucu/internal/platform"
)

func runningExeCount(exe string) (pids []int) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), exe) {
			pids = append(pids, int(e.ProcessID))
		}
	}
	return pids
}

// Reading a running windowless process by pid must report "has no window" promptly on
// Windows without launching a second copy of the executable or waiting 10 seconds.
func TestWindowlessPIDDoesNotRelaunch(t *testing.T) {
	e, _ := testEngine(t)

	cmd := exec.Command("ping.exe", "-n", "30", "127.0.0.1")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start windowless ping.exe: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	pid := cmd.Process.Pid
	before := runningExeCount("ping.exe")

	raw, _ := json.Marshal(map[string]any{"app": fmt.Sprint(pid), "screenshot": false})
	start := time.Now()
	r := e.Call("test", "test", "get_app_state", raw)
	took := time.Since(start)
	t.Logf("get_app_state(ping pid=%d) in %v: isError=%v text=%q", pid, took, r.IsError, r.Text)

	if !r.IsError || !strings.Contains(r.Text, "has no window") {
		t.Errorf("expected 'has no window' error, got isError=%v text=%q", r.IsError, r.Text)
	}
	if took > 2*time.Second {
		t.Errorf("reading a windowless pid took %v (want < 2s)", took)
	}
	if after := runningExeCount("ping.exe"); len(after) > len(before) {
		t.Errorf("ping.exe count grew from %d (%v) to %d (%v): UCU relaunched it", len(before), before, len(after), after)
	}

	// Also check a real Windows service process if one is queryable from this account.
	svchosts := runningExeCount("svchost.exe")
	testedService := false
	for _, spid := range svchosts {
		if _, ok := platform.AppByPID(spid); !ok {
			continue
		}
		testedService = true
		raw, _ := json.Marshal(map[string]any{"app": fmt.Sprint(spid), "screenshot": false})
		start := time.Now()
		r := e.Call("test", "test", "get_app_state", raw)
		took := time.Since(start)
		t.Logf("get_app_state(svchost pid=%d) in %v: isError=%v text=%q", spid, took, r.IsError, r.Text)
		if !r.IsError || !strings.Contains(r.Text, "has no window") {
			t.Errorf("svchost pid=%d: expected 'has no window' error, got isError=%v text=%q", spid, r.IsError, r.Text)
		}
		if took > 2*time.Second {
			t.Errorf("reading service pid=%d took %v (want < 2s)", spid, took)
		}
		break
	}
	if !testedService {
		t.Log("no svchost.exe process was readable via AppByPID under this account")
	}
}
