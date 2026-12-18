//go:build darwin

package platform

import "testing"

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
