package platform

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Programs that run as administrator, and the prompt Windows shows before it starts one.
// The prompt is consent.exe's. By default it is alone on the secure desktop, which no
// program sees; with the user account control set one step lower it is an ordinary-looking
// window, which still takes no input from a program like UCU.

var errAsAdministrator = errors.New("this app runs as administrator: Windows lets UCU neither read its controls nor send it input. " +
	"Use another way, or leave this step to the user")

const askingAdmin = "Windows is asking the user for administrator permission, and only the user can answer"

// Reachable reports why UCU cannot operate a process, or nil. Windows drops what UCU posts
// to a process of a higher integrity level without saying so.
func Reachable(pid int) error {
	own, _ := level(int(windows.GetCurrentProcessId()))
	if l, hidden := level(pid); hidden || l > own {
		return errAsAdministrator
	}
	return nil
}

// level is a process's integrity level (the last part of its label), or 0 when unknown;
// hidden when the process is there but does not let its token be read, as one run as
// administrator by the same user does.
func level(pid int) (l uint32, hidden bool) {
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(p)
	var tok windows.Token
	if err := windows.OpenProcessToken(p, windows.TOKEN_QUERY, &tok); err != nil {
		return 0, errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer tok.Close()
	var n uint32
	_ = windows.GetTokenInformation(tok, windows.TokenIntegrityLevel, nil, 0, &n)
	if n == 0 {
		return 0, false
	}
	buf := make([]byte, n)
	if windows.GetTokenInformation(tok, windows.TokenIntegrityLevel, &buf[0], n, &n) != nil {
		return 0, false
	}
	sid := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&buf[0])).Label.Sid
	if c := sid.SubAuthorityCount(); c > 0 {
		return sid.SubAuthority(uint32(c) - 1), false
	}
	return 0, false
}

// AskingAdmin reports whether the administrator prompt is up: its program runs only then.
func AskingAdmin() bool { return len(consentPIDs()) > 0 }

var consentPIDs = func() map[int]bool { return processesOf("consent.exe") }

// newConsent reports whether an administrator prompt started since before.
func newConsent(before map[int]bool) bool {
	for pid := range consentPIDs() {
		if !before[pid] {
			return true
		}
	}
	return false
}

// AdminHoldsInput is why nothing uses the real mouse and keyboard while the administrator
// prompt is up, or nil. On the ordinary desktop the rest goes on meanwhile.
func AdminHoldsInput() error {
	if !AskingAdmin() {
		return nil
	}
	what := ""
	if names := askedFor(); names != "" {
		what = " to open " + names
	}
	return fmt.Errorf("nothing was sent: the User Account Control prompt is open on the PC, where Windows asks the user for "+
		"administrator permission%s, and only the user can answer. The real mouse and keyboard are theirs until they do: ask them to answer it, "+
		"or act without foreground", what)
}

// LockedOut is what calls answer while ScreenLocked.
func LockedOut() string {
	if AskingAdmin() {
		what := ""
		if names := askedFor(); names != "" {
			what = " to open " + names
		}
		return fmt.Sprintf("Windows is asking the user for administrator permission%s, and only the user can answer; "+
			"ucu cannot see or operate apps until they do: ask them, then try again", what)
	}
	return "the screen is locked; ucu cannot see or operate apps until the user unlocks it"
}
