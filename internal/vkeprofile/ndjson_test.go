package vkeprofile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clocktesting "k8s.io/utils/clock/testing"
)

func TestNDJSONRoundTrip(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "samples.ndjson")
	want := validSample()

	writer, err := OpenWriter(path, 1<<20)
	if err != nil {
		t.Fatalf("OpenWriter() error = %v", err)
	}
	if writeErr := writer.WriteSample(want); writeErr != nil {
		t.Fatalf("WriteSample() error = %v", writeErr)
	}
	if closeErr := writer.Close(); closeErr != nil {
		t.Fatalf("Close() error = %v", closeErr)
	}

	got, err := ReadSamples(path)
	if err != nil {
		t.Fatalf("ReadSamples() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("ReadSamples() returned %d samples, want 1", len(got))
	}
	if !reflect.DeepEqual(got[0], want) {
		t.Fatalf("round trip mismatch:\n got: %#v\nwant: %#v", got[0], want)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if gotPerm := info.Mode().Perm(); gotPerm != 0o600 {
		t.Errorf("output permissions = %#o, want 0600", gotPerm)
	}
	contents, err := os.ReadFile(path) //nolint:gosec // The test reads its own temporary file.
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if len(contents) == 0 || contents[len(contents)-1] != '\n' {
		t.Error("sample is not terminated by exactly one newline")
	}
	if strings.Count(string(contents), "\n") != 1 {
		t.Errorf("output contains %d lines, want 1", strings.Count(string(contents), "\n"))
	}
}

func TestNDJSONRejectsSymlinkAncestorsForEveryPathOpen(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	realParent := filepath.Join(directory, "real")
	require.NoError(t, os.Mkdir(realParent, 0o700))
	samplePath := filepath.Join(realParent, "samples.ndjson")
	writer, err := OpenNewWriter(samplePath, DefaultMaxSampleFileBytes)
	require.NoError(t, err)
	require.NoError(t, writer.WriteSample(validSample()))
	require.NoError(t, writer.Close())
	linkedParent := filepath.Join(directory, "linked")
	require.NoError(t, os.Symlink(realParent, linkedParent))
	linkedSample := filepath.Join(linkedParent, "samples.ndjson")

	_, err = OpenWriter(linkedSample, DefaultMaxSampleFileBytes)
	require.Error(t, err)
	_, err = ReadSnapshot(linkedSample, DefaultMaxSampleFileBytes)
	require.Error(t, err)
	_, err = ReadSamples(linkedSample)
	require.Error(t, err)
	_, err = OpenNewWriter(filepath.Join(linkedParent, "new.ndjson"), DefaultMaxSampleFileBytes)
	require.Error(t, err)
}

func TestNDJSONDescriptorTraversalPinsAncestorAcrossSwap(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	parent := filepath.Join(directory, "evidence")
	require.NoError(t, os.Mkdir(parent, 0o700))
	path := filepath.Join(parent, "sample.ndjson")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0o600))
	originalParent := parent + "-original"
	file, _, err := openPrivateRegularFileWithHook(path, unix.O_RDONLY|unix.O_CLOEXEC, 0, "sample source", func() {
		require.NoError(t, os.Rename(parent, originalParent))
		require.NoError(t, os.Mkdir(parent, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(parent, "sample.ndjson"), []byte("attacker"), 0o600))
	})
	require.NoError(t, err)
	data, err := io.ReadAll(file)
	require.NoError(t, err)
	require.NoError(t, file.Close())
	require.Equal(t, "original", string(data))

	outputParent := filepath.Join(directory, "output")
	require.NoError(t, os.Mkdir(outputParent, 0o700))
	originalOutputParent := outputParent + "-original"
	outputPath := filepath.Join(outputParent, "new.ndjson")
	output, _, err := openPrivateRegularFileWithHook(outputPath, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0o600, "sample destination", func() {
		require.NoError(t, os.Rename(outputParent, originalOutputParent))
		require.NoError(t, os.Mkdir(outputParent, 0o700))
	})
	require.NoError(t, err)
	require.NoError(t, output.Close())
	_, err = os.Stat(filepath.Join(originalOutputParent, "new.ndjson"))
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(outputParent, "new.ndjson"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestSamplePrivacyAndQuantityPresence(t *testing.T) {
	t.Parallel()

	encoded, err := json.Marshal(validSample())
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	var document any
	if err := json.Unmarshal(encoded, &document); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}

	allowed := stringSet(
		"schema_version", "header", "cluster_uid", "interval_seconds", "namespace_scope",
		"collection_started_at", "collection_ends_at", "observed_at", "collection_generation",
		"collection_duration_millis", "containers", "controllers", "pod_scheduler_requests", "nodes",
		"warning_codes", "workload", "namespace", "controller_kind", "controller_name", "replica_key",
		"container_name", "container_type", "template_digest", "ready", "usage", "requests", "limits",
		"restart_count", "last_reason", "node_name", "node_pool", "desired", "effective", "pool",
		"allocatable", "topology", "name", "type", "milli_cpu", "memory_bytes", "pod_level_requests",
		"overhead", "scheduling", "required_node_terms", "referenced_topology_keys", "tolerates_search",
		"requires_distinct_host", "has_persistent_volume", "unsupported_required", "soft_constraint_warnings",
		"short_lived", "key", "operator", "values", "topology.kubernetes.io/zone", "kubernetes.io/hostname",
	)
	forbidden := []string{"secret", "token", "env", "annotation", "image", "command", "args", "log", "label", "payload"}
	walkJSONKeys(t, document, func(path, key string) {
		if _, ok := allowed[key]; !ok {
			t.Errorf("unexpected serialized key %q at %s", key, path)
		}
		lower := strings.ToLower(key)
		for _, term := range forbidden {
			// "topology" necessarily contains the letters "log"; topology is an
			// explicit part of the contract, not a serialized log descriptor.
			if term == "log" && strings.Contains(lower, "topology") {
				continue
			}
			if strings.Contains(lower, term) {
				t.Errorf("privacy-sensitive key %q at %s contains %q", key, path, term)
			}
		}
	})

	root, ok := document.(map[string]any)
	if !ok {
		t.Fatalf("serialized sample type = %T, want JSON object", document)
	}
	containers, ok := root["containers"].([]any)
	if !ok || len(containers) == 0 {
		t.Fatalf("serialized containers = %#v, want non-empty JSON array", root["containers"])
	}
	container, ok := containers[0].(map[string]any)
	if !ok {
		t.Fatalf("serialized container type = %T, want JSON object", containers[0])
	}
	usage, ok := container["usage"].(map[string]any)
	if !ok {
		t.Fatalf("serialized usage = %#v, want JSON object", container["usage"])
	}
	if value, ok := usage["milli_cpu"]; !ok || value != float64(0) {
		t.Errorf("zero milli_cpu = %#v, present = %v; want present zero", value, ok)
	}
	if _, ok := usage["memory_bytes"]; ok {
		t.Error("missing memory metric serialized unexpectedly")
	}
}

func TestNDJSONRejectsInvalidSamples(t *testing.T) {
	t.Parallel()

	tests := map[string]func(*Sample){
		"missing schema": func(sample *Sample) { sample.SchemaVersion = 0 },
		"future schema":  func(sample *Sample) { sample.SchemaVersion = 2 },
		"non UTC observed time": func(sample *Sample) {
			sample.ObservedAt = sample.ObservedAt.In(time.FixedZone("offset", 3600))
		},
		"zero collection start": func(sample *Sample) { sample.Header.CollectionStartedAt = time.Time{} },
		"unknown topology": func(sample *Sample) {
			sample.Nodes[0].Topology["sensitive.example/label"] = "private"
		},
	}

	for name, mutate := range tests {
		name, mutate := name, mutate
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "samples.ndjson")
			writer, err := OpenWriter(path, 1<<20)
			if err != nil {
				t.Fatalf("OpenWriter() error = %v", err)
			}
			defer writer.Close()

			sample := validSample()
			mutate(&sample)
			if writeErr := writer.WriteSample(sample); writeErr == nil {
				t.Fatal("WriteSample() error = nil, want invalid sample rejection")
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("Stat() error = %v", err)
			}
			if info.Size() != 0 {
				t.Errorf("invalid sample wrote %d bytes, want 0", info.Size())
			}
		})
	}
}

func TestCollectedCustomTopologyRoundTripsThroughNDJSON(t *testing.T) {
	t.Parallel()
	reader := completeFakeReader()
	customKey := "capacity.example.com/tier"
	reader.deployments["apps"].Items = []appsv1.Deployment{{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "custom-topology"},
		Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "app"}}, NodeSelector: map[string]string{customKey: "storage"},
		}}},
	}}
	reader.nodes.Items[0].Labels[customKey] = "storage"
	sample, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Date(2026, 8, 9, 2, 0, 0, 0, time.UTC))}).Collect(context.Background(), []string{"apps"})
	require.NoError(t, err)
	require.Equal(t, "storage", sample.Nodes[0].Topology[customKey])

	path := filepath.Join(t.TempDir(), "custom-topology.ndjson")
	writer, err := OpenWriter(path, DefaultMaxSampleFileBytes)
	require.NoError(t, err)
	require.NoError(t, writer.WriteSample(sample))
	require.NoError(t, writer.Close())
	samples, err := ReadSamples(path)
	require.NoError(t, err)
	require.Len(t, samples, 1)
	require.Equal(t, "storage", samples[0].Nodes[0].Topology[customKey])
}

func TestNDJSONTopologyMustBeReferencedAndValid(t *testing.T) {
	t.Parallel()
	t.Run("unreferenced", func(t *testing.T) {
		for _, key := range []string{"capacity.example.com/tier", "topology.kubernetes.io/zone", "topology.kubernetes.io/region"} {
			sample := validSample()
			sample.Controllers[0].Scheduling.ReferencedTopologyKeys = []string{hostnameLabel}
			delete(sample.Nodes[0].Topology, "topology.kubernetes.io/zone")
			sample.Nodes[0].Topology[key] = "storage"
			require.ErrorContains(t, validateSample(sample), "non-allowlisted", key)
		}
	})
	t.Run("invalid referenced key", func(t *testing.T) {
		sample := validSample()
		sample.Controllers[0].Scheduling.ReferencedTopologyKeys = append(sample.Controllers[0].Scheduling.ReferencedTopologyKeys, "bad key")
		sample.Nodes[0].Topology["bad key"] = "value"
		require.ErrorContains(t, validateSample(sample), "invalid topology key")
	})
}

func TestNDJSONReaderRejectsMalformedAndBoundedInput(t *testing.T) {
	t.Parallel()

	validLine, err := json.Marshal(validSample())
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	versionTwo := validSample()
	versionTwo.SchemaVersion = 2
	versionTwoLine, err := json.Marshal(versionTwo)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	tests := []struct {
		name     string
		contents []byte
		limit    int64
	}{
		{name: "trailing partial line", contents: validLine, limit: 1 << 20},
		{name: "mixed schema versions", contents: append(append(append([]byte{}, validLine...), '\n'), append(versionTwoLine, '\n')...), limit: 1 << 20},
		{name: "raw file exceeds limit", contents: append(make([]byte, 64), '\n'), limit: 64},
		{name: "unknown descriptor", contents: append(bytesWithField(validLine, `,"token":"private"`), '\n'), limit: 1 << 20},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "samples.ndjson")
			if err := os.WriteFile(path, tc.contents, 0o600); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			if _, err := readSamples(path, tc.limit); err == nil {
				t.Fatal("readSamples() error = nil, want rejection")
			}
		})
	}
}

func TestNDJSONWriterSecuresAndValidatesDestination(t *testing.T) {
	t.Parallel()

	t.Run("refuses symlink", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "target.ndjson")
		if err := os.WriteFile(target, nil, 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		link := filepath.Join(dir, "link.ndjson")
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("Symlink() error = %v", err)
		}
		if _, err := OpenWriter(link, 1<<20); err == nil {
			t.Fatal("OpenWriter() error = nil, want symlink rejection")
		}
	})

	t.Run("refuses broad existing permissions", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "samples.ndjson")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		if err := os.Chmod(path, 0o640); err != nil { //nolint:gosec // Deliberately insecure mode exercises rejection.
			t.Fatalf("Chmod() error = %v", err)
		}
		if _, err := OpenWriter(path, 1<<20); err == nil {
			t.Fatal("OpenWriter() error = nil, want permission rejection")
		}
	})

	t.Run("refuses non regular destination", func(t *testing.T) {
		if _, err := OpenWriter(t.TempDir(), 1<<20); err == nil {
			t.Fatal("OpenWriter() error = nil, want non-regular file rejection")
		}
	})

	t.Run("validates existing content before append", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "samples.ndjson")
		before := []byte(`{"schema_version":1}`)
		if err := os.WriteFile(path, before, 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		if _, err := OpenWriter(path, 1<<20); err == nil {
			t.Fatal("OpenWriter() error = nil, want invalid existing content rejection")
		}
		after, err := os.ReadFile(path) //nolint:gosec // The test reads its own temporary file.
		if err != nil {
			t.Fatalf("ReadFile() error = %v", err)
		}
		if !reflect.DeepEqual(after, before) {
			t.Errorf("OpenWriter() changed rejected file: got %q, want %q", after, before)
		}
	})
}

func TestNDJSONWriterChecksLimitBeforeAppend(t *testing.T) {
	t.Parallel()

	sample := validSample()
	line, err := json.Marshal(sample)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	lineBytes := int64(len(line) + 1)
	path := filepath.Join(t.TempDir(), "samples.ndjson")
	writer, err := OpenWriter(path, lineBytes*2-1)
	if err != nil {
		t.Fatalf("OpenWriter() error = %v", err)
	}
	defer writer.Close()

	if writeErr := writer.WriteSample(sample); writeErr != nil {
		t.Fatalf("first WriteSample() error = %v", writeErr)
	}
	before, err := os.ReadFile(path) //nolint:gosec // The test reads its own temporary file.
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if writeErr := writer.WriteSample(sample); writeErr == nil {
		t.Fatal("second WriteSample() error = nil, want byte-limit rejection")
	}
	after, err := os.ReadFile(path) //nolint:gosec // The test reads its own temporary file.
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Errorf("rejected append changed file size from %d to %d", len(before), len(after))
	}
}

func TestNDJSONWriterAppendsValidatedExistingContent(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "samples.ndjson")
	for i := 0; i < 2; i++ {
		writer, err := OpenWriter(path, 1<<20)
		if err != nil {
			t.Fatalf("OpenWriter() iteration %d error = %v", i, err)
		}
		if writeErr := writer.WriteSample(validSample()); writeErr != nil {
			t.Fatalf("WriteSample() iteration %d error = %v", i, writeErr)
		}
		if closeErr := writer.Close(); closeErr != nil {
			t.Fatalf("Close() iteration %d error = %v", i, closeErr)
		}
	}

	samples, err := ReadSamples(path)
	if err != nil {
		t.Fatalf("ReadSamples() error = %v", err)
	}
	if len(samples) != 2 {
		t.Fatalf("ReadSamples() returned %d samples, want 2", len(samples))
	}
}

func TestNDJSONTwoWritersEnforceSharedByteLimit(t *testing.T) {
	t.Parallel()

	sample := validSample()
	line, err := json.Marshal(sample)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	path := filepath.Join(t.TempDir(), "samples.ndjson")
	maxBytes := int64(len(line)*2 + 1)

	first, err := OpenWriter(path, maxBytes)
	if err != nil {
		t.Fatalf("first OpenWriter() error = %v", err)
	}
	defer first.Close()
	second, err := OpenWriter(path, maxBytes)
	if err != nil {
		t.Fatalf("second OpenWriter() error = %v", err)
	}
	defer second.Close()

	if writeErr := first.WriteSample(sample); writeErr != nil {
		t.Fatalf("first WriteSample() error = %v", writeErr)
	}
	if writeErr := second.WriteSample(sample); writeErr == nil {
		t.Fatal("second WriteSample() error = nil, want shared byte-limit rejection")
	}
	samples, err := ReadSamples(path)
	if err != nil {
		t.Fatalf("ReadSamples() error = %v", err)
	}
	if len(samples) != 1 {
		t.Fatalf("ReadSamples() returned %d samples, want 1", len(samples))
	}
}

func TestNDJSONWriterIsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()

	const writes = 16
	sample := validSample()
	line, err := json.Marshal(sample)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	path := filepath.Join(t.TempDir(), "samples.ndjson")
	writer, err := OpenWriter(path, int64((len(line)+1)*writes))
	if err != nil {
		t.Fatalf("OpenWriter() error = %v", err)
	}

	start := make(chan struct{})
	errorsByWrite := make(chan error, writes)
	var group sync.WaitGroup
	for range writes {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			errorsByWrite <- writer.WriteSample(sample)
		}()
	}
	close(start)
	group.Wait()
	close(errorsByWrite)
	for writeErr := range errorsByWrite {
		if writeErr != nil {
			t.Errorf("WriteSample() error = %v", writeErr)
		}
	}
	if closeErr := writer.Close(); closeErr != nil {
		t.Fatalf("Close() error = %v", closeErr)
	}

	samples, err := ReadSamples(path)
	if err != nil {
		t.Fatalf("ReadSamples() error = %v", err)
	}
	if len(samples) != writes {
		t.Fatalf("ReadSamples() returned %d samples, want %d", len(samples), writes)
	}
}

func TestNDJSONReaderSecuresSource(t *testing.T) {
	t.Parallel()

	line, err := json.Marshal(validSample())
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	line = append(line, '\n')

	t.Run("refuses symlink", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "target.ndjson")
		if err := os.WriteFile(target, line, 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		link := filepath.Join(dir, "link.ndjson")
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("Symlink() error = %v", err)
		}
		if _, err := ReadSamples(link); err == nil {
			t.Fatal("ReadSamples() error = nil, want symlink rejection")
		}
	})

	t.Run("refuses broad permissions", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "samples.ndjson")
		if err := os.WriteFile(path, line, 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		if err := os.Chmod(path, 0o604); err != nil { //nolint:gosec // Deliberately insecure mode exercises rejection.
			t.Fatalf("Chmod() error = %v", err)
		}
		if _, err := ReadSamples(path); err == nil {
			t.Fatal("ReadSamples() error = nil, want permission rejection")
		}
	})
}

func TestNDJSONRejectsNonCanonicalReplicaKeys(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"raw UID":   "d4caa094-e75b-4a38-a6a8-ce2e7a4cf63c",
		"short hex": "sha256:0123456789abcdef",
		"uppercase": "sha256:" + strings.Repeat("A", 64),
		"malformed": "sha256:" + strings.Repeat("g", 64),
	}
	for name, replicaKey := range tests {
		name, replicaKey := name, replicaKey
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sample := validSample()
			sample.Containers[0].ReplicaKey = replicaKey

			writePath := filepath.Join(t.TempDir(), "write.ndjson")
			writer, err := OpenWriter(writePath, 1<<20)
			if err != nil {
				t.Fatalf("OpenWriter() error = %v", err)
			}
			if writeErr := writer.WriteSample(sample); writeErr == nil {
				t.Fatal("WriteSample() error = nil, want replica-key rejection")
			}
			if closeErr := writer.Close(); closeErr != nil {
				t.Fatalf("Close() error = %v", closeErr)
			}

			readPath := filepath.Join(t.TempDir(), "read.ndjson")
			encoded, err := json.Marshal(sample)
			if err != nil {
				t.Fatalf("Marshal() error = %v", err)
			}
			if err := os.WriteFile(readPath, append(encoded, '\n'), 0o600); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			if _, err := ReadSamples(readPath); err == nil {
				t.Fatal("ReadSamples() error = nil, want replica-key rejection")
			}
		})
	}
}

func TestNDJSONRejectsNonCanonicalPodSchedulerReplicaKey(t *testing.T) {
	t.Parallel()

	sample := validSample()
	sample.PodSchedulerRequests[0].ReplicaKey = "raw-pod-uid"
	path := filepath.Join(t.TempDir(), "samples.ndjson")
	writer, err := OpenWriter(path, 1<<20)
	if err != nil {
		t.Fatalf("OpenWriter() error = %v", err)
	}
	defer writer.Close()
	if writeErr := writer.WriteSample(sample); writeErr == nil {
		t.Fatal("WriteSample() error = nil, want Pod scheduler replica-key rejection")
	}
}

func TestNDJSONMaxInt64LimitStillValidatesContent(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "samples.ndjson")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := readSamples(path, math.MaxInt64); err == nil {
		t.Fatal("readSamples() error = nil, want malformed sample rejection")
	}
}

func TestNDJSONStreamingBoundsRejectAdversarialInput(t *testing.T) {
	t.Parallel()

	t.Run("record bound", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "oversized-record.ndjson")
		contents := []byte(strings.Repeat(" ", 65) + "\n")
		if err := os.WriteFile(path, contents, 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		limits := sampleReadLimits{maxFileBytes: 1 << 10, maxRecordBytes: 64, maxSamples: 10}
		if _, err := readSamplesWithLimits(path, limits); err == nil || !strings.Contains(err.Error(), "record byte limit") {
			t.Fatalf("readSamplesWithLimits() error = %v, want record byte limit rejection", err)
		}
	})

	t.Run("sample count bound", func(t *testing.T) {
		line, err := json.Marshal(validSample())
		if err != nil {
			t.Fatalf("Marshal() error = %v", err)
		}
		contents := make([]byte, 0, (len(line)+1)*100)
		for range 100 {
			contents = append(contents, line...)
			contents = append(contents, '\n')
		}
		path := filepath.Join(t.TempDir(), "many-records.ndjson")
		if err := os.WriteFile(path, contents, 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		limits := sampleReadLimits{maxFileBytes: int64(len(contents)), maxRecordBytes: int64(len(line) + 1), maxSamples: 2}
		if _, err := readSamplesWithLimits(path, limits); err == nil || !strings.Contains(err.Error(), "sample count limit") {
			t.Fatalf("readSamplesWithLimits() error = %v, want sample count limit rejection", err)
		}
	})
}

func TestNDJSONWriterRejectsUnreadableOversizedRecord(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "samples.ndjson")
	writer, err := openWriterWithRecordLimit(path, 1<<20, 64)
	if err != nil {
		t.Fatalf("openWriterWithRecordLimit() error = %v", err)
	}
	defer writer.Close()
	if writeErr := writer.WriteSample(validSample()); writeErr == nil || !strings.Contains(writeErr.Error(), "record byte limit") {
		t.Fatalf("WriteSample() error = %v, want record byte limit rejection", writeErr)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Size() != 0 {
		t.Fatalf("oversized sample wrote %d bytes, want 0", info.Size())
	}
}

func TestNDJSONWriterReleasesLockAfterLimitError(t *testing.T) {
	t.Parallel()

	sample := validSample()
	line, err := json.Marshal(sample)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	path := filepath.Join(t.TempDir(), "samples.ndjson")
	limited, err := OpenWriter(path, int64(len(line)))
	if err != nil {
		t.Fatalf("limited OpenWriter() error = %v", err)
	}
	defer limited.Close()
	permitted, err := OpenWriter(path, int64(len(line)+1))
	if err != nil {
		t.Fatalf("permitted OpenWriter() error = %v", err)
	}
	defer permitted.Close()

	if writeErr := limited.WriteSample(sample); writeErr == nil {
		t.Fatal("limited WriteSample() error = nil, want byte-limit rejection")
	}
	done := make(chan error, 1)
	go func() { done <- permitted.WriteSample(sample) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("permitted WriteSample() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("permitted WriteSample() remained blocked; prior error did not release file lock")
	}
}

func TestNDJSONWriterSnapshotStaysBoundToOpenInodeAcrossPathSwap(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	path := filepath.Join(directory, "samples.ndjson")
	displaced := filepath.Join(directory, "displaced.ndjson")
	first := validSample()
	writer, err := OpenWriter(path, DefaultMaxSampleFileBytes)
	require.NoError(t, err)
	require.NoError(t, writer.WriteSample(first))
	require.NoError(t, os.Rename(path, displaced))

	replacement := validSample()
	replacement.Header.ClusterUID = "replacement-cluster"
	replacementWriter, err := OpenWriter(path, DefaultMaxSampleFileBytes)
	require.NoError(t, err)
	require.NoError(t, replacementWriter.WriteSample(replacement))
	require.NoError(t, replacementWriter.Close())

	displacedBytes, err := os.ReadFile(displaced) //nolint:gosec // The test reads its own temporary path.
	require.NoError(t, err)
	wantDigest := sha256.Sum256(displacedBytes)
	snapshot, err := writer.Snapshot()
	require.NoError(t, err)
	require.Equal(t, hex.EncodeToString(wantDigest[:]), snapshot.SHA256)
	require.EqualValues(t, len(displacedBytes), snapshot.Size)
	require.Equal(t, []Sample{first}, snapshot.Samples)

	snapshot.Samples[0].Header.ClusterUID = "caller-mutated"
	again, err := writer.Snapshot()
	require.NoError(t, err)
	require.Equal(t, first.Header.ClusterUID, again.Samples[0].Header.ClusterUID)
	second := first
	second.ObservedAt = second.ObservedAt.Add(time.Minute)
	require.NoError(t, writer.WriteSample(second), "Snapshot must not disturb O_APPEND writes")
	require.NoError(t, writer.Close())

	displacedSamples, err := ReadSamples(displaced)
	require.NoError(t, err)
	require.Len(t, displacedSamples, 2)
	replacementSamples, err := ReadSamples(path)
	require.NoError(t, err)
	require.Equal(t, []Sample{replacement}, replacementSamples)
}

func TestNDJSONReadSnapshotHashesAndParsesOneOpenFile(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	path := filepath.Join(directory, "samples.ndjson")
	sample := validSample()
	writer, err := OpenWriter(path, DefaultMaxSampleFileBytes)
	require.NoError(t, err)
	require.NoError(t, writer.WriteSample(sample))
	require.NoError(t, writer.Close())
	contents, err := os.ReadFile(path) //nolint:gosec // The test reads its own temporary path.
	require.NoError(t, err)
	wantDigest := sha256.Sum256(contents)

	snapshot, err := ReadSnapshot(path, DefaultMaxSampleFileBytes)
	require.NoError(t, err)
	require.Equal(t, []Sample{sample}, snapshot.Samples)
	require.Equal(t, hex.EncodeToString(wantDigest[:]), snapshot.SHA256)
	require.EqualValues(t, len(contents), snapshot.Size)

	link := filepath.Join(directory, "link.ndjson")
	require.NoError(t, os.Symlink(path, link))
	_, err = ReadSnapshot(link, DefaultMaxSampleFileBytes)
	require.Error(t, err)
	require.NoError(t, os.Chmod(path, 0o644)) //nolint:gosec // Deliberately verifies rejection of over-broad evidence permissions.
	_, err = ReadSnapshot(path, DefaultMaxSampleFileBytes)
	require.ErrorContains(t, err, "permissions")

	partial := filepath.Join(directory, "partial.ndjson")
	require.NoError(t, os.WriteFile(partial, []byte("{}"), 0o600))
	_, err = ReadSnapshot(partial, DefaultMaxSampleFileBytes)
	require.ErrorContains(t, err, "partial line")
}

func TestNDJSONOpenNewWriterAtomicallyRejectsExistingPath(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "samples.ndjson")
	require.NoError(t, os.WriteFile(path, []byte("preserve\n"), 0o600))
	_, err := OpenNewWriter(path, DefaultMaxSampleFileBytes)
	require.Error(t, err)
	contents, readErr := os.ReadFile(path) //nolint:gosec // The test reads its own temporary path.
	require.NoError(t, readErr)
	require.Equal(t, "preserve\n", string(contents))

	newPath := filepath.Join(t.TempDir(), "new.ndjson")
	writer, err := OpenNewWriter(newPath, DefaultMaxSampleFileBytes)
	require.NoError(t, err)
	require.NoError(t, writer.WriteSample(validSample()))
	require.NoError(t, writer.Close())
	info, err := os.Stat(newPath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestNDJSONNewWriterDiscardIfEmptyUsesPinnedIdentity(t *testing.T) {
	t.Parallel()
	t.Run("empty new file is removed", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "samples.ndjson")
		writer, err := OpenNewWriter(path, DefaultMaxSampleFileBytes)
		require.NoError(t, err)
		require.NoFileExists(t, path, "a new collection must remain unpublished until its first complete sample")
		require.NoError(t, writer.DiscardIfEmpty())
		require.NoError(t, writer.Close())
		require.NoFileExists(t, path)
	})

	t.Run("nonempty evidence is retained", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "samples.ndjson")
		writer, err := OpenNewWriter(path, DefaultMaxSampleFileBytes)
		require.NoError(t, err)
		require.NoError(t, writer.WriteSample(validSample()))
		require.NoError(t, writer.DiscardIfEmpty())
		require.NoError(t, writer.Close())
		samples, readErr := ReadSamples(path)
		require.NoError(t, readErr)
		require.Len(t, samples, 1)
	})

	t.Run("final-path collision is never unlinked", func(t *testing.T) {
		directory := t.TempDir()
		path := filepath.Join(directory, "samples.ndjson")
		writer, err := OpenNewWriter(path, DefaultMaxSampleFileBytes)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, []byte("replacement"), 0o600))
		require.NoError(t, writer.DiscardIfEmpty())
		require.NoError(t, writer.Close())
		replacement, readErr := os.ReadFile(path) //nolint:gosec // Test reads its own replacement fixture.
		require.NoError(t, readErr)
		require.Equal(t, "replacement", string(replacement))
	})

	t.Run("temporary leaf replacement is never unlinked", func(t *testing.T) {
		directory := t.TempDir()
		path := filepath.Join(directory, "samples.ndjson")
		writer, err := OpenNewWriter(path, DefaultMaxSampleFileBytes)
		require.NoError(t, err)
		entries, err := os.ReadDir(directory)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		tempPath := filepath.Join(directory, entries[0].Name())
		displaced := filepath.Join(directory, "original-temp")
		require.NoError(t, os.Rename(tempPath, displaced))
		require.NoError(t, os.WriteFile(tempPath, []byte("replacement"), 0o600))
		err = writer.DiscardIfEmpty()
		require.ErrorContains(t, err, "identity")
		require.Error(t, writer.Close())
		replacement, readErr := os.ReadFile(tempPath) //nolint:gosec // Test reads its own replacement fixture.
		require.NoError(t, readErr)
		require.Equal(t, "replacement", string(replacement))
		require.FileExists(t, displaced)
	})

	t.Run("parent replacement discards only from pinned original", func(t *testing.T) {
		root := t.TempDir()
		parent := filepath.Join(root, "evidence")
		displaced := filepath.Join(root, "evidence-original")
		require.NoError(t, os.Mkdir(parent, 0o700))
		path := filepath.Join(parent, "samples.ndjson")
		writer, err := OpenNewWriter(path, DefaultMaxSampleFileBytes)
		require.NoError(t, err)
		require.NoError(t, os.Rename(parent, displaced))
		require.NoError(t, os.Mkdir(parent, 0o700))
		require.NoError(t, os.WriteFile(path, []byte("attacker"), 0o600))
		require.NoError(t, writer.DiscardIfEmpty())
		require.NoError(t, writer.Close())
		require.NoFileExists(t, filepath.Join(displaced, "samples.ndjson"))
		attacker, readErr := os.ReadFile(path) //nolint:gosec // Test reads its own replacement fixture.
		require.NoError(t, readErr)
		require.Equal(t, "attacker", string(attacker))
	})
}

func validSample() Sample {
	zero := int64(0)
	cpuRequest := int64(50)
	memoryRequest := int64(64 << 20)
	cpuLimit := int64(500)
	memoryLimit := int64(256 << 20)
	started := time.Date(2026, time.August, 5, 1, 2, 3, 0, time.UTC)

	workload := WorkloadRef{Namespace: "paprika-e2e", ControllerKind: "Deployment", ControllerName: "api-server"}
	return Sample{
		SchemaVersion: SampleSchemaVersion,
		Header: SampleHeader{
			ClusterUID:          "7997fb87-6982-4cf1-a693-8cfee32d9668",
			IntervalSeconds:     60,
			NamespaceScope:      []string{"paprika-e2e"},
			CollectionStartedAt: started,
			CollectionEndsAt:    started.Add(24 * time.Hour),
		},
		ObservedAt:               started.Add(90 * time.Second),
		CollectionGeneration:     "sha256:2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881",
		CollectionDurationMillis: 37,
		Containers: []ContainerObservation{
			{
				Workload: workload, ReplicaKey: "sha256:" + strings.Repeat("1", 64), ContainerName: "api",
				ContainerType: "app", TemplateDigest: "sha256:aaaaaaaaaaaaaaaa", Ready: true,
				Usage: Quantity{MilliCPU: &zero}, Requests: Quantity{MilliCPU: &cpuRequest, MemoryBytes: &memoryRequest},
				Limits: Quantity{MilliCPU: &cpuLimit, MemoryBytes: &memoryLimit}, RestartCount: 1,
				LastReason: "Completed", NodeName: "core-a", NodePool: "core",
			},
			{
				Workload: workload, ReplicaKey: "sha256:" + strings.Repeat("2", 64), ContainerName: "api",
				ContainerType: "app", TemplateDigest: "sha256:aaaaaaaaaaaaaaaa", Ready: true,
				Usage:    Quantity{MilliCPU: &cpuRequest, MemoryBytes: &memoryRequest},
				Requests: Quantity{MilliCPU: &cpuRequest, MemoryBytes: &memoryRequest},
				Limits:   Quantity{MilliCPU: &cpuLimit, MemoryBytes: &memoryLimit}, NodeName: "core-b", NodePool: "core",
			},
		},
		Controllers: []ControllerObservation{{
			Workload: workload, TemplateDigest: "sha256:aaaaaaaaaaaaaaaa", Desired: 2, Ready: 2,
			Containers: []DeclaredContainer{{
				Name: "api", Type: "app", Requests: Quantity{MilliCPU: &cpuRequest, MemoryBytes: &memoryRequest},
				Limits: Quantity{MilliCPU: &cpuLimit, MemoryBytes: &memoryLimit},
			}},
			PodLevelRequests: Quantity{}, Overhead: Quantity{},
			Scheduling: SchedulingProjection{
				RequiredNodeTerms:      [][]NodeRequirement{{{Key: "topology.kubernetes.io/zone", Operator: "In", Values: []string{"ewr"}}}},
				ReferencedTopologyKeys: []string{"kubernetes.io/hostname", "topology.kubernetes.io/zone"}, RequiresDistinctHost: true,
				UnsupportedRequired: []string{"pod-affinity"}, SoftConstraintWarnings: []string{"preferred-node-affinity"},
			},
		}},
		PodSchedulerRequests: []PodSchedulerRequest{
			{Namespace: "paprika-e2e", ReplicaKey: "sha256:" + strings.Repeat("1", 64), Workload: workload, Effective: Quantity{MilliCPU: &cpuRequest, MemoryBytes: &memoryRequest}},
			{Namespace: "paprika-e2e", ReplicaKey: "sha256:" + strings.Repeat("2", 64), Workload: workload, Effective: Quantity{MilliCPU: &cpuRequest, MemoryBytes: &memoryRequest}},
		},
		Nodes: []NodeObservation{
			{Name: "core-a", Pool: "core", Allocatable: Quantity{MilliCPU: &cpuLimit, MemoryBytes: &memoryLimit}, Topology: map[string]string{"topology.kubernetes.io/zone": "ewr", "kubernetes.io/hostname": "core-a"}, Ready: true},
			{Name: "core-b", Pool: "core", Allocatable: Quantity{MilliCPU: &cpuLimit, MemoryBytes: &memoryLimit}, Topology: map[string]string{"topology.kubernetes.io/zone": "ewr", "kubernetes.io/hostname": "core-b"}, Ready: true},
		},
		WarningCodes: []string{"metrics-memory-missing"},
	}
}

func walkJSONKeys(t *testing.T, value any, visit func(path, key string)) {
	t.Helper()
	var walk func(string, any)
	walk = func(path string, value any) {
		switch value := value.(type) {
		case map[string]any:
			for key, child := range value {
				childPath := path + "." + key
				visit(childPath, key)
				walk(childPath, child)
			}
		case []any:
			for _, child := range value {
				walk(path+"[]", child)
			}
		}
	}
	walk("$", value)
}

func stringSet(values ...string) map[string]struct{} {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}
	return set
}

func bytesWithField(object []byte, field string) []byte {
	result := append([]byte{}, object[:len(object)-1]...)
	result = append(result, field...)
	return append(result, '}')
}
