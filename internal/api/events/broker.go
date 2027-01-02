package events

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/benebsworth/paprika/internal/clock"
	paprikametrics "github.com/benebsworth/paprika/internal/metrics"
)

const (
	backendRedis           = "redis"
	backendMemory          = "memory"
	defaultRedisAddr       = "localhost:6379"
	defaultHistoryCapacity = 256
	defaultSubscriberCap   = 64
)

var topicDashboardMetricOpt = metric.WithAttributes(attribute.String("topic", TopicDashboard))

// topicHistory is a fixed-capacity circular ring buffer of recent events for
// one topic. Reusing a fixed slice avoids sliding-window reallocations and
// overwrites evicted pointers immediately so GC can reclaim them.
type topicHistory struct {
	buf   []*Event
	start int
	count int
}

func (h *topicHistory) push(ev *Event, capLimit int) {
	if capLimit <= 0 {
		capLimit = defaultHistoryCapacity
	}
	if len(h.buf) < capLimit {
		h.buf = append(h.buf, ev)
		h.count = len(h.buf)
		return
	}
	h.buf[h.start] = ev
	h.start = (h.start + 1) % capLimit
	h.count = capLimit
}

func (h *topicHistory) oldest() *Event {
	if h == nil || h.count == 0 {
		return nil
	}
	return h.buf[h.start]
}

func (h *topicHistory) collectAfter(afterSeq uint64) []*Event {
	if h == nil || h.count == 0 {
		return nil
	}
	var out []*Event
	n := len(h.buf)
	for i := range h.count {
		ev := h.buf[(h.start+i)%n]
		if ev.Seq > afterSeq {
			if out == nil {
				out = make([]*Event, 0, h.count-i)
			}
			out = append(out, ev)
		}
	}
	return out
}

type subscriber struct {
	ch       chan *Event
	overflow chan struct{}
}

// Subscription represents a resumable, backpressure-aware topic subscription.
type Subscription struct {
	Events         <-chan *Event
	Overflow       <-chan struct{}
	Replayed       []*Event
	ResyncRequired bool
	CurrentSeq     uint64
	closeFn        func(context.Context)
	closeOnce      sync.Once
}

// Close removes the subscription from the broker. Safe to call more than once.
func (s *Subscription) Close(ctx context.Context) {
	if s == nil || s.closeFn == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.closeFn(ctx)
	})
}

func randomInstanceID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

// Broker distributes events to multiple subscribers with per-topic sequence
// history for resumable reconnects and explicit overflow notification.
// A Redis-backed broker fan-out publishes messages to all connected instances.
type Broker struct {
	mu          sync.RWMutex
	subscribers map[string][]*subscriber
	history     map[string]*topicHistory
	historyCap  int
	seq         uint64
	instanceID  string
	closed      bool
	redis       redis.UniversalClient
	pubsub      *redis.PubSub
	cancel      context.CancelFunc
	log         logr.Logger
}

// NewBroker creates a new in-memory event broker.
func NewBroker(log logr.Logger) *Broker {
	if log.GetSink() == nil {
		log = logr.Discard()
	}
	return &Broker{
		subscribers: make(map[string][]*subscriber),
		history:     make(map[string]*topicHistory),
		historyCap:  defaultHistoryCapacity,
		instanceID:  randomInstanceID(),
		log:         log,
	}
}

// NewBrokerWithHistory creates an in-memory broker with a custom per-topic replay ring capacity.
func NewBrokerWithHistory(log logr.Logger, historyCap int) *Broker {
	b := NewBroker(log)
	if historyCap > 0 {
		b.historyCap = historyCap
	}
	return b
}

// NewRedisBroker creates a broker backed by Redis pub/sub for cross-instance fan-out.
// The broker runs until Close is called.
//
// Deprecated: use NewRedisBrokerWithContext so the receive loop stops when the
// parent context is cancelled.
func NewRedisBroker(client redis.UniversalClient, log logr.Logger) (*Broker, error) {
	return NewRedisBrokerWithContext(context.Background(), client, log)
}

// NewRedisBrokerWithContext creates a Redis-backed broker whose receive loop stops
// when the provided context is cancelled or Close is called.
func NewRedisBrokerWithContext(ctx context.Context, client redis.UniversalClient, log logr.Logger) (*Broker, error) {
	if log.GetSink() == nil {
		log = logr.Discard()
	}
	ctx, cancel := context.WithCancel(ctx)
	b := &Broker{
		subscribers: make(map[string][]*subscriber),
		history:     make(map[string]*topicHistory),
		historyCap:  defaultHistoryCapacity,
		instanceID:  randomInstanceID(),
		redis:       client,
		cancel:      cancel,
		log:         log,
	}
	if client != nil {
		b.pubsub = client.Subscribe(ctx)
		go b.receiveLoop(ctx)
	}
	return b, nil
}

// NewBrokerFromEnv creates a broker from environment variables.
// PAPRIKA_CACHE_BACKEND=redis enables Redis pub/sub; otherwise an in-memory broker is used.
// PAPRIKA_REDIS_ADDR, PAPRIKA_REDIS_PASSWORD, PAPRIKA_REDIS_DB configure Redis.
//
// Deprecated: read Redis environment variables in cmd/main and pass an explicit
// redis.UniversalClient to NewRedisBrokerWithContext.
func NewBrokerFromEnv(ctx context.Context) (*Broker, error) {
	backend := os.Getenv("PAPRIKA_CACHE_BACKEND")
	if backend == "" {
		backend = backendMemory
	}
	if backend != backendRedis {
		return NewBroker(logr.Discard()), nil
	}
	addr := os.Getenv("PAPRIKA_REDIS_ADDR")
	if addr == "" {
		addr = defaultRedisAddr
	}
	db, err := strconv.Atoi(os.Getenv("PAPRIKA_REDIS_DB"))
	if err != nil {
		return nil, fmt.Errorf("invalid PAPRIKA_REDIS_DB: %w", err)
	}
	client := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: os.Getenv("PAPRIKA_REDIS_PASSWORD"),
		DB:       db,
	})
	if err := client.Ping(ctx).Err(); err != nil {
		if closeErr := client.Close(); closeErr != nil {
			return nil, fmt.Errorf("redis ping failed; close failed: %w", errors.Join(err, closeErr))
		}
		return nil, fmt.Errorf("redis ping failed: %w", err)
	}
	return NewRedisBrokerWithContext(ctx, client, logr.Discard())
}

// NewBrokerFromEnvLegacy creates a broker from environment variables using a
// background context.
//
// Deprecated: use NewBrokerFromEnv(ctx).
func NewBrokerFromEnvLegacy() (*Broker, error) {
	return NewBrokerFromEnv(context.Background())
}

// Subscribe creates a channel that receives events for the given topic.
func (b *Broker) Subscribe(ctx context.Context, topic string) <-chan *Event {
	sub := b.SubscribeSince(ctx, topic, 0)
	if sub == nil {
		return nil
	}
	return sub.Events
}

// SubscribeSince atomically captures buffered events after afterSeq and
// subscribes to live events on topic without losing messages in between.
// Returns nil if the broker is already closed.
func (b *Broker) SubscribeSince(ctx context.Context, topic string, afterSeq uint64) *Subscription {
	s := &subscriber{
		ch:       make(chan *Event, defaultSubscriberCap),
		overflow: make(chan struct{}, 1),
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		close(s.ch)
		return nil
	}
	replayed, resync := b.replaySinceLocked(topic, afterSeq)
	currentSeq := b.seq
	b.subscribers[topic] = append(b.subscribers[topic], s)
	pubsub := b.pubsub
	b.mu.Unlock()

	paprikametrics.SSEConnections.Add(ctx, 1)

	if pubsub != nil {
		// Subscribe to Redis outside the lock so Redis network I/O does not
		// serialize publishers or other subscribers.
		if err := pubsub.Subscribe(ctx, topic); err != nil {
			b.log.Error(err, "Failed to subscribe to Redis topic", "topic", topic)
		}
	}
	return &Subscription{
		Events:         s.ch,
		Overflow:       s.overflow,
		Replayed:       replayed,
		ResyncRequired: resync,
		CurrentSeq:     currentSeq,
		closeFn: func(closeCtx context.Context) {
			b.Unsubscribe(closeCtx, topic, s.ch)
		},
	}
}

func (b *Broker) replaySinceLocked(topic string, afterSeq uint64) ([]*Event, bool) {
	if afterSeq == 0 {
		return nil, false
	}
	if afterSeq > b.seq {
		// Broker restarted with a lower sequence space; client must resync.
		return nil, true
	}
	ring := b.history[topic]
	oldest := ring.oldest()
	if oldest == nil {
		return nil, afterSeq < b.seq
	}
	if oldest.Seq > afterSeq+1 {
		return nil, true
	}
	return ring.collectAfter(afterSeq), false
}

// Unsubscribe removes a subscriber channel from the given topic.
func (b *Broker) Unsubscribe(ctx context.Context, topic string, ch <-chan *Event) {
	paprikametrics.SSEConnections.Add(ctx, -1)

	b.mu.Lock()
	defer b.mu.Unlock()
	subs := b.subscribers[topic]
	for i, s := range subs {
		if s.ch != ch {
			continue
		}
		close(s.ch)
		copy(subs[i:], subs[i+1:])
		subs[len(subs)-1] = nil
		remaining := subs[:len(subs)-1]
		if len(remaining) == 0 {
			delete(b.subscribers, topic)
		} else {
			b.subscribers[topic] = remaining
		}
		return
	}
}

// Publish sends an event to all subscribers of the given topic.
func (b *Broker) Publish(ctx context.Context, topic string, event *Event) {
	if event == nil {
		return
	}
	if topic == TopicDashboard {
		paprikametrics.EventsPublished.Add(ctx, 1, topicDashboardMetricOpt)
	} else {
		paprikametrics.EventsPublished.Add(ctx, 1, metric.WithAttributes(attribute.String("topic", topic)))
	}
	stamped := b.publishLocal(topic, event)
	if b.redis != nil && stamped != nil {
		wire := *stamped
		wire.Origin = b.instanceID
		data, err := json.Marshal(&wire)
		if err != nil {
			b.log.Error(err, "Failed to marshal event for Redis publish", "topic", topic)
			return
		}
		if err := b.redis.Publish(ctx, topic, data).Err(); err != nil {
			b.log.Error(err, "Failed to publish event to Redis", "topic", topic)
		}
	}
}

func (b *Broker) publishLocal(topic string, event *Event) *Event {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.seq++
	copied := *event
	copied.Seq = b.seq
	if copied.Timestamp.IsZero() {
		copied.Timestamp = time.Now().UTC()
	}
	ring := b.history[topic]
	if ring == nil {
		ring = &topicHistory{}
		b.history[topic] = ring
	}
	ring.push(&copied, b.historyCap)

	// Fan out non-blockingly under b.mu so publishers avoid copying the
	// subscriber slice and concurrent Unsubscribe/Close cannot close s.ch
	// mid-send.
	for _, s := range b.subscribers[topic] {
		select {
		case s.ch <- &copied:
		default:
			// Deliberate backpressure policy: never block publishers; signal
			// the slow subscriber to emit a resync_required notification.
			select {
			case s.overflow <- struct{}{}:
			default:
			}
		}
	}
	b.mu.Unlock()
	return &copied
}

func (b *Broker) receiveLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-b.pubsub.Channel():
			if msg == nil {
				continue
			}
			var event Event
			if err := json.Unmarshal([]byte(msg.Payload), &event); err != nil {
				continue
			}
			// Skip self-originated Redis echoes (already delivered by Publish).
			if event.Origin != "" && event.Origin == b.instanceID {
				continue
			}
			event.Origin = ""
			b.publishLocal(msg.Channel, &event)
		}
	}
}

// Close closes all subscriber channels and Redis connections.
func (b *Broker) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	// Capture cancel and pubsub under the lock but release before calling them
	// to avoid a potential deadlock with receiveLoop (which acquires RLock).
	cancel := b.cancel
	b.cancel = nil
	pubsub := b.pubsub
	b.pubsub = nil
	subs := b.subscribers
	b.subscribers = make(map[string][]*subscriber)
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if pubsub != nil {
		if err := pubsub.Close(); err != nil {
			b.log.Error(err, "Failed to close Redis pubsub")
		}
	}
	for _, list := range subs {
		for _, s := range list {
			close(s.ch)
		}
	}
}

// Topics returns the list of active topics.
func (b *Broker) Topics() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	topics := make([]string, 0, len(b.subscribers))
	for topic := range b.subscribers {
		topics = append(topics, topic)
	}
	return topics
}

const (
	// TopicDashboard is the default SSE topic for UI dashboard updates.
	TopicDashboard = "dashboard"
	// TypeApplication identifies events for Application resources.
	TypeApplication = "application"
	// TypeRelease identifies events for Release resources.
	TypeRelease = "release"
	// TypeRollout identifies events for Rollout resources.
	TypeRollout = "rollout"
	// TypeAudit identifies events for user action audit records.
	TypeAudit = "audit"
	// TypeGate identifies events for gate approval/rejection.
	TypeGate = "gate"
	// TypePipeline identifies events for Pipeline resources.
	TypePipeline = "pipeline"
)

// NewEvent creates an event with the given type and payload.
func NewEvent(eventType string, payload any, clk clock.Clock) (*Event, error) {
	if clk == nil {
		clk = clock.Real{}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal event payload: %w", err)
	}
	return &Event{
		Type:      eventType,
		Payload:   data,
		Timestamp: clk.Now().UTC(),
	}, nil
}

// Event represents a UI-bound event.
type Event struct {
	Seq       uint64          `json:"seq,omitempty"`
	Origin    string          `json:"origin,omitempty"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	Timestamp time.Time       `json:"timestamp"`
}
