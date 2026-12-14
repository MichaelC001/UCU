package platform

import (
	"testing"
	"time"
)

// Chrome names a word as being composed long after it is finished: after one Chinese word no
// key of an agent went in any more. Taken for finished too early, a key lands in the user's
// half-typed word.
func TestPageComposes(t *testing.T) {
	key := func(vk uint32, ago time.Duration) *pressedKey { return &pressedKey{vk: vk, at: time.Now().Add(-ago)} }
	after := func(typed string, vk uint32) *pressedKey { return &pressedKey{vk: vk, at: time.Now(), letters: typed} }
	const letter, space, two, enter, escape, shift, back = 0x49, 0x20, 0x32, 0x0D, 0x1B, 0xA0, 0x08
	for _, c := range []struct {
		what, word string
		atCaret    bool
		last       *pressedKey
		want       bool
	}{
		{"half typed", "ni", true, key(letter, 2*time.Second), true},
		{"half typed, shown converted", "你好", true, key(letter, time.Second), true},
		{"a letter taken off", "n", true, key(back, time.Second), true},
		{"the first part chosen", "你hao", true, after("nihao", two), true},
		{"the first part of several chosen", "你好shi'jie", true, after("nihaoshijie", two), true},
		{"an agent typed on after it", "你j", true, after("ni", space), false},
		{"committed within a word", "你l", true, after("ni", space), false},
		{"committed in front of the letter it ended with", "你i", true, after("ni", space), false},
		{"committed", "你", true, key(space, 0), false},
		{"committed as letters", "ni", true, key(enter, 0), false},
		{"committed by Shift", "ni", true, key(shift, 0), false},
		{"given up", "ab", true, key(escape, 0), false},
		{"given up in an empty field", "", true, key(letter, 0), false},
		{"typed on after it", "你j", false, key(letter, 0), false},
		{"left long ago", "ni", true, key(letter, 2*time.Minute), false},
		{"half typed, keys unseen", "ni", true, nil, true},
		{"committed, keys unseen", "你", true, nil, false},
	} {
		if got := pageComposes(c.word, c.atCaret, c.last); got != c.want {
			t.Errorf("%s: %v", c.what, got)
		}
	}
}

// The letters of one word are not counted in with those of the one before, of another window,
// or of long ago.
func TestLettersOfAWord(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		what string
		last *pressedKey
		want string
	}{
		{"going on", &pressedKey{vk: 0x49, at: now, in: 1, letters: "ni"}, "ni"},
		{"after a choice", &pressedKey{vk: 0x20, at: now, in: 1, letters: "wo"}, ""},
		{"in another window", &pressedKey{vk: 0x49, at: now, in: 2, letters: "wo"}, ""},
		{"long ago", &pressedKey{vk: 0x49, at: now.Add(-2 * time.Minute), in: 1, letters: "wo"}, ""},
		{"the first", nil, ""},
	} {
		if got := c.last.word(1, now); got != c.want {
			t.Errorf("%s: %q", c.what, got)
		}
	}
}

// The first word typed in a browser just opened, which says nothing of it, is the user's still;
// later ones the browser tells of.
func TestWordBeforeTheBrowserListens(t *testing.T) {
	now := time.Now()
	k := func(vk uint32, letters string, since time.Duration) *pressedKey {
		return &pressedKey{vk: vk, at: now, in: 1, letters: letters, since: now.Add(-since)}
	}
	for _, c := range []struct {
		what string
		last *pressedKey
		want bool
	}{
		{"begun before", k(0x49, "ni", 2*time.Second), true},
		{"chosen", k(0x20, "ni", 2*time.Second), false},
		{"given up", k(0x1B, "", 2*time.Second), false},
		{"begun later", k(0x49, "ni", 0), false},
		{"no keys seen", nil, false},
	} {
		if got := c.last.untold(1, now.Add(-time.Second), now); got != c.want {
			t.Errorf("%s: %v", c.what, got)
		}
	}
}
