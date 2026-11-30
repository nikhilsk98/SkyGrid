package retry

import (
	"context"
	"errors"
	"testing"
	"time"
)

// maxRand always returns the largest allowed value, so Backoff returns its
// upper bound.
func maxRand(n int64) int64 { return n - 1 }

// zeroRand always returns 0.
func zeroRand(int64) int64 { return 0 }

func TestBackoffBounds(t *testing.T) {
	const base, maxWait = 10 * time.Millisecond, 200 * time.Millisecond
	want := []int64{0, 10, 20, 40, 80, 160, 200} // attempts 1..7, in ms
	for i, w := range want {
		attempt := i + 1
		if got := Backoff(attempt, base, maxWait, maxRand); got != time.Duration(w)*time.Millisecond {
			t.Errorf("attempt %d: upper bound %v, want %v", attempt, got, time.Duration(w)*time.Millisecond)
		}
		if got := Backoff(attempt, base, maxWait, zeroRand); got != 0 {
			t.Errorf("attempt %d: lower bound %v, want 0", attempt, got)
		}
	}
}

func TestBackoffPassesInclusiveRange(t *testing.T) {
	var gotN int64
	Backoff(3, 10*time.Millisecond, 200*time.Millisecond, func(n int64) int64 { gotN = n; return 0 })
	if want := int64(20*time.Millisecond) + 1; gotN != want {
		t.Errorf("rand called with %d, want %d (inclusive upper bound)", gotN, want)
	}
}

func TestBackoffFirstAttemptDoesNotCallRand(t *testing.T) {
	called := false
	for _, a := range []int{-1, 0, 1} {
		if got := Backoff(a, time.Millisecond, time.Second, func(int64) int64 { called = true; return 5 }); got != 0 {
			t.Errorf("attempt %d: %v, want 0", a, got)
		}
	}
	if called {
		t.Error("rand called for attempt <= 1")
	}
}

func TestBackoffLargeAttemptDoesNotOverflow(t *testing.T) {
	for _, a := range []int{40, 64, 65, 100, 1 << 30} {
		if got := Backoff(a, 10*time.Millisecond, 200*time.Millisecond, maxRand); got != 200*time.Millisecond {
			t.Errorf("attempt %d: %v, want capped 200ms", a, got)
		}
	}
	// A huge base must also be capped rather than overflow.
	if got := Backoff(40, time.Duration(1<<62), time.Second, maxRand); got != time.Second {
		t.Errorf("huge base: %v, want 1s", got)
	}
}

func TestSleepCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if err := Sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want context.Canceled", err)
	}
	if time.Since(start) > time.Second {
		t.Error("Sleep did not return promptly on a canceled context")
	}
}

func TestSleepZero(t *testing.T) {
	if err := Sleep(context.Background(), 0); err != nil {
		t.Errorf("Sleep(0) = %v", err)
	}
}
