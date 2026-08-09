//go:build vke_profiler_e2e

package main

import "time"

type fixtureClock struct{ start time.Time }

func (clock fixtureClock) Now() time.Time { return clock.start }

func (clock fixtureClock) NewTicker(interval time.Duration) Ticker {
	const fixtureDuration = 24 * time.Hour
	slots := int(fixtureDuration / interval)
	channel := make(chan time.Time, slots)
	for slot := 1; slot <= slots; slot++ {
		channel <- clock.start.Add(time.Duration(slot) * interval)
	}
	close(channel)
	return &fixtureTicker{channel: channel}
}

type fixtureTicker struct{ channel <-chan time.Time }

func (ticker *fixtureTicker) C() <-chan time.Time { return ticker.channel }
func (*fixtureTicker) Stop()                      {}

func defaultClock() Clock {
	return fixtureClock{start: time.Date(2026, time.August, 1, 0, 0, 0, 0, time.UTC)}
}
