package platform

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unsafe"
)

// userKey is the last key the user pressed, as the hook of the pause shortcut saw it; nil
// before the first, and while the shortcut is off.
var userKey atomic.Pointer[pressedKey]

type pressedKey struct {
	vk      uint32
	at      time.Time
	in      hwnd      // the window in front
	letters string    // of the word typed now, or just chosen: those up to this key
	since   time.Time // when that word began
}

// word is what the letters typed next go on from: a chosen candidate, another window or a long
// pause ends it.
func (k *pressedKey) word(in hwnd, now time.Time) string {
	if k == nil || k.in != in || now.Sub(k.at) > oldWord || picks(k.vk) {
		return ""
	}
	return k.letters
}

// picks is whether a key chooses a candidate: the space bar or a digit.
func picks(vk uint32) bool { return vk == 0x20 || '1' <= vk && vk <= '9' }

func noteUserKey(vk uint32) {
	switch vk {
	case 0xA2, 0xA3, 0xA4, 0xA5, 0x5B, 0x5C: // Ctrl, Alt, Windows
		return
	}
	last := userKey.Load()
	k := &pressedKey{vk: vk, at: time.Now(), in: foregroundWindow()}
	if last != nil && last.in == k.in && k.at.Sub(last.at) <= oldWord {
		k.letters, k.since = last.letters, last.since // a second choice is still of the same word
	}
	switch {
	case 'A' <= vk && vk <= 'Z':
		before := last.word(k.in, k.at)
		if before == "" {
			k.since = k.at
		}
		k.letters = before + strings.ToLower(string(rune(vk)))
		k.letters = k.letters[max(0, len(k.letters)-64):]
	case vk == 0x08: // Backspace
		k.letters = k.letters[:max(0, len(k.letters)-1)]
	case vk == 0x09, vk == 0x0D, vk == 0x1B: // Tab, Return, Escape
		k.letters = ""
	}
	userKey.Store(k)
}

// Composing reports whether the field with the system's focus, when it is the app's, holds a
// word the input method has not finished, such as half-typed Pinyin. Classic edit controls
// do not tell.
func Composing(pid int) bool {
	c, err := automation()
	if err != nil || FrontmostPID() != pid {
		return false
	}
	if front := foregroundWindow(); front.chromium() {
		if last := userKey.Load(); last.untold(front, firstAsked(front), time.Now()) && composes(front) {
			debugf("the browser was not listened to yet as the user's word began: taken as being composed")
			return true
		}
	}
	var el, p, word *comObject
	if failed(c.obj.call(uiaGetFocusedElement, uintptr(unsafe.Pointer(&el)))) || el == nil {
		return false
	}
	defer el.release()
	if p = pattern(el, patTextEdit); p == nil {
		return false
	}
	defer p.release()
	const getActiveComposition = 9
	if failed(p.call(getActiveComposition, uintptr(unsafe.Pointer(&word)))) || word == nil {
		return false
	}
	defer word.release()
	text := asTyped(rangeText(word))
	if !foregroundWindow().chromium() {
		return text != ""
	}
	composing := pageComposes(text, endsAtCaret(p, word), userKey.Load())
	if text != "" {
		debugf("the page names a word of %d characters as being composed; it is %v", len([]rune(text)), composing)
	}
	return composing
}

// browsersAsked is when the composing of a browser's window was first asked for.
var browsersAsked sync.Map // hwnd: time.Time

func firstAsked(h hwnd) time.Time {
	at, _ := browsersAsked.LoadOrStore(h, time.Now())
	return at.(time.Time)
}

// listens is how long Chromium may take to build what it tells, once asked.
const listens = 500 * time.Millisecond

// untold is whether the user's last word began before Chromium was first asked: it tells
// nothing of a word begun before that, and a key went into the first one typed in a browser
// just opened (Chrome 154, Windows 11, 2026-12-14). Later words it tells of itself.
func (k *pressedKey) untold(in hwnd, first, now time.Time) bool {
	return k.word(in, now) != "" && k.since.Before(first.Add(listens))
}

// oldWord is how long after the last key a word is still taken for one being composed.
const oldWord = time.Minute

// pageComposes tells a word being composed from one that is finished. Chromium goes on naming
// the last word: it keeps where that was, also once it is committed or given up (Chrome 154,
// AXPlatformNodeWin::OnActiveComposition), so after one Chinese word every key was refused for
// as long as the browser was in front (2026-12-14). In doubt it is finished.
func pageComposes(word string, atCaret bool, last *pressedKey) bool {
	if strings.TrimSpace(word) == "" || !atCaret {
		return false
	}
	if last != nil {
		if time.Since(last.at) > oldWord {
			return false
		}
		switch last.vk {
		case 0x08, 0x2E: // Backspace and Delete, which take letters off it
		case 0x09, 0x0D, 0x10, 0x14, 0x1B, 0xA0, 0xA1: // Tab, Return, Shift, Caps Lock, Escape
			return false
		case 0x20, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37, 0x38, 0x39: // chooses a candidate
			return goesOn(word, last.letters)
		default:
			return true
		}
	}
	return hasPhonetic(word)
}

// goesOn is whether a word has letters left once a candidate was chosen: of a longer word the
// rest goes on. What the user typed last is that rest. Other letters stood behind a finished
// word or were typed there by an agent, which Chromium counts in with it: "你" became "你j", and
// "你l" within "hello" (Chrome 154, Windows 11, 2026-12-14). Such a word is as long as the
// letters were that made it, as Chromium keeps its length: "ni" left "你i" in front of an i that
// was there. One that goes on is shorter, a Chinese character standing for two letters or more.
// Shortened Pinyin, one letter each, cannot be told, and counts as finished.
func goesOn(word, typed string) bool {
	rest := strings.TrimLeftFunc(word, func(r rune) bool { return unicode.Is(unicode.Han, r) })
	rest = strings.ToLower(strings.NewReplacer("'", "", " ", "").Replace(rest))
	if strings.ContainsFunc(rest, func(r rune) bool { return r >= 0x80 }) {
		return hasPhonetic(rest)
	}
	shown := strings.NewReplacer("'", "", " ", "").Replace(word)
	return rest != "" && strings.HasSuffix(typed, rest) && len([]rune(shown)) < len(typed)
}

// hasPhonetic is whether text has letters an input method turns into others: Pinyin, Zhuyin, Kana.
func hasPhonetic(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool {
		return unicode.In(r, unicode.Latin, unicode.Bopomofo, unicode.Hiragana, unicode.Katakana)
	})
}

// endsAtCaret is whether a range of a text pattern ends where the caret is, also when that
// cannot be read.
func endsAtCaret(p, r *comObject) bool {
	var arr, sel *comObject
	if failed(p.call(5, uintptr(unsafe.Pointer(&arr)))) || arr == nil { // GetSelection
		return true
	}
	defer arr.release()
	if failed(arr.call(4, 0, uintptr(unsafe.Pointer(&sel)))) || sel == nil {
		return true
	}
	defer sel.release()
	var off int32
	return failed(sel.call(5, rangeEnd, uintptr(unsafe.Pointer(r)), rangeEnd, uintptr(unsafe.Pointer(&off)))) || off == 0 // CompareEndpoints
}
