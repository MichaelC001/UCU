package control

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ucu/internal/platform"
)

// banners stands in for the Mac's: each stays until it is taken back.
type banners struct {
	mu     sync.Mutex
	open   map[string]chan struct{}
	hidden map[string]bool
	shown  chan string
}

func fakeBanners(t *testing.T) *banners {
	t.Setenv("UCU_HOME", t.TempDir())
	b := &banners{open: map[string]chan struct{}{}, hidden: map[string]bool{}, shown: make(chan string, 16)}
	show, hide := showPrompt, hidePrompt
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
		showPrompt, hidePrompt = show, hide
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, closed := range b.open {
			close(closed)
		}
	})
	return b
}

// next is the banner shown next.
func (b *banners) next(t *testing.T) string {
	t.Helper()
	select {
	case token := <-b.shown:
		return token
	case <-time.After(3 * time.Second):
		t.Fatal("no banner showed")
		return ""
	}
}

func (b *banners) isHidden(token string) bool {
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
