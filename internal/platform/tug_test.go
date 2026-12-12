package platform

import (
	"testing"
	"time"
)

// desk plays a tool that brings an app forward against UCU's watch on it: a look every
// 10 ms for 3 s after each background action that began with another app in front.
type desk struct {
	tug     tug
	forward bool
	watch   time.Duration // until when
	backs   int
}

func (d *desk) run(until time.Duration, acts, brings, leaves []time.Duration) {
	start := time.Unix(0, 0).Add(time.Hour)
	due := func(at *[]time.Duration, now time.Duration) (is bool) {
		for len(*at) > 0 && (*at)[0] <= now {
			*at, is = (*at)[1:], true
		}
		return is
	}
	for now := time.Duration(0); now < until; now += 10 * time.Millisecond {
		if due(&leaves, now) {
			d.forward = false
		}
		if due(&brings, now) {
			d.forward = true
		}
		if due(&acts, now) && !d.forward {
			d.watch = now + 3*time.Second
		}
		if now < d.watch && d.tug.seen(start.Add(now), d.forward, SendBacks) {
			d.forward = false
			d.backs++
		}
	}
}

func ms(at ...int) (out []time.Duration) {
	for _, n := range at {
		out = append(out, time.Duration(n)*time.Millisecond)
	}
	return out
}

// What Codex's computer use and UCU did in one window on 2026-12-12 from 18:41:50 on: when
// UCU clicked in the background, and when the window was brought forward. UCU sent it back
// every time, 32 times in all.
func TestToolHoldsAppInFront(t *testing.T) {
	clicks := ms(1286, 2515, 3816, 5380, 7180, 8624, 10163, 11523, 12721, 14369, 15552, 16770, 18497, 20119, 21707, 23956)
	brought := ms(3774, 3838, 4329, 4397, 5237, 5286, 5437, 6193, 6446, 7053, 7108, 7379, 7506, 9165, 12808, 12889, 13100,
		16265, 16311, 16346, 16957, 17083, 17560, 18023, 18091, 18151, 18911, 18964, 19886, 19908, 19998,
		20637, 20763, 20882, 21644, 21700, 21906)
	var d desk
	d.run(28*time.Second, clicks, brought, nil)
	if d.backs > 1 {
		t.Errorf("sent back %d times, want once: the tool brought it forward again at once", d.backs)
	}
	if !d.forward {
		t.Error("the app did not stay in front for the tool")
	}
}

// A tool that takes turns of its own in the app, 0.3 s every 1.2 s, while UCU clicks there.
func TestToolComesAndGoes(t *testing.T) {
	var acts, brings, leaves []time.Duration
	for i := range 25 {
		at := time.Duration(i) * 1200 * time.Millisecond
		acts, brings, leaves = append(acts, at), append(brings, at+500*time.Millisecond), append(leaves, at+800*time.Millisecond)
	}
	var d desk
	d.run(30*time.Second, acts, brings, leaves)
	if d.backs > SendBacks {
		t.Errorf("sent back %d times in 30 s, want %d at most", d.backs, SendBacks)
	}
}

// An app that comes forward by itself is sent back: WeChat's picture window twice, 0.35 s
// apart, and again when it does so a minute later.
func TestAppBringsItselfForward(t *testing.T) {
	var d desk
	d.run(70*time.Second, ms(0, 60000), ms(300, 650, 60300), nil)
	if d.backs != 3 || d.forward {
		t.Errorf("sent back %d times of 3, in front at the end: %v", d.backs, d.forward)
	}
}
