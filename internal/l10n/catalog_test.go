package l10n

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The texts the code asks for: l10n.T("…") and l10n.F("…") in Go, NSLocalizedString(@"…", …)
// in Objective-C. Each must be one literal, so this finds it.
var calls = regexp.MustCompile(`(?:l10n\.[TF]\(|NSLocalizedString\(@)("(?:[^"\\]|\\.)*")`)

// The format verbs a translation must keep, as a sorted list: "%[1]s", "%@", "%lld" …
var verbs = regexp.MustCompile(`%(?:\[\d+\])?[-+# 0]*\d*(?:\.\d+)?(?:hh|h|ll|l|q|z|t|j)?[a-zA-Z@]|%\d+\$[@a-z]+`)

func sources(t *testing.T) map[string]string {
	keys := map[string]string{} // text -> where it is asked for
	root := filepath.Join("..", "..")
	for _, dir := range []string{"cmd", "internal"} {
		filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(path, "_test.go") ||
				!(strings.HasSuffix(path, ".go") || strings.HasSuffix(path, ".m")) {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, m := range calls.FindAllStringSubmatch(string(b), -1) {
				k, err := strconv.Unquote(m[1])
				if err != nil {
					t.Errorf("%s: %s: %v", path, m[1], err)
					continue
				}
				keys[k] = path
			}
			return nil
		})
	}
	return keys
}

func formats(s string) []string {
	v := verbs.FindAllString(s, -1)
	slices.Sort(v)
	return v
}

// TestCatalogs checks each language's Localizable.strings against the code: every text
// translated, with the same format verbs, and nothing left over. Adding a language is
// adding its file; this test lists what it still lacks.
func TestCatalogs(t *testing.T) {
	keys := sources(t)
	if len(keys) == 0 {
		t.Fatal("no texts found in the code")
	}
	files, _ := filepath.Glob(filepath.Join("..", "..", "packaging", "l10n", "*.lproj", "Localizable.strings"))
	if len(files) < 2 {
		t.Fatalf("translations: %v", files)
	}
	for _, f := range files {
		lang := strings.TrimSuffix(filepath.Base(filepath.Dir(f)), ".lproj")
		out, err := exec.Command("plutil", "-convert", "json", "-o", "-", f).Output()
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		var table map[string]string
		if err := json.Unmarshal(out, &table); err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		if lang == "en" { // English is the source text itself
			if len(table) > 0 {
				t.Errorf("en.lproj holds %d texts; English belongs in the code", len(table))
			}
			continue
		}
		for k, where := range keys {
			v, ok := table[k]
			switch {
			case !ok:
				t.Errorf("%s lacks %q (%s)", lang, k, where)
			case !slices.Equal(formats(k), formats(v)):
				t.Errorf("%s: %q has verbs %v, the text %v", lang, v, formats(v), formats(k))
			}
		}
		for k := range table {
			if _, used := keys[k]; !used {
				t.Errorf("%s has %q, which the code no longer asks for", lang, k)
			}
		}
	}
}
