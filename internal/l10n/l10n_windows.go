package l10n

import (
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"ucu/internal/fileutil"
)

// The translations sit beside UCU.exe, in l10n\<language>.lproj\Localizable.strings, the
// same files UCU.app has; the language is the first of the user's display languages that
// has one, else English.

var table map[string]string

var procGetUserPreferredUILanguages = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserPreferredUILanguages")

// open loads the table of the user's language. mu is held.
func open() {
	exe, err := fileutil.Executable()
	if err != nil {
		return
	}
	app, _ := fileutil.AppBundle(exe)
	dir := filepath.Join(app, "l10n")
	for _, lang := range userLanguages() {
		if strings.HasPrefix(strings.ToLower(lang), "en") {
			return // English is the built-in source language
		}
		if name := lproj(lang); name != "" {
			if b, err := os.ReadFile(filepath.Join(dir, name+".lproj", "Localizable.strings")); err == nil {
				table = parseStrings(string(b))
				return
			}
		}
	}
}

// lproj is the folder name of a Windows language tag: zh-CN is zh-Hans, as on the Mac.
func lproj(tag string) string {
	t := strings.ToLower(tag)
	switch {
	case strings.HasPrefix(t, "zh-hans"), t == "zh-cn", t == "zh-sg", t == "zh":
		return "zh-Hans"
	case strings.HasPrefix(t, "zh-hant"), t == "zh-tw", t == "zh-hk", t == "zh-mo":
		return "zh-Hant"
	case strings.HasPrefix(t, "en"):
		return ""
	}
	base, _, _ := strings.Cut(tag, "-")
	return base
}

func userLanguages() []string {
	const muiLanguageName = 0x8
	var count, size uint32
	procGetUserPreferredUILanguages.Call(muiLanguageName, uintptr(unsafe.Pointer(&count)), 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 {
		return nil
	}
	buf := make([]uint16, size)
	if r, _, _ := procGetUserPreferredUILanguages.Call(muiLanguageName, uintptr(unsafe.Pointer(&count)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); r == 0 {
		return nil
	}
	return parseMultiUTF16(buf[:size])
}

// parseMultiUTF16 splits a Windows double-NUL-terminated UTF-16 string list.
func parseMultiUTF16(buf []uint16) []string {
	var out []string
	start := 0
	for i, u := range buf {
		if u != 0 {
			continue
		}
		if i == start {
			break
		}
		out = append(out, string(utf16.Decode(buf[start:i])))
		start = i + 1
	}
	return out
}

// lookup is the translation of text, if the language has one. mu is held.
func lookup(text string) (string, bool) {
	s, ok := table[text]
	return s, ok
}
