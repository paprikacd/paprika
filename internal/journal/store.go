package journal

import (
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// ErrInvalidRecord indicates that a journal event failed schema validation
// before persistence (for example missing namespace, application, or pipeline
// run metadata).
var ErrInvalidRecord = errors.New("invalid journal record")

// PipelineRunRecorder appends durable terminal pipeline run records to an
// execution journal, either directly on a local Store or over the authenticated
// internal ingest endpoint in split-plane deployments.
type PipelineRunRecorder interface {
	RecordPipelineRun(ctx context.Context, in *EventRecord) (EventRecord, error)
}

// Mirror persists execution journal snapshots to external durable storage
// (such as a Kubernetes ConfigMap) and hydrates a local working directory on
// startup so single-writer durability survives pod restarts without a PVC.
type Mirror interface {
	Bootstrap(ctx context.Context, dir string) error
	Sync(dir string) error
}

const (
	eventsFileName      = "events.jsonl"
	gapsFileName        = "gaps.jsonl"
	metaFileName        = "meta.json"
	quarantineDirName   = "quarantine"
	maxJournalLineBytes = 2 * 1024 * 1024
)

// StoreOptions configures durable storage bounds and clock injection.
type StoreOptions struct {
	Dir              string
	Mirror           Mirror
	BootstrapContext context.Context
	RetentionLimit   int
	RetentionAge     time.Duration
	Now              func() time.Time
}

type storeMetadata struct {
	LastSeq          uint64    `json:"lastSeq"`
	EvictedCount     uint64    `json:"evictedCount"`
	RetentionHorizon time.Time `json:"retentionHorizon,omitempty"`
}

// Store is a concurrency-safe, crash-resilient, append-oriented execution journal.
// When Dir is non-empty, events and gaps persist across restarts with partial-write
// quarantine recovery; when Dir is empty, it runs as an in-memory store for tests.
type Store struct {
	mu               sync.RWMutex
	dir              string
	mirror           Mirror
	retentionLimit   int
	retentionAge     time.Duration
	nowFn            func() time.Time
	events           []EventRecord
	byEventID        map[string]int
	latestOccurredBy map[string]time.Time
	maxRunByPipeline map[string]uint64
	gaps             []RecorderGap
	lastSeq          uint64
	evictedCount     uint64
	retentionHorizon time.Time
}

// Open initializes a durable (when Dir != "") or in-memory execution journal store.
func Open(opts StoreOptions) (*Store, error) {
	limit := opts.RetentionLimit
	if limit <= 0 {
		limit = DefaultRetentionLimit
	}
	age := opts.RetentionAge
	if age <= 0 {
		age = DefaultRetentionAge
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}

	s := &Store{
		dir:              strings.TrimSpace(opts.Dir),
		mirror:           opts.Mirror,
		retentionLimit:   limit,
		retentionAge:     age,
		nowFn:            nowFn,
		byEventID:        make(map[string]int),
		latestOccurredBy: make(map[string]time.Time),
		maxRunByPipeline: make(map[string]uint64),
	}
	if err := s.initDir(opts.BootstrapContext); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) initDir(bootCtx context.Context) error {
	if s.dir == "" {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return fmt.Errorf("create journal directory %s: %w", s.dir, err)
	}
	if s.mirror != nil {
		if err := s.mirror.Bootstrap(bootCtx, s.dir); err != nil {
			return fmt.Errorf("bootstrap execution journal mirror: %w", err)
		}
	}
	return s.loadFromDisk()
}

// Record appends an execution event idempotently, assigning server-monotonic
// IngestionSeq, RecordedAt, OutOfOrder, and Delayed flags, and sanitizing any
// credential-bearing text before durable write.
func (s *Store) Record(in *EventRecord) (EventRecord, error) {
	if err := validateBaseRecord(in); err != nil {
		return EventRecord{}, err
	}
	rec := cloneEventRecord(in)
	sanitizeRecord(&rec)

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFn().UTC()
	normalizeRecordTimestampsAndID(&rec, now)
	if idx, dup := s.byEventID[rec.EventID]; dup {
		return cloneEventRecord(&s.events[idx]), nil
	}
	return s.appendNormalizedLocked(&rec, now)
}

// RecordPipelineRun atomically deduplicates by EventID, assigns the next
// monotonic per-pipeline RunNumber when PipelineRun.RunNumber is 0, and
// durably appends the CategoryPipelineRun event under a single store lock.
func (s *Store) RecordPipelineRun(ctx context.Context, in *EventRecord) (EventRecord, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return EventRecord{}, fmt.Errorf("record pipeline run canceled: %w", err)
		}
	}
	if err := validatePipelineRunRecord(in); err != nil {
		return EventRecord{}, err
	}
	rec := cloneEventRecord(in)
	sanitizeRecord(&rec)

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFn().UTC()
	normalizeRecordTimestampsAndID(&rec, now)
	if idx, dup := s.byEventID[rec.EventID]; dup {
		return cloneEventRecord(&s.events[idx]), nil
	}
	if rec.PipelineRun.RunNumber == 0 {
		rec.PipelineRun.RunNumber = s.nextPipelineRunNumberLocked(rec.Namespace, rec.PipelineRun.PipelineName)
	}
	return s.appendNormalizedLocked(&rec, now)
}

func validateBaseRecord(in *EventRecord) error {
	if in == nil || strings.TrimSpace(in.Namespace) == "" || strings.TrimSpace(in.Application) == "" {
		return fmt.Errorf("%w: namespace and application are required", ErrInvalidRecord)
	}
	return nil
}

func validatePipelineRunRecord(in *EventRecord) error {
	if err := validateBaseRecord(in); err != nil {
		return err
	}
	if in.Category != CategoryPipelineRun {
		return fmt.Errorf("%w: category must be %q", ErrInvalidRecord, CategoryPipelineRun)
	}
	if in.PipelineRun == nil || strings.TrimSpace(in.PipelineRun.PipelineName) == "" {
		return fmt.Errorf("%w: pipelineRun.pipelineName is required", ErrInvalidRecord)
	}
	return nil
}

func pipelineRunScopeKey(namespace, pipelineName string) string {
	return namespace + "/" + pipelineName
}

func (s *Store) nextPipelineRunNumberLocked(namespace, pipelineName string) uint64 {
	return s.maxRunByPipeline[pipelineRunScopeKey(namespace, pipelineName)] + 1
}

func (s *Store) trackPipelineRunLocked(rec *EventRecord) {
	if rec.Category != CategoryPipelineRun || rec.PipelineRun == nil {
		return
	}
	key := pipelineRunScopeKey(rec.Namespace, rec.PipelineRun.PipelineName)
	if rec.PipelineRun.RunNumber > s.maxRunByPipeline[key] {
		s.maxRunByPipeline[key] = rec.PipelineRun.RunNumber
	}
}

func (s *Store) appendNormalizedLocked(rec *EventRecord, now time.Time) (EventRecord, error) {
	s.assignSequenceAndOrderingLocked(rec)
	s.trackPipelineRunLocked(rec)
	s.events = append(s.events, *rec)
	s.byEventID[rec.EventID] = len(s.events) - 1

	compacted := s.compactLocked(now)
	if s.dir != "" {
		if err := s.persistAfterRecordLocked(rec, compacted); err != nil {
			s.recordGapLocked(&RecorderGap{
				GapID:   fmt.Sprintf("gap-write-%d", s.lastSeq),
				StartAt: now,
				EndAt:   now,
				Reason:  "storage_write_error",
				Detail:  fmt.Sprintf("Durable append failed for sequence %d: %v", rec.IngestionSeq, err),
			})
			return cloneEventRecord(rec), err
		}
	}
	return cloneEventRecord(rec), nil
}

func cloneEventRecord(in *EventRecord) EventRecord {
	rec := *in
	if len(in.Components) > 0 {
		rec.Components = slices.Clone(in.Components)
	}
	if in.ResourceRef != nil {
		ref := *in.ResourceRef
		rec.ResourceRef = &ref
	}
	if in.LinkedReceipt != nil {
		receipt := *in.LinkedReceipt
		rec.LinkedReceipt = &receipt
	}
	if in.SourceEvent != nil {
		se := *in.SourceEvent
		if len(se.TriggeredApps) > 0 {
			se.TriggeredApps = slices.Clone(se.TriggeredApps)
		}
		rec.SourceEvent = &se
	}
	if in.PipelineRun != nil {
		pr := *in.PipelineRun
		if len(pr.Steps) > 0 {
			pr.Steps = slices.Clone(pr.Steps)
		}
		rec.PipelineRun = &pr
	}
	return rec
}

func normalizeRecordTimestampsAndID(rec *EventRecord, now time.Time) {
	if rec.OccurredAt.IsZero() {
		rec.OccurredAt = now
	} else {
		rec.OccurredAt = rec.OccurredAt.UTC()
	}
	rec.RecordedAt = now
	if strings.TrimSpace(rec.EventID) == "" {
		rec.EventID = deriveDeterministicEventID(rec)
	}
}

func (s *Store) assignSequenceAndOrderingLocked(rec *EventRecord) {
	scopeKey := rec.Namespace + "/" + rec.Application
	if prev, ok := s.latestOccurredBy[scopeKey]; ok && rec.OccurredAt.Before(prev) {
		rec.OutOfOrder = true
	} else {
		s.latestOccurredBy[scopeKey] = rec.OccurredAt
	}
	if rec.RecordedAt.Sub(rec.OccurredAt) > DefaultDelayThreshold {
		rec.Delayed = true
	}
	s.lastSeq++
	rec.IngestionSeq = s.lastSeq
	if s.retentionHorizon.IsZero() || rec.OccurredAt.Before(s.retentionHorizon) {
		s.retentionHorizon = rec.OccurredAt
	}
}

// RecordGap records an explicit completeness gap (for example recorder downtime).
func (s *Store) RecordGap(in *RecorderGap) error {
	if in == nil {
		return errors.New("recorder gap is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	gap := *in
	now := s.nowFn().UTC()
	if gap.StartAt.IsZero() {
		gap.StartAt = now
	}
	if gap.EndAt.IsZero() {
		gap.EndAt = now
	}
	if strings.TrimSpace(gap.GapID) == "" {
		gap.GapID = fmt.Sprintf("gap-%d", now.UnixNano())
	}
	gap.Detail = SanitizeText(gap.Detail)
	s.recordGapLocked(&gap)
	if s.dir != "" {
		if err := appendJSONLine(filepath.Join(s.dir, gapsFileName), gap); err != nil {
			return err
		}
		if s.mirror != nil {
			if err := s.mirror.Sync(s.dir); err != nil {
				return fmt.Errorf("sync execution journal mirror after gap: %w", err)
			}
		}
	}
	return nil
}

// Query filters and paginates durable journal events with explicit completeness metadata.
func (s *Store) Query(opts *QueryOptions) QueryResult {
	if opts == nil {
		opts = &QueryOptions{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	filtered := s.filterEventsLocked(opts)
	sortJournalEvents(filtered, opts.Descending)

	pageSize := opts.PageSize
	if pageSize <= 0 {
		pageSize = 100
	}
	paged, nextSeq := paginateJournalSlice(filtered, opts.CursorSeq, opts.Descending, pageSize)

	windowStart, windowEnd := computeWindowBounds(filtered)
	return QueryResult{
		Events:           paged,
		NextCursorSeq:    nextSeq,
		Gaps:             slices.Clone(s.gaps),
		RetentionHorizon: s.retentionHorizon,
		RetentionLimit:   s.retentionLimit,
		EvictedCount:     s.evictedCount,
		WindowStart:      windowStart,
		WindowEnd:        windowEnd,
	}
}

func sortJournalEvents(items []EventRecord, descending bool) {
	if descending {
		slices.SortFunc(items, func(a, b EventRecord) int {
			return cmp.Compare(b.IngestionSeq, a.IngestionSeq)
		})
		return
	}
	slices.SortFunc(items, func(a, b EventRecord) int {
		if c := a.OccurredAt.Compare(b.OccurredAt); c != 0 {
			return c
		}
		return cmp.Compare(a.IngestionSeq, b.IngestionSeq)
	})
}

// GetPipelineRun fetches one retained durable pipeline run by namespace and run name.
func (s *Store) GetPipelineRun(namespace, runName string) (EventRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for i := len(s.events) - 1; i >= 0; i-- {
		ev := s.events[i]
		if ev.Category != CategoryPipelineRun || ev.PipelineRun == nil {
			continue
		}
		if ev.Namespace == namespace && ev.PipelineRun.RunName == runName {
			return ev, true
		}
	}
	return EventRecord{}, false
}

// Stats returns the current retention limit, latest recorded timestamp, and retained count.
func (s *Store) Stats() (count, limit int, latest, horizon time.Time) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.events) > 0 {
		latest = s.events[len(s.events)-1].RecordedAt
	}
	return len(s.events), s.retentionLimit, latest, s.retentionHorizon
}

func (s *Store) filterEventsLocked(opts *QueryOptions) []EventRecord {
	out := make([]EventRecord, 0, len(s.events))
	for i := range s.events {
		ev := s.events[i]
		if !matchesQueryOptions(&ev, opts) {
			continue
		}
		out = append(out, ev)
	}
	return out
}

func matchesQueryOptions(ev *EventRecord, opts *QueryOptions) bool {
	if !matchesQueryScope(ev, opts) {
		return false
	}
	if len(opts.Categories) > 0 && !slices.Contains(opts.Categories, ev.Category) {
		return false
	}
	if !opts.Since.IsZero() && ev.OccurredAt.Before(opts.Since) {
		return false
	}
	if opts.Allow != nil && !opts.Allow(ev) {
		return false
	}
	return true
}

func matchesQueryScope(ev *EventRecord, opts *QueryOptions) bool {
	if opts.Namespace != "" && ev.Namespace != opts.Namespace {
		return false
	}
	if opts.Application != "" && ev.Application != opts.Application {
		return false
	}
	if opts.ReleaseName != "" && ev.ReleaseName != opts.ReleaseName {
		return false
	}
	return true
}

func paginateJournalSlice(items []EventRecord, cursorSeq uint64, desc bool, pageSize int) (page []EventRecord, nextSeq uint64) {
	startIdx := 0
	if cursorSeq > 0 {
		found := false
		for i := range items {
			if desc && items[i].IngestionSeq < cursorSeq {
				startIdx = i
				found = true
				break
			}
			if !desc && items[i].IngestionSeq > cursorSeq {
				startIdx = i
				found = true
				break
			}
		}
		if !found {
			return []EventRecord{}, 0
		}
	}
	endIdx := min(startIdx+pageSize, len(items))
	page = slices.Clone(items[startIdx:endIdx])
	if endIdx < len(items) && len(page) > 0 {
		nextSeq = page[len(page)-1].IngestionSeq
	}
	return page, nextSeq
}

func computeWindowBounds(items []EventRecord) (start, end time.Time) {
	for i := range items {
		ts := items[i].OccurredAt
		if ts.IsZero() {
			continue
		}
		if start.IsZero() || ts.Before(start) {
			start = ts
		}
		if end.IsZero() || ts.After(end) {
			end = ts
		}
	}
	return start, end
}

func (s *Store) compactLocked(now time.Time) bool {
	cutoff := now.Add(-s.retentionAge)
	dropCount := 0
	for dropCount < len(s.events) {
		tooMany := len(s.events)-dropCount > s.retentionLimit
		tooOld := s.events[dropCount].RecordedAt.Before(cutoff)
		if !tooMany && !tooOld {
			break
		}
		dropCount++
	}
	if dropCount == 0 {
		return false
	}
	s.evictedCount += uint64(dropCount)
	s.events = slices.Clone(s.events[dropCount:])
	s.rebuildIndexesLocked()
	if len(s.events) > 0 {
		s.retentionHorizon = s.events[0].OccurredAt
	}
	return true
}

func (s *Store) rebuildIndexesLocked() {
	s.byEventID = make(map[string]int, len(s.events))
	s.latestOccurredBy = make(map[string]time.Time)
	for i := range s.events {
		ev := s.events[i]
		s.byEventID[ev.EventID] = i
		key := ev.Namespace + "/" + ev.Application
		if prev, ok := s.latestOccurredBy[key]; !ok || ev.OccurredAt.After(prev) {
			s.latestOccurredBy[key] = ev.OccurredAt
		}
	}
}

func (s *Store) recordGapLocked(gap *RecorderGap) {
	if gap == nil {
		return
	}
	s.gaps = append(s.gaps, *gap)
	const maxRetainedGaps = 64
	if len(s.gaps) > maxRetainedGaps {
		s.gaps = slices.Clone(s.gaps[len(s.gaps)-maxRetainedGaps:])
	}
}

func (s *Store) loadFromDisk() error {
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return fmt.Errorf("create journal directory %s: %w", s.dir, err)
	}
	s.loadMetaFromDisk()
	s.loadGapsFromDisk()
	corruptLines, err := s.loadEventsFromDisk()
	if err != nil {
		return err
	}
	if len(corruptLines) > 0 {
		if qErr := s.quarantineCorruptLines(corruptLines); qErr != nil {
			return qErr
		}
	}
	return nil
}

func (s *Store) loadMetaFromDisk() {
	raw, err := os.ReadFile(filepath.Join(s.dir, metaFileName))
	if err != nil {
		return
	}
	var m storeMetadata
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	s.lastSeq = m.LastSeq
	s.evictedCount = m.EvictedCount
	s.retentionHorizon = m.RetentionHorizon
}

func (s *Store) loadGapsFromDisk() {
	f, err := os.Open(filepath.Join(s.dir, gapsFileName))
	if err != nil {
		return
	}
	defer closeQuietly(f)

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), maxJournalLineBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var g RecorderGap
		if err := json.Unmarshal([]byte(line), &g); err == nil {
			s.recordGapLocked(&g)
		}
	}
}

func (s *Store) loadEventsFromDisk() ([]string, error) {
	f, err := os.Open(filepath.Join(s.dir, eventsFileName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("open journal events file: %w", err)
	}
	defer closeQuietly(f)

	var corrupt []string
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), maxJournalLineBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if !s.ingestDiskEventLineLocked(line) {
			corrupt = append(corrupt, line)
		}
	}
	if scanErr := scanner.Err(); scanErr != nil {
		return corrupt, fmt.Errorf("scan journal events file: %w", scanErr)
	}
	s.rebuildIndexesLocked()
	if s.retentionHorizon.IsZero() && len(s.events) > 0 {
		s.retentionHorizon = s.events[0].OccurredAt
	}
	return corrupt, nil
}

func (s *Store) ingestDiskEventLineLocked(line string) bool {
	var rec EventRecord
	if err := json.Unmarshal([]byte(line), &rec); err != nil || rec.EventID == "" {
		return false
	}
	if _, dup := s.byEventID[rec.EventID]; dup {
		return true
	}
	if rec.IngestionSeq > s.lastSeq {
		s.lastSeq = rec.IngestionSeq
	}
	s.trackPipelineRunLocked(&rec)
	s.events = append(s.events, rec)
	s.byEventID[rec.EventID] = len(s.events) - 1
	return true
}

func (s *Store) quarantineCorruptLines(lines []string) error {
	now := s.nowFn().UTC()
	qDir := filepath.Join(s.dir, quarantineDirName)
	if err := os.MkdirAll(qDir, 0o750); err != nil {
		return fmt.Errorf("create journal quarantine directory: %w", err)
	}
	qFile := filepath.Join(qDir, fmt.Sprintf("corrupt-%d.jsonl", now.UnixNano()))
	if err := os.WriteFile(qFile, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return fmt.Errorf("write quarantined journal lines: %w", err)
	}
	gap := RecorderGap{
		GapID:   fmt.Sprintf("gap-quarantine-%d", now.UnixNano()),
		StartAt: now,
		EndAt:   now,
		Reason:  "corrupt_tail_quarantined",
		Detail:  fmt.Sprintf("Quarantined %d truncated or unreadable journal line(s) during startup recovery; missing events are not inferred.", len(lines)),
	}
	s.recordGapLocked(&gap)
	if err := appendJSONLine(filepath.Join(s.dir, gapsFileName), gap); err != nil {
		return err
	}
	return s.rewriteEventsAndMetaLocked()
}

func (s *Store) persistAfterRecordLocked(rec *EventRecord, compacted bool) error {
	if compacted {
		if err := s.rewriteEventsAndMetaLocked(); err != nil {
			return err
		}
	} else {
		if err := appendJSONLine(filepath.Join(s.dir, eventsFileName), rec); err != nil {
			return err
		}
		if err := s.writeMetaLocked(); err != nil {
			return err
		}
	}
	if s.mirror != nil {
		if err := s.mirror.Sync(s.dir); err != nil {
			return fmt.Errorf("sync execution journal mirror: %w", err)
		}
	}
	return nil
}

func (s *Store) rewriteEventsAndMetaLocked() error {
	var buf strings.Builder
	for i := range s.events {
		raw, err := json.Marshal(&s.events[i])
		if err != nil {
			return fmt.Errorf("marshal journal event: %w", err)
		}
		buf.Write(raw)
		buf.WriteByte('\n')
	}
	if err := atomicWriteFile(filepath.Join(s.dir, eventsFileName), []byte(buf.String())); err != nil {
		return err
	}
	return s.writeMetaLocked()
}

func (s *Store) writeMetaLocked() error {
	raw, err := json.Marshal(storeMetadata{
		LastSeq:          s.lastSeq,
		EvictedCount:     s.evictedCount,
		RetentionHorizon: s.retentionHorizon,
	})
	if err != nil {
		return fmt.Errorf("marshal journal metadata: %w", err)
	}
	return atomicWriteFile(filepath.Join(s.dir, metaFileName), raw)
}

func closeQuietly(c io.Closer) {
	if c == nil {
		return
	}
	if err := c.Close(); err != nil {
		return
	}
}

func appendJSONLine(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("marshal jsonl record: %w", err)
	}
	raw = append(raw, '\n')
	cleanPath := filepath.Clean(path)
	f, err := os.OpenFile(cleanPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open %s for append: %w", cleanPath, err)
	}
	if _, err := f.Write(raw); err != nil {
		closeQuietly(f)
		return fmt.Errorf("append to %s: %w", cleanPath, err)
	}
	if err := f.Sync(); err != nil {
		closeQuietly(f)
		return fmt.Errorf("fsync %s: %w", cleanPath, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", cleanPath, err)
	}
	return nil
}

func atomicWriteFile(path string, data []byte) error {
	cleanPath := filepath.Clean(path)
	tmp := cleanPath + ".tmp"
	//nolint:gosec // G304: path is constructed strictly inside the configured journal directory
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open temp file %s: %w", tmp, err)
	}
	if _, err := f.Write(data); err != nil {
		closeQuietly(f)
		return fmt.Errorf("write temp file %s: %w", tmp, err)
	}
	if err := f.Sync(); err != nil {
		closeQuietly(f)
		return fmt.Errorf("fsync temp file %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close temp file %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, cleanPath); err != nil {
		return fmt.Errorf("rename %s to %s: %w", tmp, cleanPath, err)
	}
	return nil
}

func deriveDeterministicEventID(rec *EventRecord) string {
	payload := strings.Join([]string{
		rec.Namespace, rec.Application, rec.ReleaseName, rec.AttemptID,
		string(rec.Category), rec.Operation, rec.Title, string(rec.Status),
		rec.OccurredAt.UTC().Format(time.RFC3339Nano),
	}, "\x00")
	sum := sha256.Sum256([]byte(payload))
	return "evt-" + hex.EncodeToString(sum[:8])
}
