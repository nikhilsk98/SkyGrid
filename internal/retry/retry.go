// Package retry implements the "full jitter" backoff from docs/design.md
// section 5.
package retry

import (
	"context"
	"time"
)

// maxShift caps the exponent so base << shift cannot overflow. 2^30 times
// any sane base is far above any sane max, so the cap never changes results.
const maxShift = 30

// Backoff returns how long to wait before attempt number attempt (1-based).
// There is no wait before the first attempt. Before attempt n >= 2 it is a
// uniformly random duration in [0, min(max, base * 2^(n-2))], inclusive.
//
// randInt63n must behave like math/rand/v2.Int64N: given n > 0 it returns a
// value in [0, n). Tests inject a deterministic function.
func Backoff(attempt int, base, maxWait time.Duration, randInt63n func(int64) int64) time.Duration {
	if attempt <= 1 || base <= 0 || maxWait <= 0 {
		return 0
	}
	shift := min(attempt-2, maxShift)
	upper := base << shift
	if upper > maxWait || upper <= 0 { // upper <= 0 means it overflowed
		upper = maxWait
	}
	// +1 makes the upper bound inclusive.
	return time.Duration(randInt63n(int64(upper) + 1))
}

// Sleep waits for d, or returns ctx.Err() if the context ends first.
func Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
