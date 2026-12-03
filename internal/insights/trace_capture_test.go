package insights

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateTraceCapture(t *testing.T) {
	root := map[string]any{"spanId": "1111111111111111", "service": "client", "operation": "apply", "status": "ok", "startTime": 1, "durationMs": 1}
	leaf := map[string]any{"spanId": "2222222222222222", "parentSpanId": root["spanId"], "service": "web", "operation": "GET /", "status": "ok", "startTime": 3, "durationMs": 0.06, "httpStatus": 200, "processId": 1}
	check := func(spans ...map[string]any) error {
		raw, err := json.Marshal(map[string]any{"traceId": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "title": "Create", "source": "Sandbox", "description": "Pinned capture", "spans": spans})
		require.NoError(t, err)
		return validateTraceCapture(raw)
	}
	require.NoError(t, check(root, leaf))
	require.Error(t, check(root, root))
	require.Error(t, check())
	leaf["httpStatus"] = 123.5
	require.Error(t, check(root, leaf))
	leaf["httpStatus"] = 200
	leaf["attributes"] = map[string]string{"unreviewed": "value"}
	require.Error(t, check(root, leaf))
}
