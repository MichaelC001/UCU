package platform

import (
	"strings"
	"testing"
)

func TestRejectUnsafeURLArgument(t *testing.T) {
	for _, address := range []string{"https://example.test/a\" b", "https://example.test/a\nb"} {
		if _, err := OpenURL(address, "nonexistent-test-browser.exe"); err == nil || !strings.Contains(err.Error(), "percent-encode") {
			t.Errorf("unsafe address passed on: %v", err)
		}
	}
}
