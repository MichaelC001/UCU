package platform

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSameAskedFile(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{`C:\Windows\regedit.exe`, `c:\windows\REGEDIT.EXE`, true},
		{`C:\Windows\System32\..\regedit.exe`, `C:/Windows/regedit.exe`, true},
		{`shell:AppsFolder\Foo!App`, `SHELL:APPSFOLDER\foo!app`, true},
		{`C:\Windows\regedit.exe`, `C:\Windows\notepad.exe`, false},
	}
	for _, tc := range cases {
		if got := sameAskedFile(tc.a, tc.b); got != tc.want {
			t.Errorf("sameAskedFile(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestAdminPromptDedupAndMessages(t *testing.T) {
	origConsent := consentPIDs
	origExec := shellExec
	origInterval := consentCheckInterval
	t.Cleanup(func() {
		consentPIDs = origConsent
		shellExec = origExec
		consentCheckInterval = origInterval
		asked.Lock()
		asked.files = nil
		asked.Unlock()
	})
	consentCheckInterval = 10 * time.Millisecond

	var consentMu sync.Mutex
	consents := map[int]bool{}
	consentPIDs = func() map[int]bool {
		consentMu.Lock()
		defer consentMu.Unlock()
		out := make(map[int]bool, len(consents))
		for k, v := range consents {
			out[k] = v
		}
		return out
	}

	releaseAdmin := make(chan struct{})
	var execCalls atomic.Int32
	shellExec = func(run command) (int, error) {
		execCalls.Add(1)
		if strings.EqualFold(run.file, `C:\Windows\regedit.exe`) {
			consentMu.Lock()
			consents[4242] = true
			consentMu.Unlock()
			<-releaseAdmin
			consentMu.Lock()
			delete(consents, 4242)
			consentMu.Unlock()
			return 0, nil
		}
		// A slow non-admin program started while another UAC prompt is open.
		time.Sleep(80 * time.Millisecond)
		return 7777, nil
	}

	// First call opens regedit.exe and returns errAsked once consent.exe stays up.
	if _, err := shellOpen(command{file: `C:\Windows\regedit.exe`}); err == nil || !strings.Contains(err.Error(), "regedit.exe") {
		t.Fatalf("first shellOpen: got %v, want admin prompt error for regedit.exe", err)
	}
	if got := execCalls.Load(); got != 1 {
		t.Fatalf("execCalls after first open = %d, want 1", got)
	}

	// Second call with different casing and slashes must NOT stack a second prompt.
	if _, err := shellOpen(command{file: `c:/windows/REGEDIT.EXE`}); err == nil || !strings.Contains(err.Error(), "REGEDIT.EXE") {
		t.Fatalf("second shellOpen: got %v, want deduplicated admin prompt error", err)
	}
	if got := execCalls.Load(); got != 1 {
		t.Fatalf("second shellOpen invoked shellExec (%d calls), would stack a second UAC prompt", got)
	}

	// Foreground input refusal and LockedOut both name the waiting program.
	if err := AdminHoldsInput(); err == nil || !strings.Contains(err.Error(), "User Account Control") || !strings.Contains(err.Error(), "regedit.exe") {
		t.Errorf("AdminHoldsInput() = %v, want User Account Control prompt naming regedit.exe", err)
	}
	if msg := LockedOut(); !strings.Contains(msg, "administrator permission") || !strings.Contains(msg, "regedit.exe") {
		t.Errorf("LockedOut() = %q, want administrator permission naming regedit.exe", msg)
	}

	// A slow non-admin app must not be misclassified because of the existing consent.exe.
	pid, err := shellOpen(command{file: `C:\Windows\notepad.exe`})
	if err != nil || pid != 7777 {
		t.Errorf("slow non-admin shellOpen while another UAC is up: pid=%d err=%v, want 7777 nil", pid, err)
	}

	// Once the user answers the prompt, asked.files clears and AdminHoldsInput returns nil.
	close(releaseAdmin)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if AdminHoldsInput() == nil && askedFor() == "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := AdminHoldsInput(); err != nil {
		t.Errorf("AdminHoldsInput() after UAC answered = %v, want nil", err)
	}
	if got := askedFor(); got != "" {
		t.Errorf("askedFor() after UAC answered = %q, want empty", got)
	}
}
