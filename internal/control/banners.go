package control

import (
	"slices"
	"strings"
	"sync"

	"ucu/internal/platform"
)

// The banners UCU shows, and the height it has for them; tests show none.
var (
	showPrompt = platform.Prompt
	hidePrompt = platform.DismissPrompt
	bannerRoom = platform.BannerRoom
)

// bannerQueue shows banners while the screen has room for them and keeps the others
// waiting: nine approvals at once stacked past the edge of the screen, where the user could
// not see or answer the last two (2026-12-12). They show oldest first, a countdown ahead of
// the rest. A banner's time runs from when it shows.
type bannerQueue struct {
	mu             sync.Mutex
	shown, waiting []*banner
	showFn         func(platform.PromptSpec, float64) int
	hideFn         func(string)
	roomFn         func() float64
}

// SilentBanners replaces OS prompt banners on this controller with an in-memory stand-in
// that keeps each prompt open until dismissed or the returned cleanup runs. Intended for
// headless tests outside package control where no UI main loop runs.
func (c *Controller) SilentBanners() func() {
	var mu sync.Mutex
	open := map[string]chan struct{}{}
	hidden := map[string]bool{}
	stopped := false
	c.banners.mu.Lock()
	c.banners.roomFn = func() float64 { return 1e6 }
	c.banners.showFn = func(spec platform.PromptSpec, _ float64) int {
		mu.Lock()
		if stopped || hidden[spec.Token] {
			mu.Unlock()
			return -1
		}
		ch := make(chan struct{})
		open[spec.Token] = ch
		mu.Unlock()
		<-ch
		return -1
	}
	c.banners.hideFn = func(token string) {
		mu.Lock()
		defer mu.Unlock()
		hidden[token] = true
		if ch := open[token]; ch != nil {
			close(ch)
			delete(open, token)
		}
	}
	c.banners.mu.Unlock()
	return func() {
		mu.Lock()
		stopped = true
		for token, ch := range open {
			close(ch)
			delete(open, token)
		}
		mu.Unlock()
	}
}

type banner struct {
	spec   platform.PromptSpec
	height float64
	turn   chan bool // one value: whether it is to show
}

// add puts a banner in the queue and reports whether it shows at once. show waits for it.
func (q *bannerQueue) add(spec platform.PromptSpec) (b *banner, shows bool) {
	b = &banner{spec: spec, height: bannerHeight(spec), turn: make(chan bool, 1)}
	q.mu.Lock()
	defer q.mu.Unlock()
	at := len(q.waiting)
	if spec.Countdown > 0 {
		at = 0
		for at < len(q.waiting) && q.waiting[at].spec.Countdown > 0 {
			at++
		}
	}
	q.waiting = slices.Insert(q.waiting, at, b)
	q.fill()
	return b, slices.Contains(q.shown, b)
}

// show waits for the banner's turn, calls showing, and returns what the user chose within
// timeout seconds from then, or -1.
func (q *bannerQueue) show(b *banner, timeout float64, showing func()) int {
	if !<-b.turn {
		return -1
	}
	showing()
	q.mu.Lock()
	show := q.showFn
	q.mu.Unlock()
	if show == nil {
		show = showPrompt
	}
	choice := show(b.spec, timeout)
	q.mu.Lock()
	defer q.mu.Unlock()
	q.shown = slices.DeleteFunc(q.shown, func(s *banner) bool { return s == b })
	q.fill()
	return choice
}

// dismiss closes a banner as unanswered, whether it shows or waits for its turn.
func (q *bannerQueue) dismiss(token string) {
	q.dismissAll(func(b *banner) bool { return b.spec.Token == token })
}

// dismissAll is dismiss for every banner that which picks.
func (q *bannerQueue) dismissAll(which func(*banner) bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.waiting = slices.DeleteFunc(q.waiting, func(b *banner) bool {
		if which(b) {
			b.turn <- false
			return true
		}
		return false
	})
	hide := q.hideFn
	if hide == nil {
		hide = hidePrompt
	}
	for _, b := range q.shown {
		if which(b) {
			hide(b.spec.Token)
		}
	}
	q.fill() // one that waited may have held up a lower one behind it
}

// fill shows the waiting banners there is room for. q.mu is held.
func (q *bannerQueue) fill() {
	const gap, reserve = 10, 150 // reserve: a countdown shows at once, or an approval opens its further buttons
	used := 0.0
	for _, b := range q.shown {
		used += b.height + gap
	}
	room := q.roomFn
	if room == nil {
		room = bannerRoom
	}
	for len(q.waiting) > 0 {
		b := q.waiting[0]
		limit := room()
		if b.spec.Countdown == 0 {
			limit -= reserve
		}
		if len(q.shown) > 0 && used+b.height > limit {
			return
		}
		q.waiting = q.waiting[1:]
		q.shown = append(q.shown, b)
		used += b.height + gap
		b.turn <- true
	}
}

// bannerHeight is about how high a banner is, from the layout both platforms give it
// (panel.m, ui_banner_windows.go): an approval with two lines of text is 111 points on the
// Mac and 118 on Windows.
func bannerHeight(spec platform.PromptSpec) float64 {
	const line = 17
	text := line * bannerLines(spec.Title, 13, 240)
	if spec.Message != "" {
		text += 2 + line*bannerLines(spec.Message, 12.5, 284)
	}
	h := 65 + max(text, 38)
	if spec.Countdown > 0 {
		h += 14
	}
	return h
}

// bannerLines is how many lines a text takes at a font size in a width: a Chinese character
// is as wide as the font is high, a Latin one about half.
func bannerLines(text string, size, width float64) float64 {
	lines := 0.0
	for _, part := range strings.Split(text, "\n") {
		w := 0.0
		for _, r := range part {
			if r >= 0x2E80 {
				w += size
			} else {
				w += size * 0.5
			}
		}
		lines += float64(int(w*1.05/width) + 1) // the rest of a word that moves to the next line
	}
	return lines
}
