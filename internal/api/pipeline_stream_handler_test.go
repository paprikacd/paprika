package apiserver

import (
	"context"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/events"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

type recordingPipelineSink struct {
	mu     sync.Mutex
	events []*paprikav1.PipelineEvent
	notify chan struct{}
}

func newRecordingPipelineSink() *recordingPipelineSink {
	return &recordingPipelineSink{notify: make(chan struct{}, 32)}
}

func (s *recordingPipelineSink) Send(ev *paprikav1.PipelineEvent) error {
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.mu.Unlock()
	select {
	case s.notify <- struct{}{}:
	default:
	}
	return nil
}

func (s *recordingPipelineSink) snapshot() []*paprikav1.PipelineEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*paprikav1.PipelineEvent, len(s.events))
	copy(out, s.events)
	return out
}

func TestListPipelines_FiltersByProjectLabel(t *testing.T) {
	cl := newPipelineTestClient(
		&pipelinesv1alpha1.Pipeline{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "payments-ci",
				Namespace: "prod",
				Labels:    map[string]string{projectLabelKey: "payments"},
			},
		},
		&pipelinesv1alpha1.Pipeline{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "search-ci",
				Namespace: "prod",
				Labels:    map[string]string{projectLabelKey: "search"},
			},
		},
	)
	srv := NewPaprikaServer(cl, nil)

	resp, err := srv.ListPipelines(context.Background(), connect.NewRequest(&paprikav1.ListPipelinesRequest{
		Project: "payments",
	}))
	require.NoError(t, err)
	require.Len(t, resp.Msg.Pipelines, 1)
	assert.Equal(t, "payments-ci", resp.Msg.Pipelines[0].Name)
}

func TestStreamPipelineEvents_InitialSnapshotAndLiveUpdates(t *testing.T) {
	started := metav1.NewTime(time.Unix(1_700_000_000, 0).UTC())
	cl := newPipelineTestClient(
		&pipelinesv1alpha1.Pipeline{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "deploy-api",
				Namespace: "prod",
				UID:       "uid-deploy-api",
				Labels:    map[string]string{projectLabelKey: "payments"},
			},
			Status: pipelinesv1alpha1.PipelineStatus{
				Phase: pipelinesv1alpha1.PipelineRunning,
				StepStatuses: []pipelinesv1alpha1.StepStatus{
					{Name: "build", Phase: pipelinesv1alpha1.StepRunning, StartedAt: &started},
				},
			},
		},
	)
	broker := events.NewBroker(logr.Discard())
	defer broker.Close()
	srv := NewPaprikaServer(cl, broker)

	sink := newRecordingPipelineSink()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.streamPipelineEvents(ctx, connect.NewRequest(&paprikav1.StreamPipelineEventsRequest{
			Namespace: "prod",
			Name:      "deploy-api",
		}), sink)
	}()

	// Wait for the 2 initial snapshot events (pipeline + build step).
	require.Eventually(t, func() bool {
		return len(sink.snapshot()) >= 2
	}, 2*time.Second, 10*time.Millisecond)

	// Publish a live step completion followed by terminal pipeline completion.
	completedUnix := int64(1_700_000_042)
	startedUnix := started.Unix()
	stepEvt, err := events.NewEvent(events.TypePipeline, events.EventPayload{
		ResourceType: events.TypePipeline,
		Namespace:    "prod",
		Name:         "build",
		Phase:        string(pipelinesv1alpha1.StepSucceeded),
		StartedAt:    &startedUnix,
		CompletedAt:  &completedUnix,
	}, nil)
	require.NoError(t, err)
	broker.Publish(ctx, "pipeline/prod/deploy-api", stepEvt)

	doneEvt, err := events.NewEvent(events.TypePipeline, events.EventPayload{
		ResourceType: events.TypePipeline,
		Namespace:    "prod",
		Name:         "deploy-api",
		Phase:        string(pipelinesv1alpha1.PipelineSucceeded),
	}, nil)
	require.NoError(t, err)
	broker.Publish(ctx, "pipeline/prod/deploy-api", doneEvt)

	require.NoError(t, <-errCh)
	got := sink.snapshot()
	require.Len(t, got, 4)

	assert.Equal(t, "Running", got[0].PipelinePhase)
	assert.Empty(t, got[0].StepName)

	assert.Equal(t, "build", got[1].StepName)
	assert.Equal(t, "Running", got[1].StepPhase)

	assert.Equal(t, "build", got[2].StepName)
	assert.Equal(t, "Succeeded", got[2].StepPhase)
	require.NotNil(t, got[2].CompletedAt)
	assert.Equal(t, completedUnix, *got[2].CompletedAt)

	assert.Empty(t, got[3].StepName)
	assert.Equal(t, "Succeeded", got[3].PipelinePhase)
}

func TestStreamPipelineEvents_RejectsInvalidAndMissing(t *testing.T) {
	cl := newPipelineTestClient()
	srv := NewPaprikaServer(cl, nil)
	sink := newRecordingPipelineSink()

	err := srv.streamPipelineEvents(context.Background(), connect.NewRequest(&paprikav1.StreamPipelineEventsRequest{}), sink)
	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

	err = srv.streamPipelineEvents(context.Background(), connect.NewRequest(&paprikav1.StreamPipelineEventsRequest{
		Namespace: "prod",
		Name:      "missing",
	}), sink)
	require.Error(t, err)
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
}
