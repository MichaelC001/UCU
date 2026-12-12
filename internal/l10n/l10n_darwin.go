//go:build darwin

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
	"unsafe"

	"ucu/internal/fileutil"
)

// open finds UCU.app from the executable, following the symlink the command line is
// installed as (~/.local/bin/ucu), which the main bundle does not. mu is held.
func open() {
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

// lookup is the translation of text, if the language has one. mu is held.
func lookup(text string) (string, bool) {
	key := C.CString(text)
	defer C.free(unsafe.Pointer(key))
	out := C.ucu_localized(key)
	if out == nil {
		return "", false
	}
	defer C.free(unsafe.Pointer(out))
	return C.GoString(out), true
}
