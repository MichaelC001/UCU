package identity

import "testing"

// The ID Chrome showed for the extension loaded with UCU's key.
func TestExtensionIDMatchesChrome(t *testing.T) {
	if ExtensionID != "fbbgibojgolanonekplcolgaacgnlkom" {
		t.Fatalf("extension ID %s", ExtensionID)
	}
}
