package platform

import (
	"path"
	"strings"
	"unicode/utf8"
)

// namesFile reports whether a window's title names the file: by its name, or by the name
// without its extension, which Windows may hide. The name stands by itself there ("notes.txt
// - Notepad", "● notes.txt - project", "C:\a\notes.txt - Notepad++"), not in the name of
// another file: a user's "old notes.txt" is not the agent's "notes.txt", and what it holds
// is not the agent's to read.
func namesFile(title, name string) bool {
	title, name = strings.ToLower(title), strings.ToLower(name)
	stem := strings.TrimSuffix(name, path.Ext(name))
	return standsIn(title, name) || stem != "" && standsIn(title, stem)
}

func standsIn(title, name string) bool {
	for from := 0; ; {
		i := strings.Index(title[from:], name)
		if i < 0 {
			return false
		}
		i += from
		if opens(title[:i]) && closes(title[i+len(name):]) {
			return true
		}
		_, n := utf8.DecodeRuneInString(title[i:])
		from = i + n
	}
}

const titleBreaks = "-–—|:：*●•"

func opens(before string) bool {
	if rest := strings.TrimRight(before, " "); rest == "" || rest != before {
		r, _ := utf8.DecodeLastRuneInString(rest)
		return rest == "" || strings.ContainsRune(titleBreaks, r)
	}
	r, _ := utf8.DecodeLastRuneInString(before)
	return strings.ContainsRune(`\/*●•([<"'“「《`, r)
}

func closes(after string) bool {
	if rest := strings.TrimLeft(after, " "); rest == "" || rest != after {
		r, _ := utf8.DecodeRuneInString(rest)
		return rest == "" || strings.ContainsRune(titleBreaks+"([", r)
	}
	r, _ := utf8.DecodeRuneInString(after)
	return strings.ContainsRune(`*●•)]>"'”」》:：`, r)
}
