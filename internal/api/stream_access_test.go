package apiserver

import (
	"errors"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/stream"
)

// The caller may write "web", read "docs", and has no role for "ledger".
func newStreamRoleCase(t *testing.T, get func(client.Object) error) (roleTestCase, *StreamServer, *stream.Engine) {
	t.Helper()
	c := newRoleTestCase(t, get,
		roleTestApplication("web", roleTestWritable),
		roleTestApplication("docs", roleTestReadOnly),
		roleTestApplication("ledger", roleTestHidden),
	)
	srv := NewStreamServer(c.srv)
	return c, srv, srv.ensureStreamEngine()
}

func ingest(eng *stream.Engine, applications ...string) {
	for _, application := range applications {
		eng.Ingest(&stream.Record{
			Signal: stream.SignalK8sEvent, Severity: stream.SeverityCritical, Source: "k8s/events", WireEncoding: stream.WireK8sProtobuf,
			Entity:  stream.EntityKey{Cluster: "prod", Namespace: roleTestNamespace, Application: application, Kind: "Pod", Name: application + "-0", Pod: application + "-0"},
			Summary: "[OOMKilled] " + application, Labels: map[string]string{"reason": "OOMKilled"},
		})
	}
}

// What the stream shows follows the project of the application it is about.
func TestStreamShowsOnlyApplicationsTheCallerMaySee(t *testing.T) {
	t.Parallel()
	c, srv, eng := newStreamRoleCase(t, nil)
	ingest(eng, "web", "docs", "ledger", "", "unlabelled")
	for _, application := range []string{"web", "ledger"} {
		eng.WaveBreakers().ManualTrip(roleTestNamespace, application, "", "bad canary", nil)
		eng.RolloutGuardian().StartWatch(&stream.RolloutWatchRequest{Namespace: roleTestNamespace, Application: application, RolloutName: application, TTL: time.Minute})
		_, err := eng.TriggerCapture(&stream.CaptureTriggerRequest{TriggerKind: stream.TriggerManual, Entity: stream.EntityKey{Namespace: roleTestNamespace, Application: application, Kind: "Application", Name: application}, SealImmediate: true})
		require.NoError(t, err)
		_, err = eng.RecordingTriggers().Upsert(&stream.RecordingTriggerRule{ID: application, Name: application, Expression: "true", Namespace: roleTestNamespace, Application: application, Enabled: true})
		require.NoError(t, err)
	}
	seen := func(names []string) {
		t.Helper()
		require.Contains(t, names, "web")
		require.NotContains(t, names, "ledger")
	}

	snap, err := srv.GetStreamSnapshot(c.ctx, connect.NewRequest(&streamv1.GetStreamSnapshotRequest{}))
	require.NoError(t, err)
	records := collect(snap.Msg.GetRecords(), func(r *streamv1.StreamRecord) string { return r.GetEntity().GetApplication() })
	seen(records)
	require.Contains(t, records, "docs")
	require.Contains(t, records, "", "a record about no application follows its namespace")
	require.Contains(t, records, "unlabelled", "and so does one about an unknown application")
	seen(collect(snap.Msg.GetAnomalies(), func(a *streamv1.AnomalyEvent) string { return a.GetEntity().GetApplication() }))

	guardian, err := srv.GetRolloutGuardian(c.ctx, connect.NewRequest(&streamv1.GetRolloutGuardianRequest{}))
	require.NoError(t, err)
	seen(collect(guardian.Msg.GetWaveBreakers(), (*streamv1.WaveBreaker).GetApplication))
	seen(collect(guardian.Msg.GetRolloutGuards(), (*streamv1.RolloutGuardStatus).GetApplication))

	capsules, err := srv.ListIncidentCapsules(c.ctx, connect.NewRequest(&streamv1.ListIncidentCapsulesRequest{}))
	require.NoError(t, err)
	seen(collect(capsules.Msg.GetCapsules(), func(s *streamv1.IncidentCapsuleSummary) string { return s.GetEntity().GetApplication() }))

	triggers, err := srv.ListRecordingTriggers(c.ctx, connect.NewRequest(&streamv1.ListRecordingTriggersRequest{}))
	require.NoError(t, err)
	seen(collect(triggers.Msg.GetTriggers(), (*streamv1.RecordingTriggerRule).GetApplication))
}

func collect[T any](items []T, name func(T) string) []string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, name(item))
	}
	return names
}

func TestStreamChangesNeedAWriteRoleForTheApplication(t *testing.T) {
	t.Parallel()
	c, srv, eng := newStreamRoleCase(t, nil)
	ingest(eng, "web", "docs", "ledger")
	anomalies := eng.Detector().Anomalies(nil)
	capsules := map[string]string{}
	for _, application := range []string{"web", "docs", "ledger"} {
		summary, err := eng.TriggerCapture(&stream.CaptureTriggerRequest{TriggerKind: stream.TriggerManual, Entity: stream.EntityKey{Namespace: roleTestNamespace, Application: application, Kind: "Application", Name: application}, SealImmediate: true})
		require.NoError(t, err)
		capsules[application] = summary.ID
	}
	calls := map[string]func(application string) error{
		"focus": func(application string) error {
			_, err := srv.SetStreamFocus(c.ctx, connect.NewRequest(&streamv1.SetStreamFocusRequest{Namespace: roleTestNamespace, Application: application, Pinned: true}))
			return err
		},
		"acknowledge": func(application string) error {
			i := slices.IndexFunc(anomalies, func(a stream.AnomalyEvent) bool { return a.Entity.Application == application })
			require.GreaterOrEqual(t, i, 0)
			_, err := srv.AcknowledgeAnomaly(c.ctx, connect.NewRequest(&streamv1.AcknowledgeAnomalyRequest{AnomalyId: anomalies[i].ID}))
			return err
		},
		"capture": func(application string) error {
			_, err := srv.TriggerFlightCapture(c.ctx, connect.NewRequest(&streamv1.TriggerFlightCaptureRequest{Namespace: roleTestNamespace, Application: application, SealImmediately: true}))
			return err
		},
		"pin": func(application string) error {
			_, err := srv.SetCapsulePin(c.ctx, connect.NewRequest(&streamv1.SetCapsulePinRequest{CapsuleId: capsules[application], Pinned: true}))
			return err
		},
		"guard": func(application string) error {
			_, err := srv.StartRolloutGuard(c.ctx, connect.NewRequest(&streamv1.StartRolloutGuardRequest{Namespace: roleTestNamespace, Application: application}))
			return err
		},
		"trip": func(application string) error {
			_, err := srv.OverrideWaveBreaker(c.ctx, connect.NewRequest(&streamv1.OverrideWaveBreakerRequest{Namespace: roleTestNamespace, Application: application, Trip: true}))
			return err
		},
		"reset, naming another application": func(application string) error {
			breaker := eng.WaveBreakers().ManualTrip(roleTestNamespace, application, "reset", "bad canary", nil)
			_, err := srv.OverrideWaveBreaker(c.ctx, connect.NewRequest(&streamv1.OverrideWaveBreakerRequest{Namespace: roleTestNamespace, Application: "web", BreakerId: breaker.ID}))
			return err
		},
		"move a trigger away": func(application string) error {
			rule := &stream.RecordingTriggerRule{ID: "move-" + application, Name: application, Expression: "true", Namespace: roleTestNamespace, Application: application, Enabled: true}
			_, err := eng.RecordingTriggers().Upsert(rule)
			require.NoError(t, err)
			_, err = srv.UpsertRecordingTrigger(c.ctx, connect.NewRequest(&streamv1.UpsertRecordingTriggerRequest{Trigger: &streamv1.RecordingTriggerRule{Id: rule.ID, Name: "mine", Expression: "true", Namespace: roleTestNamespace, Application: "web"}}))
			return err
		},
		"delete a trigger": func(application string) error {
			_, err := eng.RecordingTriggers().Upsert(&stream.RecordingTriggerRule{ID: "delete-" + application, Name: application, Expression: "true", Namespace: roleTestNamespace, Application: application})
			require.NoError(t, err)
			_, err = srv.DeleteRecordingTrigger(c.ctx, connect.NewRequest(&streamv1.DeleteRecordingTriggerRequest{TriggerId: "delete-" + application}))
			return err
		},
	}
	for name, call := range calls {
		require.NoError(t, call("web"), name)
		for _, application := range []string{"docs", "ledger"} {
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(call(application)), "%s on %s", name, application)
		}
	}
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(calls["focus"](" Ledger ")), "however the name is written")

	_, err := srv.GetIncidentCapsule(c.ctx, connect.NewRequest(&streamv1.GetIncidentCapsuleRequest{CapsuleId: capsules["docs"]}))
	require.NoError(t, err, "a reader may open a capsule")
	_, err = srv.GetIncidentCapsule(c.ctx, connect.NewRequest(&streamv1.GetIncidentCapsuleRequest{CapsuleId: capsules["ledger"]}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestStreamHidesWhatItCannotDecide(t *testing.T) {
	t.Parallel()
	c, srv, eng := newStreamRoleCase(t, func(obj client.Object) error {
		if _, ok := obj.(*pipelinesv1alpha1.Application); ok {
			return errors.New("etcd is down")
		}
		return nil
	})
	ingest(eng, "web")
	snap, err := srv.GetStreamSnapshot(c.ctx, connect.NewRequest(&streamv1.GetStreamSnapshotRequest{}))
	require.NoError(t, err)
	require.Empty(t, snap.Msg.GetRecords())
	_, err = srv.SetStreamFocus(c.ctx, connect.NewRequest(&streamv1.SetStreamFocusRequest{Namespace: roleTestNamespace, Application: "web"}))
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
}

func TestContagionAlertsLeaveOutHiddenApplications(t *testing.T) {
	t.Parallel()
	c, srv, _ := newStreamRoleCase(t, nil)
	hit := func(apps ...string) stream.ContagionClusterHit {
		return stream.ContagionClusterHit{Cluster: "prod", Namespaces: []string{roleTestNamespace, "bank"}, Apps: apps}
	}
	got := srv.filterContagionsToProto(c.ctx, []stream.ContagionAlert{
		{ID: "both", AffectedClusters: []stream.ContagionClusterHit{hit("web", "ledger"), hit("ledger")}},
		{ID: "hidden", AffectedClusters: []stream.ContagionClusterHit{hit("ledger")}},
		{ID: "elsewhere", AffectedClusters: []stream.ContagionClusterHit{{Cluster: "prod", Namespaces: []string{"bank"}}}},
	})
	require.Len(t, got, 1)
	require.Len(t, got[0].GetAffectedClusters(), 1)
	require.Equal(t, []string{"web"}, got[0].GetAffectedClusters()[0].GetApps())
	require.Equal(t, []string{roleTestNamespace}, got[0].GetAffectedClusters()[0].GetNamespaces())
}

func TestGatesNameTheApprover(t *testing.T) {
	t.Parallel()
	app := roleTestApplication("web", roleTestWritable)
	app.Status.Gates = []pipelinesv1alpha1.GateStatus{{Name: "ship", Status: pipelinesv1alpha1.GateStatusPending}}
	c := newRoleTestCase(t, nil, app)
	res, err := c.srv.ApproveGate(c.ctx, connect.NewRequest(&paprikav1.ApproveGateRequest{Namespace: roleTestNamespace, Name: "web", Gate: "ship"}))
	require.NoError(t, err)
	require.Equal(t, "alice", res.Msg.GetApplication().GetGates()[0].GetApprovedBy())
}
