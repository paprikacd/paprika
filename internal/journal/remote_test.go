package journal

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type handlerRoundTripper struct {
	handler http.Handler
}

func (rt handlerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.handler.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func TestStore_RecordPipelineRun_AtomicNumberingIdempotencyAndConcurrency(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	base := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	store, err := Open(StoreOptions{
		Dir:            dir,
		RetentionLimit: 3,
		Now:            func() time.Time { return base },
	})
	require.NoError(t, err)

	ctx := context.Background()

	// Concurrent distinct runs on the same pipeline must receive unique monotonic
	// RunNumbers (1..N) under -race without TOCTOU races.
	const workers = 12
	var wg sync.WaitGroup
	results := make([]EventRecord, workers)
	errs := make([]error, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := EventRecord{
				EventID:     fmt.Sprintf("pipeline-run/prod/deploy/exec-%d/succeeded", idx),
				Namespace:   "prod",
				Project:     "core",
				Application: "checkout",
				Category:    CategoryPipelineRun,
				Operation:   "pipeline.run",
				Title:       "Pipeline deploy succeeded",
				Status:      StatusPassed,
				OccurredAt:  base.Add(time.Duration(idx) * time.Second),
				PipelineRun: &PipelineRunFacts{
					PipelineNamespace: "prod",
					PipelineName:      "deploy",
					RunName:           fmt.Sprintf("exec-%d", idx),
					Outcome:           "succeeded",
				},
			}
			results[idx], errs[idx] = store.RecordPipelineRun(ctx, &rec)
		}(i)
	}
	wg.Wait()

	seenRuns := make(map[uint64]bool, workers)
	for i := range workers {
		require.NoError(t, errs[i])
		require.NotNil(t, results[i].PipelineRun)
		rn := results[i].PipelineRun.RunNumber
		require.False(t, seenRuns[rn], "duplicate run number %d", rn)
		seenRuns[rn] = true
	}
	for rn := uint64(1); rn <= workers; rn++ {
		require.True(t, seenRuns[rn], "missing run number %d", rn)
	}

	// Re-submitting one of the retained EventIDs is strictly idempotent and does
	// not allocate a new RunNumber.
	retained := store.Query(&QueryOptions{
		Namespace:  "prod",
		Categories: []EventCategory{CategoryPipelineRun},
	})
	require.Len(t, retained.Events, 3) // RetentionLimit = 3
	firstRetained := retained.Events[0]
	dup, err := store.RecordPipelineRun(ctx, &EventRecord{
		EventID:     firstRetained.EventID,
		Namespace:   "prod",
		Project:     "core",
		Application: "checkout",
		Category:    CategoryPipelineRun,
		Operation:   "pipeline.run",
		Title:       "Pipeline deploy succeeded",
		Status:      StatusPassed,
		PipelineRun: &PipelineRunFacts{
			PipelineNamespace: "prod",
			PipelineName:      "deploy",
			RunName:           firstRetained.PipelineRun.RunName,
			Outcome:           "succeeded",
		},
	})
	require.NoError(t, err)
	require.Equal(t, firstRetained.IngestionSeq, dup.IngestionSeq)
	require.Equal(t, firstRetained.PipelineRun.RunNumber, dup.PipelineRun.RunNumber)

	// Reopening from disk preserves the highest retained RunNumber and continues
	// monotonically.
	reopened, err := Open(StoreOptions{
		Dir:            dir,
		RetentionLimit: 10,
		Now:            func() time.Time { return base.Add(time.Minute) },
	})
	require.NoError(t, err)
	nextRun, err := reopened.RecordPipelineRun(ctx, &EventRecord{
		EventID:     "pipeline-run/prod/deploy/exec-next/succeeded",
		Namespace:   "prod",
		Project:     "core",
		Application: "checkout",
		Category:    CategoryPipelineRun,
		Operation:   "pipeline.run",
		Title:       "Pipeline deploy succeeded",
		Status:      StatusPassed,
		PipelineRun: &PipelineRunFacts{
			PipelineNamespace: "prod",
			PipelineName:      "deploy",
			RunName:           "exec-next",
			Outcome:           "succeeded",
		},
	})
	require.NoError(t, err)
	require.Equal(t, uint64(workers+1), nextRun.PipelineRun.RunNumber)

	// A different pipeline in the same namespace starts its own numbering at 1.
	otherPipe, err := reopened.RecordPipelineRun(ctx, &EventRecord{
		EventID:     "pipeline-run/prod/smoke/exec-1/succeeded",
		Namespace:   "prod",
		Project:     "core",
		Application: "checkout",
		Category:    CategoryPipelineRun,
		Operation:   "pipeline.run",
		Title:       "Pipeline smoke succeeded",
		Status:      StatusPassed,
		PipelineRun: &PipelineRunFacts{
			PipelineNamespace: "prod",
			PipelineName:      "smoke",
			RunName:           "exec-1",
			Outcome:           "succeeded",
		},
	})
	require.NoError(t, err)
	require.Equal(t, uint64(1), otherPipe.PipelineRun.RunNumber)
}

func TestStore_RecordPipelineRun_DoesNotMutateCallerInput(t *testing.T) {
	t.Parallel()

	store, err := Open(StoreOptions{})
	require.NoError(t, err)

	input := &EventRecord{
		EventID:     "pipeline-run/ns/p/exec-1/failed",
		Namespace:   "ns",
		Application: "app",
		Category:    CategoryPipelineRun,
		Operation:   "pipeline.run",
		Title:       "Pipeline p failed",
		Status:      StatusFailed,
		PipelineRun: &PipelineRunFacts{
			PipelineNamespace: "ns",
			PipelineName:      "p",
			RunName:           "exec-1",
			Outcome:           "failed",
			Steps: []PipelineRunStepFacts{
				{Name: "build", Phase: "Failed", Message: "token=secret12345"},
			},
		},
	}

	recorded, err := store.RecordPipelineRun(context.Background(), input)
	require.NoError(t, err)
	require.Equal(t, uint64(0), input.PipelineRun.RunNumber, "caller RunNumber must not be mutated")
	require.Equal(t, "token=secret12345", input.PipelineRun.Steps[0].Message, "caller step message must not be mutated")
	require.Equal(t, uint64(1), recorded.PipelineRun.RunNumber)
	require.NotContains(t, recorded.PipelineRun.Steps[0].Message, "secret12345")
}

func TestInternalHandler_SecurityAndValidation(t *testing.T) {
	t.Parallel()

	store, err := Open(StoreOptions{})
	require.NoError(t, err)

	const validToken = "super-secret-internal-journal-token"
	handler := NewInternalHandler(store, validToken)

	t.Run("empty token fails closed with 503", func(t *testing.T) {
		h := NewInternalHandler(store, "")
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, InternalIngestEventsPath, strings.NewReader(`{}`))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	})

	t.Run("missing or invalid bearer token returns 401", func(t *testing.T) {
		for _, hdr := range []string{"", "Basic dXNlcjpwYXNz", "Bearer wrong-token", validToken} {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, InternalIngestEventsPath, strings.NewReader(`{}`))
			if hdr != "" {
				req.Header.Set("Authorization", hdr)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			require.Equal(t, http.StatusUnauthorized, rec.Code, "header=%q", hdr)
		}
	})

	t.Run("non-POST returns 405", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, InternalIngestEventsPath, http.NoBody)
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
		require.Equal(t, http.MethodPost, rec.Header().Get("Allow"))
	})

	t.Run("nil store returns 503", func(t *testing.T) {
		h := NewInternalHandler(nil, validToken)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, InternalIngestEventsPath, strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	})

	t.Run("oversized body returns 413", func(t *testing.T) {
		oversized := append(
			[]byte(`{"namespace":"prod","application":"app","detail":"`),
			append(bytes.Repeat([]byte("a"), maxIngestBodyBytes+64), []byte(`"}`)...)...,
		)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, InternalIngestEventsPath, bytes.NewReader(oversized))
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	})

	t.Run("invalid JSON or missing required fields returns 400", func(t *testing.T) {
		cases := []string{
			`not-json`,
			`{"namespace":"prod","application":"app"}{"extra":true}`,
			`{"namespace":"","application":"app"}`,
			`{"namespace":"prod","application":"app","category":"pipeline_run"}`,
		}
		for _, body := range cases {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, InternalIngestEventsPath, strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+validToken)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			require.Equal(t, http.StatusBadRequest, rec.Code, "body=%s", body)
		}
	})
}

func TestRemoteRecorder_EndToEndDurabilityIdempotencyAndRetries(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	now := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	store, err := Open(StoreOptions{
		Dir: dir,
		Now: func() time.Time { return now },
	})
	require.NoError(t, err)

	const secretToken = "split-plane-journal-token-123456"
	ingestHandler := NewInternalHandler(store, secretToken)

	// Wrap ingest handler to fail the first 2 attempts with 503 and verify
	// bounded retry succeeds cleanly on attempt 3.
	var attempts atomic.Int32
	flakyHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) <= 2 {
			http.Error(w, "api-server restarting", http.StatusServiceUnavailable)
			return
		}
		ingestHandler.ServeHTTP(w, r)
	})

	recorder, err := NewRemoteRecorder(
		"http://paprika-api-server.paprika-system.svc.cluster.local:8082",
		secretToken,
		WithHTTPClient(&http.Client{Transport: handlerRoundTripper{handler: flakyHandler}}),
		WithRetryDelays([]time.Duration{time.Millisecond, time.Millisecond}),
	)
	require.NoError(t, err)

	run1 := &EventRecord{
		EventID:     "pipeline-run/prod/release-ci/exec-100/succeeded",
		Namespace:   "prod",
		Project:     "payments",
		Application: "checkout",
		Category:    CategoryPipelineRun,
		Operation:   "pipeline.run",
		Title:       "Pipeline release-ci succeeded",
		Status:      StatusPassed,
		OccurredAt:  now,
		Detail:      "pushed with Bearer topsecretjwtvalue123",
		PipelineRun: &PipelineRunFacts{
			PipelineNamespace: "prod",
			PipelineName:      "release-ci",
			RunName:           "exec-100",
			Outcome:           "succeeded",
			StepsTotal:        2,
			StepsSucceeded:    2,
		},
	}

	recorded1, err := recorder.RecordPipelineRun(context.Background(), run1)
	require.NoError(t, err)
	require.Equal(t, int32(3), attempts.Load())
	require.Equal(t, uint64(1), recorded1.IngestionSeq)
	require.Equal(t, uint64(1), recorded1.PipelineRun.RunNumber)
	require.NotContains(t, recorded1.Detail, "topsecretjwtvalue123")

	// Retrying the exact same run is idempotent on the server.
	recordedDup, err := recorder.RecordPipelineRun(context.Background(), run1)
	require.NoError(t, err)
	require.Equal(t, recorded1.IngestionSeq, recordedDup.IngestionSeq)
	require.Equal(t, uint64(1), recordedDup.PipelineRun.RunNumber)

	// Second distinct run gets RunNumber 2 and survives disk restart.
	run2 := &EventRecord{
		EventID:     "pipeline-run/prod/release-ci/exec-101/failed",
		Namespace:   "prod",
		Project:     "payments",
		Application: "checkout",
		Category:    CategoryPipelineRun,
		Operation:   "pipeline.run",
		Title:       "Pipeline release-ci failed",
		Status:      StatusFailed,
		OccurredAt:  now.Add(time.Minute),
		PipelineRun: &PipelineRunFacts{
			PipelineNamespace: "prod",
			PipelineName:      "release-ci",
			RunName:           "exec-101",
			Outcome:           "failed",
			StepsTotal:        2,
			StepsSucceeded:    1,
		},
	}
	recorded2, err := recorder.RecordPipelineRun(context.Background(), run2)
	require.NoError(t, err)
	require.Equal(t, uint64(2), recorded2.PipelineRun.RunNumber)

	reopened, err := Open(StoreOptions{Dir: dir})
	require.NoError(t, err)
	got, ok := reopened.GetPipelineRun("prod", "exec-101")
	require.True(t, ok)
	require.Equal(t, uint64(2), got.PipelineRun.RunNumber)
	require.Equal(t, "failed", got.PipelineRun.Outcome)
}

func TestRemoteRecorder_AuthFailureDoesNotRetryOrLeakToken(t *testing.T) {
	t.Parallel()

	store, err := Open(StoreOptions{})
	require.NoError(t, err)

	var attempts atomic.Int32
	ingestHandler := NewInternalHandler(store, "correct-server-token")
	counting := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		ingestHandler.ServeHTTP(w, r)
	})

	const wrongToken = "leaked-wrong-client-token-999"
	recorder, err := NewRemoteRecorder(
		"http://paprika-api-server.paprika-system.svc.cluster.local:8082",
		wrongToken,
		WithHTTPClient(&http.Client{Transport: handlerRoundTripper{handler: counting}}),
		WithRetryDelays([]time.Duration{time.Millisecond, time.Millisecond}),
	)
	require.NoError(t, err)

	_, err = recorder.Record(context.Background(), &EventRecord{
		EventID:     "evt-1",
		Namespace:   "prod",
		Application: "app",
		Category:    CategoryApply,
		Operation:   "apply",
		Title:       "Apply",
		Status:      StatusPassed,
	})
	require.Error(t, err)
	require.Equal(t, int32(1), attempts.Load(), "401 must not be retried")
	require.NotContains(t, err.Error(), wrongToken)
}

func TestNewRemoteRecorder_ValidatesURLAndToken(t *testing.T) {
	t.Parallel()

	invalidURLs := []string{
		"",
		"://broken",
		"ftp://api-server:8082",
		"file:///etc/passwd",
		"http://",
		"http://user:pass@api-server:8082",
	}
	for _, raw := range invalidURLs {
		_, err := NewRemoteRecorder(raw, "tok")
		require.Error(t, err, "url=%q", raw)
	}

	_, err := NewRemoteRecorder("http://api-server:8082", "   ")
	require.Error(t, err)
}
