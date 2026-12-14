package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Decisions about a signed program hold wherever an update puts it, and only for it: not
// under another file name, and not for a file that carries the signature but was changed.
func TestIdentityOfSignedProgram(t *testing.T) {
	var edge string
	for _, dir := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		if p := filepath.Join(os.Getenv(dir), `Microsoft\Edge\Application\msedge.exe`); edge == "" {
			if _, err := os.Stat(p); err == nil {
				edge = p
			}
		}
	}
	program, err := os.ReadFile(edge)
	if err != nil {
		t.Skip("no Edge to copy")
	}
	put := func(name string, b []byte) string {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, b, 0o755); err != nil {
			t.Fatal(err)
		}
		return Identity("", path)
	}
	id := Identity("", edge)
	if id != signedIdentity+"Microsoft Corporation/msedge.exe" {
		t.Errorf("Edge is %q", id)
	}
	if got := put("msedge.exe", program); got != id {
		t.Errorf("Edge in another folder is %q, not %q", got, id)
	}
	if got := put("other.exe", program); got == id {
		t.Errorf("a program of another name is %q too", got)
	}
	program[len(program)/2] ^= 1
	if got := put("msedge.exe", program); strings.HasPrefix(got, signedIdentity) {
		t.Errorf("a changed file passes as %q", got)
	}
}
