// Package testutil provides small, shared helpers for deterministic performance,
// allocation, and race-aware unit tests across Paprika packages.
package testutil

import (
	"runtime/debug"
	"sync"
	"testing"
)

var (
	raceOnce    sync.Once
	raceEnabled bool
)

// RaceEnabled reports whether the current test binary was compiled with -race.
func RaceEnabled() bool {
	raceOnce.Do(func() {
		info, ok := debug.ReadBuildInfo()
		if !ok {
			return
		}
		for _, s := range info.Settings {
			if s.Key == "-race" {
				raceEnabled = s.Value == "true"
				return
			}
		}
	})
	return raceEnabled
}

// SkipIfRace skips t with reason when the test binary was built with -race.
func SkipIfRace(t testing.TB, reason string) {
	t.Helper()
	if RaceEnabled() {
		t.Skip(reason)
	}
}

// AssertMaxAllocs verifies that fn allocates at most maxAllocs heap objects per
// run (averaged over runs iterations). Skips automatically under -race where
// race instrumentation alters allocation counts.
func AssertMaxAllocs(t testing.TB, runs int, maxAllocs float64, label string, fn func()) {
	t.Helper()
	SkipIfRace(t, "allocation counts are not stable under -race instrumentation")
	allocs := testing.AllocsPerRun(runs, fn)
	if allocs > maxAllocs {
		t.Errorf("%s allocated %.1f allocs/run, want <= %.1f", label, allocs, maxAllocs)
	}
}
