//go:build vke_profiler_e2e

package main

import (
	"sync"
	"time"
)

type fixtureClock struct {
	mu    sync.Mutex
	start time.Time
}

func (clock *fixtureClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.start
}

func (clock *fixtureClock) NewTicker(interval time.Duration) Ticker {
	const fixtureDuration = 24 * time.Hour
	slots := int(fixtureDuration / interval)
	channel := make(chan time.Time, slots)
	start := clock.Now()
	ticks := make([]time.Time, slots)
	for slot := 1; slot <= slots; slot++ {
		ticks[slot-1] = start.Add(time.Duration(slot) * interval)
		channel <- ticks[slot-1]
	}
	close(channel)
	return &fixtureTicker{channel: channel, clock: clock, ticks: ticks}
}

type fixtureTicker struct {
	channel <-chan time.Time
	clock   *fixtureClock
	ticks   []time.Time
	reads   int
}

func (ticker *fixtureTicker) C() <-chan time.Time {
	if ticker.reads < len(ticker.ticks) {
		ticker.clock.mu.Lock()
		ticker.clock.start = ticker.ticks[ticker.reads]
		ticker.clock.mu.Unlock()
		ticker.reads++
	}
	return ticker.channel
}
func (*fixtureTicker) Stop() {}

func defaultClock() Clock {
	return &fixtureClock{start: time.Date(2026, time.August, 1, 0, 0, 0, 0, time.UTC)}
}
