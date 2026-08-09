package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

const latestCompleteWindow = "latest-complete-24h"

type reportOptions struct {
	input  string
	policy string
	window string
	output string
}

func newReportCommand() *cobra.Command {
	options := reportOptions{}
	command := &cobra.Command{
		Use:   "report",
		Short: "Render the latest complete read-only VKE report",
		RunE: func(command *cobra.Command, _ []string) error {
			return runReport(command, options)
		},
	}
	flags := command.Flags()
	flags.StringVar(&options.input, "input", "", "Exact private NDJSON input path")
	flags.StringVar(&options.policy, "policy", "", "Exact reviewed policy path")
	flags.StringVar(&options.window, "window", "", "Report window (latest-complete-24h)")
	flags.StringVar(&options.output, "output", "", "Exact private Markdown output path")
	mustMarkFlagRequired(command, "input")
	mustMarkFlagRequired(command, "policy")
	mustMarkFlagRequired(command, "window")
	mustMarkFlagRequired(command, "output")
	return command
}

//nolint:cyclop,gocyclo // Report generation keeps each cohort, integrity, fit, and private-write gate explicit.
func runReport(command *cobra.Command, options reportOptions) error {
	if options.window != latestCompleteWindow {
		return errors.New("report window must be latest-complete-24h")
	}
	outputPath, err := validateExplicitPath(options.output, false)
	if err != nil {
		return fmt.Errorf("validate report output: %w", err)
	}
	evidence, err := readEvidenceFile(options.input)
	if err != nil {
		return err
	}
	policy, policyDigest, err := loadPolicyAndDigest(options.policy)
	if err != nil {
		return err
	}
	cohort, err := newestEvidenceCohort(evidence.samples)
	if err != nil {
		return err
	}
	header := cohort[0].Header
	if header.IntervalSeconds != int64(defaultCollectionInterval/time.Second) || header.CollectionEndsAt.Sub(header.CollectionStartedAt) != 24*time.Hour {
		return errors.New("newest cohort is not an exact five-minute 24h window")
	}
	_, expected, err := validatePersistedCollection(cohort, &header, defaultCollectionInterval)
	if err != nil {
		return fmt.Errorf("validate newest cohort: %w", err)
	}
	if expected != 289 || len(cohort) != expected {
		return errors.New("newest cohort is incomplete; older complete cohorts are not current")
	}
	if policyErr := requireExactPolicy(&policy, &cohort[len(cohort)-1]); policyErr != nil {
		return policyErr
	}
	analysis, err := vkeprofile.Analyze(cohort, vkeprofile.AnalysisOptions{Start: header.CollectionStartedAt, End: header.CollectionEndsAt, Interval: defaultCollectionInterval})
	if err != nil {
		return fmt.Errorf("analyze report cohort: %w", err)
	}
	coverage := minimumCoverage(&analysis, expected)
	provenance := vkeprofile.Provenance{
		ClusterUID: header.ClusterUID, Interval: defaultCollectionInterval, Start: header.CollectionStartedAt, End: header.CollectionEndsAt,
		SampleCount: len(cohort), ExpectedSamples: expected, MinimumCPUCoverage: coverage.CPUSlots, MinimumMemoryCoverage: coverage.MemorySlots,
		RawEvidenceSHA256: evidence.digest, PolicySHA256: policyDigest,
	}
	inventory, err := vkeprofile.BuildInventory(cohort[len(cohort)-1])
	if err != nil {
		return fmt.Errorf("build fit inventory: %w", err)
	}
	decisions, err := vkeprofile.BuildReportDecisions(analysis, policy, provenance)
	if err != nil {
		return fmt.Errorf("build exact fit decisions: %w", err)
	}
	fit := projectOmegaFit(&inventory, decisions, policy)
	var rendered bytes.Buffer
	if renderErr := vkeprofile.RenderMarkdown(&rendered, analysis, policy, fit, provenance); renderErr != nil {
		return fmt.Errorf("render report: %w", renderErr)
	}
	file, err := createPrivateOutput(outputPath)
	if err != nil {
		return fmt.Errorf("create report output: %w", err)
	}
	written, writeErr := file.Write(rendered.Bytes())
	closeErr := file.Close()
	if writeErr != nil || written != rendered.Len() || closeErr != nil {
		cleanupErr := os.Remove(outputPath)
		return errors.Join(writeErr, closeErr, cleanupErr, errors.New("write complete report"))
	}
	_, err = fmt.Fprintf(command.OutOrStdout(), "samples=%d coverage=%d/%d output=%s\n", len(cohort), len(cohort), expected, outputPath)
	if err != nil {
		return fmt.Errorf("write report summary: %w", err)
	}
	return nil
}

func projectOmegaFit(inventory *vkeprofile.Inventory, decisions []vkeprofile.Decision, policy vkeprofile.Policy) vkeprofile.FitResult {
	options, ok := omegaFitOptions(inventory.Nodes)
	if !ok {
		return vkeprofile.FitResult{Status: "blocked", BlockedReasons: []string{"unproven_omega_topology"}}
	}
	return vkeprofile.ProjectFit(*inventory, decisions, policy, options)
}

//nolint:cyclop // Exact two-pool cardinality inference is a fail-closed topology boundary.
func omegaFitOptions(nodes []vkeprofile.NodeObservation) (vkeprofile.FitOptions, bool) {
	if len(nodes) != 4 {
		return vkeprofile.FitOptions{}, false
	}
	poolNodes := make(map[string][]string, 2)
	seen := make(map[string]struct{}, len(nodes))
	for index := range nodes {
		node := &nodes[index]
		if node.Name == "" || node.Pool == "" {
			return vkeprofile.FitOptions{}, false
		}
		if _, duplicate := seen[node.Name]; duplicate {
			return vkeprofile.FitOptions{}, false
		}
		seen[node.Name] = struct{}{}
		poolNodes[node.Pool] = append(poolNodes[node.Pool], node.Name)
	}
	if len(poolNodes) != 2 {
		return vkeprofile.FitOptions{}, false
	}
	corePool, searchPool := "", ""
	coreNames := []string(nil)
	for pool, names := range poolNodes {
		switch len(names) {
		case 3:
			corePool, coreNames = pool, names
		case 1:
			searchPool = pool
		default:
			return vkeprofile.FitOptions{}, false
		}
	}
	if corePool == "" || searchPool == "" {
		return vkeprofile.FitOptions{}, false
	}
	sort.Strings(coreNames)
	return vkeprofile.FitOptions{CandidateCoreNodes: coreNames, SurvivingCoreNodes: 2, CorePool: corePool, SearchPool: searchPool}, true
}

func newestEvidenceCohort(samples []vkeprofile.Sample) ([]vkeprofile.Sample, error) {
	if len(samples) == 0 {
		return nil, errors.New("evidence contains no cohorts")
	}
	newestStart := samples[0].Header.CollectionStartedAt
	for index := 1; index < len(samples); index++ {
		if samples[index].Header.CollectionStartedAt.After(newestStart) {
			newestStart = samples[index].Header.CollectionStartedAt
		}
	}
	result := make([]vkeprofile.Sample, 0)
	var header vkeprofile.SampleHeader
	for index := range samples {
		sample := samples[index]
		if !sample.Header.CollectionStartedAt.Equal(newestStart) {
			continue
		}
		if len(result) == 0 {
			header = sample.Header
		} else if !sameSampleHeader(&sample.Header, &header) {
			return nil, errors.New("newest cohort contains conflicting headers")
		}
		result = append(result, sample)
	}
	if len(result) == 0 || strings.TrimSpace(header.ClusterUID) == "" {
		return nil, errors.New("newest cohort has invalid identity")
	}
	return result, nil
}
