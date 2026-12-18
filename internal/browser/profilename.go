package browser

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
)

// profileName is the name the user gave the browser profile, in dataDir, whose UCU extension
// keeps instance ("工作", "个人"), "" when it is not found. No browser tells an extension its
// profile, so the profile is the one whose folder holds the instance: the extension keeps it in
// IndexedDB, which Chrome 154 stores as SQLite, the string as it is (2026-12-18). The names are
// in the data folder's Local State.
func profileName(dataDir, instance string) string {
	if dataDir == "" || instance == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "Local State"))
	if err != nil {
		return ""
	}
	var state struct {
		Profile struct {
			InfoCache map[string]struct {
				Name string `json:"name"`
			} `json:"info_cache"`
		} `json:"profile"`
	}
	if json.Unmarshal(raw, &state) != nil {
		return ""
	}
	for dir, info := range state.Profile.InfoCache {
		if info.Name != "" && keeps(filepath.Join(dataDir, dir, "IndexedDB"), instance) {
			return info.Name
		}
	}
	return ""
}

// keeps is whether a file of the UCU extension's IndexedDB in folder holds text.
func keeps(folder, text string) bool {
	stores, _ := filepath.Glob(filepath.Join(folder, "chrome-extension_"+ExtensionID+"_*"))
	for _, store := range stores {
		found := false
		_ = filepath.WalkDir(store, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || found {
				return nil
			}
			if b, err := os.ReadFile(path); err == nil && bytes.Contains(b, []byte(text)) {
				found = true
			}
			return nil
		})
		if found {
			return true
		}
	}
	return false
}
