package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	clocktesting "k8s.io/utils/clock/testing"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

func TestCollectRejectsInvalidIntervalDurationAndExistingOutput(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "operator", "https://fixture.invalid", "collect-validation-token")
	deps := collectDeps(time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), nil, emptyCollector("cluster-uid"))
	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{name: "zero interval", args: []string{"--interval", "0", "--duration", "24h"}, want: "interval"},
		{name: "subsecond interval", args: []string{"--interval", "1500ms", "--duration", "24h"}, want: "whole seconds"},
		{name: "short duration", args: []string{"--duration", "23h59m"}, want: "24h"},
		{name: "unaligned duration", args: []string{"--interval", "7m", "--duration", "24h"}, want: "aligned"},
	} {
		t.Run(test.name, func(t *testing.T) {
			output := filepath.Join(directory, strings.ReplaceAll(test.name, " ", "-")+".ndjson")
			command := newCollectCommand(deps)
			command.SetArgs(append([]string{"--kubeconfig", kubeconfig, "--context", "operator", "--output", output}, test.args...))
			err := command.Execute()
			require.ErrorContains(t, err, test.want)
		})
	}

	existing := filepath.Join(directory, "existing.ndjson")
	require.NoError(t, os.WriteFile(existing, []byte("sentinel\n"), 0o600))
	command := newCollectCommand(deps)
	command.SetArgs([]string{"--kubeconfig", kubeconfig, "--context", "operator", "--output", existing, "--duration", "24h"})
	err := command.Execute()
	require.ErrorContains(t, err, "--resume")
	content, readErr := os.ReadFile(existing) //nolint:gosec // Test path is contained in t.TempDir.
	require.NoError(t, readErr)
	require.Equal(t, "sentinel\n", string(content))
}

func TestCollectDefaultIntervalPersistsOriginalHeaderAndCancellationIsClean(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "operator", "https://fixture.invalid", "collect-header-token")
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	ctx, cancel := context.WithCancel(context.Background())
	reader := &emptyReader{clusterUID: "stable-cluster-uid", cancel: cancel}
	collector := &vkeprofile.Collector{Reader: reader, Clock: clocktesting.NewFakeClock(start)}
	clock := &scriptClock{now: start}
	deps := commandDeps{Clock: clock, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) { return collector, nil }}
	output := filepath.Join(directory, "samples.ndjson")
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command := newCollectCommand(deps)
	command.SetOut(stdout)
	command.SetErr(stderr)
	command.SetContext(ctx)
	command.SetArgs([]string{"--kubeconfig", kubeconfig, "--context", "operator", "--output", output, "--duration", "24h"})
	require.NoError(t, command.Execute())
	require.Equal(t, 5*time.Minute, clock.interval)
	samples, err := vkeprofile.ReadSamples(output)
	require.NoError(t, err)
	require.Len(t, samples, 1)
	header := samples[0].Header
	require.Equal(t, "stable-cluster-uid", header.ClusterUID)
	require.Equal(t, int64(300), header.IntervalSeconds)
	require.Equal(t, []string{"*"}, header.NamespaceScope)
	require.Equal(t, start, header.CollectionStartedAt)
	require.Equal(t, start.Add(24*time.Hour), header.CollectionEndsAt)
	require.Equal(t, start, samples[0].ObservedAt)
	captured := stdout.String() + stderr.String()
	for _, forbidden := range []string{"collect-header-token", "stable-cluster-uid", "pod-uid", "{\""} {
		require.NotContains(t, captured, forbidden)
	}

	canceledOutput := filepath.Join(directory, "canceled.ndjson")
	canceledCtx, canceled := context.WithCancel(context.Background())
	canceled()
	command = newCollectCommand(collectDeps(start, nil, emptyCollector("cluster-uid")))
	command.SetContext(canceledCtx)
	command.SetArgs([]string{"--kubeconfig", kubeconfig, "--context", "operator", "--output", canceledOutput, "--duration", "24h"})
	require.NoError(t, command.Execute())
	content, err := os.ReadFile(canceledOutput) //nolint:gosec // Test path is contained in t.TempDir.
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	require.NoError(t, err)
	require.Empty(t, content)
}

func TestCollectResumeValidatesEveryLineAndHeader(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "operator", "https://fixture.invalid", "collect-resume-token")
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		samples []vkeprofile.Sample
		raw     string
		want    string
	}{
		{name: "partial line", raw: "{\"schema_version\":1}", want: "partial line"},
		{name: "duplicate timestamp", samples: []vkeprofile.Sample{collectSample(start, start), collectSample(start, start)}, want: "duplicate"},
		{name: "changed cluster", samples: func() []vkeprofile.Sample {
			first, second := collectSample(start, start), collectSample(start, start.Add(5*time.Minute))
			second.Header.ClusterUID = "other-cluster"
			return []vkeprofile.Sample{first, second}
		}(), want: "header"},
		{name: "changed schema", raw: validSampleLine(t, collectSample(start, start)) + strings.Replace(validSampleLine(t, collectSample(start, start.Add(5*time.Minute))), `"schema_version":1`, `"schema_version":2`, 1), want: "schema_version"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			output := filepath.Join(directory, strings.ReplaceAll(test.name, " ", "-")+".ndjson")
			if test.raw != "" {
				require.NoError(t, os.WriteFile(output, []byte(test.raw), 0o600))
			} else {
				writeCollectSamples(t, output, test.samples)
			}
			command := newCollectCommand(collectDeps(start.Add(10*time.Minute), nil, emptyCollector("cluster-uid")))
			command.SetArgs([]string{"--kubeconfig", kubeconfig, "--context", "operator", "--output", output, "--duration", "48h", "--resume"})
			err := command.Execute()
			require.ErrorContains(t, err, test.want)
		})
	}
}

func TestCollectAPIFailureAppendsNoPartialAndResumeKeepsDeadline(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "operator", "https://fixture.invalid", "collect-api-token")
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	sentinel := errors.New("whole-list sentinel")
	reader := &emptyReader{clusterUID: "cluster-uid", metricsFailOn: 2, metricsErr: sentinel}
	collector := &vkeprofile.Collector{Reader: reader, Clock: clocktesting.NewFakeClock(start)}
	clock := &scriptClock{now: start, ticks: []time.Time{start.Add(5 * time.Minute)}}
	deps := commandDeps{Clock: clock, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) { return collector, nil }}
	output := filepath.Join(directory, "samples.ndjson")
	command := newCollectCommand(deps)
	command.SetArgs([]string{"--kubeconfig", kubeconfig, "--context", "operator", "--output", output, "--duration", "24h"})
	err := command.Execute()
	require.ErrorIs(t, err, sentinel)
	content, readErr := os.ReadFile(output) //nolint:gosec // Test path is contained in t.TempDir.
	require.NoError(t, readErr)
	require.True(t, bytes.HasSuffix(content, []byte("\n")))
	require.Equal(t, 1, bytes.Count(content, []byte("\n")))

	resumeCtx, cancel := context.WithCancel(context.Background())
	resumeReader := &emptyReader{clusterUID: "cluster-uid", cancel: cancel}
	resumeCollector := &vkeprofile.Collector{Reader: resumeReader, Clock: clocktesting.NewFakeClock(start.Add(5 * time.Minute))}
	resumeDeps := commandDeps{Clock: &scriptClock{now: start.Add(5 * time.Minute)}, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) { return resumeCollector, nil }}
	command = newCollectCommand(resumeDeps)
	command.SetContext(resumeCtx)
	command.SetArgs([]string{"--kubeconfig", kubeconfig, "--context", "operator", "--output", output, "--duration", "72h", "--resume"})
	require.NoError(t, command.Execute())
	samples, readErr := vkeprofile.ReadSamples(output)
	require.NoError(t, readErr)
	require.Len(t, samples, 2)
	require.Equal(t, start.Add(24*time.Hour), samples[1].Header.CollectionEndsAt)
}

func TestCollectFirstFailureLeavesNoEmptyPoisonFile(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		deps func(time.Time) commandDeps
	}{
		{
			name: "first API failure",
			deps: func(start time.Time) commandDeps {
				reader := &emptyReader{clusterUID: "cluster-uid", metricsFailOn: 1, metricsErr: errors.New("first-call-secret")}
				return collectDeps(start, nil, &vkeprofile.Collector{Reader: reader, Clock: clocktesting.NewFakeClock(start)})
			},
		},
		{
			name: "first call crosses cadence before write",
			deps: func(start time.Time) commandDeps {
				clock := &advancingClock{now: start}
				reader := &emptyReader{clusterUID: "cluster-uid", afterMetrics: func(int) { clockTimeSet(clock, start.Add(5*time.Minute)) }}
				collector := &vkeprofile.Collector{Reader: reader, Clock: clocktesting.NewFakeClock(start)}
				return commandDeps{Clock: clock, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) { return collector, nil }}
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
			kubeconfig := writeTestKubeconfig(t, directory, "operator", "https://fixture.invalid", "first-failure-token")
			output := filepath.Join(directory, "samples.ndjson")
			command := newCollectCommand(test.deps(start))
			command.SetArgs([]string{"--kubeconfig", kubeconfig, "--context", "operator", "--output", output, "--duration", "24h"})
			err := command.Execute()
			require.Error(t, err)
			require.NoFileExists(t, output)
			require.NotContains(t, err.Error(), "first-call-secret")
		})
	}
}

func TestCollectResumeCompletesInclusive289SlotsWithoutExtending(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "operator", "https://fixture.invalid", "collect-inclusive-token")
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	output := filepath.Join(directory, "samples.ndjson")
	writeCollectSamples(t, output, []vkeprofile.Sample{collectSample(start, start)})
	ticks := make([]time.Time, 0, 288)
	for slot := 2; slot <= 288; slot++ {
		ticks = append(ticks, start.Add(time.Duration(slot)*5*time.Minute))
	}
	ticks = append(ticks, start.Add(24*time.Hour+5*time.Minute))
	clock := &scriptClock{now: start.Add(5 * time.Minute), ticks: ticks}
	command := newCollectCommand(collectDeps(start.Add(5*time.Minute), clock, emptyCollector("cluster-uid")))
	command.SetArgs([]string{"--kubeconfig", kubeconfig, "--context", "operator", "--output", output, "--duration", "48h", "--resume"})
	require.NoError(t, command.Execute())
	samples, err := vkeprofile.ReadSamples(output)
	require.NoError(t, err)
	require.Len(t, samples, 289)
	require.Equal(t, start, samples[0].ObservedAt)
	require.Equal(t, start.Add(24*time.Hour), samples[288].ObservedAt)
	seen := make(map[time.Time]struct{}, len(samples))
	for _, sample := range samples {
		_, duplicate := seen[sample.ObservedAt]
		require.False(t, duplicate)
		seen[sample.ObservedAt] = struct{}{}
		require.Equal(t, start.Add(24*time.Hour), sample.Header.CollectionEndsAt)
	}
}

func TestCollectResumeUsesAbsoluteCanonicalCadence(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name             string
		restart          time.Time
		tickerScripts    [][]time.Time
		cancelOnCall     int
		wantErr          string
		wantObserved     []time.Time
		wantTickerDelays []time.Duration
	}{
		{
			name: "seconds after failed next slot catches up then returns to cadence", restart: start.Add(5*time.Minute + 30*time.Second),
			tickerScripts: [][]time.Time{{start.Add(10 * time.Minute)}, {start.Add(15 * time.Minute)}}, cancelOnCall: 3,
			wantObserved:     []time.Time{start, start.Add(5 * time.Minute), start.Add(10 * time.Minute), start.Add(15 * time.Minute)},
			wantTickerDelays: []time.Duration{4*time.Minute + 30*time.Second, 5 * time.Minute},
		},
		{
			name: "before next slot waits only to absolute slot", restart: start.Add(4*time.Minute + 30*time.Second),
			tickerScripts: [][]time.Time{{start.Add(5 * time.Minute)}}, cancelOnCall: 1,
			wantObserved: []time.Time{start, start.Add(5 * time.Minute)}, wantTickerDelays: []time.Duration{30 * time.Second},
		},
		{
			name: "one full interval late fails closed", restart: start.Add(10 * time.Minute),
			wantErr: "missed", wantObserved: []time.Time{start},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			kubeconfig := writeTestKubeconfig(t, directory, "operator", "https://fixture.invalid", "resume-offset-token")
			output := filepath.Join(directory, "samples.ndjson")
			writeCollectSamples(t, output, []vkeprofile.Sample{collectSample(start, start)})
			ctx, cancel := context.WithCancel(context.Background())
			reader := &emptyReader{clusterUID: "cluster-uid", cancel: cancel, cancelOnMetricsCall: test.cancelOnCall}
			collector := &vkeprofile.Collector{Reader: reader, Clock: clocktesting.NewFakeClock(test.restart)}
			clock := &scriptClock{now: test.restart, tickerScripts: test.tickerScripts}
			command := newCollectCommand(commandDeps{Clock: clock, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) { return collector, nil }})
			command.SetContext(ctx)
			command.SetArgs([]string{"--kubeconfig", kubeconfig, "--context", "operator", "--output", output, "--duration", "24h", "--resume"})
			err := command.Execute()
			if test.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, test.wantErr)
			}
			samples, readErr := vkeprofile.ReadSamples(output)
			require.NoError(t, readErr)
			observed := make([]time.Time, len(samples))
			for index := range samples {
				observed[index] = samples[index].ObservedAt
				require.Equal(t, start.Add(24*time.Hour), samples[index].Header.CollectionEndsAt)
			}
			require.Equal(t, test.wantObserved, observed)
			require.Equal(t, test.wantTickerDelays, clock.intervals)
		})
	}
}

func TestCollectRejectsStaleWakeupsAndSamplesThatCrossCadence(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)

	t.Run("buffered old tick cannot hide a full missed slot", func(t *testing.T) {
		directory := t.TempDir()
		kubeconfig := writeTestKubeconfig(t, directory, "operator", "https://fixture.invalid", "stale-tick-token")
		output := filepath.Join(directory, "samples.ndjson")
		writeCollectSamples(t, output, []vkeprofile.Sample{collectSample(start, start), collectSample(start, start.Add(5*time.Minute))})
		clock := &advancingClock{now: start.Add(10 * time.Minute)}
		clock.tickers = []advancingTickerScript{{
			ticks:  []time.Time{start.Add(15 * time.Minute)},
			onRead: func() { clockTimeSet(clock, start.Add(20*time.Minute)) },
		}}
		reader := &emptyReader{clusterUID: "cluster-uid"}
		collector := &vkeprofile.Collector{Reader: reader, Clock: clocktesting.NewFakeClock(start)}
		command := newCollectCommand(commandDeps{Clock: clock, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) { return collector, nil }})
		command.SetArgs([]string{"--kubeconfig", kubeconfig, "--context", "operator", "--output", output, "--duration", "24h", "--resume"})
		err := command.Execute()
		require.ErrorContains(t, err, "missed")
		samples, readErr := vkeprofile.ReadSamples(output)
		require.NoError(t, readErr)
		require.Len(t, samples, 3, "the canonical 15-minute slot must not be appended from a stale buffered wakeup")
		require.Equal(t, start.Add(10*time.Minute), samples[2].ObservedAt)
	})

	for _, test := range []struct {
		name      string
		existing  []vkeprofile.Sample
		now       time.Time
		finishNow time.Time
	}{
		{
			name:     "slow first resumed call crosses the next cadence boundary",
			existing: []vkeprofile.Sample{collectSample(start, start)},
			now:      start.Add(5 * time.Minute), finishNow: start.Add(10 * time.Minute),
		},
		{
			name:     "slow last-slot call is rejected before append",
			existing: collectSampleRange(start, 288),
			now:      start.Add(24 * time.Hour), finishNow: start.Add(24*time.Hour + 5*time.Minute),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			kubeconfig := writeTestKubeconfig(t, directory, "operator", "https://fixture.invalid", "slow-call-token")
			output := filepath.Join(directory, "samples.ndjson")
			writeCollectSamples(t, output, test.existing)
			clock := &advancingClock{now: test.now}
			reader := &emptyReader{clusterUID: "cluster-uid", afterMetrics: func(int) { clockTimeSet(clock, test.finishNow) }}
			collector := &vkeprofile.Collector{Reader: reader, Clock: clocktesting.NewFakeClock(start)}
			command := newCollectCommand(commandDeps{Clock: clock, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) { return collector, nil }})
			command.SetArgs([]string{"--kubeconfig", kubeconfig, "--context", "operator", "--output", output, "--duration", "24h", "--resume"})
			err := command.Execute()
			require.ErrorContains(t, err, "cadence")
			samples, readErr := vkeprofile.ReadSamples(output)
			require.NoError(t, readErr)
			require.Len(t, samples, len(test.existing), "a call that crosses a cadence boundary must append no sample")
		})
	}
}

type advancingTickerScript struct {
	ticks  []time.Time
	onRead func()
}

type advancingClock struct {
	now     time.Time
	tickers []advancingTickerScript
}

func (clock *advancingClock) Now() time.Time { return clock.now }

func (clock *advancingClock) NewTicker(time.Duration) Ticker {
	script := advancingTickerScript{}
	if len(clock.tickers) > 0 {
		script = clock.tickers[0]
		clock.tickers = clock.tickers[1:]
	}
	channel := make(chan time.Time, len(script.ticks))
	for _, tick := range script.ticks {
		channel <- tick
	}
	close(channel)
	return &advancingTicker{channel: channel, onRead: script.onRead}
}

type advancingTicker struct {
	channel <-chan time.Time
	onRead  func()
}

func (ticker *advancingTicker) C() <-chan time.Time {
	if ticker.onRead != nil {
		ticker.onRead()
		ticker.onRead = nil
	}
	return ticker.channel
}
func (*advancingTicker) Stop() {}

func clockTimeSet(clock *advancingClock, now time.Time) { clock.now = now }

func collectSampleRange(start time.Time, count int) []vkeprofile.Sample {
	samples := make([]vkeprofile.Sample, count)
	for index := range samples {
		samples[index] = collectSample(start, start.Add(time.Duration(index)*5*time.Minute))
	}
	return samples
}

type scriptClock struct {
	now           time.Time
	ticks         []time.Time
	tickerScripts [][]time.Time
	interval      time.Duration
	intervals     []time.Duration
}

func (clock *scriptClock) Now() time.Time { return clock.now }

func (clock *scriptClock) NewTicker(interval time.Duration) Ticker {
	clock.interval = interval
	clock.intervals = append(clock.intervals, interval)
	ticks := clock.ticks
	if len(clock.tickerScripts) > 0 {
		ticks = clock.tickerScripts[0]
		clock.tickerScripts = clock.tickerScripts[1:]
	}
	channel := make(chan time.Time, len(ticks))
	for _, tick := range ticks {
		channel <- tick
	}
	close(channel)
	return &scriptTicker{channel: channel, clock: clock, ticks: ticks}
}

type scriptTicker struct {
	channel <-chan time.Time
	clock   *scriptClock
	ticks   []time.Time
	reads   int
}

func (ticker *scriptTicker) C() <-chan time.Time {
	if ticker.reads < len(ticker.ticks) {
		ticker.clock.now = ticker.ticks[ticker.reads]
		ticker.reads++
	}
	return ticker.channel
}
func (*scriptTicker) Stop() {}

func collectDeps(now time.Time, outer *scriptClock, collector *vkeprofile.Collector) commandDeps {
	if outer == nil {
		outer = &scriptClock{now: now}
	}
	return commandDeps{Clock: outer, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) { return collector, nil }}
}

func collectSample(start, observed time.Time) vkeprofile.Sample {
	return vkeprofile.Sample{
		SchemaVersion: vkeprofile.SampleSchemaVersion,
		Header:        vkeprofile.SampleHeader{ClusterUID: "cluster-uid", IntervalSeconds: 300, NamespaceScope: []string{"*"}, CollectionStartedAt: start, CollectionEndsAt: start.Add(24 * time.Hour)},
		ObservedAt:    observed, CollectionGeneration: "sha256:" + strings.Repeat("0", 64),
	}
}

func writeCollectSamples(t *testing.T, path string, samples []vkeprofile.Sample) {
	t.Helper()
	writer, err := vkeprofile.OpenWriter(path, vkeprofile.DefaultMaxSampleFileBytes)
	require.NoError(t, err)
	for _, sample := range samples {
		require.NoError(t, writer.WriteSample(sample))
	}
	require.NoError(t, writer.Close())
}

func validSampleLine(t *testing.T, sample vkeprofile.Sample) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "one.ndjson")
	writeCollectSamples(t, path, []vkeprofile.Sample{sample})
	content, err := os.ReadFile(path) //nolint:gosec // Test path is contained in t.TempDir.
	require.NoError(t, err)
	return string(content)
}
