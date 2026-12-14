package apiserver

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func TestConvertHookStatusesIncludesSyncWave(t *testing.T) {
	started := metav1.NewTime(time.Unix(1_700_000_000, 0).UTC())
	completed := metav1.NewTime(time.Unix(1_700_000_045, 0).UTC())

	got := convertHookStatuses([]pipelinesv1alpha1.HookStatus{
		{
			Kind:        "Job",
			Name:        "db-migrate",
			Namespace:   "prod",
			Phase:       "PreSync",
			Status:      "Succeeded",
			StartedAt:   &started,
			CompletedAt: &completed,
			Message:     "ok",
			SyncWave:    -2,
		},
		{
			Kind:     "Job",
			Name:     "warmup",
			Phase:    "Sync",
			Status:   "Running",
			SyncWave: 3,
		},
	})

	require.Len(t, got, 2)
	assert.Equal(t, int32(-2), got[0].SyncWave)
	assert.Equal(t, int64(1_700_000_000), got[0].StartedAt)
	assert.Equal(t, int64(1_700_000_045), got[0].CompletedAt)
	assert.Equal(t, int32(3), got[1].SyncWave)
}

func TestConvertNotificationConfigIncludesDeliveries(t *testing.T) {
	sent1 := metav1.NewTime(time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	sent2 := metav1.NewTime(time.Date(2026, 12, 14, 9, 5, 0, 0, time.UTC))

	cfg := &pipelinesv1alpha1.NotificationConfig{
		ObjectMeta: metav1.ObjectMeta{Name: "prod-alerts", Namespace: "payments"},
		Spec: pipelinesv1alpha1.NotificationConfigSpec{
			Triggers: []pipelinesv1alpha1.NotificationTrigger{
				{ResourceType: "Application", Phase: "Degraded", Reason: "SyncFailed"},
			},
			Destinations: []pipelinesv1alpha1.NotificationDestination{
				{Name: "ops-slack", SlackWebhookURL: "https://hooks.slack.com/services/X/Y/Z"},
			},
			RateLimit: &pipelinesv1alpha1.NotificationRateLimit{MinInterval: "5m"},
		},
		Status: pipelinesv1alpha1.NotificationConfigStatus{
			Deliveries: []pipelinesv1alpha1.NotificationDelivery{
				{
					DestinationName: "ops-slack",
					Phase:           "Degraded",
					SentAt:          &sent1,
					Success:         true,
				},
				{
					DestinationName: "ops-slack",
					Phase:           "Failed",
					SentAt:          &sent2,
					Success:         false,
					Error:           "502 bad gateway",
				},
			},
		},
	}

	got := convertNotificationConfig(cfg)
	require.Len(t, got.Deliveries, 2)
	assert.Equal(t, "ops-slack", got.Deliveries[0].DestinationName)
	assert.Equal(t, "Degraded", got.Deliveries[0].Phase)
	assert.Equal(t, sent1.UnixMilli(), got.Deliveries[0].SentAtUnixMs)
	assert.True(t, got.Deliveries[0].Success)
	assert.Empty(t, got.Deliveries[0].Error)

	assert.Equal(t, "Failed", got.Deliveries[1].Phase)
	assert.Equal(t, sent2.UnixMilli(), got.Deliveries[1].SentAtUnixMs)
	assert.False(t, got.Deliveries[1].Success)
	assert.Equal(t, "502 bad gateway", got.Deliveries[1].Error)
}
