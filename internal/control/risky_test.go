package control

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"ucu/internal/platform"
)

func nextEventOf(t *testing.T, sub *Subscription, typ string) Event {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev, ok := <-sub.C:
			if !ok {
				t.Fatalf("subscription closed waiting for %s", typ)
			}
			if ev.Type == typ {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s", typ)
		}
	}
}

// Changing an app to Always Deny while the user is away must immediately withdraw any open
// dangerous_action or payment card for that app, reject attempts to approve it, and drop
// stored one-time / payment / session approvals even if the app is later allowed again.
func TestDenyingAppWithdrawsRiskyCard(t *testing.T) {
	b := fakeBanners(t)
	oldIdle, oldWait := userIdle, callWait
	userIdle = func() float64 { return awayAfter.Seconds() + 30 }
	callWait = 50 * time.Millisecond
	t.Cleanup(func() { userIdle, callWait = oldIdle, oldWait })

	c := New()
	const appID = "com.example.mail"
	c.statusAction("allow", appID)

	sub := c.Subscribe(nil)
	defer c.Unsubscribe(sub)
	nextEventOf(t, sub, "snapshot")

	scope := RiskyScope{Subjects: []string{appID}, Key: "click\x00Send\x00101\x00Draft A\x0014", Places: []string{"app:" + appID + ":101"}}
	done := make(chan error, 1)
	go func() {
		done <- c.ConfirmRisky(context.Background(), "s1", "test", "About to click “Send” in Mail", `click "Send"`, "/Applications/Mail.app", scope, nil)
	}()
	opened := nextEventOf(t, sub, "request.opened")
	if opened.Request == nil || opened.Request.Kind != "dangerous_action" {
		t.Fatalf("opened: %+v", opened)
	}
	banner := b.next(t)

	// User sets Mail to Always Deny while the card is open.
	c.statusAction("deny", appID)

	closed := nextEventOf(t, sub, "request.closed")
	if closed.ID != opened.Request.ID || closed.Reason != "withdrawn" {
		t.Fatalf("closed = %+v, want withdrawn for %s", closed, opened.Request.ID)
	}
	if !b.isHidden(banner) {
		t.Fatal("banner stayed open after app was denied")
	}
	if err := c.Respond(Answer{ID: opened.Request.ID, Action: "run"}); err != ErrExpired {
		t.Fatalf("approving card for a denied app returned %v, want ErrExpired", err)
	}
	if err := returned(t, done, "waiting risky call after Always Deny"); err == nil {
		t.Fatal("risky call went ahead after app was set to Always Deny")
	}

	// Editing config.json by hand to deny the app also blocks a stale card on Respond.
	c.statusAction("allow", appID)
	payDone := make(chan error, 1)
	go func() {
		payDone <- c.ConfirmPayment(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Mail.app", []string{appID}, nil)
	}()
	payOpen := nextEventOf(t, sub, "request.opened")
	b.next(t)
	if err := os.WriteFile(configPath(), []byte(`{"deny":["`+appID+`"]}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.Respond(Answer{ID: payOpen.Request.ID, Action: "allow"}); err != ErrExpired {
		t.Fatalf("approving payment card after hand-edited deny returned %v, want ErrExpired", err)
	}
	nextEventOf(t, sub, "request.closed")
	if err := returned(t, payDone, "waiting payment call after hand-edited deny"); err == nil {
		t.Fatal("payment call went ahead after app was denied")
	}

	// An approval granted before Always Deny must not survive if the app is later re-allowed.
	c.statusAction("allow", appID)
	if err := c.ConfirmRisky(context.Background(), "s1", "test", "About to click “Send” in Mail", `click "Send"`, "/Applications/Mail.app", scope, nil); err == nil {
		t.Fatal("call did not return waiting for user")
	}
	late := nextEventOf(t, sub, "request.opened")
	b.next(t)
	if err := c.Respond(Answer{ID: late.Request.ID, Action: "run"}); err != nil {
		t.Fatalf("late respond: %v", err)
	}
	nextEventOf(t, sub, "request.closed")

	c.statusAction("deny", appID)
	c.statusAction("allow", appID)
	if err := c.ConfirmRisky(context.Background(), "s1", "test", "About to click “Send” in Mail", `click "Send"`, "/Applications/Mail.app", scope, nil); err == nil {
		t.Fatal("prior risky approval survived Always Deny and re-allow")
	}
	nextEventOf(t, sub, "request.opened")
	b.next(t)
}

// One away approval of "Send" covers only the exact email button it was asked for: it lets
// one retry of that button through, refuses a second click, never covers another email's
// "Send" button, and is dropped once another mutating action runs in that window or !unchanged.
func TestRiskyApprovalScopedToSingleAction(t *testing.T) {
	b := fakeBanners(t)
	oldIdle, oldWait := userIdle, callWait
	userIdle = func() float64 { return awayAfter.Seconds() + 30 }
	callWait = 50 * time.Millisecond
	t.Cleanup(func() { userIdle, callWait = oldIdle, oldWait })

	c := New()
	const appID = "com.example.mail"
	c.statusAction("allow", appID)
	sub := c.Subscribe(nil)
	defer c.Unsubscribe(sub)
	nextEventOf(t, sub, "snapshot")

	email1 := RiskyScope{Subjects: []string{appID}, Key: "click\x00Send\x00101\x00Draft A\x0014", Places: []string{"app:" + appID + ":101"}}
	email2 := RiskyScope{Subjects: []string{appID}, Key: "click\x00Send\x00102\x00Draft B\x0029", Places: []string{"app:" + appID + ":102"}}

	// Call 1 on Email 1 times out waiting for user; user approves it on phone.
	if err := c.ConfirmRisky(context.Background(), "s1", "test", "About to click “Send” in Mail", `click "Send"`, "/Applications/Mail.app", email1, nil); err == nil {
		t.Fatal("first call did not wait for user")
	}
	ev := nextEventOf(t, sub, "request.opened")
	b.next(t)
	if err := c.Respond(Answer{ID: ev.Request.ID, Action: "run"}); err != nil {
		t.Fatalf("respond: %v", err)
	}
	nextEventOf(t, sub, "request.closed")

	// Clicking "Send" on Email 2 must NOT consume Email 1's approval.
	if err := c.ConfirmRisky(context.Background(), "s1", "test", "About to click “Send” in Mail", `click "Send"`, "/Applications/Mail.app", email2, nil); err == nil {
		t.Fatal("Email 2's Send button silently consumed Email 1's approval")
	}
	ev2 := nextEventOf(t, sub, "request.opened")
	b.next(t)
	_ = c.Respond(Answer{ID: ev2.Request.ID, Action: "cancel"})
	nextEventOf(t, sub, "request.closed")

	// Retrying the exact Email 1 button succeeds ONCE, and a second click asks again.
	if err := c.ConfirmRisky(context.Background(), "s1", "test", "About to click “Send” in Mail", `click "Send"`, "/Applications/Mail.app", email1, nil); err != nil {
		t.Fatalf("exact retry of Email 1 failed: %v", err)
	}
	if err := c.ConfirmRisky(context.Background(), "s1", "test", "About to click “Send” in Mail", `click "Send"`, "/Applications/Mail.app", email1, nil); err == nil {
		t.Fatal("second click of Email 1 reused the already-consumed approval")
	}
	ev3 := nextEventOf(t, sub, "request.opened")
	b.next(t)
	if err := c.Respond(Answer{ID: ev3.Request.ID, Action: "run"}); err != nil {
		t.Fatalf("respond: %v", err)
	}
	nextEventOf(t, sub, "request.closed")

	// A mutating action on Email 1's window (even from another session) invalidates the unused
	// approval for the same button and withdraws open cards (whether waiting or dangling).
	c.InvalidateRisky(email1.Places[0])
	if err := c.ConfirmRisky(context.Background(), "s1", "test", "About to click “Send” in Mail", `click "Send"`, "/Applications/Mail.app", email1, nil); err == nil {
		t.Fatal("approval survived a mutating action on the same window")
	}
	ev4 := nextEventOf(t, sub, "request.opened")
	b.next(t)
	// A mutating action also withdraws an open dangling card (waiters == 0).
	c.InvalidateRisky(email1.Places[0])
	closed := nextEventOf(t, sub, "request.closed")
	if closed.ID != ev4.Request.ID || closed.Reason != "withdrawn" {
		t.Fatalf("mutating window did not withdraw dangling card: %+v", closed)
	}
}

// A mutating action on a tab or window while another call (even from a different session,
// with aside == nil like web tools) is actively waiting on a dangerous_action card must
// immediately withdraw that card and stop the waiting call from going ahead.
func TestMutationWithdrawsWaitingRiskyCardAcrossSessions(t *testing.T) {
	b := fakeBanners(t)
	oldIdle := userIdle
	userIdle = func() float64 { return awayAfter.Seconds() + 30 }
	t.Cleanup(func() { userIdle = oldIdle })

	c := New()
	const siteID = "site:https://mail.example"
	c.statusAction("allow", siteID)
	sub := c.Subscribe(nil)
	defer c.Unsubscribe(sub)
	nextEventOf(t, sub, "snapshot")

	scope := RiskyScope{Subjects: []string{siteID}, Key: "tab:5\x0014\x00Send", Places: []string{"tab:5"}}
	done := make(chan error, 1)
	go func() {
		done <- c.ConfirmRisky(context.Background(), "s1", "test", "About to click “Send”", `click "Send"`, "/Applications/Chrome.app", scope, nil)
	}()
	opened := nextEventOf(t, sub, "request.opened")
	banner := b.next(t)

	// Another call mutates tab 5 while s1 is actively waiting on the card.
	c.InvalidateRisky("tab:5")

	closed := nextEventOf(t, sub, "request.closed")
	if closed.ID != opened.Request.ID || closed.Reason != "withdrawn" {
		t.Fatalf("closed = %+v, want withdrawn for %s", closed, opened.Request.ID)
	}
	if !b.isHidden(banner) {
		t.Fatal("banner stayed open after tab mutated")
	}
	if err := c.Respond(Answer{ID: opened.Request.ID, Action: "run"}); err != ErrExpired {
		t.Fatalf("late approval after mutation returned %v, want ErrExpired", err)
	}
	err := returned(t, done, "waiting risky call after tab mutation")
	if err == nil {
		t.Fatal("waiting risky call went ahead after tab mutated")
	}
	if !strings.Contains(err.Error(), "another call used the app") {
		t.Fatalf("unexpected error after mutation: %v", err)
	}

	// Bidirectional desktop <-> web crossover: desktop mutation withdraws a web card and
	// web mutation withdraws a desktop card.
	webScope := RiskyScope{Subjects: []string{siteID}, Key: "tab:5\x0014\x00Send", Places: []string{"tab:5", "desktop:com.google.Chrome"}}
	doneWeb := make(chan error, 1)
	go func() {
		doneWeb <- c.ConfirmRisky(context.Background(), "s1", "test", "About to click “Send”", `click "Send"`, "/Applications/Chrome.app", webScope, nil)
	}()
	openedWeb := nextEventOf(t, sub, "request.opened")
	b.next(t)
	c.InvalidateRisky("app:com.google.Chrome:42", "app:com.google.Chrome", "desktop:com.google.Chrome")
	if cl := nextEventOf(t, sub, "request.closed"); cl.ID != openedWeb.Request.ID || cl.Reason != "withdrawn" {
		t.Fatalf("desktop mutation did not withdraw web card: %+v", cl)
	}
	if err := returned(t, doneWeb, "web call after desktop mutation"); err == nil {
		t.Fatal("web call proceeded after desktop mutation on browser")
	}

	c.statusAction("allow", "com.google.Chrome")
	deskScope := RiskyScope{Subjects: []string{"com.google.Chrome"}, Key: "win:42\x00Send", Places: []string{"app:com.google.Chrome:42", "web:com.google.Chrome"}}
	doneDesk := make(chan error, 1)
	go func() {
		doneDesk <- c.ConfirmRisky(context.Background(), "s1", "test", "About to click “Send”", `click "Send"`, "/Applications/Chrome.app", deskScope, nil)
	}()
	openedDesk := nextEventOf(t, sub, "request.opened")
	b.next(t)
	c.InvalidateRisky("tab:5", "web:com.google.Chrome")
	if cl := nextEventOf(t, sub, "request.closed"); cl.ID != openedDesk.Request.ID || cl.Reason != "withdrawn" {
		t.Fatalf("web mutation did not withdraw desktop card: %+v", cl)
	}
	if err := returned(t, doneDesk, "desktop call after web mutation"); err == nil {
		t.Fatal("desktop call proceeded after web mutation on browser")
	}
}

// Approving a checkout page in one app must not carry over to the same URL in another app.
func TestPaymentApprovalScopedToApp(t *testing.T) {
	b := fakeBanners(t)
	oldIdle, oldWait := userIdle, callWait
	userIdle = func() float64 { return awayAfter.Seconds() + 30 }
	callWait = 50 * time.Millisecond
	t.Cleanup(func() { userIdle, callWait = oldIdle, oldWait })

	c := New()
	const appA, appB = "com.example.browserA", "com.example.browserB"
	c.statusAction("allow", appA)
	c.statusAction("allow", appB)
	sub := c.Subscribe(nil)
	defer c.Unsubscribe(sub)
	nextEventOf(t, sub, "snapshot")

	if err := c.ConfirmPayment(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/A.app", []string{appA}, nil); err == nil {
		t.Fatal("first payment call did not wait for user")
	}
	ev := nextEventOf(t, sub, "request.opened")
	b.next(t)
	if err := c.Respond(Answer{ID: ev.Request.ID, Action: "allow"}); err != nil {
		t.Fatalf("respond: %v", err)
	}
	nextEventOf(t, sub, "request.closed")

	// Same app reuses the 10-minute payment grant.
	if err := c.ConfirmPayment(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/A.app", []string{appA}, nil); err != nil {
		t.Fatalf("same app payment call failed: %v", err)
	}
	// Different app with the same checkout URL must ask again.
	if err := c.ConfirmPayment(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/B.app", []string{appB}, nil); err == nil {
		t.Fatal("payment approval from app A leaked into app B")
	}
	evB := nextEventOf(t, sub, "request.opened")
	b.next(t)
	_ = c.Respond(Answer{ID: evB.Request.ID, Action: "block"})
	nextEventOf(t, sub, "request.closed")
}

// Local (non-away) risky confirmation with "Go Ahead Now" or countdown completion must
// succeed without panicking or leaving c.mu locked, and subsequent approval checks must work.
func TestLocalRiskyCountdownProceedsAndKeepsLockHealthy(t *testing.T) {
	_ = fakeBanners(t)
	oldIdle := userIdle
	userIdle = func() float64 { return 0 } // user is at the Mac -> local 2s countdown
	t.Cleanup(func() { userIdle = oldIdle })

	c := New()
	const appID = "com.example.mail"
	c.statusAction("allow", appID)

	scope := RiskyScope{Subjects: []string{appID}, Key: "click\x00Send\x00101\x00Draft A\x0014", Places: []string{"app:" + appID + ":101"}}
	for _, tc := range []struct {
		name    string
		choose  func(platform.PromptSpec) int
		wantErr bool
	}{
		{"manual Go Ahead Now", func(platform.PromptSpec) int { return 1 }, false},
		{"countdown completes with default", func(s platform.PromptSpec) int { return s.Default }, false},
		{"manual Cancel", func(platform.PromptSpec) int { return 0 }, true},
		{"mutated during local countdown returns errChanged", func(platform.PromptSpec) int {
			c.InvalidateRisky(scope.Places[0])
			return 1
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldShow := showPrompt
			showPrompt = func(spec platform.PromptSpec, _ float64) int { return tc.choose(spec) }
			t.Cleanup(func() { showPrompt = oldShow })

			done := make(chan error, 1)
			go func() {
				defer func() {
					if r := recover(); r != nil {
						done <- &panicErr{r}
					}
				}()
				done <- c.ConfirmRisky(context.Background(), "s1", "test", "About to click “Send” in Mail", `click "Send"`, "/Applications/Mail.app", scope, nil)
			}()
			err := returned(t, done, tc.name)
			if tc.wantErr {
				if err == nil {
					t.Fatal("cancelled local countdown returned nil")
				}
			} else if err != nil {
				t.Fatalf("local countdown returned unexpected error: %v", err)
			}
			// Verify c.mu is not wedged after local countdown finishes.
			lockOK := make(chan bool, 1)
			go func() { lockOK <- c.Allowed("s1", appID) }()
			select {
			case ok := <-lockOK:
				if !ok {
					t.Fatal("app unexpectedly not allowed after local countdown")
				}
			case <-time.After(time.Second):
				t.Fatal("controller lock deadlocked after local risky countdown")
			}
		})
	}
}

type panicErr struct{ v any }

func (e *panicErr) Error() string { return "panic: " + strings.TrimSpace(fmt.Sprint(e.v)) }

// When another call used the app while the user was deciding (!unchanged), the approval must
// be dropped instead of left in c.once for a later call to consume.
func TestRiskyApprovalNotLeftBehindAfterAppChanged(t *testing.T) {
	b := fakeBanners(t)
	oldIdle := userIdle
	userIdle = func() float64 { return awayAfter.Seconds() + 30 }
	t.Cleanup(func() { userIdle = oldIdle })

	c := New()
	const appID = "com.example.mail"
	c.statusAction("allow", appID)
	sub := c.Subscribe(nil)
	defer c.Unsubscribe(sub)
	nextEventOf(t, sub, "snapshot")

	scope := RiskyScope{Subjects: []string{appID}, Key: "click\x00Send\x00101\x00Draft A\x0014", Places: []string{"app:" + appID + ":101"}}
	changedAside := func() func() bool { return func() bool { return false } }
	done := make(chan error, 1)
	go func() {
		done <- c.ConfirmRisky(context.Background(), "s1", "test", "About to click “Send” in Mail", `click "Send"`, "/Applications/Mail.app", scope, changedAside)
	}()
	opened := nextEventOf(t, sub, "request.opened")
	b.next(t)
	if err := c.Respond(Answer{ID: opened.Request.ID, Action: "run"}); err != nil {
		t.Fatalf("respond: %v", err)
	}
	if err := returned(t, done, "changed app"); err == nil {
		t.Fatal("call went ahead despite app changing")
	}

	// A subsequent call must ask again instead of consuming a leftover one-time grant.
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := c.ConfirmRisky(ctx, "s1", "test", "About to click “Send” in Mail", `click "Send"`, "/Applications/Mail.app", scope, nil); err == nil {
		t.Fatal("subsequent call silently consumed the leftover approval after !unchanged")
	}
}

// ConfirmPaymentScoped (used by cross-window drag) must withdraw open payment cards and
// drop stored grants when either endpoint mutates, keep distinct drag items separate, and
// leave plain ConfirmPayment's 10-minute per-page cache intact and isolated.
func TestConfirmPaymentScopedMutationWithdrawAndPlainCacheKept(t *testing.T) {
	b := fakeBanners(t)
	c := New()
	const srcApp = "com.apple.finder"
	const dstApp = "com.google.Chrome"
	c.statusAction("allow", srcApp)
	c.statusAction("allow", dstApp)
	sub := c.Subscribe(nil)
	defer c.Unsubscribe(sub)
	nextEventOf(t, sub, "snapshot")

	srcPlace := "app:" + srcApp + ":11"
	dstWinPlace := "app:" + dstApp + ":22"
	dstWebPlace := "web:" + dstApp
	scopeA := RiskyScope{
		Subjects: []string{srcApp, dstApp},
		Key:      "from:finder:11:1:fileA\x00to:chrome:22:7:upload",
		Places:   []string{srcPlace, dstWinPlace, dstWebPlace},
	}
	scopeB := RiskyScope{
		Subjects: []string{srcApp, dstApp},
		Key:      "from:finder:11:2:fileB\x00to:chrome:22:7:upload",
		Places:   []string{srcPlace, dstWinPlace, dstWebPlace},
	}

	// 1. Plain ConfirmPayment approved once stays cached for 10m and is NOT reused by scoped cross-drag.
	donePlain := make(chan error, 1)
	go func() {
		donePlain <- c.ConfirmPayment(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", []string{dstApp}, nil)
	}()
	openedPlain := nextEventOf(t, sub, "request.opened")
	b.next(t)
	if err := c.Respond(Answer{ID: openedPlain.Request.ID, Action: "allow"}); err != nil {
		t.Fatalf("respond plain payment: %v", err)
	}
	nextEventOf(t, sub, "request.closed")
	if err := returned(t, donePlain, "plain payment"); err != nil {
		t.Fatalf("plain payment failed: %v", err)
	}

	// 2. Scoped payment must still ask, and mutating the source window withdraws the open card.
	doneA := make(chan error, 1)
	go func() {
		doneA <- c.ConfirmPaymentScoped(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", scopeA, nil)
	}()
	openedA := nextEventOf(t, sub, "request.opened")
	b.next(t)
	c.InvalidateRisky(srcPlace)
	closedA := nextEventOf(t, sub, "request.closed")
	if closedA.ID != openedA.Request.ID || closedA.Reason != "withdrawn" {
		t.Fatalf("expected scoped payment card withdrawn on source mutation, got %+v", closedA)
	}
	if err := returned(t, doneA, "withdrawn scoped payment"); err == nil {
		t.Fatal("scoped payment succeeded despite source mutation while waiting")
	}
	if err := c.Respond(Answer{ID: openedA.Request.ID, Action: "allow"}); err != ErrExpired {
		t.Fatalf("late answer to withdrawn scoped payment = %v, want ErrExpired", err)
	}

	// 3. Mutating destination via web channel withdraws the waiting card too.
	doneWeb := make(chan error, 1)
	go func() {
		doneWeb <- c.ConfirmPaymentScoped(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", scopeA, nil)
	}()
	openedWeb := nextEventOf(t, sub, "request.opened")
	b.next(t)
	c.InvalidateRisky("tab:9", dstWebPlace)
	closedWeb := nextEventOf(t, sub, "request.closed")
	if closedWeb.ID != openedWeb.Request.ID || closedWeb.Reason != "withdrawn" {
		t.Fatalf("expected scoped payment card withdrawn on web mutation, got %+v", closedWeb)
	}
	if err := returned(t, doneWeb, "web-withdrawn scoped payment"); err == nil {
		t.Fatal("scoped payment succeeded despite destination web mutation while waiting")
	}

	// 4. Create an unconsumed late approval for scopeA (caller returns after callWait, then
	// user allows): scopeB must NOT consume it, mutating source must clear it so scopeA must
	// re-prompt, while plain ConfirmPayment's 10m cache remains valid throughout.
	oldWait := callWait
	callWait = 50 * time.Millisecond
	t.Cleanup(func() { callWait = oldWait })
	if err := c.ConfirmPaymentScoped(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", scopeA, nil); err == nil {
		t.Fatal("initial scoped payment call did not wait for answer")
	}
	openedAllow := nextEventOf(t, sub, "request.opened")
	b.next(t)
	if err := c.Respond(Answer{ID: openedAllow.Request.ID, Action: "allow"}); err != nil {
		t.Fatalf("respond scoped allow: %v", err)
	}
	nextEventOf(t, sub, "request.closed")

	// Trying scopeB while scopeA's late approval sits unconsumed must still prompt.
	if err := c.ConfirmPaymentScoped(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", scopeB, nil); err == nil {
		t.Fatal("different drag item scopeB reused scopeA's unconsumed scoped payment approval")
	}
	openedB := nextEventOf(t, sub, "request.opened")
	b.next(t)
	_ = c.Respond(Answer{ID: openedB.Request.ID, Action: "block"})
	nextEventOf(t, sub, "request.closed")

	// Mutating source clears scopeA's unconsumed late approval so retrying scopeA must ask again.
	c.InvalidateRisky(srcPlace)
	if err := c.ConfirmPaymentScoped(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", scopeA, nil); err == nil {
		t.Fatal("scopeA reused its unconsumed payment approval after source window mutated")
	}
	openedA2 := nextEventOf(t, sub, "request.opened")
	b.next(t)
	_ = c.Respond(Answer{ID: openedA2.Request.ID, Action: "block"})
	nextEventOf(t, sub, "request.closed")

	// Plain ConfirmPayment cache is still valid (not invalidated by cross-drag scoped mutations).
	if err := c.ConfirmPayment(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", []string{dstApp}, nil); err != nil {
		t.Fatalf("plain ConfirmPayment 10-minute cache was unexpectedly cleared: %v", err)
	}
}

// ConfirmPaymentScoped grants a single use: when two identical cross-window drags wait on the
// same payment card concurrently, one "allow" must let at most one of them proceed. A late
// approval arriving with no waiter left must still be consumable once by the next retry (and
// not twice), while plain ConfirmPayment's 10-minute cache remains unchanged.
func TestConfirmPaymentScopedSingleUseAcrossConcurrentWaiters(t *testing.T) {
	b := fakeBanners(t)
	oldWait := callWait
	callWait = 50 * time.Millisecond
	t.Cleanup(func() { callWait = oldWait })

	c := New()
	const srcApp = "com.apple.finder"
	const dstApp = "com.google.Chrome"
	c.statusAction("allow", srcApp)
	c.statusAction("allow", dstApp)
	sub := c.Subscribe(nil)
	defer c.Unsubscribe(sub)
	nextEventOf(t, sub, "snapshot")

	scope := RiskyScope{
		Subjects: []string{srcApp, dstApp},
		Key:      "from:finder:11:1:AXRow::invoice.pdf:Order 1\x00to:chrome:22:7:AXButton::Upload:Order 1",
		Places:   []string{"app:" + srcApp + ":11", "app:" + dstApp + ":22", "web:" + dstApp},
	}

	// 1. Two concurrent identical calls share one payment card: one allow must admit only ONE.
	done1 := make(chan error, 1)
	done2 := make(chan error, 1)
	go func() {
		done1 <- c.ConfirmPaymentScoped(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", scope, nil)
	}()
	opened := nextEventOf(t, sub, "request.opened")
	b.next(t)
	// Start second identical call while the first is still waiting on the open card.
	go func() {
		done2 <- c.ConfirmPaymentScoped(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", scope, nil)
	}()
	// Wait until the second call has joined the same pending request.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		r := c.waiting[opened.Request.ID]
		waiters := 0
		if r != nil {
			waiters = r.waiters
		}
		c.mu.Unlock()
		if waiters >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := c.Respond(Answer{ID: opened.Request.ID, Action: "allow"}); err != nil {
		t.Fatalf("respond allow: %v", err)
	}
	nextEventOf(t, sub, "request.closed")
	err1 := returned(t, done1, "concurrent waiter 1")
	err2 := returned(t, done2, "concurrent waiter 2")
	passed := 0
	if err1 == nil {
		passed++
	}
	if err2 == nil {
		passed++
	}
	if passed != 1 {
		t.Fatalf("concurrent payment waiters passed=%d (err1=%v err2=%v), want exactly 1", passed, err1, err2)
	}

	// 2. Late approval with no waiter left: next retry consumes it ONCE, second retry asks again.
	if err := c.ConfirmPaymentScoped(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", scope, nil); err == nil {
		t.Fatal("first call after single-use approval did not wait for a new answer")
	}
	opened2 := nextEventOf(t, sub, "request.opened")
	b.next(t)
	if err := c.Respond(Answer{ID: opened2.Request.ID, Action: "allow"}); err != nil {
		t.Fatalf("respond late allow: %v", err)
	}
	nextEventOf(t, sub, "request.closed")
	if err := c.ConfirmPaymentScoped(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", scope, nil); err != nil {
		t.Fatalf("first retry after late approval failed: %v", err)
	}
	if err := c.ConfirmPaymentScoped(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", scope, nil); err == nil {
		t.Fatal("second retry reused an already-consumed late scoped payment approval")
	}
	opened3 := nextEventOf(t, sub, "request.opened")
	b.next(t)
	_ = c.Respond(Answer{ID: opened3.Request.ID, Action: "block"})
	nextEventOf(t, sub, "request.closed")

	// 3. Plain ConfirmPayment still allows repeated actions for 10 minutes after one allow.
	doneP := make(chan error, 1)
	go func() {
		doneP <- c.ConfirmPayment(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", []string{dstApp}, nil)
	}()
	openedP := nextEventOf(t, sub, "request.opened")
	b.next(t)
	if err := c.Respond(Answer{ID: openedP.Request.ID, Action: "allow"}); err != nil {
		t.Fatalf("respond plain allow: %v", err)
	}
	nextEventOf(t, sub, "request.closed")
	if err := returned(t, doneP, "plain payment"); err != nil {
		t.Fatalf("plain payment failed: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := c.ConfirmPayment(context.Background(), "s1", "test", "shop.example/checkout", "/Applications/Google Chrome.app", []string{dstApp}, nil); err != nil {
			t.Fatalf("plain payment reuse #%d failed: %v", i+1, err)
		}
	}
}
