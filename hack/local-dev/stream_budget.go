package main

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"connectrpc.com/connect"

	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type http1ContextKey struct{}

// withLocalHTTP1Marker tags plaintext HTTP/1.1 requests so the local-dev
// Connect streaming budget only bounds browser HTTP/1.1 connection pools
// (Chrome/Safari/Firefox allow 6 concurrent sockets per plaintext origin).
func withLocalHTTP1Marker(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 1 {
			r = r.WithContext(context.WithValue(r.Context(), http1ContextKey{}, true))
		}
		next.ServeHTTP(w, r)
	})
}

func isLocalHTTP1(ctx context.Context) bool {
	v, ok := ctx.Value(http1ContextKey{}).(bool)
	return ok && v
}

type activeBrowserStream struct {
	id     uint64
	cancel context.CancelFunc
}

type streamPoolPolicy struct {
	maxSlots   int
	evictOldOn bool
}

// localHTTP1StreamBudget guarantees that browser tabs connecting to plaintext
// http://127.0.0.1:3100 can never exhaust the browser's 6-socket HTTP/1.1 pool:
//   - StreamFleetEvents: max 1 (reject extras with CodeUnimplemented so old
//     unrefreshed tabs stop reconnecting and fall back to polling cleanly;
//     current tabs already multiplex 1 socket across all tabs via Web Locks).
//   - WatchStream: max 2 with latest-wins eviction.
//   - StreamResourceLogs: max 1 with latest-wins eviction.
//
// Worst-case total browser HTTP/1.1 streaming sockets = 1 + 2 + 1 = 4 of 6,
// always leaving at least 2 free sockets for navigation, reloads, and RPCs.
type localHTTP1StreamBudget struct {
	mu       sync.Mutex
	nextID   uint64
	pools    map[string][]activeBrowserStream
	policies map[string]streamPoolPolicy
}

func newLocalHTTP1StreamBudget() *localHTTP1StreamBudget {
	return &localHTTP1StreamBudget{
		pools: make(map[string][]activeBrowserStream),
		policies: map[string]streamPoolPolicy{
			v1connect.PaprikaServiceStreamFleetEventsProcedure:  {maxSlots: 1, evictOldOn: false},
			streamv1connect.StreamServiceWatchStreamProcedure:   {maxSlots: 2, evictOldOn: true},
			v1connect.PaprikaServiceStreamResourceLogsProcedure: {maxSlots: 1, evictOldOn: true},
		},
	}
}

func (b *localHTTP1StreamBudget) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return next
}

func (b *localHTTP1StreamBudget) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (b *localHTTP1StreamBudget) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		proc := conn.Spec().Procedure
		policy, governed := b.policies[proc]
		if !governed || !isLocalHTTP1(ctx) || conn.RequestHeader().Get("Sec-Fetch-Mode") == "" {
			return next(ctx, conn)
		}

		streamCtx, cancel := context.WithCancel(ctx)
		id, ok := b.acquire(proc, policy, cancel)
		if !ok {
			cancel()
			return connect.NewError(
				connect.CodeUnimplemented,
				errors.New("another tab already holds the shared HTTP/1.1 stream on this local-dev origin"),
			)
		}
		defer func() {
			cancel()
			b.release(proc, id)
		}()
		return next(streamCtx, conn)
	}
}

func (b *localHTTP1StreamBudget) acquire(proc string, policy streamPoolPolicy, cancel context.CancelFunc) (uint64, bool) {
	b.mu.Lock()
	active := b.pools[proc]
	var evicted []context.CancelFunc
	if len(active) >= policy.maxSlots {
		if !policy.evictOldOn {
			b.mu.Unlock()
			return 0, false
		}
		overflow := len(active) - policy.maxSlots + 1
		for i := range overflow {
			evicted = append(evicted, active[i].cancel)
		}
		active = append([]activeBrowserStream(nil), active[overflow:]...)
	}
	b.nextID++
	id := b.nextID
	active = append(active, activeBrowserStream{id: id, cancel: cancel})
	b.pools[proc] = active
	b.mu.Unlock()

	for _, fn := range evicted {
		fn()
	}
	return id, true
}

func (b *localHTTP1StreamBudget) release(proc string, id uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	active := b.pools[proc]
	for i := range active {
		if active[i].id == id {
			b.pools[proc] = append(active[:i], active[i+1:]...)
			return
		}
	}
}
