// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import (
	"math"
	"time"
)

// Time is a monotonic timestamp in nanoseconds from an arbitrary origin, such
// as boot. The package never reads a clock: every call that depends on time
// takes the current Time from the caller, which must not decrease between
// calls on the same object. If it does, deadlines are simply reached later.
type Time int64

// Add returns t+d, saturating instead of overflowing.
func (t Time) Add(d time.Duration) Time {
	if d > 0 && t > math.MaxInt64-Time(d) {
		return math.MaxInt64
	}
	if d < 0 && t < math.MinInt64-Time(d) {
		return math.MinInt64
	}
	return t + Time(d)
}

// Before reports whether t is earlier than u.
func (t Time) Before(u Time) bool { return t < u }
