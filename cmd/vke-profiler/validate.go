package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

type validateOptions struct {
	input           string
	policy          string
	output          string
	allowIncomplete bool
}

//nolint:tagliatelle // The operator JSON contract intentionally uses snake_case.
type coverageStatus struct {
	CPUSlots    int `json:"cpu_slots"`
	MemorySlots int `json:"memory_slots"`
}

//nolint:tagliatelle // The operator JSON contract intentionally uses snake_case.
type validationStatus struct {
	Status                      string         `json:"status"`
	SHA256                      string         `json:"sha256"`
	ClusterUID                  string         `json:"cluster_uid"`
	IntervalSeconds             int64          `json:"interval_seconds"`
	InclusiveStart              string         `json:"inclusive_start"`
	InclusiveEnd                string         `json:"inclusive_end"`
	SampleCount                 int            `json:"sample_count"`
	ExpectedCount               int            `json:"expected_count"`
	FileBytes                   int64          `json:"file_bytes"`
	DuplicateStatus             string         `json:"duplicate_status"`
	MinimumPerContainerCoverage coverageStatus `json:"minimum_per_container_coverage"`
}

type evidenceFile struct {
	samples []vkeprofile.Sample
	digest  string
	size    int64
}

func newValidateCommand() *cobra.Command {
	options := validateOptions{}
	command := &cobra.Command{
		Use:   "validate",
		Short: "Validate private VKE evidence",
		RunE: func(command *cobra.Command, _ []string) error {
			return runValidate(command, options)
		},
	}
	flags := command.Flags()
	flags.StringVar(&options.input, "input", "", "Exact private NDJSON input path")
	flags.StringVar(&options.policy, "policy", "", "Exact reviewed policy path")
	flags.StringVar(&options.output, "output", "", "Output format (json)")
	flags.BoolVar(&options.allowIncomplete, "allow-incomplete", false, "Report an actively growing valid collection")
	mustMarkFlagRequired(command, "input")
	mustMarkFlagRequired(command, "policy")
	mustMarkFlagRequired(command, "output")
	return command
}

//nolint:nestif // Complete/growing/error status branches intentionally keep the approval semantics explicit.
func runValidate(command *cobra.Command, options validateOptions) error {
	if options.output != "json" {
		return errors.New("validate output must be json")
	}
	evidence, err := readEvidenceFile(options.input)
	if err != nil {
		return err
	}
	policy, _, err := loadPolicyAndDigest(options.policy)
	if err != nil {
		return err
	}
	status, complete, err := validateSingleCohort(evidence, policy)
	if err != nil {
		return err
	}
	if !complete {
		if !options.allowIncomplete {
			status.Status = "incomplete"
			if encodeErr := json.NewEncoder(command.OutOrStdout()).Encode(status); encodeErr != nil {
				return fmt.Errorf("encode incomplete validation status: %w", encodeErr)
			}
			return errors.New("evidence collection is incomplete")
		}
		if !activelyGrowing(evidence, status.IntervalSeconds) {
			return errors.New("incomplete evidence is not actively growing")
		}
		status.Status = "growing"
	} else {
		status.Status = "complete"
	}
	if err := json.NewEncoder(command.OutOrStdout()).Encode(status); err != nil {
		return fmt.Errorf("encode validation status: %w", err)
	}
	return nil
}

func readEvidenceFile(path string) (evidenceFile, error) {
	cleanPath, err := validateExplicitPath(path, true)
	if err != nil {
		return evidenceFile{}, fmt.Errorf("validate evidence path: %w", err)
	}
	snapshot, err := vkeprofile.ReadSnapshot(cleanPath, vkeprofile.DefaultMaxSampleFileBytes)
	if err != nil {
		return evidenceFile{}, publicError(fmt.Errorf("snapshot evidence: %w", err))
	}
	if len(snapshot.Samples) == 0 {
		return evidenceFile{}, errors.New("evidence contains no samples")
	}
	return evidenceFile{samples: snapshot.Samples, digest: snapshot.SHA256, size: snapshot.Size}, nil
}

func loadPolicyAndDigest(path string) (vkeprofile.Policy, string, error) {
	file, err := openBoundedInput(path, maxAuxiliaryInputBytes)
	if err != nil {
		return vkeprofile.Policy{}, "", fmt.Errorf("open policy: %w", err)
	}
	data, readErr := io.ReadAll(io.LimitReader(file, maxAuxiliaryInputBytes+1))
	closeErr := file.Close()
	if readErr != nil || closeErr != nil || int64(len(data)) > maxAuxiliaryInputBytes {
		return vkeprofile.Policy{}, "", publicError(errors.Join(readErr, closeErr, errors.New("read bounded policy")))
	}
	policy, err := vkeprofile.LoadPolicy(bytes.NewReader(data))
	if err != nil {
		return vkeprofile.Policy{}, "", publicError(err)
	}
	digest := sha256.Sum256(data)
	return policy, hex.EncodeToString(digest[:]), nil
}

func validateSingleCohort(evidence evidenceFile, policy vkeprofile.Policy) (validationStatus, bool, error) {
	header := evidence.samples[0].Header
	if header.IntervalSeconds <= 0 || header.IntervalSeconds > int64(maximumCollectionDuration/time.Second) {
		return validationStatus{}, false, errors.New("evidence header interval is invalid")
	}
	interval := time.Duration(header.IntervalSeconds) * time.Second
	_, expected, err := validatePersistedCollection(evidence.samples, &header, interval)
	if err != nil {
		return validationStatus{}, false, err
	}
	analysis, err := vkeprofile.Analyze(evidence.samples, vkeprofile.AnalysisOptions{Start: header.CollectionStartedAt, End: header.CollectionEndsAt, Interval: interval})
	if err != nil {
		return validationStatus{}, false, publicError(fmt.Errorf("analyze evidence: %w", err))
	}
	if err := requireExactPolicy(&policy, &evidence.samples[len(evidence.samples)-1]); err != nil {
		return validationStatus{}, false, err
	}
	minimum := minimumCoverage(&analysis, expected)
	status := validationStatus{
		SHA256: evidence.digest, ClusterUID: header.ClusterUID, IntervalSeconds: header.IntervalSeconds,
		InclusiveStart: header.CollectionStartedAt.Format(time.RFC3339), InclusiveEnd: header.CollectionEndsAt.Format(time.RFC3339),
		SampleCount: len(evidence.samples), ExpectedCount: expected, DuplicateStatus: "none", MinimumPerContainerCoverage: minimum,
		FileBytes: evidence.size,
	}
	return status, len(evidence.samples) == expected, nil
}

func requireExactPolicy(policy *vkeprofile.Policy, latest *vkeprofile.Sample) error {
	inventory, err := vkeprofile.BuildInventory(*latest)
	if err != nil {
		return publicError(errors.New("build policy inventory"))
	}
	keys := inventoryPolicyKeys(&inventory)
	if _, err := vkeprofile.Match(*policy, keys); err != nil {
		return publicError(fmt.Errorf("match exact policy: %w", err))
	}
	return nil
}

func minimumCoverage(analysis *vkeprofile.Analysis, expected int) coverageStatus {
	if len(analysis.Containers) == 0 {
		return coverageStatus{}
	}
	result := coverageStatus{CPUSlots: expected, MemorySlots: expected}
	for index := range analysis.Containers {
		result.CPUSlots = min(result.CPUSlots, analysis.Containers[index].CPUValidSlots)
		result.MemorySlots = min(result.MemorySlots, analysis.Containers[index].MemoryValidSlots)
	}
	return result
}

func activelyGrowing(evidence evidenceFile, intervalSeconds int64) bool {
	now := time.Now().UTC()
	header := evidence.samples[0].Header
	if intervalSeconds <= 0 || now.Before(header.CollectionStartedAt) || !now.Before(header.CollectionEndsAt) {
		return false
	}
	lastObserved := evidence.samples[len(evidence.samples)-1].ObservedAt
	if !lastObserved.Before(header.CollectionEndsAt) {
		return false
	}
	interval := time.Duration(intervalSeconds) * time.Second
	return !lastObserved.Add(2*interval).Before(now) && !lastObserved.After(now.Add(interval))
}
