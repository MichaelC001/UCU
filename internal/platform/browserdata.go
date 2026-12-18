package platform

import "strings"

// userDataDir is the folder a browser started with these arguments keeps its profiles in, as
// --user-data-dir names it: "" when it is the browser's own.
func userDataDir(args []string) string {
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--user-data-dir="); ok {
			return strings.Trim(v, `"`)
		}
		if a == "--user-data-dir" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}
