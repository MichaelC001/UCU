//go:build darwin

package platform

import (
	"sync"
	"sync/atomic"
	"testing"
)

// Chrome 154 on macOS 27 returns kAXErrorAttributeUnsupported (-25205) for
// AXManualAccessibility and kAXErrorNotImplemented (-25208) for AXEnhancedUserInterface
// even while turning on its asynchronous web accessibility tree. The first enable attempt
// must still be treated as freshly enabled with a bounded warmup window so ucu_ax_snapshot
// waits for the web tree instead of returning chrome-only elements.
func TestWebAXEnableWarmupOnNonSuccess(t *testing.T) {
	const key = "test-chrome-154:1.0"
	webAXStateReset(key)
	t.Cleanup(func() { webAXStateReset(key) })

	// 1. First enable on Chrome 154 returning kAXErrorNotImplemented (-25208):
	// must report fresh=true and start the bounded warmup clock (age >= 0).
	fresh, calls := webAXEnableProbe(key, true, -25208, 100.0)
	if !fresh || calls != 1 {
		t.Fatalf("first non-success enable: fresh=%v calls=%d, want true/1", fresh, calls)
	}
	if a := webAXWarmupAge(key, 100.3); a < 0 || a > 1.0 {
		t.Fatalf("warmup age after 0.3s = %.2f, want ~0.3", a)
	}

	// 2. Within 2 s, a second snapshot must not re-send AX attributes and must not reset warmup.
	fresh, calls = webAXEnableProbe(key, true, -25208, 101.0)
	if fresh || calls != 0 {
		t.Fatalf("second call within 2s: fresh=%v calls=%d, want false/0", fresh, calls)
	}

	// 3. Past 2 s, one retry is allowed when still unconfirmed, but warmup must remain bounded
	// (original firstAt is NOT reset on another failure, so age exceeds 4 s and waiting ends).
	fresh, calls = webAXEnableProbe(key, true, -25208, 102.5)
	if fresh || calls != 1 {
		t.Fatalf("retry after 2s still failing: fresh=%v calls=%d, want false/1", fresh, calls)
	}
	if a := webAXWarmupAge(key, 104.5); a < 4.0 {
		t.Fatalf("warmup age at t+4.5s = %.2f, want >= 4.0 so waiting stays bounded", a)
	}

	// 4. Retries are bounded too: once max retries are exhausted, no further IPC calls are made.
	for now := 105.0; now <= 120.0; now += 3.0 {
		webAXEnableProbe(key, true, -25208, now)
	}
	fresh, calls = webAXEnableProbe(key, true, -25208, 130.0)
	if fresh || calls != 0 {
		t.Fatalf("after retry budget exhausted: fresh=%v calls=%d, want false/0", fresh, calls)
	}

	// 5. Non-Chromium processes never enter warmup and are remembered as non-Chromium.
	const nonChrom = "test-finder:2.0"
	webAXStateReset(nonChrom)
	t.Cleanup(func() { webAXStateReset(nonChrom) })
	fresh, calls = webAXEnableProbe(nonChrom, false, 0, 200.0)
	if fresh || calls != 0 || webAXWarmupAge(nonChrom, 200.0) >= 0 {
		t.Fatalf("non-Chromium: fresh=%v calls=%d age=%.2f, want false/0/<0", fresh, calls, webAXWarmupAge(nonChrom, 200.0))
	}

	// 6. Slow-starting Chromium: fails transiently at t=300 (-25204), succeeds at t=302.5 (0),
	// then stops retrying permanently.
	const slowKey = "test-slow-chrom:3.0"
	webAXStateReset(slowKey)
	t.Cleanup(func() { webAXStateReset(slowKey) })
	fresh, calls = webAXEnableProbe(slowKey, true, -25204, 300.0)
	if !fresh || calls != 1 {
		t.Fatalf("slow Chromium initial: fresh=%v calls=%d, want true/1", fresh, calls)
	}
	fresh, calls = webAXEnableProbe(slowKey, true, 0, 302.5)
	if !fresh || calls != 1 {
		t.Fatalf("slow Chromium newly succeeded retry: fresh=%v calls=%d, want true/1", fresh, calls)
	}
	if a := webAXWarmupAge(slowKey, 302.8); a < 0 || a > 1.0 {
		t.Fatalf("slow Chromium warmup age after confirmed retry = %.2f, want ~0.3", a)
	}
	fresh, calls = webAXEnableProbe(slowKey, true, 0, 310.0)
	if fresh || calls != 0 {
		t.Fatalf("slow Chromium after confirmed success: fresh=%v calls=%d, want false/0", fresh, calls)
	}
}

// Concurrent snapshots of the same Chromium process must claim an attempt under the lock
// before calling AXUIElementSetAttributeValue so parallel callers never breach the 2-second
// retry gap or the 3-attempt lifetime cap.
func TestWebAXEnableConcurrentAttemptCap(t *testing.T) {
	const key = "test-chrome-concurrent:4.0"
	webAXStateReset(key)
	t.Cleanup(func() { webAXStateReset(key) })

	runBurst := func(now float64) (freshCount, callCount int) {
		const workers = 8
		start := make(chan struct{})
		var wg sync.WaitGroup
		var fresh, calls atomic.Int32
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				<-start
				f, c := webAXEnableProbeDelay(key, true, -25208, now, 25)
				if f {
					fresh.Add(1)
				}
				calls.Add(int32(c))
			}()
		}
		close(start)
		wg.Wait()
		return int(fresh.Load()), int(calls.Load())
	}

	// Burst 1 (initial enable): exactly one caller sends the AX attribute and marks warmup fresh.
	f, c := runBurst(400.0)
	if f != 1 || c != 1 {
		t.Fatalf("initial concurrent burst: fresh=%d calls=%d, want 1/1", f, c)
	}
	// Burst 2 (past 2 s gap, attempt 2): exactly one caller retries, fresh stays 0.
	f, c = runBurst(402.5)
	if f != 0 || c != 1 {
		t.Fatalf("second concurrent burst: fresh=%d calls=%d, want 0/1", f, c)
	}
	// Burst 3 (past 2 s gap, attempt 3): final allowed retry, exactly one caller.
	f, c = runBurst(405.0)
	if f != 0 || c != 1 {
		t.Fatalf("third concurrent burst: fresh=%d calls=%d, want 0/1", f, c)
	}
	// Burst 4 (budget exhausted): zero callers invoke the AX attribute.
	f, c = runBurst(408.0)
	if f != 0 || c != 0 {
		t.Fatalf("post-cap concurrent burst: fresh=%d calls=%d, want 0/0", f, c)
	}
}
