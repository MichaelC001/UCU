// Package l10n translates the words users read. The source text, in English, is the key;
// the translations are UCU.app's Localizable.strings, one file per language
// (packaging/l10n/<language>.lproj), the same files the native interface reads. The
// language is UCU's own in System Settings, else the system's; outside UCU.app (tests,
// bin/ucu) the text stays English.
package l10n

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode"
)

var (
	mu     sync.Mutex
	cache  = map[string]string{}
	opened bool
)

// T is the text in the user's language.
func T(text string) string {
	mu.Lock()
	defer mu.Unlock()
	if s, ok := cache[text]; ok {
		return s
	}
	if !opened {
		opened = true
		open()
	}
	s := text
	if t, ok := lookup(text); ok {
		s = t
	}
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
