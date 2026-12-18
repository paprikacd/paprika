//go:build !vke_profiler_e2e

package main

import "time"

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }

func (systemClock) NewTicker(interval time.Duration) Ticker {
	return &systemTicker{ticker: time.NewTicker(interval)}
}

type systemTicker struct{ ticker *time.Ticker }

func (ticker *systemTicker) C() <-chan time.Time { return ticker.ticker.C }
func (ticker *systemTicker) Stop()               { ticker.ticker.Stop() }

func defaultClock() Clock { return systemClock{} }
