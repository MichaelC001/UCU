package control

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ucu/internal/platform"
)

// fakes stands in for the banners on the screen: each stays until it is taken back.
type fakes struct {
	mu     sync.Mutex
	open   map[string]chan struct{}
	hidden map[string]bool
	shown  chan string
}

func fakeBanners(t *testing.T) *fakes {
	t.Setenv("UCU_HOME", t.TempDir())
	b := &fakes{open: map[string]chan struct{}{}, hidden: map[string]bool{}, shown: make(chan string, 16)}
	show, hide, room := showPrompt, hidePrompt, bannerRoom
	bannerRoom = func() float64 { return 1e6 }
	showPrompt = func(spec platform.PromptSpec, _ float64) int {
		b.mu.Lock()
		closed := make(chan struct{})
		if b.hidden[spec.Token] {
			close(closed)
		} else {
			b.open[spec.Token] = closed
		}
		b.mu.Unlock()
		b.shown <- spec.Token
		<-closed
		return -1
	}
	hidePrompt = func(token string) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.hidden[token] = true
		if closed := b.open[token]; closed != nil {
			close(closed)
			delete(b.open, token)
		}
	}
	t.Cleanup(func() {
		showPrompt, hidePrompt, bannerRoom = show, hide, room
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, closed := range b.open {
			close(closed)
		}
	})
	return b
}

// next is the banner shown next.
func (b *fakes) next(t *testing.T) string {
	t.Helper()
	select {
	case token := <-b.shown:
		return token
	case <-time.After(3 * time.Second):
		t.Fatal("no banner showed")
		return ""
	}
}

func (b *fakes) isHidden(token string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.hidden[token]
}

// approving asks for id as session would, in the background.
func approving(ctx context.Context, c *Controller, session, id string) <-chan error {
	done := make(chan error, 1)
	go func() { done <- c.Approve(ctx, session, "test", Subject{ID: id, Name: id}) }()
	return done
}

// returned is what a call got, or a failure when it still waits.
func returned(t *testing.T, call <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-call:
		return err
	case <-time.After(3 * time.Second):
		t.Fatalf("%s: the call still waits", what)
		return nil
	}
}

func waits(t *testing.T, call <-chan error, what string) {
	t.Helper()
	select {
	case err := <-call:
		t.Fatalf("%s: the call returned (%v)", what, err)
	case <-time.After(100 * time.Millisecond):
	}
}

// An agent that stops waiting (its command timed out, it cancelled the call) takes its
// question back: the banner closes, and allowing afterwards runs nothing, as on Windows a
// tab opened for a call long given up. A question two calls wait for stays until both go.
func TestApprovalWithdrawnWhenNoCallWaits(t *testing.T) {
	b := fakeBanners(t)
	c := New()
	const site = SitePrefix + "https://docs.example.com"
	first, leaveFirst := context.WithCancel(context.Background())
	second, leaveSecond := context.WithCancel(context.Background())
	defer leaveSecond()
	call1 := approving(first, c, "s1", site)
	token := b.next(t)
	call2 := approving(second, c, "s2", site)
	waits(t, call2, "joining the open question")

	leaveFirst()
	if err := returned(t, call1, "first call ended"); err == nil {
		t.Fatal("a call that ended went ahead")
	}
	if b.isHidden(token) {
		t.Fatal("the banner closed while another call still waits for it")
	}
	leaveSecond()
	if err := returned(t, call2, "second call ended"); err == nil {
		t.Fatal("a call that ended went ahead")
	}
	if !b.isHidden(token) {
		t.Fatal("the banner stays after every call waiting for it ended")
	}
	if err := c.Respond(Answer{ID: token, Action: "allow_session"}); err != ErrExpired {
		t.Fatalf("an answer after the calls ended counted: %v", err)
	}
	if c.Allowed("s1", site) || c.Allowed("s2", site) {
		t.Fatal("the withdrawn question still allowed the site")
	}
}

// A rule the user makes in the window while banners wait answers every one it decides: a
// whole domain, every website, a website or an app allowed or denied. The banners close,
// the calls go on or are refused, and the rules stay as the user made them.
func TestRuleAnswersWaitingApprovals(t *testing.T) {
	b := fakeBanners(t)
	c := New()
	bg := context.Background()
	ask := func(id string) (<-chan error, string) {
		call := approving(bg, c, "s", id)
		return call, b.next(t)
	}
	docs, docsBanner := ask(SitePrefix + "https://docs.example.com")
	other, otherBanner := ask(SitePrefix + "https://other.test")
	notes, notesBanner := ask("com.example.notes")
	blocked, blockedBanner := ask(SitePrefix + "https://blocked.example.org")

	settled := func(call <-chan error, banner, what string, allowed bool) {
		t.Helper()
		err := returned(t, call, what)
		if allowed && err != nil || !allowed && (err == nil || !strings.Contains(err.Error(), "does not let agents")) {
			t.Fatalf("%s: got %v", what, err)
		}
		if !b.isHidden(banner) {
			t.Fatalf("%s: the banner stays", what)
		}
	}
	c.statusAction("add_site", SitePrefix+"*.example.com")
	settled(docs, docsBanner, "whole domain allowed", true)
	waits(t, other, "a site outside the domain")
	waits(t, blocked, "a site of another domain")

	c.statusAction("deny", SitePrefix+"https://blocked.example.org")
	settled(blocked, blockedBanner, "site denied", false)

	c.statusAction("all_sites", "on")
	settled(other, otherBanner, "every website allowed", true)
	waits(t, notes, "an app, under every website allowed")

	c.statusAction("allow", "com.example.notes")
	settled(notes, notesBanner, "app allowed", true)

	c.mu.Lock()
	allow, deny := slices.Sorted(slices.Values(c.cfg.Allow)), c.cfg.Deny
	c.mu.Unlock()
	if !slices.Equal(allow, []string{"com.example.notes", AllSites, SitePrefix + "*.example.com"}) ||
		!slices.Equal(deny, []string{SitePrefix + "https://blocked.example.org"}) {
		t.Fatalf("the rules changed by being applied: allow %v deny %v", allow, deny)
	}
}

// A rule written into the settings file by hand answers a waiting banner as well, with no
// other call needed to read the file (as list_apps does not).
func TestHandEditAnswersWaitingApproval(t *testing.T) {
	b := fakeBanners(t)
	c := New()
	call := approving(context.Background(), c, "s", SitePrefix+"https://docs.example.com")
	banner := b.next(t)
	if err := os.WriteFile(configPath(), []byte(`{"allow":["site:*.example.com"]}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := returned(t, call, "whole domain allowed by hand"); err != nil {
		t.Fatalf("whole domain allowed by hand: got %v", err)
	}
	if !b.isHidden(banner) {
		t.Fatal("the banner stays")
	}
}

// A step handed to the user outlasts the agent's limit on one call (Codex: five minutes,
// after which the panel went and Done was lost): the call returns, the panel stays, and the
// same request made again waits on or finds what the user pressed meanwhile. The panel goes
// with the agent.
func TestHandOffOutlastsTheCall(t *testing.T) {
	b := fakeBanners(t)
	wait := handOffWait
	handOffWait = 50 * time.Millisecond
	t.Cleanup(func() { handOffWait = wait })
	c := New()
	hand := func(message string) (bool, error) {
		return c.HandOff(context.Background(), "s1", "test", "Mail", "", message)
	}
	press := func(token string, choice int) {
		t.Helper()
		c.mu.Lock()
		r := c.waiting[token]
		c.mu.Unlock()
		if r == nil || !c.finish(r, choice, "answered_on_mac") {
			t.Fatal("the panel takes no answer")
		}
	}
	for _, done := range []bool{true, false} {
		if _, err := hand("Sign in"); err == nil {
			t.Fatal("the call did not return before the agent's limit")
		}
		token := b.next(t)
		if b.isHidden(token) {
			t.Fatal("the panel closed with the call")
		}
		if _, err := hand("Sign in"); err == nil || len(b.shown) != 0 {
			t.Fatalf("the second call did not join the open panel (%v)", err)
		}
		press(token, map[bool]int{true: 1, false: 0}[done])
		if got, err := hand("Sign in"); err != nil || got != done {
			t.Fatalf("pressed between two calls: got %v, %v", got, err)
		}
	}

	if _, err := hand("Type the code"); err == nil {
		t.Fatal("an answer to another request counted")
	}
	token := b.next(t)
	c.EndSession("s1")
	if !b.isHidden(token) {
		t.Fatal("the panel stays after its agent has gone")
	}
}

// Nine approvals at once (Codex asked which windows are open, 2026-12-12) stacked past the
// edge of the screen, and the two nobody could see ran out while Codex waited for them.
// Those without room wait for their turn with their time not running; a countdown does not
// wait behind them; answered from the phone or taken back by a pause, they never show.
func TestBannersWaitForRoom(t *testing.T) {
	b := fakeBanners(t)
	bannerRoom = func() float64 { return 3*130 + 150 }
	c := New()
	var calls []<-chan error
	for i := range 9 {
		calls = append(calls, approving(context.Background(), c, "s", fmt.Sprintf("app%d", i)))
	}
	none := func(what string) {
		t.Helper()
		select {
		case <-b.shown:
			t.Fatalf("%s: a banner showed without room", what)
		case <-time.After(100 * time.Millisecond):
		}
	}
	shown := []string{b.next(t), b.next(t), b.next(t)}
	none("three banners fill the screen")

	sub := c.Subscribe(nil)
	defer c.Unsubscribe(sub)
	waiting := *(<-sub.C).Requests
	if len(waiting) != 9 {
		t.Fatalf("subscribers see %d of 9 requests", len(waiting))
	}
	var queued []string
	for _, w := range waiting {
		c.mu.Lock()
		running := !c.waiting[w.ID].alone.IsZero()
		c.mu.Unlock()
		if slices.Contains(shown, w.ID) != running {
			t.Fatalf("shown %v, but its time runs: %v", !running, running)
		}
		if !running {
			queued = append(queued, w.ID)
		}
	}

	answer := func(token string) {
		t.Helper()
		if err := c.Respond(Answer{ID: token, Action: "allow_session"}); err != nil {
			t.Fatal(err)
		}
	}
	answer(queued[0])
	none("one that waits was answered")
	answer(shown[0])
	if token := b.next(t); token == queued[0] {
		t.Fatal("a banner answered before its turn showed")
	}
	none("one banner took the place of another")

	countdown := make(chan int, 1)
	go func() { countdown <- c.countdown(platform.PromptSpec{Title: "Quit", Countdown: 2}) }()
	b.next(t)

	c.SetPaused(true)
	for _, call := range calls {
		returned(t, call, "paused")
	}
	if len(b.shown) != 0 || <-countdown != -1 {
		t.Fatal("pausing left a banner")
	}
}

func TestAlwaysSaveFailureReportsEffectiveAction(t *testing.T) {
	b := fakeBanners(t)
	if err := os.WriteFile(configPath(), []byte(`{"allow": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := New()
	sub := c.Subscribe(nil)
	defer c.Unsubscribe(sub)
	<-sub.C // snapshot

	done := approving(context.Background(), c, "s1", "com.example.app")
	token := b.next(t)
	<-sub.C // request.opened

	res, err := c.RespondDetail(Answer{ID: token, Action: "allow_always"})
	if err != nil {
		t.Fatalf("RespondDetail: %v", err)
	}
	if res.Action != "allow_session" || res.SaveError == "" {
		t.Fatalf("got %+v, want downgraded action allow_session and non-empty SaveError", res)
	}
	ev := <-sub.C
	if ev.Type != "request.closed" || ev.Action != "allow_session" || ev.SaveError == "" {
		t.Fatalf("closed event = %+v, want allow_session and SaveError", ev)
	}
	if err := <-done; err != nil {
		t.Fatalf("approval for this session failed: %v", err)
	}
}

func TestTrailingDotSiteCannotBypassDeny(t *testing.T) {
	t.Setenv("UCU_HOME", t.TempDir())
	if err := os.WriteFile(configPath(), []byte(`{"allow":["site:*"],"deny":["site:https://bank.example","site:https://legacy.example.","site:*.corp.example."]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := New()
	for _, id := range []string{
		"site:https://bank.example.",
		"site:https://bank.example.:443",
		"site:https://legacy.example",
		"site:https://legacy.example.",
		"site:https://pay.corp.example",
		"site:https://pay.corp.example.",
	} {
		if !c.Denied(id) || !c.Refused("s1", id) || c.Allowed("s1", id) {
			t.Errorf("site %q bypassed denial: denied=%v refused=%v allowed=%v", id, c.Denied(id), c.Refused("s1", id), c.Allowed("s1", id))
		}
	}
}

func TestAlwaysDenySaveFailureNoticeMentionsTenMinutes(t *testing.T) {
	t.Setenv("UCU_HOME", t.TempDir())
	if err := os.WriteFile(configPath(), []byte(`{"allow": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	show, hide, room := showPrompt, hidePrompt, bannerRoom
	t.Cleanup(func() { showPrompt, hidePrompt, bannerRoom = show, hide, room })
	bannerRoom = func() float64 { return 1e6 }
	hidePrompt = func(string) {}
	notices := make(chan platform.PromptSpec, 4)
	first := true
	showPrompt = func(spec platform.PromptSpec, _ float64) int {
		if first {
			first = false
			return 0 // deny_always on Mac
		}
		notices <- spec
		return 0
	}

	c := New()
	if err := c.Approve(context.Background(), "s1", "test", Subject{ID: "com.example.app", Name: "Example"}); err == nil {
		t.Fatal("expected refusal error")
	}
	select {
	case spec := <-notices:
		if !strings.Contains(spec.Message, "10 minutes") {
			t.Fatalf("save failure notice for always deny = %q, want mention of 10 minutes", spec.Message)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected save failure notice banner")
	}
}
