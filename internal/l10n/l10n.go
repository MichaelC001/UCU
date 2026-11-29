// Package l10n translates the words users read. The source text, in English, is the key;
// the translations are UCU.app's Localizable.strings, one file per language
// (packaging/l10n/<language>.lproj), the same files the native interface reads. The
// language is UCU's own in System Settings, else the system's; outside UCU.app (tests,
// bin/ucu) the text stays English.
package l10n

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
#include <string.h>

static CFDictionaryRef ucu_table; // the chosen language's Localizable.strings; none for English

// Loads the table of the language UCU shows in: UCU's own language in System Settings, else
// the system's first one it has a translation for, else English. The bundle is UCU.app at
// path, or the main bundle when path is empty.
static void ucu_l10n_open(const char *path) {
	CFBundleRef bundle = NULL;
	if (*path) {
		CFURLRef url = CFURLCreateFromFileSystemRepresentation(NULL, (const UInt8 *)path, strlen(path), true);
		if (url) {
			bundle = CFBundleCreate(NULL, url);
			CFRelease(url);
		}
	}
	if (!bundle) bundle = (CFBundleRef)CFRetain(CFBundleGetMainBundle());
	CFStringRef id = CFBundleGetIdentifier(bundle);
	CFPropertyListRef prefs = id ? CFPreferencesCopyAppValue(CFSTR("AppleLanguages"), id) : NULL;
	if (!prefs || CFGetTypeID(prefs) != CFArrayGetTypeID()) {
		if (prefs) CFRelease(prefs);
		prefs = CFLocaleCopyPreferredLanguages();
	}
	CFArrayRef have = CFBundleCopyBundleLocalizations(bundle);
	CFArrayRef chosen = have ? CFBundleCopyLocalizationsForPreferences(have, prefs) : NULL;
	if (chosen && CFArrayGetCount(chosen) > 0) {
		CFStringRef lang = CFArrayGetValueAtIndex(chosen, 0);
		CFURLRef url = CFBundleCopyResourceURLForLocalization(bundle, CFSTR("Localizable"), CFSTR("strings"), NULL, lang);
		CFDataRef data = NULL;
		if (url) {
			CFReadStreamRef in = CFReadStreamCreateWithFile(NULL, url);
			if (in && CFReadStreamOpen(in)) {
				CFMutableDataRef buf = CFDataCreateMutable(NULL, 0);
				UInt8 chunk[16384];
				CFIndex n;
				while ((n = CFReadStreamRead(in, chunk, sizeof chunk)) > 0) CFDataAppendBytes(buf, chunk, n);
				CFReadStreamClose(in);
				data = buf;
			}
			if (in) CFRelease(in);
			CFRelease(url);
		}
		if (data) {
			CFPropertyListRef t = CFPropertyListCreateWithData(NULL, data, kCFPropertyListImmutable, NULL, NULL);
			if (t && CFGetTypeID(t) == CFDictionaryGetTypeID()) ucu_table = t;
			else if (t) CFRelease(t);
			CFRelease(data);
		}
	}
	if (chosen) CFRelease(chosen);
	if (have) CFRelease(have);
	if (prefs) CFRelease(prefs);
	CFRelease(bundle);
}

static char *ucu_localized(const char *key) {
	if (!ucu_table) return NULL;
	CFStringRef k = CFStringCreateWithCString(NULL, key, kCFStringEncodingUTF8);
	if (!k) return NULL;
	CFStringRef s = CFDictionaryGetValue(ucu_table, k);
	CFRelease(k);
	if (!s || CFGetTypeID(s) != CFStringGetTypeID()) return NULL;
	CFIndex n = CFStringGetMaximumSizeForEncoding(CFStringGetLength(s), kCFStringEncodingUTF8) + 1;
	char *out = malloc(n);
	if (out && !CFStringGetCString(s, out, n, kCFStringEncodingUTF8)) { free(out); out = NULL; }
	return out;
}
*/
import "C"

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unsafe"

	"ucu/internal/fileutil"
)

var (
	mu     sync.Mutex
	cache  = map[string]string{}
	opened bool
)

// open finds UCU.app from the executable, following the symlink the command line is
// installed as (~/.local/bin/ucu), which the main bundle does not. mu is held.
func open() {
	opened = true
	path := ""
	if exe, err := fileutil.Executable(); err == nil {
		if app, inApp := fileutil.AppBundle(exe); inApp {
			path = app
		}
	}
	p := C.CString(path)
	C.ucu_l10n_open(p)
	C.free(unsafe.Pointer(p))
}

// T is the text in the user's language.
func T(text string) string {
	mu.Lock()
	defer mu.Unlock()
	if s, ok := cache[text]; ok {
		return s
	}
	if !opened {
		open()
	}
	s := text
	key := C.CString(text)
	if out := C.ucu_localized(key); out != nil {
		s = C.GoString(out)
		C.free(unsafe.Pointer(out))
	}
	C.free(unsafe.Pointer(key))
	cache[text] = s
	return s
}

// The marks around each argument while F formats, so it can find where they meet the text.
var mark = [2]rune{'\x01', '\x02'}

// A verb of a format, "%%" included so that it is skipped.
var verb = regexp.MustCompile(`%%|%(?:\[\d+\])?[-+# 0]*(?:\d+|\*)?(?:\.(?:\d+|\*))?[a-zA-Z]`)

// F formats the translated text. Where an argument and the text around it meet as Chinese
// (or Japanese) and Latin letters, a space goes between them, so a translation can write
// "%[1]s 想操作%[2]s" and get both "想操作微信" and "想操作 Chrome".
func F(format string, args ...any) string {
	// The marks go around each verb of the format, so each argument keeps its type.
	marked := verb.ReplaceAllStringFunc(T(format), func(v string) string {
		if v == "%%" {
			return v
		}
		return string(mark[0]) + v + string(mark[1])
	})
	s := fmt.Sprintf(marked, args...)
	var b strings.Builder
	rs := []rune(s)
	var prev rune // the last rune written
	for i, r := range rs {
		if r == mark[0] || r == mark[1] {
			if apart(prev, after(rs[i+1:])) {
				b.WriteByte(' ')
				prev = ' ' // one space where two arguments meet
			}
			continue
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

// after is the first rune that is not a mark.
func after(rs []rune) rune {
	for _, r := range rs {
		if r != mark[0] && r != mark[1] {
			return r
		}
	}
	return 0
}

// apart says whether two neighbours want a space between them: one Han or kana, the other a Latin letter or digit.
func apart(a, b rune) bool {
	cjk := func(r rune) bool { return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) }
	latin := func(r rune) bool { return r < 0x2E80 && (unicode.IsLetter(r) || unicode.IsDigit(r)) }
	return (cjk(a) && latin(b)) || (latin(a) && cjk(b))
}
