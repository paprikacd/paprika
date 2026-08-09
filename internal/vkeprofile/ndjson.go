package vkeprofile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

const DefaultMaxSampleFileBytes int64 = 256 << 20

var allowedTopologyKeys = map[string]struct{}{
	"kubernetes.io/hostname":        {},
	"topology.kubernetes.io/zone":   {},
	"topology.kubernetes.io/region": {},
}

type Writer struct {
	file     *os.File
	maxBytes int64
	size     int64
}

func OpenWriter(path string, maxBytes int64) (*Writer, error) {
	if maxBytes <= 0 {
		return nil, errors.New("maximum file size must be positive")
	}

	fd, err := unix.Open(path, unix.O_RDWR|unix.O_APPEND|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open sample file: %w", err)
	}
	file := os.NewFile(uintptr(fd), path) //nolint:gosec // unix.Open returned a valid non-negative descriptor.
	if file == nil {
		if closeErr := unix.Close(fd); closeErr != nil {
			return nil, fmt.Errorf("open sample file: invalid descriptor; close descriptor: %w", closeErr)
		}
		return nil, errors.New("open sample file: invalid descriptor")
	}
	fail := func(err error) (*Writer, error) {
		if closeErr := file.Close(); closeErr != nil {
			return nil, errors.Join(err, fmt.Errorf("close rejected sample file: %w", closeErr))
		}
		return nil, err
	}

	size, err := validateWriterDestination(file, fd, maxBytes)
	if err != nil {
		return fail(err)
	}

	return &Writer{file: file, maxBytes: maxBytes, size: size}, nil
}

func validateWriterDestination(file *os.File, fd int, maxBytes int64) (int64, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return 0, fmt.Errorf("inspect sample file: %w", err)
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return 0, errors.New("sample destination is not a regular file")
	}
	if os.FileMode(stat.Mode).Perm()&0o077 != 0 {
		return 0, fmt.Errorf("sample file permissions %#o expose group or other access", os.FileMode(stat.Mode).Perm())
	}
	if stat.Size > maxBytes {
		return 0, fmt.Errorf("sample file size %d exceeds limit %d", stat.Size, maxBytes)
	}
	if _, err := readSamplesFrom(file, stat.Size, maxBytes); err != nil {
		return 0, fmt.Errorf("validate existing sample file: %w", err)
	}
	return stat.Size, nil
}

//nolint:gocritic // Passing Sample by value keeps the append API immutable for callers.
func (w *Writer) WriteSample(sample Sample) error {
	if w == nil || w.file == nil {
		return errors.New("sample writer is closed")
	}
	if err := validateSample(sample); err != nil {
		return err
	}

	line, err := json.Marshal(sample)
	if err != nil {
		return fmt.Errorf("encode sample: %w", err)
	}
	line = append(line, '\n')
	if int64(len(line)) > w.maxBytes-w.size {
		return fmt.Errorf("sample line would exceed file limit %d", w.maxBytes)
	}

	written, err := w.file.Write(line)
	w.size += int64(written)
	if err != nil {
		return fmt.Errorf("append sample: %w", err)
	}
	if written != len(line) {
		return io.ErrShortWrite
	}
	return nil
}

func (w *Writer) Close() error {
	if w == nil || w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	if err != nil {
		return fmt.Errorf("close sample file: %w", err)
	}
	return nil
}

func ReadSamples(path string) ([]Sample, error) {
	return readSamples(path, DefaultMaxSampleFileBytes)
}

func readSamples(path string, maxBytes int64) ([]Sample, error) {
	if maxBytes <= 0 {
		return nil, errors.New("maximum file size must be positive")
	}
	file, err := os.Open(path) //nolint:gosec // The caller explicitly selects the local sample file.
	if err != nil {
		return nil, fmt.Errorf("open sample file: %w", err)
	}
	defer func() { _ = file.Close() }() //nolint:errcheck // A read-only close error cannot affect decoded data.

	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("inspect sample file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("sample source is not a regular file")
	}
	return readSamplesFrom(file, info.Size(), maxBytes)
}

func readSamplesFrom(reader io.Reader, size, maxBytes int64) ([]Sample, error) {
	if size > maxBytes {
		return nil, fmt.Errorf("sample file size %d exceeds limit %d", size, maxBytes)
	}
	contents, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read sample file: %w", err)
	}
	if int64(len(contents)) > maxBytes {
		return nil, fmt.Errorf("sample file exceeds limit %d", maxBytes)
	}
	if len(contents) == 0 {
		return nil, nil
	}
	if contents[len(contents)-1] != '\n' {
		return nil, errors.New("sample file has a trailing partial line")
	}
	return decodeSampleLines(contents)
}

func decodeSampleLines(contents []byte) ([]Sample, error) {
	lines := bytes.Split(contents[:len(contents)-1], []byte{'\n'})
	samples := make([]Sample, 0, len(lines))
	for index, line := range lines {
		if len(line) == 0 {
			return nil, fmt.Errorf("sample line %d is empty", index+1)
		}
		var sample Sample
		decoder := json.NewDecoder(bytes.NewReader(line))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&sample); err != nil {
			return nil, fmt.Errorf("decode sample line %d: %w", index+1, err)
		}
		if err := ensureJSONEOF(decoder); err != nil {
			return nil, fmt.Errorf("decode sample line %d: %w", index+1, err)
		}
		if err := validateSample(sample); err != nil {
			return nil, fmt.Errorf("validate sample line %d: %w", index+1, err)
		}
		samples = append(samples, sample)
	}
	return samples, nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return fmt.Errorf("decode trailing JSON value: %w", err)
	}
	return nil
}

//nolint:gocritic // Validation accepts the same immutable value contract as WriteSample.
func validateSample(sample Sample) error {
	if sample.SchemaVersion != SampleSchemaVersion {
		return fmt.Errorf("schema_version must be %d, got %d", SampleSchemaVersion, sample.SchemaVersion)
	}
	if err := validateUTCTime("collection_started_at", sample.Header.CollectionStartedAt); err != nil {
		return err
	}
	if err := validateUTCTime("collection_ends_at", sample.Header.CollectionEndsAt); err != nil {
		return err
	}
	if err := validateUTCTime("observed_at", sample.ObservedAt); err != nil {
		return err
	}
	if sample.Header.CollectionEndsAt.Before(sample.Header.CollectionStartedAt) {
		return errors.New("collection_ends_at precedes collection_started_at")
	}
	if sample.CollectionDurationMillis < 0 {
		return errors.New("collection_duration_millis must not be negative")
	}
	for _, node := range sample.Nodes {
		for key := range node.Topology {
			if _, ok := allowedTopologyKeys[key]; !ok {
				return fmt.Errorf("node %q has non-allowlisted topology key %q", node.Name, key)
			}
		}
	}
	return nil
}

func validateUTCTime(name string, value time.Time) error {
	if value.IsZero() {
		return fmt.Errorf("%s must be set", name)
	}
	if value.Location() != time.UTC {
		return fmt.Errorf("%s must use UTC", name)
	}
	return nil
}
