//go:build darwin

package platform

import (
	"errors"
	"strings"
	"testing"
	"time"
)

type keyLog struct {
	code int
	ch   uint16
	down bool
}

func stubPopupSilentOps(keys *[]keyLog) popupSilentOps {
	return popupSilentOps{
		shows:      func(int, uint32, int, string) bool { return false },
		windowIDs:  func(int) map[uint32]bool { return map[uint32]bool{100: true} },
		frontPID:   func() int { return 9999 },
		keysTo:     func(int, uint32, bool) uint32 { return 0 },
		keyWindow:  func(int, uint32) {},
		focus:      func(int, uint32, int) error { return nil },
		focused:    func(int, uint32, int) bool { return true },
		menuOpen:   func(int, uint32, int) bool { return false },
		closeMenus: func(int) {},
		keyEvent: func(_ int, code int, ch uint16, down bool) {
			*keys = append(*keys, keyLog{code: code, ch: ch, down: down})
		},
		keycode: func(ch uint16) int {
			if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
				return int(ch)
			}
			return -1
		},
		takeover: func(int, uint32) error { return nil },
		sleep:    func(time.Duration) {},
	}
}

func assertKeysBalanced(t *testing.T, keys []keyLog) {
	t.Helper()
	if len(keys)%2 != 0 {
		t.Fatalf("unbalanced key events (left a key held): %+v", keys)
	}
	for i := 0; i < len(keys); i += 2 {
		if !keys[i].down || keys[i+1].down || keys[i].code != keys[i+1].code || keys[i].ch != keys[i+1].ch {
			t.Fatalf("unpaired key event at %d: down=%+v up=%+v", i, keys[i], keys[i+1])
		}
	}
}

// When focus on the pop-up button cannot be positively confirmed (e.g. a validating text
// field kept focus, or the keyboard window is different), zero keys are sent and silent
// selection falls back cleanly to the menu-open path.
func TestPopupSilentAbortsBeforeFirstKeyWhenUnfocused(t *testing.T) {
	var keys []keyLog
	ops := stubPopupSilentOps(&keys)
	ops.focused = func(int, uint32, int) bool { return false }

	ok, err := runPopupSilent(42, 100, 10, "Cherry", ops)
	if ok || err != nil {
		t.Fatalf("want fallback (false, nil), got (%v, %v)", ok, err)
	}
	if len(keys) != 0 {
		t.Fatalf("sent %d key events when popup focus was never confirmed; want 0", len(keys))
	}
}

// When focus leaves the pop-up button after some prefix keys were already sent, silent
// selection stops immediately, keeps every pressed key released, and returns an explicit
// error instead of falling back or auto-retrying.
func TestPopupSilentStopsWithErrorOnMidSequenceFocusLoss(t *testing.T) {
	var keys []keyLog
	ops := stubPopupSilentOps(&keys)
	ops.focused = func(int, uint32, int) bool {
		// Lose focus after 2 complete key presses (4 down+up events).
		return len(keys) < 4
	}

	ok, err := runPopupSilent(42, 100, 10, "Cherry", ops)
	if ok || err == nil {
		t.Fatalf("want abort error on mid-sequence focus loss, got (%v, %v)", ok, err)
	}
	if !strings.Contains(err.Error(), "2 of 6") || !strings.Contains(err.Error(), "focus") {
		t.Fatalf("unexpected error message: %v", err)
	}
	assertKeysBalanced(t, keys)
	if len(keys) != 4 {
		t.Fatalf("expected exactly 2 keys (4 events) before stopping, got %d events", len(keys))
	}
}

// When the user resumes input mid-sequence, silent selection stops before the next key,
// leaves no key held, and reports the interruption without retrying.
func TestPopupSilentStopsWithErrorOnMidSequenceTakeover(t *testing.T) {
	var keys []keyLog
	ops := stubPopupSilentOps(&keys)
	takeoverErr := errors.New("user resumed input")
	ops.takeover = func(int, uint32) error {
		if len(keys) >= 6 { // after 3 keys sent
			return takeoverErr
		}
		return nil
	}

	ok, err := runPopupSilent(42, 100, 10, "Cherry", ops)
	if ok || !errors.Is(err, takeoverErr) {
		t.Fatalf("want takeover error after partial keys, got (%v, %v)", ok, err)
	}
	if !strings.Contains(err.Error(), "3 of 6") {
		t.Fatalf("expected partial key count in error, got: %v", err)
	}
	assertKeysBalanced(t, keys)
	if len(keys) != 6 {
		t.Fatalf("expected exactly 3 keys (6 events), got %d events", len(keys))
	}
}

// When focus stays on the pop-up button throughout and no takeover occurs, all prefix keys
// are sent and verified selection succeeds silently.
func TestPopupSilentSucceedsWhenFocusConfirmedThroughout(t *testing.T) {
	var keys []keyLog
	ops := stubPopupSilentOps(&keys)
	polls := 0
	ops.shows = func(int, uint32, int, string) bool {
		if len(keys) < 12 {
			return false
		}
		polls++
		return polls >= 3
	}

	ok, err := runPopupSilent(42, 100, 10, "Cherry", ops)
	if !ok || err != nil {
		t.Fatalf("want silent selection success (true, nil), got (%v, %v)", ok, err)
	}
	assertKeysBalanced(t, keys)
	if len(keys) != 12 {
		t.Fatalf("expected 6 keys (12 events), got %d events", len(keys))
	}
}
