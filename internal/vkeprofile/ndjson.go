package vkeprofile

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	utilvalidation "k8s.io/apimachinery/pkg/util/validation"
)

const (
	DefaultMaxSampleFileBytes   int64 = 256 << 20
	DefaultMaxSampleRecordBytes int64 = 8 << 20
	DefaultMaxSamplesPerFile          = 1_000_000
)

type sampleReadLimits struct {
	maxFileBytes   int64
	maxRecordBytes int64
	maxSamples     int
}

var allowedTopologyKeys = map[string]struct{}{
	hostnameLabel: {},
	nodePoolLabel: {},
}

type Writer struct {
	mu             sync.Mutex
	file           *os.File
	fd             int
	parentFD       int
	temporaryLeaf  string
	finalLeaf      string
	published      bool
	maxBytes       int64
	maxRecordBytes int64
}

// Snapshot is a same-inode, bounded view of a private NDJSON evidence file.
// SHA256 is the lowercase hexadecimal digest of the exact bytes that produced
// Samples. Raw evidence bytes are intentionally not exposed.
type Snapshot struct {
	Samples []Sample
	SHA256  string
	Size    int64
}

func OpenWriter(path string, maxBytes int64) (*Writer, error) {
	return openWriterWithRecordLimit(path, maxBytes, DefaultMaxSampleRecordBytes)
}

// OpenNewWriter atomically creates a private evidence file and rejects any
// existing destination. It is the safe entrypoint for a non-resume collection.
func OpenNewWriter(path string, maxBytes int64) (*Writer, error) {
	return openWriter(path, maxBytes, DefaultMaxSampleRecordBytes, unix.O_EXCL)
}

func openWriterWithRecordLimit(path string, maxBytes, maxRecordBytes int64) (*Writer, error) {
	return openWriter(path, maxBytes, maxRecordBytes, 0)
}

func openWriter(path string, maxBytes, maxRecordBytes int64, extraFlags int) (*Writer, error) {
	if maxBytes <= 0 {
		return nil, errors.New("maximum file size must be positive")
	}
	if maxRecordBytes <= 0 {
		return nil, errors.New("maximum record size must be positive")
	}

	var file *os.File
	var fd, parentFD int
	var temporaryLeaf, finalLeaf string
	var err error
	if extraFlags&unix.O_EXCL != 0 {
		var unpublished unpublishedPrivateFile
		unpublished, err = openUnpublishedPrivateRegularFile(path, "sample destination")
		file, fd, parentFD = unpublished.file, unpublished.fd, unpublished.parentFD
		temporaryLeaf, finalLeaf = unpublished.temporaryLeaf, unpublished.finalLeaf
	} else {
		file, fd, err = openPrivateRegularFile(
			path,
			unix.O_RDWR|unix.O_APPEND|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW,
			0o600,
			"sample destination",
		)
		parentFD = -1
	}
	if err != nil {
		return nil, err
	}

	err = withFileLock(fd, unix.LOCK_SH, func() error {
		return validateWriterDestination(file, fd, maxBytes)
	})
	if err != nil {
		closeErr := closeFileAfterError(file, err)
		if parentFD >= 0 {
			closeErr = errors.Join(closeErr, unix.Close(parentFD))
		}
		return nil, closeErr
	}

	return &Writer{
		file: file, fd: fd, parentFD: parentFD, temporaryLeaf: temporaryLeaf, finalLeaf: finalLeaf,
		published: extraFlags&unix.O_EXCL == 0, maxBytes: maxBytes, maxRecordBytes: maxRecordBytes,
	}, nil
}

func validateWriterDestination(file *os.File, fd int, maxBytes int64) error {
	stat, err := privateRegularFileStat(fd, "sample destination")
	if err != nil {
		return err
	}
	if stat.Size > maxBytes {
		return fmt.Errorf("sample file size %d exceeds limit %d", stat.Size, maxBytes)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("seek sample file: %w", err)
	}
	if _, err := readSamplesFrom(file, stat.Size, maxBytes); err != nil {
		return fmt.Errorf("validate existing sample file: %w", err)
	}
	return nil
}

//nolint:gocritic // Passing Sample by value keeps the append API immutable for callers.
func (w *Writer) WriteSample(sample Sample) error {
	if w == nil {
		return errors.New("sample writer is closed")
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file == nil {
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
	if int64(len(line)) > w.maxRecordBytes {
		return fmt.Errorf("sample record byte limit %d exceeded", w.maxRecordBytes)
	}
	return w.appendLine(line)
}

// Snapshot reads, validates, and hashes the Writer's already-open inode. It
// never reopens the pathname and restores the descriptor position before
// returning.
func (w *Writer) Snapshot() (Snapshot, error) {
	if w == nil {
		return Snapshot{}, errors.New("sample writer is closed")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return Snapshot{}, errors.New("sample writer is closed")
	}
	position, err := w.file.Seek(0, io.SeekCurrent)
	if err != nil {
		return Snapshot{}, fmt.Errorf("inspect sample writer position: %w", err)
	}
	var snapshot Snapshot
	readErr := withFileLock(w.fd, unix.LOCK_SH, func() error {
		var snapshotErr error
		snapshot, snapshotErr = snapshotOpenFile(w.file, w.fd, w.maxBytes)
		return snapshotErr
	})
	if _, err := w.file.Seek(position, io.SeekStart); err != nil {
		readErr = errors.Join(readErr, fmt.Errorf("restore sample writer position: %w", err))
	}
	if readErr != nil {
		return Snapshot{}, readErr
	}
	return snapshot, nil
}

func (w *Writer) appendLine(line []byte) error {
	return withFileLock(w.fd, unix.LOCK_EX, func() error {
		stat, err := privateRegularFileStat(w.fd, "sample destination")
		if err != nil {
			return err
		}
		if stat.Size > w.maxBytes || int64(len(line)) > w.maxBytes-stat.Size {
			return fmt.Errorf("sample line would exceed file limit %d", w.maxBytes)
		}

		written, err := w.file.Write(line)
		if err != nil {
			return fmt.Errorf("append sample: %w", err)
		}
		if written != len(line) {
			return io.ErrShortWrite
		}
		if !w.published {
			if err := w.publishLocked(); err != nil {
				return err
			}
		}
		return nil
	})
}

// DiscardIfEmpty removes only an unpublished, zero-byte new collection. The
// temporary leaf is checked against the already-open descriptor before unlink.
func (w *Writer) DiscardIfEmpty() error {
	if w == nil {
		return errors.New("sample writer is closed")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return errors.New("sample writer is closed")
	}
	if w.published || w.parentFD < 0 {
		return nil
	}
	stat, err := privateRegularFileStat(w.fd, "sample destination")
	if err != nil {
		return err
	}
	if stat.Size != 0 {
		return nil
	}
	return w.unlinkTemporaryLocked()
}

func (w *Writer) publishLocked() error {
	if err := w.file.Sync(); err != nil {
		return fmt.Errorf("sync first complete sample: %w", err)
	}
	if err := unix.Linkat(w.parentFD, w.temporaryLeaf, w.parentFD, w.finalLeaf, 0); err != nil {
		return fmt.Errorf("publish first complete sample without replacement: %w", err)
	}
	w.published = true
	if err := w.unlinkTemporaryLocked(); err != nil {
		return fmt.Errorf("remove published sample temporary link: %w", err)
	}
	if err := unix.Fsync(w.parentFD); err != nil {
		return fmt.Errorf("sync published sample directory: %w", err)
	}
	return nil
}

func (w *Writer) unlinkTemporaryLocked() error {
	if w.temporaryLeaf == "" {
		return nil
	}
	var descriptorStat, leafStat unix.Stat_t
	if err := unix.Fstat(w.fd, &descriptorStat); err != nil {
		return fmt.Errorf("inspect sample temporary descriptor: %w", err)
	}
	if err := unix.Fstatat(w.parentFD, w.temporaryLeaf, &leafStat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return fmt.Errorf("inspect sample temporary identity: %w", err)
	}
	if descriptorStat.Dev != leafStat.Dev || descriptorStat.Ino != leafStat.Ino {
		return errors.New("sample temporary identity changed")
	}
	if err := unix.Unlinkat(w.parentFD, w.temporaryLeaf, 0); err != nil {
		return fmt.Errorf("unlink sample temporary file: %w", err)
	}
	w.temporaryLeaf = ""
	return nil
}

func (w *Writer) Close() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file == nil {
		return nil
	}
	var err error
	if !w.published && w.parentFD >= 0 && w.temporaryLeaf != "" {
		err = w.unlinkTemporaryLocked()
	}
	err = errors.Join(err, w.file.Close())
	if w.parentFD >= 0 {
		err = errors.Join(err, unix.Close(w.parentFD))
	}
	w.file = nil
	w.fd = -1
	w.parentFD = -1
	if err != nil {
		return fmt.Errorf("close sample file: %w", err)
	}
	return nil
}

func ReadSamples(path string) ([]Sample, error) {
	return readSamples(path, DefaultMaxSampleFileBytes)
}

// ReadSnapshot opens a private regular evidence file once, then parses and
// hashes the same locked inode. Path replacement cannot bind the digest and
// parsed samples to different files.
func ReadSnapshot(path string, maxBytes int64) (Snapshot, error) {
	if maxBytes <= 0 {
		return Snapshot{}, errors.New("maximum file size must be positive")
	}
	file, fd, err := openPrivateRegularFile(
		path,
		unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW,
		0,
		"sample source",
	)
	if err != nil {
		return Snapshot{}, err
	}
	var snapshot Snapshot
	readErr := withFileLock(fd, unix.LOCK_SH, func() error {
		var snapshotErr error
		snapshot, snapshotErr = snapshotOpenFile(file, fd, maxBytes)
		return snapshotErr
	})
	closeErr := file.Close()
	if readErr != nil || closeErr != nil {
		return Snapshot{}, errors.Join(readErr, closeErr)
	}
	return snapshot, nil
}

func snapshotOpenFile(file *os.File, fd int, maxBytes int64) (Snapshot, error) {
	stat, err := privateRegularFileStat(fd, "sample source")
	if err != nil {
		return Snapshot{}, err
	}
	if stat.Size > maxBytes {
		return Snapshot{}, fmt.Errorf("sample file size %d exceeds limit %d", stat.Size, maxBytes)
	}
	if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
		return Snapshot{}, fmt.Errorf("seek sample file: %w", seekErr)
	}
	readLimit := maxBytes
	if maxBytes < math.MaxInt64 {
		readLimit++
	}
	data, err := io.ReadAll(io.LimitReader(file, readLimit))
	if err != nil {
		return Snapshot{}, fmt.Errorf("read sample snapshot: %w", err)
	}
	if int64(len(data)) != stat.Size || int64(len(data)) > maxBytes {
		return Snapshot{}, errors.New("sample file changed or exceeded limit during snapshot")
	}
	samples, err := readSamplesFrom(bytes.NewReader(data), int64(len(data)), maxBytes)
	if err != nil {
		return Snapshot{}, err
	}
	digest := sha256.Sum256(data)
	return Snapshot{Samples: samples, SHA256: hex.EncodeToString(digest[:]), Size: int64(len(data))}, nil
}

func readSamples(path string, maxBytes int64) ([]Sample, error) {
	return readSamplesWithLimits(path, sampleReadLimits{
		maxFileBytes:   maxBytes,
		maxRecordBytes: DefaultMaxSampleRecordBytes,
		maxSamples:     DefaultMaxSamplesPerFile,
	})
}

func readSamplesWithLimits(path string, limits sampleReadLimits) ([]Sample, error) {
	if err := validateReadLimits(limits); err != nil {
		return nil, err
	}
	file, fd, err := openPrivateRegularFile(
		path,
		unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW,
		0,
		"sample source",
	)
	if err != nil {
		return nil, err
	}

	var samples []Sample
	readErr := withFileLock(fd, unix.LOCK_SH, func() error {
		stat, err := privateRegularFileStat(fd, "sample source")
		if err != nil {
			return err
		}
		if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
			return fmt.Errorf("seek sample file: %w", seekErr)
		}
		samples, err = readSamplesFromWithLimits(file, stat.Size, limits)
		return err
	})
	return closeSampleRead(file, samples, readErr)
}

func closeSampleRead(file *os.File, samples []Sample, readErr error) ([]Sample, error) {
	closeErr := file.Close()
	if readErr != nil {
		if closeErr != nil {
			return nil, errors.Join(readErr, fmt.Errorf("close sample file: %w", closeErr))
		}
		return nil, readErr
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close sample file: %w", closeErr)
	}
	return samples, nil
}

func readSamplesFrom(reader io.Reader, size, maxBytes int64) ([]Sample, error) {
	return readSamplesFromWithLimits(reader, size, sampleReadLimits{
		maxFileBytes:   maxBytes,
		maxRecordBytes: DefaultMaxSampleRecordBytes,
		maxSamples:     DefaultMaxSamplesPerFile,
	})
}

func readSamplesFromWithLimits(reader io.Reader, size int64, limits sampleReadLimits) ([]Sample, error) {
	if err := validateReadLimits(limits); err != nil {
		return nil, err
	}
	if size > limits.maxFileBytes {
		return nil, fmt.Errorf("sample file size %d exceeds limit %d", size, limits.maxFileBytes)
	}
	limited := &io.LimitedReader{R: reader, N: limits.maxFileBytes}
	samples, err := decodeSampleStream(limited, limits)
	if err != nil {
		return nil, err
	}
	if err := rejectDataBeyondLimit(reader, limited.N, limits.maxFileBytes); err != nil {
		return nil, err
	}
	return samples, nil
}

func validateReadLimits(limits sampleReadLimits) error {
	if limits.maxFileBytes <= 0 {
		return errors.New("maximum file size must be positive")
	}
	if limits.maxRecordBytes <= 0 {
		return errors.New("maximum record size must be positive")
	}
	if limits.maxSamples <= 0 {
		return errors.New("maximum sample count must be positive")
	}
	return nil
}

func decodeSampleStream(reader io.Reader, limits sampleReadLimits) ([]Sample, error) {
	buffered := bufio.NewReader(reader)
	samples := make([]Sample, 0)
	for {
		record, err := readBoundedRecord(buffered, limits.maxRecordBytes)
		if errors.Is(err, io.EOF) {
			return samples, nil
		}
		if err != nil {
			return nil, err
		}
		if len(samples) >= limits.maxSamples {
			return nil, fmt.Errorf("sample count limit %d exceeded", limits.maxSamples)
		}
		sample, err := decodeSampleRecord(record, len(samples)+1)
		if err != nil {
			return nil, err
		}
		samples = append(samples, sample)
	}
}

func readBoundedRecord(reader *bufio.Reader, maxRecordBytes int64) ([]byte, error) {
	var record []byte
	for {
		fragment, err := reader.ReadSlice('\n')
		if int64(len(fragment)) > maxRecordBytes || int64(len(record)) > maxRecordBytes-int64(len(fragment)) {
			return nil, fmt.Errorf("sample record byte limit %d exceeded", maxRecordBytes)
		}
		record = append(record, fragment...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(record) == 0 {
				return nil, io.EOF
			}
			return nil, errors.New("sample file has a trailing partial line")
		}
		if err != nil {
			return nil, fmt.Errorf("read sample record: %w", err)
		}
		return record, nil
	}
}

func decodeSampleRecord(record []byte, lineNumber int) (Sample, error) {
	line := record[:len(record)-1]
	if len(line) == 0 {
		return Sample{}, fmt.Errorf("sample line %d is empty", lineNumber)
	}
	var sample Sample
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&sample); err != nil {
		return Sample{}, fmt.Errorf("decode sample line %d: %w", lineNumber, err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return Sample{}, fmt.Errorf("decode sample line %d: %w", lineNumber, err)
	}
	if err := validateSample(sample); err != nil {
		return Sample{}, fmt.Errorf("validate sample line %d: %w", lineNumber, err)
	}
	return sample, nil
}

func rejectDataBeyondLimit(reader io.Reader, remaining, maxBytes int64) error {
	if remaining != 0 {
		return nil
	}
	var probe [1]byte
	read, err := reader.Read(probe[:])
	if read > 0 {
		return fmt.Errorf("sample file exceeds limit %d", maxBytes)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("probe sample file limit: %w", err)
	}
	return nil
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

func privateRegularFileStat(fd int, description string) (unix.Stat_t, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return unix.Stat_t{}, fmt.Errorf("inspect %s: %w", description, err)
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return unix.Stat_t{}, fmt.Errorf("%s is not a regular file", description)
	}
	permissions := os.FileMode(stat.Mode).Perm()
	if permissions&0o077 != 0 {
		return unix.Stat_t{}, fmt.Errorf("%s permissions %#o expose group or other access", description, permissions)
	}
	return stat, nil
}

func openPrivateRegularFile(path string, flags int, mode uint32, description string) (*os.File, int, error) {
	return openPrivateRegularFileWithHook(path, flags, mode, description, nil)
}

func openPrivateRegularFileWithHook(path string, flags int, mode uint32, description string, beforeLeaf func()) (*os.File, int, error) {
	fd, err := openPathNoFollow(path, flags, mode, beforeLeaf)
	if err != nil {
		return nil, -1, fmt.Errorf("open sample file: %w", err)
	}
	file := os.NewFile(uintptr(fd), path) //nolint:gosec // unix.Open returned a valid non-negative descriptor.
	if file == nil {
		if closeErr := unix.Close(fd); closeErr != nil {
			return nil, -1, fmt.Errorf("open sample file: invalid descriptor; close descriptor: %w", closeErr)
		}
		return nil, -1, errors.New("open sample file: invalid descriptor")
	}
	if _, err := privateRegularFileStat(fd, description); err != nil {
		return nil, -1, closeFileAfterError(file, err)
	}
	return file, fd, nil
}

type unpublishedPrivateFile struct {
	file                     *os.File
	fd, parentFD             int
	temporaryLeaf, finalLeaf string
}

func openUnpublishedPrivateRegularFile(path, description string) (unpublishedPrivateFile, error) {
	parentFD, finalLeaf, err := openPathParentNoFollow(path)
	if err != nil {
		return unpublishedPrivateFile{}, fmt.Errorf("open sample file parent: %w", err)
	}
	var finalStat unix.Stat_t
	if statErr := unix.Fstatat(parentFD, finalLeaf, &finalStat, unix.AT_SYMLINK_NOFOLLOW); statErr == nil {
		return unpublishedPrivateFile{}, closeDescriptorAfterError(parentFD, errors.New("sample destination already exists"))
	} else if !errors.Is(statErr, unix.ENOENT) {
		return unpublishedPrivateFile{}, closeDescriptorAfterError(parentFD, errors.New("inspect sample destination"))
	}
	for range 16 {
		temporaryLeaf, nameErr := randomSampleTemporaryLeaf()
		if nameErr != nil {
			return unpublishedPrivateFile{}, closeDescriptorAfterError(parentFD, nameErr)
		}
		fd, openErr := unix.Openat(parentFD, temporaryLeaf, unix.O_RDWR|unix.O_APPEND|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
		if errors.Is(openErr, unix.EEXIST) {
			continue
		}
		if openErr != nil {
			return unpublishedPrivateFile{}, closeDescriptorAfterError(parentFD, errors.New("create sample temporary file"))
		}
		file := os.NewFile(uintptr(fd), path) //nolint:gosec // Openat returned a valid non-negative descriptor.
		if file == nil {
			cleanupErr := errors.Join(unix.Unlinkat(parentFD, temporaryLeaf, 0), unix.Close(fd), unix.Close(parentFD))
			return unpublishedPrivateFile{}, errors.Join(errors.New("open sample temporary file"), cleanupErr)
		}
		if _, statErr := privateRegularFileStat(fd, description); statErr != nil {
			cleanupErr := errors.Join(unix.Unlinkat(parentFD, temporaryLeaf, 0), file.Close(), unix.Close(parentFD))
			return unpublishedPrivateFile{}, errors.Join(statErr, cleanupErr)
		}
		return unpublishedPrivateFile{file: file, fd: fd, parentFD: parentFD, temporaryLeaf: temporaryLeaf, finalLeaf: finalLeaf}, nil
	}
	return unpublishedPrivateFile{}, closeDescriptorAfterError(parentFD, errors.New("allocate unique sample temporary file"))
}

func randomSampleTemporaryLeaf() (string, error) {
	var entropy [16]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return "", errors.New("generate sample temporary name")
	}
	return ".vke-profiler-sample-" + hex.EncodeToString(entropy[:]) + ".tmp", nil
}

func openPathNoFollow(path string, flags int, mode uint32, beforeLeaf func()) (int, error) {
	parentFD, leaf, err := openPathParentNoFollow(path)
	if err != nil {
		return -1, err
	}
	if beforeLeaf != nil {
		beforeLeaf()
	}
	leafFD, openErr := unix.Openat(parentFD, leaf, flags|unix.O_NOFOLLOW, mode)
	closeErr := unix.Close(parentFD)
	if openErr != nil || closeErr != nil {
		if openErr == nil {
			return -1, closeDescriptorAfterError(leafFD, closeErr)
		}
		return -1, errors.Join(openErr, closeErr)
	}
	return leafFD, nil
}

//nolint:cyclop // Descriptor traversal keeps every ancestor/open/close race gate explicit.
func openPathParentNoFollow(path string) (parentFD int, leaf string, returnErr error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return -1, "", errors.New("resolve sample path")
	}
	absolute = canonicalDarwinRootAlias(filepath.Clean(absolute))
	components := strings.Split(strings.TrimPrefix(absolute, string(filepath.Separator)), string(filepath.Separator))
	if len(components) == 0 || components[0] == "" {
		return -1, "", errors.New("sample path has no leaf")
	}
	parentFD, err = unix.Open(string(filepath.Separator), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return -1, "", fmt.Errorf("open filesystem root: %w", err)
	}
	for _, component := range components[:len(components)-1] {
		if component == "" || component == "." || component == ".." {
			return -1, "", closeDescriptorAfterError(parentFD, errors.New("sample path has invalid ancestor"))
		}
		nextFD, openErr := unix.Openat(parentFD, component, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		closeErr := unix.Close(parentFD)
		if openErr != nil || closeErr != nil {
			if openErr == nil {
				return -1, "", closeDescriptorAfterError(nextFD, closeErr)
			}
			return -1, "", errors.Join(openErr, closeErr)
		}
		parentFD = nextFD
	}
	return parentFD, components[len(components)-1], nil
}

func closeDescriptorAfterError(fd int, cause error) error {
	return errors.Join(cause, unix.Close(fd))
}

func canonicalDarwinRootAlias(path string) string {
	if runtime.GOOS != "darwin" {
		return path
	}
	for alias, target := range map[string]string{"/tmp": "/private/tmp", "/var": "/private/var", "/etc": "/private/etc"} {
		if path == alias {
			return target
		}
		if strings.HasPrefix(path, alias+string(filepath.Separator)) {
			return target + strings.TrimPrefix(path, alias)
		}
	}
	return path
}

func withFileLock(fd, operation int, action func() error) (returnErr error) {
	if err := unix.Flock(fd, operation); err != nil {
		return fmt.Errorf("lock sample file: %w", err)
	}
	defer func() {
		if err := unix.Flock(fd, unix.LOCK_UN); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("unlock sample file: %w", err))
		}
	}()
	return action()
}

func closeFileAfterError(file *os.File, cause error) error {
	if err := file.Close(); err != nil {
		return errors.Join(cause, fmt.Errorf("close rejected sample file: %w", err))
	}
	return cause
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
	if err := validateReplicaKeys(sample); err != nil {
		return err
	}
	return validateNodeTopology(&sample)
}

//nolint:gocritic // Validation accepts the same immutable value contract as validateSample.
func validateReplicaKeys(sample Sample) error {
	for index, container := range sample.Containers {
		if err := validateReplicaKey(container.ReplicaKey); err != nil {
			return fmt.Errorf("container observation %d: %w", index+1, err)
		}
	}
	for index, pod := range sample.PodSchedulerRequests {
		if err := validateReplicaKey(pod.ReplicaKey); err != nil {
			return fmt.Errorf("pod scheduler request %d: %w", index+1, err)
		}
	}
	return nil
}

func validateNodeTopology(sample *Sample) error {
	allowed := make(map[string]struct{}, len(allowedTopologyKeys))
	for key := range allowedTopologyKeys {
		allowed[key] = struct{}{}
	}
	for controllerIndex := range sample.Controllers {
		controller := &sample.Controllers[controllerIndex]
		for _, key := range controller.Scheduling.ReferencedTopologyKeys {
			if problems := utilvalidation.IsQualifiedName(key); len(problems) > 0 {
				return fmt.Errorf("controller %s/%s references invalid topology key %q: %s", controller.Workload.Namespace, controller.Workload.ControllerName, key, strings.Join(problems, "; "))
			}
			allowed[key] = struct{}{}
		}
	}
	for _, node := range sample.Nodes {
		for key := range node.Topology {
			if problems := utilvalidation.IsQualifiedName(key); len(problems) > 0 {
				return fmt.Errorf("node %q has invalid topology key %q: %s", node.Name, key, strings.Join(problems, "; "))
			}
			if _, ok := allowed[key]; !ok {
				return fmt.Errorf("node %q has non-allowlisted topology key %q", node.Name, key)
			}
		}
	}
	return nil
}

func validateReplicaKey(value string) error {
	const (
		prefix    = "sha256:"
		hexLength = 64
	)
	if len(value) != len(prefix)+hexLength || !strings.HasPrefix(value, prefix) {
		return errors.New("replica_key must match sha256:<64 lowercase hexadecimal characters>")
	}
	for _, character := range value[len(prefix):] {
		if (character < '0' || character > '9') && (character < 'a' || character > 'f') {
			return errors.New("replica_key must match sha256:<64 lowercase hexadecimal characters>")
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
