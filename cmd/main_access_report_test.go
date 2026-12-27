package main

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/benebsworth/paprika/internal/api/auth"
)

func TestKeepAccessReport(t *testing.T) {
	t.Setenv("PAPRIKA_AUTH_REPORT_CONFIGMAP", "access-report")
	t.Setenv("PAPRIKA_AUTH_REPORT_NAMESPACE", "paprika")
	cfg := &cliConfig{}
	require.NoError(t, newManagerViper().Unmarshal(cfg))
	require.Equal(t, "access-report", cfg.AuthReportConfigMap)

	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "paprika", Name: "access-report"}}
	keep := func(cfg *cliConfig, mode auth.Mode) (data map[string]string, err error) {
		objects := fake.NewClientBuilder().WithObjects(cm).Build()
		stop, err := keepAccessReport(t.Context(), cfg, &auth.Config{Roles: &auth.RoleConfig{Mode: mode, Refusals: auth.NewRefusalReport()}}, objects)
		if err != nil {
			return nil, err
		}
		stop()
		var stored corev1.ConfigMap
		require.NoError(t, objects.Get(t.Context(), client.ObjectKeyFromObject(cm), &stored))
		return stored.Data, nil
	}
	data, err := keep(cfg, auth.ModeReport)
	require.NoError(t, err)
	require.Contains(t, data["refusals.json"], `"since":"20`)
	for name, one := range map[string]struct {
		cfg  *cliConfig
		mode auth.Mode
	}{"not reporting": {cfg, auth.ModeEnforce}, "not configured": {&cliConfig{}, auth.ModeReport}} {
		data, err = keep(one.cfg, one.mode)
		require.NoError(t, err, name)
		require.Empty(t, data, name)
	}
	_, err = keep(&cliConfig{AuthReportConfigMap: "access-report"}, auth.ModeReport)
	require.ErrorContains(t, err, "PAPRIKA_AUTH_REPORT_NAMESPACE")
}
