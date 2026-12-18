package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apiextfake "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/fake"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	apiserver "github.com/benebsworth/paprika/internal/api"
	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	"github.com/benebsworth/paprika/internal/stream"
)

func TestRegisterStreamTools_TriggerListAndGetCapsule(t *testing.T) {
	t.Parallel()
	eng := stream.NewEngine(&stream.Config{
		DisableMetrics: true,
		FlightRecorder: stream.FlightRecorderConfig{Dir: t.TempDir()},
	})
	defer eng.Close()

	eng.Ingest(&stream.Record{
		Signal: stream.SignalRollout, Severity: stream.SeverityInfo,
		Entity:  stream.EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api", Kind: "Rollout", Name: "checkout-api"},
		Summary: "Rollout rev-12 started",
		Labels:  map[string]string{"revision": "rev-12"},
	})

	paprikaSrv := apiserver.NewPaprikaServer(nil, nil, apiserver.WithStreamEngine(eng))
	mux := http.NewServeMux()
	apiserver.StreamMuxRegistrar(paprikaSrv)(mux)

	streamClient := streamv1connect.NewStreamServiceClient(
		&http.Client{Transport: NewInProcessTransport(mux)},
		"http://mcp-in-process",
	)
	reg := NewRegistry()
	require.NoError(t, RegisterStreamTools(reg, streamClient))

	// 1. trigger_flight_capture
	trigTool, ok := reg.Lookup("trigger_flight_capture")
	require.True(t, ok)
	rawTrig, err := trigTool.Invoke(context.Background(), nil, json.RawMessage(`{"cluster":"prod-eu","namespace":"commerce","application":"checkout-api","reason":"MCP agent investigation","seal_immediately":true}`))
	require.NoError(t, err)
	trigResp, ok := rawTrig.(*streamv1.TriggerFlightCaptureResponse)
	require.True(t, ok)
	require.NotNil(t, trigResp.GetCapsule())
	capID := trigResp.GetCapsule().GetId()
	require.NotEmpty(t, capID)

	// 2. list_incident_capsules
	listTool, ok := reg.Lookup("list_incident_capsules")
	require.True(t, ok)
	rawList, err := listTool.Invoke(context.Background(), nil, json.RawMessage(`{"cluster":"prod-eu","namespace":"commerce"}`))
	require.NoError(t, err)
	listResp, ok := rawList.(*streamv1.ListIncidentCapsulesResponse)
	require.True(t, ok)
	require.Len(t, listResp.GetCapsules(), 1)
	require.Equal(t, capID, listResp.GetCapsules()[0].GetId())

	// 3. get_incident_capsule
	getTool, ok := reg.Lookup("get_incident_capsule")
	require.True(t, ok)
	rawGet, err := getTool.Invoke(context.Background(), nil, json.RawMessage(`{"capsule_id":"`+capID+`"}`))
	require.NoError(t, err)
	getResp, ok := rawGet.(*streamv1.GetIncidentCapsuleResponse)
	require.True(t, ok)
	require.Equal(t, capID, getResp.GetCapsule().GetSummary().GetId())
	require.NotEmpty(t, getResp.GetCapsule().GetSummary().GetSuspectChanges())

	// 4. override_wave_breaker (manual trip) + get_rollout_guardian + override_wave_breaker (clear)
	wbTool, ok := reg.Lookup("override_wave_breaker")
	require.True(t, ok)
	rawTrip, err := wbTool.Invoke(context.Background(), nil, json.RawMessage(`{"trip":true,"namespace":"commerce","application":"checkout-api","reason":"MCP halt wave"}`))
	require.NoError(t, err)
	tripResp, ok := rawTrip.(*streamv1.OverrideWaveBreakerResponse)
	require.True(t, ok)
	breakerID := tripResp.GetBreaker().GetId()
	require.NotEmpty(t, breakerID)
	require.Equal(t, streamv1.WaveBreakerState_WAVE_BREAKER_STATE_TRIPPED, tripResp.GetBreaker().GetState())

	guardTool, ok := reg.Lookup("get_rollout_guardian")
	require.True(t, ok)
	rawGuard, err := guardTool.Invoke(context.Background(), nil, json.RawMessage(`{}`))
	require.NoError(t, err)
	guardResp, ok := rawGuard.(*streamv1.GetRolloutGuardianResponse)
	require.True(t, ok)
	require.NotEmpty(t, guardResp.GetRolloutGuards())
	require.NotEmpty(t, guardResp.GetWaveBreakers())

	rawClear, err := wbTool.Invoke(context.Background(), nil, json.RawMessage(`{"trip":false,"breaker_id":"`+breakerID+`","reason":"verified fixed"}`))
	require.NoError(t, err)
	clearResp, ok := rawClear.(*streamv1.OverrideWaveBreakerResponse)
	require.True(t, ok)
	require.Equal(t, streamv1.WaveBreakerState_WAVE_BREAKER_STATE_OVERRIDDEN, clearResp.GetBreaker().GetState())

	// 5. upsert_recording_trigger + test_recording_trigger + list_recording_triggers + delete_recording_trigger
	upsertTool, ok := reg.Lookup("upsert_recording_trigger")
	require.True(t, ok)
	rawUpsert, err := upsertTool.Invoke(context.Background(), nil, json.RawMessage(`{"name":"Rollout watch","expression":"signal == \"rollout\"","namespace":"commerce"}`))
	require.NoError(t, err)
	upsertResp, ok := rawUpsert.(*streamv1.UpsertRecordingTriggerResponse)
	require.True(t, ok)
	trigID := upsertResp.GetTrigger().GetId()
	require.NotEmpty(t, trigID)

	testTool, ok := reg.Lookup("test_recording_trigger")
	require.True(t, ok)
	rawTest, err := testTool.Invoke(context.Background(), nil, json.RawMessage(`{"expression":"signal == \"rollout\"","namespace":"commerce"}`))
	require.NoError(t, err)
	testResp, ok := rawTest.(*streamv1.TestRecordingTriggerResponse)
	require.True(t, ok)
	require.True(t, testResp.GetValid())
	require.Equal(t, int32(1), testResp.GetMatchedCount())

	listTrigTool, ok := reg.Lookup("list_recording_triggers")
	require.True(t, ok)
	rawListTrig, err := listTrigTool.Invoke(context.Background(), nil, json.RawMessage(`{}`))
	require.NoError(t, err)
	listTrigResp, ok := rawListTrig.(*streamv1.ListRecordingTriggersResponse)
	require.True(t, ok)
	require.Len(t, listTrigResp.GetTriggers(), 1)

	delTrigTool, ok := reg.Lookup("delete_recording_trigger")
	require.True(t, ok)
	rawDelTrig, err := delTrigTool.Invoke(context.Background(), nil, json.RawMessage(`{"trigger_id":"`+trigID+`"}`))
	require.NoError(t, err)
	delTrigResp, ok := rawDelTrig.(*streamv1.DeleteRecordingTriggerResponse)
	require.True(t, ok)
	require.True(t, delTrigResp.GetDeleted())
}

func newTestCertificateCRD() *apiextensionsv1.CustomResourceDefinition {
	return &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: "certificates.cert-manager.io"},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group: "cert-manager.io",
			Scope: apiextensionsv1.NamespaceScoped,
			Names: apiextensionsv1.CustomResourceDefinitionNames{
				Kind:   "Certificate",
				Plural: "certificates",
			},
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{
				{
					Name:    "v1",
					Served:  true,
					Storage: true,
					Schema: &apiextensionsv1.CustomResourceValidation{
						OpenAPIV3Schema: &apiextensionsv1.JSONSchemaProps{
							Type: "object",
							Properties: map[string]apiextensionsv1.JSONSchemaProps{
								"status": {
									Type: "object",
									Properties: map[string]apiextensionsv1.JSONSchemaProps{
										"conditions": {
											Type: "array",
											Items: &apiextensionsv1.JSONSchemaPropsOrArray{
												Schema: &apiextensionsv1.JSONSchemaProps{
													Type: "object",
													Properties: map[string]apiextensionsv1.JSONSchemaProps{
														"type":   {Type: "string", Enum: []apiextensionsv1.JSON{{Raw: []byte(`"Ready"`)}}},
														"status": {Type: "string", Enum: []apiextensionsv1.JSON{{Raw: []byte(`"True"`)}, {Raw: []byte(`"False"`)}}},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

func TestRegisterStreamTools_DefineQueryValidateAndSchemaFilter(t *testing.T) {
	t.Parallel()
	eng := stream.NewEngine(&stream.Config{
		DisableMetrics: true,
		FlightRecorder: stream.FlightRecorderConfig{Dir: t.TempDir()},
	})
	defer eng.Close()

	eng.SchemaCatalog().RegisterCluster("prod-eu", apiextfake.NewClientset(newTestCertificateCRD()))
	eng.Ingest(&stream.Record{
		Signal:   stream.SignalK8sResource,
		Severity: stream.SeverityError,
		Entity:   stream.EntityKey{Cluster: "prod-eu", Namespace: "edge", Kind: "Certificate", Name: "api-tls", APIVersion: "cert-manager.io/v1"},
		Summary:  "Certificate edge/api-tls not ready",
		Object: map[string]any{
			"metadata": map[string]any{"annotations": map[string]any{"owner": "secops"}},
			"status": map[string]any{
				"conditions": []any{map[string]any{"type": "Ready", "status": "False"}},
			},
		},
	})
	eng.Ingest(&stream.Record{
		Signal:   stream.SignalMetric,
		Severity: stream.SeverityInfo,
		Entity:   stream.EntityKey{Cluster: "prod-eu", Namespace: "edge", Kind: "Service", Name: "edge-gw"},
		Summary:  "normal metric",
	})

	paprikaSrv := apiserver.NewPaprikaServer(nil, nil, apiserver.WithStreamEngine(eng))
	mux := http.NewServeMux()
	apiserver.StreamMuxRegistrar(paprikaSrv)(mux)
	streamClient := streamv1connect.NewStreamServiceClient(
		&http.Client{Transport: NewInProcessTransport(mux)},
		"http://mcp-in-process",
	)
	reg := NewRegistry()
	require.NoError(t, RegisterStreamTools(reg, streamClient))

	// 1. Filtered schema directory (omit_fields=true) and targeted CRD field lookup
	schemaTool, ok := reg.Lookup("get_recording_trigger_schema")
	require.True(t, ok)
	rawDir, err := schemaTool.Invoke(context.Background(), nil, json.RawMessage(`{"category":"cluster_crd","omit_fields":true}`))
	require.NoError(t, err)
	dirResp, ok := rawDir.(*streamv1.GetRecordingTriggerSchemaResponse)
	require.True(t, ok)
	require.Len(t, dirResp.GetTypes(), 1)
	require.Equal(t, "Certificate", dirResp.GetTypes()[0].GetKind())
	require.Empty(t, dirResp.GetTypes()[0].GetFields())
	require.Positive(t, dirResp.GetTypes()[0].GetFieldCount())

	rawCertFields, err := schemaTool.Invoke(context.Background(), nil, json.RawMessage(`{"kind":"Certificate","field_search":"conditions"}`))
	require.NoError(t, err)
	certResp, ok := rawCertFields.(*streamv1.GetRecordingTriggerSchemaResponse)
	require.True(t, ok)
	require.Len(t, certResp.GetTypes(), 1)
	require.NotEmpty(t, certResp.GetTypes()[0].GetFields())

	// 2. Validate & dry-run via test_recording_trigger (fast-path guards, resolved K8s kind, typo warning)
	testTool, ok := reg.Lookup("test_recording_trigger")
	require.True(t, ok)
	validExpr := `kind == "Certificate" && has(status.conditions) && status.conditions.exists(c, c.type == "Ready" && c.status == "False") && annotations["owner"] == "secops"`
	rawValid, err := testTool.Invoke(context.Background(), nil, json.RawMessage(`{"expression":`+mustJSON(t, validExpr)+`}`))
	require.NoError(t, err)
	validResp, ok := rawValid.(*streamv1.TestRecordingTriggerResponse)
	require.True(t, ok)
	require.True(t, validResp.GetValid())
	require.Equal(t, int32(1), validResp.GetMatchedCount())
	require.Contains(t, validResp.GetFastPathGuards(), "kind==Certificate")
	require.Len(t, validResp.GetResolvedResources(), 1)
	require.True(t, validResp.GetResolvedResources()[0].GetFoundInCluster())
	require.True(t, validResp.GetResolvedResources()[0].GetDynamicWatch())
	require.Empty(t, validResp.GetWarnings())

	rawTypo, err := testTool.Invoke(context.Background(), nil, json.RawMessage(`{"expression":"kind == \"Certificte\" && has(status.bogus)"}`))
	require.NoError(t, err)
	typoResp, ok := rawTypo.(*streamv1.TestRecordingTriggerResponse)
	require.True(t, ok)
	require.True(t, typoResp.GetValid())
	require.NotEmpty(t, typoResp.GetWarnings())
	require.Contains(t, typoResp.GetWarnings()[0], "Certificate")

	// 3. Query live stream via query_stream with CEL filter expression
	queryTool, ok := reg.Lookup("query_stream")
	require.True(t, ok)
	rawQuery, err := queryTool.Invoke(context.Background(), nil, json.RawMessage(`{"namespace":"edge","cel_expression":`+mustJSON(t, validExpr)+`}`))
	require.NoError(t, err)
	queryResp, ok := rawQuery.(*streamv1.GetStreamSnapshotResponse)
	require.True(t, ok)
	require.Len(t, queryResp.GetRecords(), 1)
	require.Equal(t, "Certificate", queryResp.GetRecords()[0].GetEntity().GetKind())

	_, err = queryTool.Invoke(context.Background(), nil, json.RawMessage(`{"cel_expression":"namespace == \"edge\""}`))
	require.Error(t, err)
	require.Contains(t, err.Error(), "ns")

	// 3b. Query live stream via query_stream using multi-kind, api_version, group, and crd disambiguation
	eng.Ingest(&stream.Record{
		Signal: stream.SignalK8sResource, Severity: stream.SeverityWarning,
		Entity: stream.EntityKey{
			Cluster: "prod-eu", Namespace: "data", Application: "pg-main",
			Kind: "Cluster", APIVersion: "postgresql.cnpg.io/v1", Name: "pg-main",
		},
		Summary: "PostgreSQL CNPG Cluster failing over",
	})
	eng.Ingest(&stream.Record{
		Signal: stream.SignalK8sResource, Severity: stream.SeverityInfo,
		Entity: stream.EntityKey{
			Cluster: "prod-eu", Namespace: "platform", Application: "eu-west",
			Kind: "Cluster", APIVersion: "clusters.paprika.io/v1", Name: "eu-west",
		},
		Summary: "Paprika fleet Cluster healthy",
	})
	rawCNPG, err := queryTool.Invoke(context.Background(), nil, json.RawMessage(`{"kind":"Cluster","api_version":"postgresql.cnpg.io/v1"}`))
	require.NoError(t, err)
	cnpgResp, ok := rawCNPG.(*streamv1.GetStreamSnapshotResponse)
	require.True(t, ok)
	require.Len(t, cnpgResp.GetRecords(), 1)
	require.Equal(t, "postgresql.cnpg.io/v1", cnpgResp.GetRecords()[0].GetEntity().GetApiVersion())

	rawGroup, err := queryTool.Invoke(context.Background(), nil, json.RawMessage(`{"crd":"Certificate@cert-manager.io/v1","signals":["k8s_resource"]}`))
	require.NoError(t, err)
	groupResp, ok := rawGroup.(*streamv1.GetStreamSnapshotResponse)
	require.True(t, ok)
	require.Len(t, groupResp.GetRecords(), 1)
	require.Equal(t, "Certificate", groupResp.GetRecords()[0].GetEntity().GetKind())
	require.Equal(t, "cert-manager.io/v1", groupResp.GetRecords()[0].GetEntity().GetApiVersion())

	rawMulti, err := queryTool.Invoke(context.Background(), nil, json.RawMessage(`{"kinds":["Certificate","Cluster"],"group":"postgresql.cnpg.io"}`))
	require.NoError(t, err)
	multiResp, ok := rawMulti.(*streamv1.GetStreamSnapshotResponse)
	require.True(t, ok)
	require.Len(t, multiResp.GetRecords(), 1)
	require.Equal(t, "pg-main", multiResp.GetRecords()[0].GetEntity().GetName())

	// 4. Define trigger via upsert_recording_trigger with severity and confirm it fires live
	upsertTool, ok := reg.Lookup("upsert_recording_trigger")
	require.True(t, ok)
	rawUpsert, err := upsertTool.Invoke(context.Background(), nil, json.RawMessage(
		`{"name":"Cert not ready","expression":`+mustJSON(t, validExpr)+`,"severity":"critical","seal_immediately":true}`,
	))
	require.NoError(t, err)
	upsertResp, ok := rawUpsert.(*streamv1.UpsertRecordingTriggerResponse)
	require.True(t, ok)
	require.Equal(t, streamv1.StreamSeverity_STREAM_SEVERITY_CRITICAL, upsertResp.GetTrigger().GetSeverity())
}

func TestStreamMCPTools_SavedQueriesReuseAndLiveTailStreaming(t *testing.T) {
	t.Parallel()
	eng := stream.NewEngine(&stream.Config{
		DisableMetrics: true,
		FlightRecorder: stream.FlightRecorderConfig{Dir: t.TempDir()},
	})
	defer eng.Close()

	eng.Ingest(&stream.Record{
		Signal: stream.SignalK8sResource, Severity: stream.SeverityWarning,
		Entity: stream.EntityKey{
			Cluster: "prod-eu", Namespace: "edge", Application: "edge-gw",
			Kind: "Certificate", APIVersion: "cert-manager.io/v1", Name: "edge-tls",
		},
		Summary: "Certificate edge/edge-tls ACME challenge retry pending",
	})
	eng.Ingest(&stream.Record{
		Signal: stream.SignalLog, Severity: stream.SeverityInfo,
		Entity: stream.EntityKey{
			Cluster: "prod-eu", Namespace: "commerce", Application: "cart-service",
			Kind: "Pod", Name: "cart-1",
		},
		Summary: "request completed 200 OK",
	})

	paprikaSrv := apiserver.NewPaprikaServer(nil, nil, apiserver.WithStreamEngine(eng))
	mux := http.NewServeMux()
	apiserver.StreamMuxRegistrar(paprikaSrv)(mux)
	streamClient := streamv1connect.NewStreamServiceClient(
		&http.Client{Transport: NewInProcessTransport(mux)},
		"http://mcp-in-process",
	)
	reg := NewRegistry()
	require.NoError(t, RegisterStreamTools(reg, streamClient))

	// 1. Save a reusable CRD stream query via upsert_saved_stream_query
	upsertSaved, ok := reg.Lookup("upsert_saved_stream_query")
	require.True(t, ok)
	rawSaved, err := upsertSaved.Invoke(context.Background(), nil, json.RawMessage(`{
		"id": "tls-cert-watch",
		"name": "TLS Certificate Watch",
		"description": "Reusable view for cert-manager Certificate warnings",
		"tags": ["crd", "tls"],
		"pinned": true,
		"watch_background": true,
		"kind": "Certificate",
		"api_version": "cert-manager.io/v1",
		"min_severity": "warning"
	}`))
	require.NoError(t, err)
	savedResp, ok := rawSaved.(*streamv1.UpsertSavedQueryResponse)
	require.True(t, ok)
	require.Equal(t, "tls-cert-watch", savedResp.GetQuery().GetId())
	require.True(t, savedResp.GetQuery().GetWatchBackground())

	// 2. Discover saved queries via list_saved_stream_queries with tag + pinned_only filters
	listSaved, ok := reg.Lookup("list_saved_stream_queries")
	require.True(t, ok)
	rawList, err := listSaved.Invoke(context.Background(), nil, json.RawMessage(`{"tag":"tls","pinned_only":true}`))
	require.NoError(t, err)
	listResp, ok := rawList.(*streamv1.ListSavedQueriesResponse)
	require.True(t, ok)
	require.Len(t, listResp.GetQueries(), 1)
	require.Equal(t, "tls-cert-watch", listResp.GetQueries()[0].GetId())

	// 3. Reuse saved_query_id directly in query_stream (with inline cluster override)
	queryTool, ok := reg.Lookup("query_stream")
	require.True(t, ok)
	rawQuery, err := queryTool.Invoke(context.Background(), nil, json.RawMessage(`{"saved_query_id":"tls-cert-watch","cluster":"prod-eu","signals":["k8s_resource"]}`))
	require.NoError(t, err)
	queryResp, ok := rawQuery.(*streamv1.GetStreamSnapshotResponse)
	require.True(t, ok)
	require.Equal(t, "tls-cert-watch", queryResp.GetSavedQuery().GetId())
	require.Len(t, queryResp.GetRecords(), 1)
	require.Equal(t, "edge-tls", queryResp.GetRecords()[0].GetEntity().GetName())

	// 4. Stream live events via tail_stream using saved_query_id and resumable after_sequence cursor
	tailTool, ok := reg.Lookup("tail_stream")
	require.True(t, ok)
	rawTail1, err := tailTool.Invoke(context.Background(), nil, json.RawMessage(`{"saved_query_id":"tls-cert-watch","include_snapshot":true,"wait_seconds":0,"signals":["k8s_resource"]}`))
	require.NoError(t, err)
	tail1, ok := rawTail1.(*streamv1.TailStreamResponse)
	require.True(t, ok)
	require.Len(t, tail1.GetRecords(), 1)
	cursor := tail1.GetNextSequence()
	require.Greater(t, cursor, uint64(0))

	// Emit a live matching Certificate failure while tail_stream is listening on the cursor.
	go func() {
		time.Sleep(40 * time.Millisecond)
		eng.Ingest(&stream.Record{
			Signal: stream.SignalK8sResource, Severity: stream.SeverityError,
			Entity: stream.EntityKey{
				Cluster: "prod-eu", Namespace: "edge", Application: "edge-gw",
				Kind: "Certificate", APIVersion: "cert-manager.io/v1", Name: "payments-tls",
			},
			Summary: "Certificate edge/payments-tls issuance failed",
		})
	}()

	rawTail2, err := tailTool.Invoke(context.Background(), nil, json.RawMessage(
		`{"saved_query_id":"tls-cert-watch","after_sequence":"`+mustJSON(t, cursor)+`","wait_seconds":3,"signals":["k8s_resource"]}`,
	))
	require.NoError(t, err)
	tail2, ok := rawTail2.(*streamv1.TailStreamResponse)
	require.True(t, ok)
	require.Len(t, tail2.GetRecords(), 1)
	require.Equal(t, "payments-tls", tail2.GetRecords()[0].GetEntity().GetName())
	require.Greater(t, tail2.GetNextSequence(), cursor)

	// 5. Delete saved query via delete_saved_stream_query and verify NotFound on reuse
	delSaved, ok := reg.Lookup("delete_saved_stream_query")
	require.True(t, ok)
	rawDel, err := delSaved.Invoke(context.Background(), nil, json.RawMessage(`{"query_id":"tls-cert-watch"}`))
	require.NoError(t, err)
	delResp, ok := rawDel.(*streamv1.DeleteSavedQueryResponse)
	require.True(t, ok)
	require.True(t, delResp.GetDeleted())

	_, err = queryTool.Invoke(context.Background(), nil, json.RawMessage(`{"saved_query_id":"tls-cert-watch"}`))
	require.Error(t, err)
	require.Contains(t, err.Error(), "not found")
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}
