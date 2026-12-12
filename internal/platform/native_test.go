//go:build darwin

package platform

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// A child that waits a moment: this test binary itself, since the system's own programs
// do not show their environment to others.
func TestHelperWait(t *testing.T) {
	if os.Getenv("UCU_TEST_HELPER") == "1" {
		time.Sleep(5 * time.Second)
	}
}

// An environment line that is not UTF-8 is left out; it used to raise an exception that
// ended the daemon.
func TestProcessChainSkipsUndecodableEnvironment(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperWait$")
	cmd.Env = append(os.Environ(), "UCU_TEST_HELPER=1", "UCU_TEST_BAD=\xff\xfe", "UCU_TEST_GOOD=yes")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	chain := ProcessChain(cmd.Process.Pid)
	if len(chain) == 0 || chain[0].PID != cmd.Process.Pid {
		t.Fatalf("chain %+v", chain)
	}
	if chain[0].Env["UCU_TEST_GOOD"] != "yes" {
		t.Errorf("env %v", chain[0].Env)
	}
}
