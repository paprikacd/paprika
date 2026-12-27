package apiserver

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

func TestFleetDescriptor(t *testing.T) {
	file := paprikav1.File_paprika_v1_api_proto
	assertLegacyFleetDescriptors(t, file)

	wantEnums := map[string]map[string]int32{
		"FleetHealth": {
			"FLEET_HEALTH_UNSPECIFIED": 0, "FLEET_HEALTH_HEALTHY": 1,
			"FLEET_HEALTH_PROGRESSING": 2, "FLEET_HEALTH_DEGRADED": 3,
			"FLEET_HEALTH_FAILED": 4, "FLEET_HEALTH_UNKNOWN": 5,
			"FLEET_HEALTH_MISSING": 6,
		},
		"FleetSyncState": {
			"FLEET_SYNC_STATE_UNSPECIFIED": 0, "FLEET_SYNC_STATE_SYNCED": 1,
			"FLEET_SYNC_STATE_OUT_OF_SYNC": 2, "FLEET_SYNC_STATE_UNKNOWN": 3,
		},
		"FleetSourceType": {
			"FLEET_SOURCE_TYPE_UNSPECIFIED": 0, "FLEET_SOURCE_TYPE_GIT": 1,
			"FLEET_SOURCE_TYPE_HELM": 2, "FLEET_SOURCE_TYPE_KUSTOMIZE": 3,
			"FLEET_SOURCE_TYPE_S3": 4, "FLEET_SOURCE_TYPE_OCI": 5,
			"FLEET_SOURCE_TYPE_INLINE": 6,
		},
		"FleetReleaseState": {
			"FLEET_RELEASE_STATE_UNSPECIFIED": 0, "FLEET_RELEASE_STATE_PENDING": 1,
			"FLEET_RELEASE_STATE_PROMOTING": 2, "FLEET_RELEASE_STATE_CANARYING": 3,
			"FLEET_RELEASE_STATE_VERIFYING": 4, "FLEET_RELEASE_STATE_COMPLETE": 5,
			"FLEET_RELEASE_STATE_FAILED": 6, "FLEET_RELEASE_STATE_ROLLED_BACK": 7,
			"FLEET_RELEASE_STATE_SUPERSEDED": 8, "FLEET_RELEASE_STATE_AWAITING_APPROVAL": 9,
		},
		"FleetRolloutState": {
			"FLEET_ROLLOUT_STATE_UNSPECIFIED": 0, "FLEET_ROLLOUT_STATE_PENDING": 1,
			"FLEET_ROLLOUT_STATE_PROGRESSING": 2, "FLEET_ROLLOUT_STATE_PAUSED": 3,
			"FLEET_ROLLOUT_STATE_HEALTHY": 4, "FLEET_ROLLOUT_STATE_DEGRADED": 5,
			"FLEET_ROLLOUT_STATE_FAILED": 6, "FLEET_ROLLOUT_STATE_ROLLED_BACK": 7,
			"FLEET_ROLLOUT_STATE_ABORTED": 8,
		},
		"FleetSortField": {
			"FLEET_SORT_FIELD_UNSPECIFIED": 0, "FLEET_SORT_FIELD_NAME": 1,
			"FLEET_SORT_FIELD_PROJECT": 2, "FLEET_SORT_FIELD_CLUSTER": 3,
			"FLEET_SORT_FIELD_STAGE": 4, "FLEET_SORT_FIELD_HEALTH": 5,
			"FLEET_SORT_FIELD_SYNC": 6, "FLEET_SORT_FIELD_RELEASE": 7,
			"FLEET_SORT_FIELD_ROLLOUT": 8, "FLEET_SORT_FIELD_RESOURCE_COUNT": 9,
			"FLEET_SORT_FIELD_LAST_TRANSITION": 10, "FLEET_SORT_FIELD_IMPACT": 11,
			"FLEET_SORT_FIELD_RELEVANCE": 12,
		},
		"FleetSortDirection": {
			"FLEET_SORT_DIRECTION_UNSPECIFIED": 0, "FLEET_SORT_DIRECTION_ASC": 1,
			"FLEET_SORT_DIRECTION_DESC": 2,
		},
		"FleetGroupDimension": {
			"FLEET_GROUP_DIMENSION_UNSPECIFIED": 0, "FLEET_GROUP_DIMENSION_PROJECT": 1,
			"FLEET_GROUP_DIMENSION_CLUSTER": 2, "FLEET_GROUP_DIMENSION_STAGE": 3,
			"FLEET_GROUP_DIMENSION_HEALTH": 4,
		},
		"FleetSizeMetric": {
			"FLEET_SIZE_METRIC_UNSPECIFIED": 0, "FLEET_SIZE_METRIC_RESOURCE_COUNT": 1,
			"FLEET_SIZE_METRIC_REQUEST_RATE": 2,
		},
		"FleetFacetDimension": {
			"FLEET_FACET_DIMENSION_UNSPECIFIED": 0, "FLEET_FACET_DIMENSION_PROJECT": 1,
			"FLEET_FACET_DIMENSION_NAMESPACE": 2, "FLEET_FACET_DIMENSION_CLUSTER": 3,
			"FLEET_FACET_DIMENSION_STAGE": 4, "FLEET_FACET_DIMENSION_HEALTH": 5,
			"FLEET_FACET_DIMENSION_SYNC": 6, "FLEET_FACET_DIMENSION_RELEASE": 7,
			"FLEET_FACET_DIMENSION_ROLLOUT": 8, "FLEET_FACET_DIMENSION_SOURCE_TYPE": 9,
		},
		"FleetCapability": {
			"FLEET_CAPABILITY_UNSPECIFIED": 0, "FLEET_CAPABILITY_APPLICATION_SYNC": 1,
			"FLEET_CAPABILITY_RELEASE_ROLLBACK": 2, "FLEET_CAPABILITY_GATE_APPROVE": 3,
			"FLEET_CAPABILITY_PIPELINE_RETRY": 4, "FLEET_CAPABILITY_ROLLOUT_HOLD": 5,
			"FLEET_CAPABILITY_RESOURCE_PATCH": 6, "FLEET_CAPABILITY_DRIFT_IGNORE": 7,
		},
		"FleetConnectionState": {
			"FLEET_CONNECTION_STATE_UNSPECIFIED": 0, "FLEET_CONNECTION_STATE_HEALTHY": 1,
			"FLEET_CONNECTION_STATE_UNHEALTHY": 2, "FLEET_CONNECTION_STATE_DISABLED": 3,
			"FLEET_CONNECTION_STATE_NOT_CONFIGURED": 4,
		},
		"FleetMapNodeKind": {
			"FLEET_MAP_NODE_KIND_UNSPECIFIED": 0, "FLEET_MAP_NODE_KIND_GROUP": 1,
			"FLEET_MAP_NODE_KIND_APPLICATION": 2,
		},
	}
	for enumName, wantValues := range wantEnums {
		enum := file.Enums().ByName(protoreflect.Name(enumName))
		require.NotNilf(t, enum, "missing enum %s", enumName)
		gotValues := make(map[string]int32, enum.Values().Len())
		for i := 0; i < enum.Values().Len(); i++ {
			value := enum.Values().Get(i)
			gotValues[string(value.Name())] = int32(value.Number())
		}
		require.Equalf(t, wantValues, gotValues, "enum %s changed", enumName)
	}

	assertFleetMessageDescriptors(t, file.Messages())

	service := file.Services().ByName("PaprikaService")
	require.NotNil(t, service)
	for _, wantMethod := range fleetQueryServiceMethods {
		method := service.Methods().ByName(protoreflect.Name(wantMethod.name))
		require.NotNilf(t, method, "missing RPC %s", wantMethod.name)
		assertFleetMethodDescriptor(t, method, wantMethod)
	}
}

func TestSystemStatusContract(t *testing.T) {
	file := paprikav1.File_paprika_v1_api_proto

	assertMessage := func(name string, want map[string]fleetFieldDescriptorContract) {
		t.Helper()
		message := file.Messages().ByName(protoreflect.Name(name))
		require.NotNilf(t, message, "missing message %s", name)
		require.Equalf(t, len(want), message.Fields().Len(), "message %s field count changed", name)
		for fieldName, wantField := range want {
			field := message.Fields().ByName(protoreflect.Name(fieldName))
			require.NotNilf(t, field, "message %s missing field %s", name, fieldName)
			require.Equalf(t, wantField.number, field.Number(), "message %s field %s number changed", name, fieldName)
			require.Equalf(t, wantField.kind, field.Kind(), "message %s field %s kind changed", name, fieldName)
			require.Equalf(t, wantField.cardinality, field.Cardinality(), "message %s field %s cardinality changed", name, fieldName)

			var gotReferencedType protoreflect.FullName
			if field.Kind() == protoreflect.EnumKind {
				gotReferencedType = field.Enum().FullName()
			}
			if field.Kind() == protoreflect.MessageKind || field.Kind() == protoreflect.GroupKind {
				gotReferencedType = field.Message().FullName()
			}
			require.Equalf(t, wantField.referencedType, gotReferencedType, "message %s field %s referenced type changed", name, fieldName)
		}
	}

	assertMessage("FleetSyncBucket", map[string]fleetFieldDescriptorContract{
		"sync": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetSyncState",
		},
		"count": {number: 2, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
	})
	assertMessage("GetSystemStatusRequest", map[string]fleetFieldDescriptorContract{
		"namespace":       {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"attention_limit": {number: 2, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
	})
	request := file.Messages().ByName("GetSystemStatusRequest")
	require.True(t, request.Fields().ByName("namespace").HasPresence(), "namespace must preserve explicit presence")
	assertMessage("GetSystemStatusResponse", map[string]fleetFieldDescriptorContract{
		"index_generation": {number: 1, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"total":            {number: 2, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"health": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetHealthBucket",
		},
		"sync": {
			number: 4, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetSyncBucket",
		},
		"attention_total": {number: 5, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"attention": {
			number: 6, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ApplicationSummary",
		},
		"has_more_attention": {number: 7, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"server_version":     {number: 8, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"server_git_commit":  {number: 9, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"server_build_date":  {number: 10, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	})

	service := file.Services().ByName("PaprikaService")
	require.NotNil(t, service)
	method := service.Methods().ByName("GetSystemStatus")
	require.NotNil(t, method, "missing RPC GetSystemStatus")
	assertFleetMethodDescriptor(t, method, fleetMethodDescriptorContract{
		name: "GetSystemStatus", input: "paprika.v1.GetSystemStatusRequest", output: "paprika.v1.GetSystemStatusResponse",
	})
}

type fleetFieldDescriptorContract struct {
	number         protoreflect.FieldNumber
	kind           protoreflect.Kind
	cardinality    protoreflect.Cardinality
	referencedType protoreflect.FullName
	oneof          protoreflect.Name
	// explicitPresence locks the proto3 `optional` keyword. It is what lets a
	// caller distinguish "no filter" from a filter on the empty string, which
	// optionalNamespaceScope in console_stub.go relies on, so dropping the
	// keyword is a silent behaviour change rather than a cosmetic one.
	explicitPresence bool
}

var fleetMessageDescriptorContracts = map[string]map[string]fleetFieldDescriptorContract{
	"FleetObjectKey": {
		"namespace": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"name":      {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"FleetFilter": {
		"projects": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"namespaces": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
		"clusters": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"stages": {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
		"health": {
			number: 5, kind: protoreflect.EnumKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetHealth",
		},
		"sync": {
			number: 6, kind: protoreflect.EnumKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetSyncState",
		},
		"release_states": {
			number: 7, kind: protoreflect.EnumKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetReleaseState",
		},
		"rollout_states": {
			number: 8, kind: protoreflect.EnumKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetRolloutState",
		},
		"source_types": {
			number: 9, kind: protoreflect.EnumKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetSourceType",
		},
	},
	"StageTargetSummary": {
		"stable_id": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"stage":     {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"ring":      {number: 3, kind: protoreflect.Int32Kind, cardinality: protoreflect.Optional},
		"cluster": {
			number: 4, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"cluster_label": {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"health": {
			number: 6, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetHealth",
		},
		"cluster_connection": {
			number: 7, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetConnectionState",
		},
		"unmanaged_inline_cluster": {number: 8, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
	},
	"ApplicationSummary": {
		"identity": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"project": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"targets": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.StageTargetSummary",
		},
		"current_stage": {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"current_cluster": {
			number: 5, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"current_cluster_label": {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"source_type": {
			number: 7, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetSourceType",
		},
		"source_revision": {number: 8, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"health": {
			number: 9, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetHealth",
		},
		"sync": {
			number: 10, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetSyncState",
		},
		"drift_count":            {number: 11, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"missing_resource_count": {number: 12, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"release_state": {
			number: 13, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetReleaseState",
		},
		"rollout_state": {
			number: 14, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetRolloutState",
		},
		"resource_count": {number: 15, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"repository": {
			number: 16, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"repository_connection": {
			number: 17, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetConnectionState",
		},
		"effective_observability_source": {
			number: 18, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"observability_connection": {
			number: 19, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetConnectionState",
		},
		"blocked_gate_count":      {number: 20, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"last_transition_unix_ms": {number: 21, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"capabilities": {
			number: 22, kind: protoreflect.EnumKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetCapability",
		},
		"lifecycle": {
			number: 23, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.LifecycleVector",
		},
		"ownership": {
			number: 24, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.OwnershipSummary",
		},
		"commit": {
			number: 25, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.CommitSummary",
		},
		"release_id": {number: 26, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"attention_label": {
			number: 27, kind: protoreflect.StringKind, cardinality: protoreflect.Optional,
		},
		"attention_detail": {
			number: 28, kind: protoreflect.StringKind, cardinality: protoreflect.Optional,
		},
		"attention_resource": {
			number: 29, kind: protoreflect.StringKind, cardinality: protoreflect.Optional,
		},
	},
	"FleetFacetBucket": {
		"dimension": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetFacetDimension",
		},
		"object": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey", oneof: "key",
		},
		"value": {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional, oneof: "key"},
		"label": {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"count": {number: 5, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
	},
	"FleetHealthBucket": {
		"health": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetHealth",
		},
		"count": {number: 2, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
	},
	"QueryApplicationsRequest": {
		"filter": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetFilter",
		},
		"search": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"sort": {
			number: 3, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetSortField",
		},
		"direction": {
			number: 4, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetSortDirection",
		},
		"page_size": {number: 5, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"cursor":    {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"QueryApplicationsResponse": {
		"applications": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ApplicationSummary",
		},
		"total":            {number: 2, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"next_cursor":      {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"index_generation": {number: 4, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"facets": {
			number: 5, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetFacetBucket",
		},
	},
	"FleetMapNode": {
		"stable_id": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"kind": {
			number: 2, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetMapNodeKind",
		},
		"label": {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"application": {
			number: 4, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"group_object": {
			number: 5, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey", oneof: "group_key",
		},
		"group_value":            {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional, oneof: "group_key"},
		"application_count":      {number: 7, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"target_count":           {number: 8, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"health":                 {number: 9, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated, referencedType: "paprika.v1.FleetHealthBucket"},
		"resource_weight":        {number: 10, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"request_rate_weight":    {number: 11, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"effective_weight":       {number: 12, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"used_resource_fallback": {number: 13, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"children": {
			number: 14, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetMapNode",
		},
	},
	"QueryFleetMapRequest": {
		"filter": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetFilter",
		},
		"search": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"group": {
			number: 3, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetGroupDimension",
		},
		"size_metric": {
			number: 4, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetSizeMetric",
		},
	},
	"QueryFleetMapResponse": {
		"roots": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetMapNode",
		},
		"total":            {number: 2, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"index_generation": {number: 3, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"facets": {
			number: 4, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetFacetBucket",
		},
	},
	"FleetMatrixHeader": {
		"stable_id": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"label":     {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"object": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey", oneof: "key",
		},
		"value": {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional, oneof: "key"},
	},
	"FleetMatrixCell": {
		"row_id":            {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"column_id":         {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"application_count": {number: 3, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"target_count":      {number: 4, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"health": {
			number: 5, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetHealthBucket",
		},
		"resource_weight":        {number: 6, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"request_rate_weight":    {number: 7, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"used_resource_fallback": {number: 8, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
	},
	"QueryFleetMatrixRequest": {
		"filter": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetFilter",
		},
		"search": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"row_group": {
			number: 3, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetGroupDimension",
		},
		"column_group": {
			number: 4, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetGroupDimension",
		},
		"size_metric": {
			number: 5, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetSizeMetric",
		},
	},
	"QueryFleetMatrixResponse": {
		"rows": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetMatrixHeader",
		},
		"columns": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetMatrixHeader",
		},
		"cells": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetMatrixCell",
		},
		"total":            {number: 4, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"index_generation": {number: 5, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"facets": {
			number: 6, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetFacetBucket",
		},
	},
}

func assertFleetMessageDescriptors(t *testing.T, messages protoreflect.MessageDescriptors) {
	t.Helper()
	require.Len(t, fleetMessageDescriptorContracts, 15)
	assertMessageDescriptorContracts(t, messages, fleetMessageDescriptorContracts)
}

func assertMessageDescriptorContracts(
	t *testing.T,
	messages protoreflect.MessageDescriptors,
	contracts map[string]map[string]fleetFieldDescriptorContract,
) {
	t.Helper()
	for messageName, wantFields := range contracts {
		message := messages.ByName(protoreflect.Name(messageName))
		require.NotNilf(t, message, "missing message %s", messageName)
		require.Equalf(t, len(wantFields), message.Fields().Len(), "message %s field count changed", messageName)
		for fieldName, wantField := range wantFields {
			field := message.Fields().ByName(protoreflect.Name(fieldName))
			require.NotNilf(t, field, "message %s missing field %s", messageName, fieldName)
			require.Equalf(t, wantField.number, field.Number(), "message %s field %s number changed", messageName, fieldName)
			require.Equalf(t, wantField.kind, field.Kind(), "message %s field %s kind changed", messageName, fieldName)
			require.Equalf(t, wantField.cardinality, field.Cardinality(), "message %s field %s cardinality changed", messageName, fieldName)

			var gotReferencedType protoreflect.FullName
			if field.Kind() == protoreflect.EnumKind {
				gotReferencedType = field.Enum().FullName()
			}
			if field.Kind() == protoreflect.MessageKind || field.Kind() == protoreflect.GroupKind {
				gotReferencedType = field.Message().FullName()
			}
			require.Equalf(t, wantField.referencedType, gotReferencedType, "message %s field %s referenced type changed", messageName, fieldName)

			// Synthetic oneofs are the wrapper proto3 generates for an `optional`
			// field, not a declared union, so they are asserted as presence below.
			var gotOneof protoreflect.Name
			if oneof := field.ContainingOneof(); oneof != nil && !oneof.IsSynthetic() {
				gotOneof = oneof.Name()
			}
			require.Equalf(t, wantField.oneof, gotOneof, "message %s field %s oneof changed", messageName, fieldName)
			require.Equalf(t, wantField.explicitPresence, field.HasOptionalKeyword(),
				"message %s field %s explicit presence changed", messageName, fieldName)
		}
	}
}

func assertLegacyFleetDescriptors(t *testing.T, file protoreflect.FileDescriptor) {
	t.Helper()
	require.Len(t, legacyFleetMessageDescriptorHashes, 120, "snapshot must cover every pre-existing top-level message")
	for messageName, wantHash := range legacyFleetMessageDescriptorHashes {
		message := file.Messages().ByName(protoreflect.Name(messageName))
		require.NotNilf(t, message, "legacy message %s was removed", messageName)
		encoded, err := (proto.MarshalOptions{Deterministic: true}).Marshal(protodesc.ToDescriptorProto(message))
		require.NoError(t, err)
		gotHash := fmt.Sprintf("%x", sha256.Sum256(encoded))
		require.Equalf(t, wantHash, gotHash, "legacy message %s descriptor changed", messageName)
	}

	service := file.Services().ByName("PaprikaService")
	require.NotNil(t, service)
	methods := service.Methods()
	require.Len(t, legacyFleetServiceMethods, 37, "snapshot must cover every pre-existing RPC")
	require.Len(t, fleetQueryServiceMethods, 3, "snapshot must cover every fleet query RPC")
	require.GreaterOrEqual(t, methods.Len(), len(legacyFleetServiceMethods)+len(fleetQueryServiceMethods))
	for i, wantMethod := range legacyFleetServiceMethods {
		assertFleetMethodDescriptor(t, methods.Get(i), wantMethod)
	}
	for i, wantMethod := range fleetQueryServiceMethods {
		methodIndex := len(legacyFleetServiceMethods) + i
		assertFleetMethodDescriptor(t, methods.Get(methodIndex), wantMethod)
	}
}

type fleetMethodDescriptorContract struct {
	name            string
	input           protoreflect.FullName
	output          protoreflect.FullName
	clientStreaming bool
	serverStreaming bool
}

func assertFleetMethodDescriptor(t *testing.T, method protoreflect.MethodDescriptor, want fleetMethodDescriptorContract) {
	t.Helper()
	require.Equal(t, protoreflect.Name(want.name), method.Name())
	require.Equalf(t, want.input, method.Input().FullName(), "RPC %s input changed", want.name)
	require.Equalf(t, want.output, method.Output().FullName(), "RPC %s output changed", want.name)
	require.Equalf(t, want.clientStreaming, method.IsStreamingClient(), "RPC %s client streaming changed", want.name)
	require.Equalf(t, want.serverStreaming, method.IsStreamingServer(), "RPC %s server streaming changed", want.name)
}

var fleetQueryServiceMethods = []fleetMethodDescriptorContract{
	{name: "QueryApplications", input: "paprika.v1.QueryApplicationsRequest", output: "paprika.v1.QueryApplicationsResponse"},
	{name: "QueryFleetMap", input: "paprika.v1.QueryFleetMapRequest", output: "paprika.v1.QueryFleetMapResponse"},
	{name: "QueryFleetMatrix", input: "paprika.v1.QueryFleetMatrixRequest", output: "paprika.v1.QueryFleetMatrixResponse"},
}

var legacyFleetServiceMethods = []fleetMethodDescriptorContract{
	{name: "ListPipelines", input: "paprika.v1.ListPipelinesRequest", output: "paprika.v1.ListPipelinesResponse"},
	{name: "ListReleases", input: "paprika.v1.ListReleasesRequest", output: "paprika.v1.ListReleasesResponse"},
	{name: "ListStages", input: "paprika.v1.ListStagesRequest", output: "paprika.v1.ListStagesResponse"},
	{name: "ListApplications", input: "paprika.v1.ListApplicationsRequest", output: "paprika.v1.ListApplicationsResponse"},
	{name: "ListPolicies", input: "paprika.v1.ListPoliciesRequest", output: "paprika.v1.ListPoliciesResponse"},
	{name: "ListApplicationSets", input: "paprika.v1.ListApplicationSetsRequest", output: "paprika.v1.ListApplicationSetsResponse"},
	{name: "GetApplicationSet", input: "paprika.v1.GetApplicationSetRequest", output: "paprika.v1.GetApplicationSetResponse"},
	{name: "ListNotificationConfigs", input: "paprika.v1.ListNotificationConfigsRequest", output: "paprika.v1.ListNotificationConfigsResponse"},
	{name: "GetApplication", input: "paprika.v1.GetApplicationRequest", output: "paprika.v1.GetApplicationResponse"},
	{name: "SyncApplication", input: "paprika.v1.SyncApplicationRequest", output: "paprika.v1.SyncApplicationResponse"},
	{name: "ApproveGate", input: "paprika.v1.ApproveGateRequest", output: "paprika.v1.ApproveGateResponse"},
	{name: "ListGateStatus", input: "paprika.v1.ListGateStatusRequest", output: "paprika.v1.ListGateStatusResponse"},
	{name: "RejectGate", input: "paprika.v1.RejectGateRequest", output: "paprika.v1.RejectGateResponse"},
	{name: "ResolveSource", input: "paprika.v1.ResolveSourceRequest", output: "paprika.v1.ResolveSourceResponse"},
	{name: "Render", input: "paprika.v1.RenderRequest", output: "paprika.v1.RenderResponse"},
	{name: "ApplyBundle", input: "paprika.v1.ApplyBundleRequest", output: "paprika.v1.ApplyBundleResponse"},
	{name: "RollbackRelease", input: "paprika.v1.RollbackReleaseRequest", output: "paprika.v1.RollbackReleaseResponse"},
	{name: "ListRollouts", input: "paprika.v1.ListRolloutsRequest", output: "paprika.v1.ListRolloutsResponse"},
	{name: "GetRollout", input: "paprika.v1.GetRolloutRequest", output: "paprika.v1.GetRolloutResponse"},
	{name: "PromoteRollout", input: "paprika.v1.PromoteRolloutRequest", output: "paprika.v1.PromoteRolloutResponse"},
	{name: "AbortRollout", input: "paprika.v1.AbortRolloutRequest", output: "paprika.v1.AbortRolloutResponse"},
	{name: "ListAnalysisRuns", input: "paprika.v1.ListAnalysisRunsRequest", output: "paprika.v1.ListAnalysisRunsResponse"},
	{name: "GetAnalysisRun", input: "paprika.v1.GetAnalysisRunRequest", output: "paprika.v1.GetAnalysisRunResponse"},
	{name: "GetPipeline", input: "paprika.v1.GetPipelineRequest", output: "paprika.v1.GetPipelineResponse"},
	{name: "GetArtifact", input: "paprika.v1.GetArtifactRequest", output: "paprika.v1.GetArtifactResponse"},
	{name: "ListArtifacts", input: "paprika.v1.ListArtifactsRequest", output: "paprika.v1.ListArtifactsResponse"},
	{name: "RetryStep", input: "paprika.v1.RetryStepRequest", output: "paprika.v1.RetryStepResponse"},
	{name: "SkipStep", input: "paprika.v1.SkipStepRequest", output: "paprika.v1.SkipStepResponse"},
	{name: "CancelPipeline", input: "paprika.v1.CancelPipelineRequest", output: "paprika.v1.CancelPipelineResponse"},
	{name: "GetStepLogs", input: "paprika.v1.GetStepLogsRequest", output: "paprika.v1.GetStepLogsResponse"},
	{name: "GetResource", input: "paprika.v1.GetResourceRequest", output: "paprika.v1.GetResourceResponse"},
	{name: "GetResourceTree", input: "paprika.v1.GetResourceTreeRequest", output: "paprika.v1.GetResourceTreeResponse"},
	{name: "GetResourceLogs", input: "paprika.v1.GetResourceLogsRequest", output: "paprika.v1.GetResourceLogsResponse"},
	{name: "GetResourceTreeDetailed", input: "paprika.v1.GetResourceTreeDetailedRequest", output: "paprika.v1.GetResourceTreeDetailedResponse"},
	{
		name: "StreamResourceLogs", input: "paprika.v1.StreamResourceLogsRequest", output: "paprika.v1.LogChunk",
		serverStreaming: true,
	},
	{name: "Investigate", input: "paprika.v1.InvestigateRequest", output: "paprika.v1.InvestigateResponse"},
	{name: "ListInvestigatorPlugins", input: "paprika.v1.ListInvestigatorPluginsRequest", output: "paprika.v1.ListInvestigatorPluginsResponse"},
}

var legacyFleetMessageDescriptorHashes = map[string]string{
	"Step":                            "49817fbb112b1debde50a727a793330a3caa027c09cd1cdbdbe046e7f4556db2",
	"StepStatus":                      "54185b2f88d6030029335d9469e437187f023f20783cae4d1dc9a992d338efb4",
	"ArtifactRef":                     "28b808907d5ca3b9bed528f73a8583f36aef46f1b03cbf0031ca0b44a3c2b726",
	"ChartRef":                        "c07ea5dcbde8e636a41cda08e88ec56dd60026cecc6a61f15be8084e814991a3",
	"InlineSource":                    "cb5ce5b8e73cac78518781d5059fabc2ee5f795f1af75c760158676375f0bea8",
	"OCISource":                       "98eca7520c78796a5808cfa20f909543b9e0d53cb31600983c2180be458c2ab1",
	"ApplicationSource":               "5cb5a9b512a5fd690d4a2686fee3acd49e15531650463b026b7c39ad748dacc0",
	"ApplicationStage":                "2eb853f73cdd240cff83e2af8b55d33332e5df966b8f5ce6caeb190b3f3208bd",
	"HTTPProbe":                       "88aa6ae5cb999ef1e39c9195d80b9a34c40934b2e6aa73e21297ab8808f282d6",
	"HealthCheck":                     "212e885604d6479d0cfbe9f93352d94e0d03f232de88e3bc46eb285ade43ff19",
	"HealthCheckResult":               "03cc50844fa021b7d29cd0f491dbfafd378e18b7e4607c38fce4df7208d79ae4",
	"ResourceSync":                    "27c03d6dfe07b123fc7b2249a5b0a311d9636c29c8425b46a71a941bd815063f",
	"ResourceHealth":                  "8538b3b3fb94ddf0a3adf21f90824b9382dd738ac86927b95517104b1d37fe45",
	"GateStatus":                      "7029c6f25f2a5571fdae5b47047e0638a2277cfddcfa7aef55c29a2b3743c1d5",
	"Condition":                       "5153d114d3fcee89260789a7c15f51cc974707f941dda5fa0a53906a3c1884eb",
	"AnalysisResult":                  "36bf3e50d081bbfd652ae8dcc12539d562659da94765dec980e39f0c5998c5a4",
	"AnalysisRunResult":               "c6579c4b88cd99359b7462942f50ee61676847ffd54314a3efac0c2ee822835d",
	"AnalysisRun":                     "6a84dcb7147ad7ba8d7763a395e2336e8a0e8b1f1a9b8ae32120ef930462a798",
	"Application":                     "13a1f6bfc96cc5c62fbbe52c017b69ed19ca4243d677fe85ac4f2cbe1d7eb7c6",
	"Pipeline":                        "0569d43ff198497537987d88afea6d8531b1cbf57d7f15fb8871d39590079ff2",
	"ManifestSource":                  "6fd2c813b5b4e5998fe5095419248a5bbfbb8c5d63b155e527264a3564f9b729",
	"PolicyResult":                    "cf37eb8bbc14a30b100d648b0276c2ca311f20b38090813773451e6431e2ee42",
	"Release":                         "033622240df24e656388bbfb0235a629d1825e3fe3d5e393a6849501649390d2",
	"Promotion":                       "75883e8659c4e5daa70dfcae41fee002e7c745ccfd19d2223a77b1fb47a7b3ae",
	"HookStatus":                      "95533840b0dc917d25878d4a863fb8adc70ae880a7516534581340b1910d5d4d",
	"Stage":                           "491a73905bc8d2c864a5c8b72c4ebeb76cd927fcdf55405f09c49bf481db74ff",
	"TrafficRouter":                   "285aaf969e8f328872f32622d0ddfe618511269d51702ec8145c6eb273d7dd96",
	"IstioRouterConfig":               "8897f3564c8e560430072603a866313fea6511b5a5cdfb8096189ce89825b8e0",
	"GatewayAPIRouterConfig":          "e6246ee9360ce144341be06611b44ccd6989197eb4e6d3e7866e17b4c1fc30d9",
	"RolloutStep":                     "a5a2864b238d3b2fc74493f212d6bd9794dc187c7bf77ece7be39a5c7fe43d78",
	"RolloutAnalysisCheck":            "1cf2ad10d8b7106eec920d82e13fb4442b46922f9505c77ed4b7b36153369c79",
	"RolloutABRoute":                  "cf654c36ce9821a02249dd46223ca99ca5d5669bc3c9e9e36e1e5c16bfb02f5b",
	"ListPipelinesRequest":            "1bbca9f24c2f250c576d3f45ac2e6ab22c6ac2d3eb49340b41ab61e043af59dd",
	"ListPipelinesResponse":           "b213a20ce972ea4e9e9069b3eefc32681484e6f7620e2b88b9f1e48425fb6221",
	"ListReleasesRequest":             "ba7a7d5e64ab2825a4ca35d4a4e2a6232d8ad48a83d133822a72a4f4feb06440",
	"ListReleasesResponse":            "b2c3cd47a995002babdcdec0af1f27d7cca34191af12876dc945d232db8e7d95",
	"ListStagesRequest":               "a09d401321c8d58d0e858acbf6ddd3d1434873883da30d2cce3f5877e388ddb6",
	"ListStagesResponse":              "0948ec18ca5408a02a70f7c8404f2f2df9a74cd88a5343d122c4187927b8b048",
	"ListApplicationsRequest":         "6777f3957c84fb7476626118d1d06d8db838bd34ddc9682d4193ba7672b9446f",
	"ListApplicationsResponse":        "94916fcab16612e37c458708917bbe68404f1c46e6f87b0087693607c1d0a9a6",
	"ListPoliciesRequest":             "f3defaac024dedf03bac434a716ff1208b9a9bc348ecfbbe76df3e54a0b0e008",
	"ListPoliciesResponse":            "06006665163148e35ba027312c6c4923a36641365bd8c13ba1ba41d7b7fb7158",
	"Policy":                          "1db15bbec53108466837281c61cddb1e9b15a6e9d4ee53461cc3d83626842ab4",
	"GetApplicationRequest":           "967ec3e79b1d2529aa06658ec8e9628134ca78ccc7afe5fd8f3a362b463ab4af",
	"GetApplicationResponse":          "60930e4dbd755feb6a2a0a0450eef27ddd1ad5119fef5a52e58818ed82426d01",
	"ApplicationSet":                  "df3e067bbb94d210c30d77fb4b26799ef5c192469f170519179442c9db411b4c",
	"ListApplicationSetsRequest":      "dbf97ea26f0e3e58409b9ba91a2f6f7b0389f128246400568826ce6d5b6219a6",
	"ListApplicationSetsResponse":     "655f2c0beff03f930cb680054469a778a3426c01f73db19fcb1e8ede929cbe4c",
	"GetApplicationSetRequest":        "9e4ed4ad447d7854aff637d79b3373f053d95c00dddde1d3969da8bb658fe743",
	"GetApplicationSetResponse":       "5355c98a912a994a2d2ac2c42c0167e40bad647c866a36a1623fdbb34e5e0746",
	"SyncApplicationRequest":          "93d29208e403d5cd17caa1d5e19db1e85fe0416718207b3cceb452fc7889ec10",
	"SyncApplicationResponse":         "fb137db2775fd3defb0a60f28a4ac360337a6ee69fc4e44c4c3b07606d2e371f",
	"NotificationTrigger":             "e4a54552c3abbb5f7e089ba5a344a1a8bcd25d68fe1727d1407e7680d3a2e5bc",
	"NotificationDestination":         "daad09f5890d61c8b7e6c5e943d7afaa82003b7994634f73ffbb2d77232f74f4",
	"SMTPConfig":                      "94d90dba9eb5b7102d68164476978f45224c9c6f0d3c17d3d29f25036f82558c",
	"NotificationRateLimit":           "417f34852b201e5742f533c5fda3c86c7782551755ea59910b04ef57644fe69f",
	"NotificationConfig":              "b2d1c0bd2bbf578ae6ee73e12a7f8973adf61c212b203a12f64c0e8cc8432bbd",
	"ListNotificationConfigsRequest":  "86b2a80c47420b680c7ec3fdf990a15593360542f31b2a86540949723c56eb91",
	"ListNotificationConfigsResponse": "74016d2dc5a73bdcc9ad98eb6feca503bf6a428eacf600968e25391e30116d56",
	"ApproveGateRequest":              "59d06579d04e65f1b43329a1fa74df9e04ff8e60ed2d2827741cbc987fb86629",
	"ApproveGateResponse":             "9e7876cc69cb0243220179bcffb5e2fe04a927a3978d17071dc8cffe623850ba",
	"ListGateStatusRequest":           "3778f22f8deca2f17a2023fc6747845158a14bb17aceea1df57e5c960618c28b",
	"ListGateStatusResponse":          "59abc7372a8f4d37314fe66f36a973987d08916a9eba47b8682815b2bfdc1415",
	"RejectGateRequest":               "2e98547c1ea304e6605fb7c2fceae5c7e6f7c694028ae314794380f9af38dfa6",
	"RejectGateResponse":              "dd6a08e7151dc9265c27fc6937d79a90e4833e55e8087266deebd5ac03a22b7b",
	"ResolveSourceRequest":            "2ea16efdd045c66514c71bccb299c5366d3575886d7bcde7f5d6d98e1d049531",
	"ResolveSourceResponse":           "6b86ab1fb26a7e25921da9887e9206584865b62ba66a8ba2e0a3f9ea18aea435",
	"RenderRequest":                   "83dc37a7fa43d1c8a2cfcbaaf8d7dfdaf1de300a4c1d1e77d0b03ed0a39cab95",
	"RenderResponse":                  "f0cc0a73b785d7e71f9381985370bddd62f2cfa54494210afd23e25c33341885",
	"ApplyBundleRequest":              "4dcd92a51bd86f237829297611dc71a7d8f0bee3b78279149aad371ca4e17ec4",
	"ApplyBundleResponse":             "d05dae6326bce57c73bffca6358f78653c5516232b939257ba0977710aec58b9",
	"RollbackReleaseRequest":          "b0ff759e13b412a625f1a3886c7cba1157f710492534d2ac77d0a4f90d233f99",
	"RollbackReleaseResponse":         "6866343dba4cef4f9252580de4ed78292cb6cb1f511cd6ff76dc4768b5d43f5e",
	"Rollout":                         "7b8811339a21e5e5597fdac3543f7aed9a1c909ba0d03b32c00b23a140d418c8",
	"ListRolloutsRequest":             "527fb50637aabc20a28d67c3f0cd078cfca7b9e8e62e05364539f61292e676a3",
	"ListRolloutsResponse":            "75b1c1fea1ecae6d4f6c62b127bf516a62d9a9d6e4b27a886af0f9deb1dc2234",
	"GetRolloutRequest":               "b0a1d28ad919bc73e11dea6f0b5bfab4a0cba6d1856a515220a8ba24877af1cf",
	"GetRolloutResponse":              "7bd5dfb4cf74e8ddf58003329b5f6b1ad64627cef42533622107fa2deff50cee",
	"PromoteRolloutRequest":           "a454e7452f2f251123b22d5a8b79430881ad0e923e41cdee8155cf9b3e1e26a4",
	"PromoteRolloutResponse":          "0a02c209f66a780956ca791bd6f2db1e761521f85b27f09fd7ef9759fdc3d3af",
	"AbortRolloutRequest":             "9a6a69f1dc335f61a6289b7eb1cb125ba6472772bdfb277600abac8358218b7d",
	"AbortRolloutResponse":            "918432553bfcd3005d4aa6d90b1ebb48928e670b06a8ace022a42ca1a1305099",
	"ListAnalysisRunsRequest":         "8be06e4e923a445dbd5b64dce80a4ed5b6e43949951fbb9a86d5485780042151",
	"ListAnalysisRunsResponse":        "d385d12cc76d52214ea6215e6c6118514c1fcb63d4a5f1d4be9ffd0c2885a54d",
	"GetAnalysisRunRequest":           "5be9cc31021e639bb4e8d42c62c34de59d0b031109dc97193b9c3418c00b9f11",
	"GetAnalysisRunResponse":          "5bc1653dabb102172b91f22fa9ea2504a075835a53445363f5fa076d9afcc16f",
	"GetPipelineRequest":              "78aeaf4724dc3c33358415a16366fed84c778a31196f3e3df72b09e174c27de5",
	"GetPipelineResponse":             "352f070e6df1cb272589165f52d630b1a24f80986aaa29b6bb746e9de5ca8546",
	"GetArtifactRequest":              "6effbb5df7594dbe6fb77a8f282842c6457c76241a780f8c8dd3c0ec03471ba9",
	"GetArtifactResponse":             "c38cc153e950dc559a1e959d8db1a1f49dbdceca20993ade7ddb4b2177603a07",
	"ListArtifactsRequest":            "4b6a4626ca2b2e7b92f74a52ed1835de35f51424b97c3b0f871138aeadd74b48",
	"ListArtifactsResponse":           "90188a070b6e7b84f0b507c4296ea1a3e0f8eef782521ae63db592fcf1d2feea",
	"RetryStepRequest":                "9af71b29255df2d4f3d3a52bf8e8525e6085b28429c56d545252018cefae1f87",
	"RetryStepResponse":               "1283ea0e3959e1a0f6f4dfd4eb0956c719d15b555944b2a28148c83dc5746f65",
	"SkipStepRequest":                 "1bac64ce0458c73aa04eb2011b98de5f1d2929bfbb16771f3f3603416ead1afe",
	"SkipStepResponse":                "82d38e8d5bc38e324768febb1b616643d909c5261c8e34cadb5a91cffde05e1d",
	"CancelPipelineRequest":           "d542f7a5aac0aa5d0c3b7b344206841bdba8e4f4055cf8d3d16705d4bb53bed7",
	"CancelPipelineResponse":          "bc9e7fba404111e38727dcc659c339521749ef9048898a7a60335c4877cdb06c",
	"GetStepLogsRequest":              "2ae0d44a6ea096bb706141309b3303995a10310ba68fc2d973fbf3a54a740fd1",
	"GetStepLogsResponse":             "c005ce589ab444c18a168ad54f1d6bd2dcc69cfc76bfbab114719edbab810848",
	"GetResourceRequest":              "ac3a01c370ce1b4b67375394b1cf120b8c001606be3bb15093ac6dd1d0adf738",
	"KubernetesEvent":                 "b02e00a72be25e5b3916dd7b2f966cedc0a03e899161f549494e0637703d8f3a",
	"GetResourceResponse":             "7b58be684ababb3a76bc59325f3086ea04c48f361088eaa41a8ee9249fa1a902",
	"GetResourceTreeRequest":          "dba087c15fd9a2337180fcfb2215d6f35f274cd4ae4d6ecf973985e02dc073e2",
	"ResourceNode":                    "948bf15780b08e98609771fc1a48743ec1300c4e3fdeb58b12ec7ecc7a732099",
	"GetResourceTreeResponse":         "5262612a5c99bfff9c154487d543881d456fb8d78bbbec59b7bd53980de6479e",
	"GetResourceLogsRequest":          "e7e80c16be403d1d7da0df942f63f6618fde024596c6f946e4865295d7a60f1c",
	"GetResourceLogsResponse":         "424ce36da2beefda271623a0c6ef66f231789069deaa5a53bf88188ad362f707",
	"GetResourceTreeDetailedRequest":  "a8b5c4e568e25a9e64600fddd7aa65b70597fb3197e5fb7b38b64bbc03152db7",
	"ResourceTreeNode":                "1b64c16aeda6386f9019ad4461799cde595d53af00054ecc4135b626be31bf01",
	"GetResourceTreeDetailedResponse": "a1808619ab9b2c28e5d660425b71afae282da62656e63f1ca1cf70e4aae36d62",
	"InvestigateRequest":              "20d6204f8c5c56dc68551f42df4596e6965286de1a67ca6b364fd08b8646307f",
	"FindingEvidence":                 "ded8c822dbb4e70333d20d320ad3abd081198bfb685200735165a5d4cd992e5c",
	"InvestigationFinding":            "9aa8f6deb5fa4b7c3a2c435a40951c91fa52530a8ec1affb9cd48a7c039787c8",
	"InvestigateResponse":             "8b6ff78e6e96b95be44a58339d52f36bad0fb030e6c7edc21f886943d5a7d473",
	"ListInvestigatorPluginsRequest":  "d2424cac20f513800c33b75065fbdf1e9439b9e55868723b062201a49672e1ed",
	"PluginInfo":                      "bc38a78ab29cbcf5aecb3219e125ac0f0c9e1802e95738884500c341513dba80",
	"ListInvestigatorPluginsResponse": "8e5dcaaa105879f6eb15b64de764c50553bd271dbc736f94d601313eaed1463c",
	"StreamResourceLogsRequest":       "9f63f1443d5c914093e48a6f1d2cc5865baee4e57d48d10c28788ca16bdb50d3",
	"LogChunk":                        "12fe0532cd57f589fcbc266a784bf81d7e1847969e59f9a6059536af782a6703",
}

// TestConsoleDescriptor is TestFleetDescriptor for the console redesign surface
// added in Phase 0 (design docs/superpowers/specs/console-redesign/01-backend-design.md
// section 2): the 19 enums, the 70 messages and the 19 RPCs the console is
// being written against. It is a guardrail of the same kind — the tables below
// are the contract, so a field number reused, a kind widened, an enum member
// renumbered or an RPC reordered fails here rather than at a client that
// silently decodes the wrong field.
func TestConsoleDescriptor(t *testing.T) {
	file := paprikav1.File_paprika_v1_api_proto

	require.Len(t, consoleEnumValues, 19, "snapshot must cover every console enum")
	for enumName, wantValues := range consoleEnumValues {
		enum := file.Enums().ByName(protoreflect.Name(enumName))
		require.NotNilf(t, enum, "missing enum %s", enumName)
		require.Equalf(t, wantValues, enumValueNumbers(enum), "enum %s changed", enumName)
	}

	require.Len(t, consoleMessageDescriptorContracts, 93, "snapshot must cover every console message")
	assertMessageDescriptorContracts(t, file.Messages(), consoleMessageDescriptorContracts)

	service := file.Services().ByName("PaprikaService")
	require.NotNil(t, service)
	require.Len(t, consoleServiceMethods, 79, "snapshot must cover every console RPC")

	// The console RPCs are appended after GetSystemStatus, which is itself
	// appended after the fleet query RPCs. Asserting by index, and asserting the
	// total, is what makes an inserted or reordered RPC — a wire-breaking change
	// for every generated client — fail here instead of in the field.
	const systemStatusMethodCount = 1
	firstConsoleMethod := len(legacyFleetServiceMethods) + len(fleetQueryServiceMethods) + systemStatusMethodCount
	require.Equal(t, firstConsoleMethod+len(consoleServiceMethods), service.Methods().Len(),
		"console RPCs must be appended, never inserted")
	for i, wantMethod := range consoleServiceMethods {
		method := service.Methods().Get(firstConsoleMethod + i)
		require.NotNilf(t, method, "missing RPC %s", wantMethod.name)
		assertFleetMethodDescriptor(t, method, wantMethod)
	}
}

func enumValueNumbers(enum protoreflect.EnumDescriptor) map[string]int32 {
	values := make(map[string]int32, enum.Values().Len())
	for i := 0; i < enum.Values().Len(); i++ {
		value := enum.Values().Get(i)
		values[string(value.Name())] = int32(value.Number())
	}
	return values
}

var consoleServiceMethods = []fleetMethodDescriptorContract{
	{name: "GetDataSources", input: "paprika.v1.GetDataSourcesRequest", output: "paprika.v1.GetDataSourcesResponse"},
	{name: "ListClusters", input: "paprika.v1.ListClustersRequest", output: "paprika.v1.ListClustersResponse"},
	{name: "GetCluster", input: "paprika.v1.GetClusterRequest", output: "paprika.v1.GetClusterResponse"},
	{name: "QueryApplicationSignals", input: "paprika.v1.QueryApplicationSignalsRequest", output: "paprika.v1.QueryApplicationSignalsResponse"},
	{name: "QueryCost", input: "paprika.v1.QueryCostRequest", output: "paprika.v1.QueryCostResponse"},
	{name: "ListSourceEvents", input: "paprika.v1.ListSourceEventsRequest", output: "paprika.v1.ListSourceEventsResponse"},
	{name: "ListRolloutHistory", input: "paprika.v1.ListRolloutHistoryRequest", output: "paprika.v1.ListRolloutHistoryResponse"},
	{name: "ListPipelineRuns", input: "paprika.v1.ListPipelineRunsRequest", output: "paprika.v1.ListPipelineRunsResponse"},
	{name: "GetPipelineRun", input: "paprika.v1.GetPipelineRunRequest", output: "paprika.v1.GetPipelineRunResponse"},
	{name: "GetRevisionInfo", input: "paprika.v1.GetRevisionInfoRequest", output: "paprika.v1.GetRevisionInfoResponse"},
	{name: "GetApplicationOwnership", input: "paprika.v1.GetApplicationOwnershipRequest", output: "paprika.v1.GetApplicationOwnershipResponse"},
	{name: "ListDriftDetails", input: "paprika.v1.ListDriftDetailsRequest", output: "paprika.v1.ListDriftDetailsResponse"},
	{name: "GetApplicationLifecycle", input: "paprika.v1.GetApplicationLifecycleRequest", output: "paprika.v1.GetApplicationLifecycleResponse"},
	{name: "GetRolloutHold", input: "paprika.v1.GetRolloutHoldRequest", output: "paprika.v1.GetRolloutHoldResponse"},
	{name: "HoldRollout", input: "paprika.v1.HoldRolloutRequest", output: "paprika.v1.HoldRolloutResponse"},
	{name: "ResumeRollout", input: "paprika.v1.ResumeRolloutRequest", output: "paprika.v1.ResumeRolloutResponse"},
	{name: "IgnoreDriftedField", input: "paprika.v1.IgnoreDriftedFieldRequest", output: "paprika.v1.IgnoreDriftedFieldResponse"},
	{name: "ApplyResourcePatch", input: "paprika.v1.ApplyResourcePatchRequest", output: "paprika.v1.ApplyResourcePatchResponse"},
	{name: "SyncResources", input: "paprika.v1.SyncResourcesRequest", output: "paprika.v1.SyncResourcesResponse"},
	{name: "ListObservabilityProviders", input: "paprika.v1.ListObservabilityProvidersRequest", output: "paprika.v1.ListObservabilityProvidersResponse"},
	{name: "GetObservabilityUsage", input: "paprika.v1.GetObservabilityUsageRequest", output: "paprika.v1.GetObservabilityUsageResponse"},
	{name: "ListObservabilityProviderTypes", input: "paprika.v1.ListObservabilityProviderTypesRequest", output: "paprika.v1.ListObservabilityProviderTypesResponse"},
	{name: "GetObservabilityProviderType", input: "paprika.v1.GetObservabilityProviderTypeRequest", output: "paprika.v1.GetObservabilityProviderTypeResponse"},
	{name: "ValidateObservabilityProvider", input: "paprika.v1.ValidateObservabilityProviderRequest", output: "paprika.v1.ValidateObservabilityProviderResponse"},
	{name: "CreateObservabilityProvider", input: "paprika.v1.CreateObservabilityProviderRequest", output: "paprika.v1.CreateObservabilityProviderResponse"},
	{name: "GetSystemHealth", input: "paprika.v1.GetSystemHealthRequest", output: "paprika.v1.GetSystemHealthResponse"},
	{name: "ListWorkloads", input: "paprika.v1.ListWorkloadsRequest", output: "paprika.v1.ListWorkloadsResponse"},
	{name: "GetWorkload", input: "paprika.v1.GetWorkloadRequest", output: "paprika.v1.GetWorkloadResponse"},
	{name: "CreateWorkload", input: "paprika.v1.CreateWorkloadRequest", output: "paprika.v1.CreateWorkloadResponse"},
	{name: "CreateWorkloadRun", input: "paprika.v1.CreateWorkloadRunRequest", output: "paprika.v1.CreateWorkloadRunResponse"},
	{name: "TerminateWorkload", input: "paprika.v1.TerminateWorkloadRequest", output: "paprika.v1.TerminateWorkloadResponse"},
	{name: "ListCompute", input: "paprika.v1.ListComputeRequest", output: "paprika.v1.ListComputeResponse"},
	{name: "GetComputePod", input: "paprika.v1.GetComputePodRequest", output: "paprika.v1.GetComputePodResponse"},
	{name: "GetApplicationSyncWindows", input: "paprika.v1.GetApplicationSyncWindowsRequest", output: "paprika.v1.GetApplicationSyncWindowsResponse"},
	{name: "GetPipelineRetryPreview", input: "paprika.v1.GetPipelineRetryPreviewRequest", output: "paprika.v1.GetPipelineRetryPreviewResponse"},
	{name: "GetReleaseRollbackPlan", input: "paprika.v1.GetReleaseRollbackPlanRequest", output: "paprika.v1.GetReleaseRollbackPlanResponse"},
	{name: "GetApplicationPromotion", input: "paprika.v1.GetApplicationPromotionRequest", output: "paprika.v1.GetApplicationPromotionResponse"},
	{name: "ApproveApplicationPromotion", input: "paprika.v1.ApproveApplicationPromotionRequest", output: "paprika.v1.ApproveApplicationPromotionResponse"},
	{name: "RetryApplicationPromotionVerification", input: "paprika.v1.RetryApplicationPromotionVerificationRequest", output: "paprika.v1.RetryApplicationPromotionVerificationResponse"},
	{name: "GetFleetDriftReview", input: "paprika.v1.GetFleetDriftReviewRequest", output: "paprika.v1.GetFleetDriftReviewResponse"},
	{name: "GetRolloutDecisionEvidence", input: "paprika.v1.GetRolloutDecisionEvidenceRequest", output: "paprika.v1.GetRolloutDecisionEvidenceResponse"},
	{name: "GetDeploymentPreflight", input: "paprika.v1.GetDeploymentPreflightRequest", output: "paprika.v1.GetDeploymentPreflightResponse"},
	{name: "GetArtifactComposer", input: "paprika.v1.GetArtifactComposerRequest", output: "paprika.v1.GetArtifactComposerResponse"},
	{name: "ReviewArtifactPublication", input: "paprika.v1.ReviewArtifactPublicationRequest", output: "paprika.v1.ReviewArtifactPublicationResponse"},
	{name: "PublishVersionedArtifact", input: "paprika.v1.PublishVersionedArtifactRequest", output: "paprika.v1.PublishVersionedArtifactResponse"},
	{name: "GetDeploymentExecutionJournal", input: "paprika.v1.GetDeploymentExecutionJournalRequest", output: "paprika.v1.GetDeploymentExecutionJournalResponse"},
	{name: "ListReleaseTrainPlans", input: "paprika.v1.ListReleaseTrainPlansRequest", output: "paprika.v1.ListReleaseTrainPlansResponse"},
	{name: "GetReleaseTrainPlan", input: "paprika.v1.GetReleaseTrainPlanRequest", output: "paprika.v1.GetReleaseTrainPlanResponse"},
	{name: "ReviewReleaseTrainPlan", input: "paprika.v1.ReviewReleaseTrainPlanRequest", output: "paprika.v1.ReviewReleaseTrainPlanResponse"},
	{name: "SaveReleaseTrainPlan", input: "paprika.v1.SaveReleaseTrainPlanRequest", output: "paprika.v1.SaveReleaseTrainPlanResponse"},
	{name: "ListRunbookChecklists", input: "paprika.v1.ListRunbookChecklistsRequest", output: "paprika.v1.ListRunbookChecklistsResponse"},
	{name: "GetRunbookChecklist", input: "paprika.v1.GetRunbookChecklistRequest", output: "paprika.v1.GetRunbookChecklistResponse"},
	{name: "SaveRunbookChecklist", input: "paprika.v1.SaveRunbookChecklistRequest", output: "paprika.v1.SaveRunbookChecklistResponse"},
	{name: "RunChecklistDiagnosticRead", input: "paprika.v1.RunChecklistDiagnosticReadRequest", output: "paprika.v1.RunChecklistDiagnosticReadResponse"},
	{name: "GetClusterCapacityScenarios", input: "paprika.v1.GetClusterCapacityScenariosRequest", output: "paprika.v1.GetClusterCapacityScenariosResponse"},
	{name: "ListInvestigationCasebooks", input: "paprika.v1.ListInvestigationCasebooksRequest", output: "paprika.v1.ListInvestigationCasebooksResponse"},
	{name: "GetInvestigationCasebook", input: "paprika.v1.GetInvestigationCasebookRequest", output: "paprika.v1.GetInvestigationCasebookResponse"},
	{name: "CreateInvestigationCasebook", input: "paprika.v1.CreateInvestigationCasebookRequest", output: "paprika.v1.CreateInvestigationCasebookResponse"},
	{name: "SaveInvestigationCasebookNotes", input: "paprika.v1.SaveInvestigationCasebookNotesRequest", output: "paprika.v1.SaveInvestigationCasebookNotesResponse"},
	{name: "CompareCasebookWithCurrent", input: "paprika.v1.CompareCasebookWithCurrentRequest", output: "paprika.v1.CompareCasebookWithCurrentResponse"},
	{name: "GetIncidentReplay", input: "paprika.v1.GetIncidentReplayRequest", output: "paprika.v1.GetIncidentReplayResponse"},
	{name: "ListWorkflowActions", input: "paprika.v1.ListWorkflowActionsRequest", output: "paprika.v1.ListWorkflowActionsResponse"},
	{name: "GetWorkflowAction", input: "paprika.v1.GetWorkflowActionRequest", output: "paprika.v1.GetWorkflowActionResponse"},
	{name: "SaveWorkflowActionDraft", input: "paprika.v1.SaveWorkflowActionDraftRequest", output: "paprika.v1.SaveWorkflowActionDraftResponse"},
	{name: "PublishWorkflowActionVersion", input: "paprika.v1.PublishWorkflowActionVersionRequest", output: "paprika.v1.PublishWorkflowActionVersionResponse"},
	{name: "TestWorkflowActionFixture", input: "paprika.v1.TestWorkflowActionFixtureRequest", output: "paprika.v1.TestWorkflowActionFixtureResponse"},
	{name: "ListWorkflowRuns", input: "paprika.v1.ListWorkflowRunsRequest", output: "paprika.v1.ListWorkflowRunsResponse"},
	{name: "GetWorkflowRun", input: "paprika.v1.GetWorkflowRunRequest", output: "paprika.v1.GetWorkflowRunResponse"},
	{name: "CreateWorkflowRun", input: "paprika.v1.CreateWorkflowRunRequest", output: "paprika.v1.CreateWorkflowRunResponse"},
	{name: "HoldWorkflowRun", input: "paprika.v1.HoldWorkflowRunRequest", output: "paprika.v1.HoldWorkflowRunResponse"},
	{name: "ResumeWorkflowRun", input: "paprika.v1.ResumeWorkflowRunRequest", output: "paprika.v1.ResumeWorkflowRunResponse"},
	{name: "ResumeWorkflowWait", input: "paprika.v1.ResumeWorkflowWaitRequest", output: "paprika.v1.ResumeWorkflowWaitResponse"},
	{name: "CancelWorkflowRun", input: "paprika.v1.CancelWorkflowRunRequest", output: "paprika.v1.CancelWorkflowRunResponse"},
	{name: "StreamPipelineEvents", input: "paprika.v1.StreamPipelineEventsRequest", output: "paprika.v1.PipelineEvent", serverStreaming: true},
	{name: "ValidatePipelineYAML", input: "paprika.v1.ValidatePipelineYAMLRequest", output: "paprika.v1.ValidatePipelineYAMLResponse"},
	{name: "ApplyPipelineYAML", input: "paprika.v1.ApplyPipelineYAMLRequest", output: "paprika.v1.ApplyPipelineYAMLResponse"},
	{name: "StreamFleetEvents", input: "paprika.v1.StreamFleetEventsRequest", output: "paprika.v1.FleetEvent", serverStreaming: true},
	{name: "GetMyAccess", input: "paprika.v1.GetMyAccessRequest", output: "paprika.v1.GetMyAccessResponse"},
	{name: "GetAccessReport", input: "paprika.v1.GetAccessReportRequest", output: "paprika.v1.GetAccessReportResponse"},
}

var consoleEnumValues = map[string]map[string]int32{
	"DataState": {
		"DATA_STATE_UNSPECIFIED":    0,
		"DATA_STATE_OK":             1,
		"DATA_STATE_NOT_CONFIGURED": 2,
		"DATA_STATE_NOT_AVAILABLE":  3,
		"DATA_STATE_STALE":          4,
		"DATA_STATE_ERROR":          5,
		"DATA_STATE_FORBIDDEN":      6,
	},
	"DataClass": {
		"DATA_CLASS_UNSPECIFIED":         0,
		"DATA_CLASS_CLUSTER_INVENTORY":   1,
		"DATA_CLASS_CLUSTER_CAPACITY":    2,
		"DATA_CLASS_APPLICATION_SIGNALS": 3,
		"DATA_CLASS_COST":                4,
		"DATA_CLASS_SOURCE_EVENTS":       5,
		"DATA_CLASS_ROLLOUT_HISTORY":     6,
		"DATA_CLASS_PIPELINE_RUNS":       7,
		"DATA_CLASS_COMMIT_METADATA":     8,
		"DATA_CLASS_OWNERSHIP":           9,
		"DATA_CLASS_DRIFT_DETAIL":        10,
		"DATA_CLASS_LIFECYCLE":           11,
	},
	"ResourceUnit": {
		"RESOURCE_UNIT_UNSPECIFIED": 0,
		"RESOURCE_UNIT_MILLICORES":  1,
		"RESOURCE_UNIT_BYTES":       2,
	},
	"ClusterMode": {
		"CLUSTER_MODE_UNSPECIFIED": 0,
		"CLUSTER_MODE_IN_CLUSTER":  1,
		"CLUSTER_MODE_DIRECT":      2,
		"CLUSTER_MODE_AGENT":       3,
	},
	"ClusterPhase": {
		"CLUSTER_PHASE_UNSPECIFIED": 0,
		"CLUSTER_PHASE_PENDING":     1,
		"CLUSTER_PHASE_HEALTHY":     2,
		"CLUSTER_PHASE_UNHEALTHY":   3,
		"CLUSTER_PHASE_DISABLED":    4,
	},
	"SignalKind": {
		"SIGNAL_KIND_UNSPECIFIED":  0,
		"SIGNAL_KIND_REQUEST_RATE": 1,
		"SIGNAL_KIND_ERROR_RATE":   2,
		"SIGNAL_KIND_LATENCY":      3,
		"SIGNAL_KIND_SATURATION":   4,
	},
	"SignalUnit": {
		"SIGNAL_UNIT_UNSPECIFIED":         0,
		"SIGNAL_UNIT_REQUESTS_PER_SECOND": 1,
		"SIGNAL_UNIT_RATIO":               2,
		"SIGNAL_UNIT_MILLISECONDS":        3,
		"SIGNAL_UNIT_PERCENT":             4,
	},
	"CostBasis": {
		"COST_BASIS_UNSPECIFIED":           0,
		"COST_BASIS_RATE_CARD_REQUESTED":   1,
		"COST_BASIS_RATE_CARD_ALLOCATABLE": 2,
		"COST_BASIS_BILLING":               3,
	},
	"SourceEventKind": {
		"SOURCE_EVENT_KIND_UNSPECIFIED":   0,
		"SOURCE_EVENT_KIND_GIT_PUSH":      1,
		"SOURCE_EVENT_KIND_GIT_TAG":       2,
		"SOURCE_EVENT_KIND_OCI_PUSH":      3,
		"SOURCE_EVENT_KIND_S3_OBJECT":     4,
		"SOURCE_EVENT_KIND_POLL_DETECTED": 5,
		"SOURCE_EVENT_KIND_MANUAL_SYNC":   6,
	},
	"SourceEventOutcome": {
		"SOURCE_EVENT_OUTCOME_UNSPECIFIED": 0,
		"SOURCE_EVENT_OUTCOME_ACCEPTED":    1,
		"SOURCE_EVENT_OUTCOME_NO_MATCH":    2,
		"SOURCE_EVENT_OUTCOME_REJECTED":    3,
		"SOURCE_EVENT_OUTCOME_FAILED":      4,
	},
	"RolloutOutcome": {
		"ROLLOUT_OUTCOME_UNSPECIFIED": 0,
		"ROLLOUT_OUTCOME_SUCCEEDED":   1,
		"ROLLOUT_OUTCOME_ABORTED":     2,
		"ROLLOUT_OUTCOME_FAILED":      3,
		"ROLLOUT_OUTCOME_ROLLED_BACK": 4,
		"ROLLOUT_OUTCOME_SUPERSEDED":  5,
	},
	"PipelineRunOutcome": {
		"PIPELINE_RUN_OUTCOME_UNSPECIFIED": 0,
		"PIPELINE_RUN_OUTCOME_SUCCEEDED":   1,
		"PIPELINE_RUN_OUTCOME_FAILED":      2,
		"PIPELINE_RUN_OUTCOME_CANCELLED":   3,
	},
	"ComputeBasis": {
		"COMPUTE_BASIS_UNSPECIFIED": 0,
		"COMPUTE_BASIS_REQUESTED":   1,
		"COMPUTE_BASIS_MEASURED":    2,
	},
	"OwnershipTier": {
		"OWNERSHIP_TIER_UNSPECIFIED": 0,
		"OWNERSHIP_TIER_1":           1,
		"OWNERSHIP_TIER_2":           2,
		"OWNERSHIP_TIER_3":           3,
		"OWNERSHIP_TIER_4":           4,
	},
	"DrilldownKind": {
		"DRILLDOWN_KIND_UNSPECIFIED": 0,
		"DRILLDOWN_KIND_DASHBOARD":   1,
		"DRILLDOWN_KIND_LOGS":        2,
		"DRILLDOWN_KIND_TRACES":      3,
		"DRILLDOWN_KIND_RUNBOOK":     4,
		"DRILLDOWN_KIND_COST":        5,
		"DRILLDOWN_KIND_REPOSITORY":  6,
		"DRILLDOWN_KIND_CUSTOM":      7,
	},
	"DriftReason": {
		"DRIFT_REASON_UNSPECIFIED":        0,
		"DRIFT_REASON_FIELD_CHANGED":      1,
		"DRIFT_REASON_RESOURCE_MISSING":   2,
		"DRIFT_REASON_RESOURCE_UNMANAGED": 3,
		"DRIFT_REASON_PRUNE_PENDING":      4,
		"DRIFT_REASON_IGNORED":            5,
	},
	"LifecyclePhase": {
		"LIFECYCLE_PHASE_UNSPECIFIED": 0,
		"LIFECYCLE_PHASE_SOURCE":      1,
		"LIFECYCLE_PHASE_BUILD":       2,
		"LIFECYCLE_PHASE_TEST":        3,
		"LIFECYCLE_PHASE_RENDER":      4,
		"LIFECYCLE_PHASE_DEPLOY":      5,
		"LIFECYCLE_PHASE_VERIFY":      6,
	},
	"LifecyclePhaseState": {
		"LIFECYCLE_PHASE_STATE_UNSPECIFIED":    0,
		"LIFECYCLE_PHASE_STATE_NOT_APPLICABLE": 1,
		"LIFECYCLE_PHASE_STATE_PENDING":        2,
		"LIFECYCLE_PHASE_STATE_RUNNING":        3,
		"LIFECYCLE_PHASE_STATE_BLOCKED":        4,
		"LIFECYCLE_PHASE_STATE_SUCCEEDED":      5,
		"LIFECYCLE_PHASE_STATE_FAILED":         6,
		"LIFECYCLE_PHASE_STATE_UNKNOWN":        7,
	},
	"PatchType": {
		"PATCH_TYPE_UNSPECIFIED":     0,
		"PATCH_TYPE_JSON_PATCH":      1,
		"PATCH_TYPE_MERGE_PATCH":     2,
		"PATCH_TYPE_STRATEGIC_MERGE": 3,
	},
}

var consoleMessageDescriptorContracts = map[string]map[string]fleetFieldDescriptorContract{
	"DataSourceStatus": {
		"data_class": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataClass",
		},
		"observed_at_unix_ms": {number: 4, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"provider":            {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"retention_limit":     {number: 7, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"retention_window_ms": {number: 8, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"staleness_budget_ms": {number: 5, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"state": {
			number: 2, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"unavailable_reason": {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"GetDataSourcesRequest": {
		"namespace": {
			number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional,
			explicitPresence: true,
		},
	},
	"GetDataSourcesResponse": {
		"index_generation": {number: 2, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"sources": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.DataSourceStatus",
		},
	},
	"ResourceMeter": {
		"allocatable": {number: 7, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"allocatable_state": {
			number: 6, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"capacity":            {number: 8, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"observed_at_unix_ms": {number: 9, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"requested":           {number: 5, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"requested_state": {
			number: 4, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"unavailable_reason": {number: 10, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"unit": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.ResourceUnit",
		},
		"used": {number: 3, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"used_state": {
			number: 2, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
	},
	"ClusterInventory": {
		"kubelet_versions":    {number: 9, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
		"namespace_count":     {number: 6, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"node_count":          {number: 2, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"observed_at_unix_ms": {number: 10, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"pod_count":           {number: 4, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"ready_node_count":    {number: 3, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"regions":             {number: 7, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
		"running_pod_count":   {number: 5, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"unavailable_reason": {number: 11, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"zones":              {number: 8, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
	},
	"ClusterCapacity": {
		"cpu": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.ResourceMeter",
		},
		"memory": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.ResourceMeter",
		},
		"usage_provider": {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ClusterAgentInfo": {
		"address":           {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"connected":         {number: 5, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"last_seen_unix_ms": {number: 4, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"version": {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"Cluster": {
		"agent": {
			number: 20, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.ClusterAgentInfo",
		},
		"application_count": {number: 15, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"capacity": {
			number: 18, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.ClusterCapacity",
		},
		"conditions": {
			number: 14, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.Condition",
		},
		"connection": {
			number: 9, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetConnectionState",
		},
		"cost": {
			number: 19, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.CostSummary",
		},
		"created_at_unix_ms":    {number: 12, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"disabled":              {number: 7, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"display_name":          {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"health_check_interval": {number: 21, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"health_check_timeout":  {number: 22, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"identity": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"inventory": {
			number: 17, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.ClusterInventory",
		},
		"kubernetes_version": {number: 10, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"labels": {
			number: 6, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.Cluster.LabelsEntry",
		},
		"last_health_check_unix_ms": {number: 11, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"mode": {
			number: 3, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.ClusterMode",
		},
		"observed_generation": {number: 13, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"phase": {
			number: 8, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.ClusterPhase",
		},
		"provider": {
			number: 23, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			explicitPresence: true,
			referencedType:   "paprika.v1.ClusterProvider",
		},
		"management_policies": {number: 24, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
		"satellite": {
			number: 25, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			explicitPresence: true,
			referencedType:   "paprika.v1.ClusterSatellite",
		},
		"server":          {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"service_account": {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"target_count":    {number: 16, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
	},
	"ClusterSatellite": {
		"active_overrides":         {number: 6, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"autonomous_since_unix_ms": {number: 5, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"autonomy":                 {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"effective_policies":       {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
		"last_seen_unix_ms":        {number: 4, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"operating_state":          {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ClusterNodePool": {
		"allocatable_cpu_millis":   {number: 7, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"allocatable_memory_bytes": {number: 8, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"auto_scaled":              {number: 6, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"machine_type":             {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"max_nodes":                {number: 5, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"min_nodes":                {number: 4, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"name":                     {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"node_count":               {number: 2, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
	},
	"ClusterProvider": {
		"node_pools": {
			number: 5, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ClusterNodePool",
		},
		"observed_at_unix_ms": {number: 6, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"provider_cluster_id": {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"region":              {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"type":               {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"unavailable_reason": {number: 7, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ListClustersRequest": {
		"cursor":               {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"include_capacity":     {number: 4, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"include_unreferenced": {number: 5, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"namespace": {
			number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional,
			explicitPresence: true,
		},
		"page_size": {number: 2, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
	},
	"ListClustersResponse": {
		"clusters": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.Cluster",
		},
		"index_generation": {number: 4, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"next_cursor":      {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"total":            {number: 2, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
	},
	"GetClusterRequest": {
		"name":      {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"GetClusterResponse": {
		"cluster": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.Cluster",
		},
		"index_generation": {number: 2, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
	},
	"SignalValue": {
		"kind": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.SignalKind",
		},
		"observed_at_unix_ms": {number: 6, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"quantile":            {number: 5, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"state": {
			number: 2, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"unavailable_reason": {number: 8, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"unit": {
			number: 4, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.SignalUnit",
		},
		"value":          {number: 3, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"window_seconds": {number: 7, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
	},
	"ApplicationSignals": {
		"application": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"cluster": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"signals": {
			number: 6, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.SignalValue",
		},
		"source": {
			number: 5, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"stage": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"state": {
			number: 4, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
	},
	"QueryApplicationSignalsRequest": {
		"applications": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"signals": {
			number: 3, kind: protoreflect.EnumKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.SignalKind",
		},
		"stage":          {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"window_seconds": {number: 4, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
	},
	"QueryApplicationSignalsResponse": {
		"applications": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ApplicationSignals",
		},
		"index_generation": {number: 3, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
	},
	"CostSummary": {
		"basis": {
			number: 2, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.CostBasis",
		},
		"currency":            {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"monthly_amount":      {number: 3, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"observed_at_unix_ms": {number: 5, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"provider":            {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"unavailable_reason": {number: 7, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ApplicationCost": {
		"application": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"cost": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.CostSummary",
		},
	},
	"ClusterCost": {
		"cluster": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"cost": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.CostSummary",
		},
	},
	"QueryCostRequest": {
		"applications": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"clusters": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"cursor": {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"filter": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetFilter",
		},
		"page_size": {number: 4, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
	},
	"QueryCostResponse": {
		"applications": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ApplicationCost",
		},
		"clusters": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ClusterCost",
		},
		"index_generation": {number: 6, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"next_cursor":      {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"total": {
			number: 4, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.CostSummary",
		},
	},
	"CommitInfo": {
		"author_email":         {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"author_name":          {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"committed_at_unix_ms": {number: 7, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"message":              {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"revision":             {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"short_revision":       {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"url": {number: 8, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"GetRevisionInfoRequest": {
		"application": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace":   {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"revision":    {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"GetRevisionInfoResponse": {
		"commit": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.CommitInfo",
		},
		"repository": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"repository_url": {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"run_number":     {number: 4, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"run_number_state": {
			number: 5, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
	},
	"SourceEvent": {
		"commit": {
			number: 7, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.CommitInfo",
		},
		"delivery_id": {number: 9, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"identity": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"kind": {
			number: 2, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.SourceEventKind",
		},
		"message": {number: 15, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"outcome": {
			number: 11, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.SourceEventOutcome",
		},
		"provider":            {number: 8, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"received_at_unix_ms": {number: 10, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"reference":           {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"repository": {
			number: 5, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"repository_url": {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"source_type": {
			number: 3, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetSourceType",
		},
		"triggered_application_count": {number: 13, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"triggered_applications": {
			number: 12, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"triggered_applications_truncated": {number: 14, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
	},
	"ListSourceEventsRequest": {
		"applications": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"cursor": {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"kinds": {
			number: 3, kind: protoreflect.EnumKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.SourceEventKind",
		},
		"namespace": {
			number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional,
			explicitPresence: true,
		},
		"page_size":     {number: 5, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"since_unix_ms": {number: 4, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
	},
	"ListSourceEventsResponse": {
		"events": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.SourceEvent",
		},
		"next_cursor":               {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"retention_horizon_unix_ms": {number: 4, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"retention_limit":           {number: 5, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
	},
	"RolloutHistoryEntry": {
		"application": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"cluster": {
			number: 6, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"commit": {
			number: 16, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.CommitInfo",
		},
		"duration_ms":         {number: 11, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"final_weight":        {number: 14, kind: protoreflect.Int32Kind, cardinality: protoreflect.Optional},
		"finished_at_unix_ms": {number: 10, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"identity": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"message": {number: 18, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"outcome": {
			number: 8, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.RolloutOutcome",
		},
		"reason": {number: 17, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"release": {
			number: 4, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"revision": {number: 15, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"rollout": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"stage":              {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"started_at_unix_ms": {number: 9, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"steps_completed":    {number: 12, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"steps_total":        {number: 13, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"strategy":           {number: 7, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"triggered_by":       {number: 19, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"RolloutHistoryStats": {
		"aborted":            {number: 4, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"failed":             {number: 5, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"median_duration_ms": {number: 7, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"p90_duration_ms":    {number: 8, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"rolled_back":        {number: 6, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"sample_size":        {number: 9, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"succeeded":            {number: 3, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"total":                {number: 2, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"window_start_unix_ms": {number: 10, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
	},
	"ListRolloutHistoryRequest": {
		"applications": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"clusters": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"cursor": {number: 7, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace": {
			number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional,
			explicitPresence: true,
		},
		"page_size":     {number: 6, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"since_unix_ms": {number: 5, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"stages":        {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
	},
	"ListRolloutHistoryResponse": {
		"entries": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.RolloutHistoryEntry",
		},
		"next_cursor":               {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"retention_horizon_unix_ms": {number: 5, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"retention_limit":           {number: 6, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"stats": {
			number: 4, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.RolloutHistoryStats",
		},
	},
	"StepResources": {
		"cpu_limit_millicores":   {number: 4, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"cpu_request_millicores": {number: 2, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"memory_limit_bytes":     {number: 5, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"memory_request_bytes":   {number: 3, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
	},
	"PipelineRunStep": {
		"attempts":            {number: 6, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"duration_ms":         {number: 5, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"finished_at_unix_ms": {number: 4, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"image":               {number: 8, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"message":             {number: 9, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"name":                {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"phase":               {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"resources": {
			number: 7, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.StepResources",
		},
		"started_at_unix_ms": {number: 3, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
	},
	"PipelineTestSummary": {
		"failed":        {number: 4, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"flaked":        {number: 6, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"passed":        {number: 3, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"report_format": {number: 7, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"skipped":       {number: 5, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"total": {number: 2, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
	},
	"PipelineCacheSummary": {
		"hit_ratio": {number: 4, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"hits":      {number: 2, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"misses":    {number: 3, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"scope":     {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
	},
	"PipelineRunSummary": {
		"application": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"artifacts": {
			number: 19, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ArtifactRef",
		},
		"cache": {
			number: 15, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.PipelineCacheSummary",
		},
		"commit": {
			number: 12, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.CommitInfo",
		},
		"compute_state": {
			number: 16, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"cpu_minutes": {number: 17, kind: protoreflect.DoubleKind, cardinality: protoreflect.Optional},
		"cpu_minutes_basis": {
			number: 18, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.ComputeBasis",
		},
		"duration_ms":         {number: 8, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"finished_at_unix_ms": {number: 7, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"identity": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"outcome": {
			number: 5, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.PipelineRunOutcome",
		},
		"pipeline": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"run_number":         {number: 4, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"started_at_unix_ms": {number: 6, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"steps": {
			number: 11, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.PipelineRunStep",
		},
		"steps_succeeded": {number: 10, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"steps_total":     {number: 9, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"tests": {
			number: 14, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.PipelineTestSummary",
		},
		"triggered_by": {number: 13, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ListPipelineRunsRequest": {
		"application": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"cursor": {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace": {
			number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional,
			explicitPresence: true,
		},
		"page_size": {number: 5, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"pipeline": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"since_unix_ms": {number: 4, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
	},
	"ListPipelineRunsResponse": {
		"next_cursor":               {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"retention_horizon_unix_ms": {number: 4, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"retention_limit":           {number: 5, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"runs": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.PipelineRunSummary",
		},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
	},
	"GetPipelineRunRequest": {
		"name":      {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"GetPipelineRunResponse": {
		"run": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.PipelineRunSummary",
		},
	},
	"DrilldownLink": {
		"kind": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DrilldownKind",
		},
		"label": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"url":   {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"Ownership": {
		"escalation_url": {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"links": {
			number: 7, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.DrilldownLink",
		},
		"on_call":     {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"owner":       {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"owner_label": {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"source":      {number: 8, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"tier": {
			number: 5, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.OwnershipTier",
		},
	},
	"GetApplicationOwnershipRequest": {
		"name":      {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"GetApplicationOwnershipResponse": {
		"ownership": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.Ownership",
		},
	},
	"DriftedField": {
		"desired": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"ignored": {number: 4, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"live":    {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"path":    {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ResourceDriftDetail": {
		"changed_field_count": {number: 8, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"detail_state": {
			number: 12, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"drift_detected_at_unix_ms": {number: 11, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"fields": {
			number: 9, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.DriftedField",
		},
		"fields_truncated":        {number: 10, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"group":                   {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"kind":                    {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"last_applied_at_unix_ms": {number: 14, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"last_applied_by":         {number: 13, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"name":                    {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace":               {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"reason": {
			number: 7, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DriftReason",
		},
		"sync": {
			number: 6, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetSyncState",
		},
		"version": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ListDriftDetailsRequest": {
		"application":    {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"cursor":         {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"include_fields": {number: 5, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"namespace":      {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"page_size":      {number: 3, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
	},
	"ListDriftDetailsResponse": {
		"drifted_count":        {number: 3, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"evaluated_at_unix_ms": {number: 7, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"ignore_rules": {
			number: 8, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.IgnoredFieldRule",
		},
		"missing_count": {number: 4, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"next_cursor":   {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"pruned_count":  {number: 5, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"resources": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ResourceDriftDetail",
		},
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
	},
	"LifecycleVector": {
		"observed_at_unix_ms": {number: 2, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"states": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.LifecyclePhaseState",
		},
	},
	"LifecyclePhaseStatus": {
		"detail":              {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"duration_ms":         {number: 5, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"finished_at_unix_ms": {number: 4, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"phase": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.LifecyclePhase",
		},
		"reference": {
			number: 7, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"reference_kind":     {number: 8, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"started_at_unix_ms": {number: 3, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"state": {
			number: 2, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.LifecyclePhaseState",
		},
	},
	"ApplicationLifecycle": {
		"application": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.FleetObjectKey",
		},
		"observed_at_unix_ms": {number: 3, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"phases": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.LifecyclePhaseStatus",
		},
	},
	"GetApplicationLifecycleRequest": {
		"name":      {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"GetApplicationLifecycleResponse": {
		"lifecycle": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.ApplicationLifecycle",
		},
	},
	"RolloutHold": {
		"expires_at_unix_ms": {number: 4, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"frozen_weight":      {number: 6, kind: protoreflect.Int32Kind, cardinality: protoreflect.Optional},
		"held":               {number: 1, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"held_at_unix_ms":    {number: 3, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"held_by":            {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"reason":             {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"GetRolloutHoldRequest": {
		"name":      {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"GetRolloutHoldResponse": {
		"hold": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.RolloutHold",
		},
	},
	"HoldRolloutRequest": {
		"expires_at_unix_ms": {number: 4, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"name":               {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace":          {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"reason":             {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"HoldRolloutResponse": {
		"hold": {
			number: 2, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.RolloutHold",
		},
		"rollout": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.Rollout",
		},
	},
	"ResumeRolloutRequest": {
		"name":      {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"reason":    {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ResumeRolloutResponse": {
		"rollout": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.Rollout",
		},
	},
	"IgnoredFieldRule": {
		"created_at_unix_ms": {number: 8, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"created_by":         {number: 7, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"group":              {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"json_pointers":      {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
		"kind":               {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"name":               {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace":          {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"reason":             {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"IgnoreDriftedFieldRequest": {
		"group":              {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"json_pointers":      {number: 7, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
		"kind":               {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"name":               {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace":          {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"reason":             {number: 8, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"remove":             {number: 9, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"resource_name":      {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"resource_namespace": {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"IgnoreDriftedFieldResponse": {
		"rules": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.IgnoredFieldRule",
		},
	},
	"ApplyResourcePatchRequest": {
		"confirm":   {number: 10, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"group":     {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"kind":      {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"name":      {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"patch":     {number: 9, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"patch_type": {
			number: 8, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.PatchType",
		},
		"reason":             {number: 11, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"resource_name":      {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"resource_namespace": {number: 7, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"version":            {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ApplyResourcePatchResponse": {
		"applied":            {number: 1, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"applied_at_unix_ms": {number: 6, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"diff":               {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"dry_run":            {number: 2, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"result_manifest":    {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"warning":            {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ResourceSelector": {
		"group":     {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"kind":      {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"name":      {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace": {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"version":   {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"SyncResourcesRequest": {
		"confirm":   {number: 5, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"name":      {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"prune":     {number: 4, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"reason":    {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"resources": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ResourceSelector",
		},
	},
	"SyncResourcesResponse": {
		"accepted":       {number: 1, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"dry_run":        {number: 2, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"selected_count": {number: 3, kind: protoreflect.Uint32Kind, cardinality: protoreflect.Optional},
		"sync_token":     {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"unmatched": {
			number: 4, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ResourceSelector",
		},
	},
	"OwnershipSummary": {
		"on_call": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"owner":   {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"tier": {
			number: 3, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.OwnershipTier",
		},
	},
	"CommitSummary": {
		"author_name":          {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"committed_at_unix_ms": {number: 4, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"message":              {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"short_revision":       {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ListObservabilityProvidersRequest": {
		"namespace": {
			number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional,
			explicitPresence: true,
		},
	},
	"ObservabilityProviderItem": {
		"name":                {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace":           {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"type":                {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"state":               {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"reason":              {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"discovered":          {number: 6, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"endpoint":            {number: 7, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"signals":             {number: 8, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
		"observed_at_unix_ms": {number: 9, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
	},
	"ListObservabilityProvidersResponse": {
		"items": {
			number: 1, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ObservabilityProviderItem",
		},
		"total":            {number: 2, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"index_generation": {number: 3, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
	},
	"GetObservabilityUsageRequest": {},
	"ObservabilityToolUsage": {
		"name":   {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"calls":  {number: 2, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
		"errors": {number: 3, kind: protoreflect.Uint64Kind, cardinality: protoreflect.Optional},
	},
	"GetObservabilityUsageResponse": {
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"unavailable_reason":  {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"observed_at_unix_ms": {number: 3, kind: protoreflect.Int64Kind, cardinality: protoreflect.Optional},
		"tools": {
			number: 4, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ObservabilityToolUsage",
		},
	},
	"ListObservabilityProviderTypesRequest": {},
	"ProviderTypeSummary": {
		"type":           {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"display_name":   {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"vendor":         {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"category":       {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"signals":        {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
		"summary":        {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"insights_kinds": {number: 7, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
		"insights_note":  {number: 8, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ListObservabilityProviderTypesResponse": {
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"unavailable_reason": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"types": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ProviderTypeSummary",
		},
	},
	"GetObservabilityProviderTypeRequest": {
		"type": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ProviderTypeField": {
		"key":         {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"label":       {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"input":       {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"required":    {number: 4, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
		"placeholder": {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"help":        {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"secret":      {number: 7, kind: protoreflect.BoolKind, cardinality: protoreflect.Optional},
	},
	"ProviderTypeCredential": {
		"kind": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"help": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ProviderTypeStep": {
		"title": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"body":  {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"code":  {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ProviderTypeProbe": {
		"signal": {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"note":   {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ProviderTypeDetail": {
		"type":         {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"display_name": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"vendor":       {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"category":     {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"signals":      {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Repeated},
		"summary":      {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"description":  {number: 7, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"config_fields": {
			number: 8, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ProviderTypeField",
		},
		"credential": {
			number: 9, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.ProviderTypeCredential",
		},
		"steps": {
			number: 10, kind: protoreflect.MessageKind, cardinality: protoreflect.Repeated,
			referencedType: "paprika.v1.ProviderTypeStep",
		},
		"probe": {
			number: 11, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.ProviderTypeProbe",
		},
	},
	"GetObservabilityProviderTypeResponse": {
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"unavailable_reason": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"type_detail": {
			number: 3, kind: protoreflect.MessageKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.ProviderTypeDetail",
		},
	},
	"ValidateObservabilityProviderRequest": {
		"type":        {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"config_json": {number: 2, kind: protoreflect.BytesKind, cardinality: protoreflect.Optional},
		"credentials": {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"ValidateObservabilityProviderResponse": {
		"state": {
			number: 1, kind: protoreflect.EnumKind, cardinality: protoreflect.Optional,
			referencedType: "paprika.v1.DataState",
		},
		"unavailable_reason": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"connector_state":    {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"reason":             {number: 4, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"CreateObservabilityProviderRequest": {
		"name":                   {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace":              {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"type":                   {number: 3, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"config_json":            {number: 4, kind: protoreflect.BytesKind, cardinality: protoreflect.Optional},
		"credential_secret_name": {number: 5, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"credential_document":    {number: 6, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
	"CreateObservabilityProviderResponse": {
		"name":      {number: 1, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
		"namespace": {number: 2, kind: protoreflect.StringKind, cardinality: protoreflect.Optional},
	},
}
