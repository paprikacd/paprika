package stream

import (
	"sync/atomic"
	"time"
)

// testClock is a clock a test moves by hand. The engine's own sweep reads the
// clock from another goroutine, so a plain time variable would be a data race.
type testClock struct{ nanos atomic.Int64 }

func newTestClock(start time.Time) *testClock {
	c := &testClock{}
	c.nanos.Store(start.UnixNano())
	return c
}

func (c *testClock) Now() time.Time { return time.Unix(0, c.nanos.Load()).UTC() }

// Advance moves the clock on and returns its new time.
func (c *testClock) Advance(d time.Duration) time.Time {
	return time.Unix(0, c.nanos.Add(int64(d))).UTC()
}
