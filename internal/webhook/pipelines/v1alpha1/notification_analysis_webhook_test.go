package v1alpha1

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func TestNotificationConfigValidatorRejectsUnsafeURLs(t *testing.T) {
	t.Parallel()
	validator := &NotificationConfigCustomValidator{}
	ctx := context.Background()

	unsafeURLs := []string{
		"file:///etc/passwd",
		"gopher://127.0.0.1:70/",
		"ftp://example.com/hook",
		"https://user:pass@hooks.example.com/notify",
		"https://hooks.example.com/bad\r\nheader",
		"not-a-url",
	}
	for _, bad := range unsafeURLs {
		cfg := &pipelinesv1alpha1.NotificationConfig{
			ObjectMeta: metav1.ObjectMeta{Name: "bad-notif", Namespace: "shop"},
			Spec: pipelinesv1alpha1.NotificationConfigSpec{
				Destinations: []pipelinesv1alpha1.NotificationDestination{{
					Name:       "webhook",
					WebhookURL: bad,
				}},
			},
		}
		_, err := validator.ValidateCreate(ctx, cfg)
		require.Error(t, err, "webhookUrl=%q should be rejected", bad)

		slackCfg := &pipelinesv1alpha1.NotificationConfig{
			ObjectMeta: metav1.ObjectMeta{Name: "bad-slack", Namespace: "shop"},
			Spec: pipelinesv1alpha1.NotificationConfigSpec{
				Destinations: []pipelinesv1alpha1.NotificationDestination{{
					Name:            "slack",
					SlackWebhookURL: bad,
					SecretRef:       "slack-secret",
				}},
			},
		}
		_, err = validator.ValidateCreate(ctx, slackCfg)
		require.Error(t, err, "slackWebhookUrl=%q should be rejected", bad)
	}

	valid := &pipelinesv1alpha1.NotificationConfig{
		ObjectMeta: metav1.ObjectMeta{Name: "good-notif", Namespace: "shop"},
		Spec: pipelinesv1alpha1.NotificationConfigSpec{
			Destinations: []pipelinesv1alpha1.NotificationDestination{
				{Name: "webhook", WebhookURL: "https://hooks.example.com/paprika"},
				{Name: "slack", SlackWebhookURL: "https://hooks.slack.com/services/T/B/X", SecretRef: "slack-secret"},
			},
		},
	}
	_, err := validator.ValidateCreate(ctx, valid)
	require.NoError(t, err)
}

func TestAnalysisTemplateValidatorRejectsUnsafeEndpointURLs(t *testing.T) {
	t.Parallel()
	validator := &AnalysisTemplateCustomValidator{}
	ctx := context.Background()

	unsafeEndpoints := []string{
		"file:///etc/passwd",
		"ftp://example.com/metrics",
		"https://user:pass@prom.example.com",
		"http://user:pass@{{ .application }}/health",
		"https://prom.example.com/\nX-Evil: 1",
	}
	for _, bad := range unsafeEndpoints {
		httpTmpl := &pipelinesv1alpha1.AnalysisTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "bad-http", Namespace: "shop"},
			Spec: pipelinesv1alpha1.AnalysisTemplateSpec{
				Checks: []pipelinesv1alpha1.AnalysisCheck{{
					Name: "probe", Type: "http", URL: bad,
				}},
			},
		}
		_, err := validator.ValidateCreate(ctx, httpTmpl)
		require.Error(t, err, "http url=%q should be rejected", bad)

		promTmpl := &pipelinesv1alpha1.AnalysisTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "bad-prom", Namespace: "shop"},
			Spec: pipelinesv1alpha1.AnalysisTemplateSpec{
				Checks: []pipelinesv1alpha1.AnalysisCheck{{
					Name: "err-rate", Type: "prometheus", Address: bad, Query: "up",
				}},
			},
		}
		_, err = validator.ValidateCreate(ctx, promTmpl)
		require.Error(t, err, "prometheus address=%q should be rejected", bad)
	}

	valid := &pipelinesv1alpha1.AnalysisTemplate{
		ObjectMeta: metav1.ObjectMeta{Name: "good-analysis", Namespace: "shop"},
		Spec: pipelinesv1alpha1.AnalysisTemplateSpec{
			Checks: []pipelinesv1alpha1.AnalysisCheck{
				{Name: "http-static", Type: "http", URL: "https://svc.shop.svc/healthz"},
				{Name: "http-templated", Type: "http", URL: "http://{{ .application }}/{{ .args.path }}"},
				{Name: "http-full-template", Type: "http", URL: "{{ .args.endpoint }}"},
				{Name: "prom", Type: "prometheus", Address: "http://prometheus.monitoring.svc:9090", Query: "up"},
			},
		},
	}
	_, err := validator.ValidateCreate(ctx, valid)
	require.NoError(t, err)
}
