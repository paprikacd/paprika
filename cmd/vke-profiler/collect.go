package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

const (
	minimumCollectionDuration = 24 * time.Hour
	maximumCollectionDuration = 7 * 24 * time.Hour
	maximumCollectionSlots    = 10_000
)

type collectOptions struct {
	kubeconfig string
	context    string
	output     string
	interval   time.Duration
	duration   time.Duration
	resume     bool
}

type collectionState struct {
	header          vkeprofile.SampleHeader
	samples         []vkeprofile.Sample
	nextSlot        time.Time
	expectedSamples int
}

func newCollectCommand(deps commandDeps) *cobra.Command {
	options := collectOptions{interval: defaultCollectionInterval}
	command := &cobra.Command{
		Use:   "collect",
		Short: "Collect bounded read-only VKE evidence",
		RunE: func(command *cobra.Command, _ []string) error {
			return runCollect(command, deps, &options)
		},
	}
	flags := command.Flags()
	flags.StringVar(&options.kubeconfig, "kubeconfig", "", "Path to the kubeconfig")
	flags.StringVar(&options.context, "context", "", "Exact kubeconfig context name")
	flags.StringVar(&options.output, "output", "", "Exact private NDJSON output path")
	flags.DurationVar(&options.interval, "interval", defaultCollectionInterval, "Sampling interval")
	flags.DurationVar(&options.duration, "duration", 0, "Collection duration (minimum 24h)")
	flags.BoolVar(&options.resume, "resume", false, "Resume a structurally valid collection")
	mustMarkFlagRequired(command, "kubeconfig")
	mustMarkFlagRequired(command, "context")
	mustMarkFlagRequired(command, "output")
	mustMarkFlagRequired(command, "duration")
	return command
}

//nolint:cyclop // The collection trust boundary keeps validation, same-inode opening, and cleanup explicit.
func runCollect(command *cobra.Command, deps commandDeps, options *collectOptions) error {
	if err := validateCollectionDurations(options.interval, options.duration); err != nil {
		return err
	}
	select {
	case <-command.Context().Done():
		return nil
	default:
	}
	outputPath, err := collectionOutputPath(options.output, options.resume)
	if err != nil {
		return err
	}
	config, err := loadRESTConfig(options.kubeconfig, options.context)
	if err != nil {
		return err
	}
	collector, err := deps.NewCollector(config)
	if err != nil {
		return publicError(err)
	}
	var writer *vkeprofile.Writer
	if options.resume {
		writer, err = vkeprofile.OpenWriter(outputPath, vkeprofile.DefaultMaxSampleFileBytes)
	} else {
		writer, err = vkeprofile.OpenNewWriter(outputPath, vkeprofile.DefaultMaxSampleFileBytes)
	}
	if err != nil {
		return publicError(fmt.Errorf("open collection output: %w", err))
	}
	snapshot, err := writer.Snapshot()
	if err != nil {
		return errors.Join(publicError(fmt.Errorf("snapshot collection output: %w", err)), writer.Close())
	}
	if options.resume && len(snapshot.Samples) == 0 {
		return errors.Join(errors.New("resume evidence has no persisted header"), writer.Close())
	}
	operationStarted := deps.Clock.Now().UTC()
	state, err := prepareCollectionState(operationStarted, *options, snapshot.Samples)
	if err != nil {
		return errors.Join(err, writer.Close())
	}
	if !operationStarted.After(state.header.CollectionEndsAt) && operationStarted.After(state.nextSlot) {
		return errors.Join(errors.New("resume has missed the next persisted cadence slot"), writer.Close())
	}
	if state.nextSlot.After(state.header.CollectionEndsAt) {
		return errors.Join(writeCollectionSummary(command, outputPath, state.samples, state.expectedSamples, 0), writer.Close())
	}
	returnErr := collectSlots(command.Context(), command, deps, collector, writer, &state, operationStarted, outputPath)
	if closeErr := writer.Close(); closeErr != nil {
		returnErr = errors.Join(returnErr, closeErr)
	}
	return returnErr
}

func validateCollectionDurations(interval, duration time.Duration) error {
	if interval <= 0 {
		return errors.New("interval must be positive")
	}
	if interval%time.Second != 0 {
		return errors.New("interval must use whole seconds")
	}
	if duration < minimumCollectionDuration {
		return errors.New("duration must be at least 24h")
	}
	if duration > maximumCollectionDuration {
		return errors.New("duration exceeds the bounded seven-day maximum")
	}
	if duration%interval != 0 {
		return errors.New("duration must be aligned to interval")
	}
	slots := duration/interval + 1
	if slots > maximumCollectionSlots || slots > time.Duration(math.MaxInt) {
		return errors.New("collection slot count exceeds bound")
	}
	return nil
}

func collectionOutputPath(path string, resume bool) (string, error) {
	if !resume {
		if _, err := os.Lstat(path); err == nil {
			return "", errors.New("output already exists; pass --resume explicitly")
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", errors.New("inspect collection output")
		}
		cleanPath, err := validateExplicitPath(path, false)
		return cleanPath, err
	}
	cleanPath, err := validateExplicitPath(path, true)
	if err != nil {
		return "", fmt.Errorf("validate resume output: %w", err)
	}
	return cleanPath, nil
}

func prepareCollectionState(now time.Time, options collectOptions, existing []vkeprofile.Sample) (collectionState, error) {
	if len(existing) == 0 {
		expected := int(options.duration/options.interval) + 1
		return collectionState{
			header: vkeprofile.SampleHeader{
				IntervalSeconds: int64(options.interval / time.Second), NamespaceScope: []string{allNamespacesScope},
				CollectionStartedAt: now, CollectionEndsAt: now.Add(options.duration),
			},
			nextSlot: now, expectedSamples: expected,
		}, nil
	}
	header := existing[0].Header
	interval, expected, err := validatePersistedCollection(existing, &header, options.interval)
	if err != nil {
		return collectionState{}, err
	}
	return collectionState{
		header: header, samples: slices.Clone(existing),
		nextSlot: header.CollectionStartedAt.Add(time.Duration(len(existing)) * interval), expectedSamples: expected,
	}, nil
}

//nolint:cyclop // Resume validation intentionally checks every persisted invariant before append.
func validatePersistedCollection(samples []vkeprofile.Sample, header *vkeprofile.SampleHeader, requestedInterval time.Duration) (time.Duration, int, error) {
	if header.ClusterUID == "" || len(header.ClusterUID) > 256 {
		return 0, 0, errors.New("resume header has invalid cluster UID")
	}
	if header.IntervalSeconds <= 0 || header.IntervalSeconds > math.MaxInt64/int64(time.Second) {
		return 0, 0, errors.New("resume header has invalid interval")
	}
	interval := time.Duration(header.IntervalSeconds) * time.Second
	if interval != requestedInterval {
		return 0, 0, errors.New("resume header interval does not match requested interval")
	}
	if !slices.Equal(header.NamespaceScope, []string{allNamespacesScope}) {
		return 0, 0, errors.New("resume header namespace scope is not all namespaces")
	}
	window := header.CollectionEndsAt.Sub(header.CollectionStartedAt)
	if window < minimumCollectionDuration || window%interval != 0 {
		return 0, 0, errors.New("resume header has invalid collection window")
	}
	expected := int(window/interval) + 1
	if expected > maximumCollectionSlots || len(samples) > expected {
		return 0, 0, errors.New("resume evidence exceeds persisted slot bound")
	}
	seen := make(map[time.Time]struct{}, len(samples))
	for index := range samples {
		sample := &samples[index]
		if sample.SchemaVersion != vkeprofile.SampleSchemaVersion {
			return 0, 0, fmt.Errorf("resume sample %d changes schema", index+1)
		}
		if !sameSampleHeader(&sample.Header, header) {
			return 0, 0, fmt.Errorf("resume sample %d changes header", index+1)
		}
		if _, duplicate := seen[sample.ObservedAt]; duplicate {
			return 0, 0, fmt.Errorf("resume sample %d has duplicate timestamp", index+1)
		}
		seen[sample.ObservedAt] = struct{}{}
		want := header.CollectionStartedAt.Add(time.Duration(index) * interval)
		if !sample.ObservedAt.Equal(want) {
			return 0, 0, fmt.Errorf("resume sample %d is not on the persisted contiguous cadence", index+1)
		}
	}
	return interval, expected, nil
}

func sameSampleHeader(left, right *vkeprofile.SampleHeader) bool {
	return left.ClusterUID == right.ClusterUID && left.IntervalSeconds == right.IntervalSeconds &&
		slices.Equal(left.NamespaceScope, right.NamespaceScope) && left.CollectionStartedAt.Equal(right.CollectionStartedAt) &&
		left.CollectionEndsAt.Equal(right.CollectionEndsAt)
}

//nolint:cyclop // Slot progression handles completion, cancellation, closed clocks, and missed cadence separately.
func collectSlots(ctx context.Context, command commandOutput, deps commandDeps, collector *vkeprofile.Collector, writer *vkeprofile.Writer, state *collectionState, operationStarted time.Time, outputPath string) error {
	ticker := deps.Clock.NewTicker(time.Duration(state.header.IntervalSeconds) * time.Second)
	defer ticker.Stop()
	current := operationStarted
	for {
		if current.Equal(state.nextSlot) {
			if err := collectOneSlot(ctx, collector, writer, state, current); err != nil {
				return err
			}
			if state.nextSlot.After(state.header.CollectionEndsAt) {
				elapsed := deps.Clock.Now().UTC().Sub(operationStarted)
				return writeCollectionSummary(command, outputPath, state.samples, state.expectedSamples, elapsed)
			}
			if ctx.Err() != nil {
				elapsed := deps.Clock.Now().UTC().Sub(operationStarted)
				return writeCollectionSummary(command, outputPath, state.samples, state.expectedSamples, elapsed)
			}
		}
		select {
		case <-ctx.Done():
			elapsed := deps.Clock.Now().UTC().Sub(operationStarted)
			return writeCollectionSummary(command, outputPath, state.samples, state.expectedSamples, elapsed)
		case tick, ok := <-ticker.C():
			if !ok {
				return errors.New("collection clock stopped before persisted deadline")
			}
			current = tick.UTC()
			if current.After(state.header.CollectionEndsAt) {
				return errors.New("collection clock passed persisted deadline before all slots were captured")
			}
			if current.Before(state.nextSlot) {
				continue
			}
			if current.After(state.nextSlot) {
				return errors.New("collection clock missed a persisted cadence slot")
			}
		}
	}
}

// commandOutput is the narrow seam used by the slot loop without retaining the Cobra command.
type commandOutput interface {
	OutOrStdout() io.Writer
}

func collectOneSlot(ctx context.Context, collector *vkeprofile.Collector, writer *vkeprofile.Writer, state *collectionState, slot time.Time) error {
	collector.Header.IntervalSeconds = state.header.IntervalSeconds
	sample, err := collector.Collect(ctx, []string{allNamespacesScope})
	if err != nil {
		return publicError(fmt.Errorf("collect read-only sample: %w", err))
	}
	if state.header.ClusterUID == "" {
		state.header.ClusterUID = sample.Header.ClusterUID
	} else if sample.Header.ClusterUID != state.header.ClusterUID {
		return errors.New("cluster UID changed during collection")
	}
	sample.Header = state.header
	sample.ObservedAt = slot
	if err := writer.WriteSample(sample); err != nil {
		return publicError(fmt.Errorf("append complete sample: %w", err))
	}
	state.samples = append(state.samples, sample)
	state.nextSlot = state.nextSlot.Add(time.Duration(state.header.IntervalSeconds) * time.Second)
	return nil
}

func writeCollectionSummary(command commandOutput, outputPath string, samples []vkeprofile.Sample, expected int, elapsed time.Duration) error {
	if command == nil {
		return nil
	}
	warnings := make(map[string]int)
	for sampleIndex := range samples {
		for _, code := range samples[sampleIndex].WarningCodes {
			warnings[code]++
		}
	}
	codes := make([]string, 0, len(warnings))
	for code := range warnings {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	parts := make([]string, 0, len(codes))
	for _, code := range codes {
		parts = append(parts, fmt.Sprintf("%s:%d", code, warnings[code]))
	}
	if elapsed < 0 {
		elapsed = 0
	}
	_, err := fmt.Fprintf(command.OutOrStdout(), "samples=%d expected=%d coverage=%d/%d warning_codes=%s elapsed=%s output=%s\n",
		len(samples), expected, len(samples), expected, strings.Join(parts, ","), elapsed.Round(time.Second), outputPath)
	if err != nil {
		return fmt.Errorf("write collection summary: %w", err)
	}
	return nil
}
