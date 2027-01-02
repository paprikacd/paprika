package events

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBroker_UnsubscribeDeletesEmptyTopicAndPreventsSendRace(t *testing.T) {
	t.Parallel()

	b := NewBroker(logr.Discard())
	defer b.Close()

	ch := b.Subscribe(context.Background(), "pipeline/prod/one-shot")
	require.NotNil(t, ch)
	assert.Contains(t, b.Topics(), "pipeline/prod/one-shot")

	b.Unsubscribe(context.Background(), "pipeline/prod/one-shot", ch)
	assert.NotContains(t, b.Topics(), "pipeline/prod/one-shot")

	// Stress concurrent Publish and Subscribe/Unsubscribe to verify no
	// send-on-closed-channel panic or data race occurs.
	const workers = 4
	const iters = 200
	var wg sync.WaitGroup
	ctx := context.Background()
	ev := &Event{Type: TypeApplication, Payload: []byte(`{"name":"app"}`), Timestamp: time.Now().UTC()}

	for range workers {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range iters {
				b.Publish(ctx, TopicDashboard, ev)
			}
		}()
		go func() {
			defer wg.Done()
			for range iters {
				sub := b.Subscribe(ctx, TopicDashboard)
				if sub != nil {
					b.Unsubscribe(ctx, TopicDashboard, sub)
				}
			}
		}()
	}
	wg.Wait()
}

func TestBroker_TopicHistoryRingBufferWrapAround(t *testing.T) {
	t.Parallel()

	b := NewBrokerWithHistory(logr.Discard(), 4)
	defer b.Close()
	ctx := context.Background()

	// Publish 14 events (> 3 full wraps of the 4-slot ring).
	for i := range 14 {
		b.Publish(ctx, TopicDashboard, &Event{
			Type:      TypeApplication,
			Payload:   []byte(`{"name":"app"}`),
			Timestamp: time.Unix(int64(1_700_000_000+i), 0).UTC(),
		})
	}

	// Ring holds sequences 11, 12, 13, 14.
	sub := b.SubscribeSince(ctx, TopicDashboard, 11)
	require.NotNil(t, sub)
	defer sub.Close(ctx)
	assert.False(t, sub.ResyncRequired)
	assert.Equal(t, uint64(14), sub.CurrentSeq)
	require.Len(t, sub.Replayed, 3)
	assert.Equal(t, uint64(12), sub.Replayed[0].Seq)
	assert.Equal(t, uint64(13), sub.Replayed[1].Seq)
	assert.Equal(t, uint64(14), sub.Replayed[2].Seq)

	// Cursor at exact boundary (afterSeq=10, oldest=11): still contiguous, replays all 4.
	boundary := b.SubscribeSince(ctx, TopicDashboard, 10)
	require.NotNil(t, boundary)
	defer boundary.Close(ctx)
	assert.False(t, boundary.ResyncRequired)
	require.Len(t, boundary.Replayed, 4)
	assert.Equal(t, uint64(11), boundary.Replayed[0].Seq)
	assert.Equal(t, uint64(14), boundary.Replayed[3].Seq)

	// Cursor behind oldest (afterSeq=9, oldest=11): must signal ResyncRequired.
	gap := b.SubscribeSince(ctx, TopicDashboard, 9)
	require.NotNil(t, gap)
	defer gap.Close(ctx)
	assert.True(t, gap.ResyncRequired)
	assert.Empty(t, gap.Replayed)
}

func BenchmarkBrokerPublishNoSubscribers(b *testing.B) {
	broker := NewBroker(logr.Discard())
	defer broker.Close()
	ctx := context.Background()
	ev := &Event{
		Type:      TypeApplication,
		Payload:   []byte(`{"resource_type":"application","namespace":"prod","name":"checkout","phase":"Healthy"}`),
		Timestamp: time.Now().UTC(),
	}
	// Warm the ring buffer once so steady-state wrap-around allocations are measured.
	for range defaultHistoryCapacity {
		broker.Publish(ctx, TopicDashboard, ev)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		broker.Publish(ctx, TopicDashboard, ev)
	}
}

func BenchmarkBrokerPublish16Subscribers(b *testing.B) {
	broker := NewBroker(logr.Discard())
	defer broker.Close()
	ctx := context.Background()
	ev := &Event{
		Type:      TypeApplication,
		Payload:   []byte(`{"resource_type":"application","namespace":"prod","name":"checkout","phase":"Healthy"}`),
		Timestamp: time.Now().UTC(),
	}
	subs := make([]<-chan *Event, 16)
	done := make(chan struct{})
	var wg sync.WaitGroup
	for i := range subs {
		ch := broker.Subscribe(ctx, TopicDashboard)
		subs[i] = ch
		wg.Add(1)
		go func(c <-chan *Event) {
			defer wg.Done()
			for {
				select {
				case _, ok := <-c:
					if !ok {
						return
					}
				case <-done:
					return
				}
			}
		}(ch)
	}
	for range defaultHistoryCapacity {
		broker.Publish(ctx, TopicDashboard, ev)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		broker.Publish(ctx, TopicDashboard, ev)
	}
	b.StopTimer()
	close(done)
	broker.Close()
	wg.Wait()
}
