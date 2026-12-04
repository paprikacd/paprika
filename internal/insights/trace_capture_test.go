package insights

import (
	"bytes"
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

func TestCapturedDashboardSurvivesSaveAndRestart(t *testing.T) {
	service, store := testService(t)
	document := []byte(`{
		"schemaVersion":1,"id":"capture","title":"Trace","timeRange":"1h","refreshInterval":0,"widgets":[],
		"traceCapture":{"traceId":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","title":"Apply","source":"Test",
			"description":"Recorded request","spans":[
				{"spanId":"1111111111111111","service":"client","operation":"apply","status":"ok","startTime":10,"durationMs":5},
				{"spanId":"2222222222222222","parentSpanId":"1111111111111111","service":"container","operation":"GET /","status":"ok","startTime":450,"durationMs":0.06,"httpStatus":200,"processId":1}
			]}
	}`)
	response := request(t, service.Handler(), "PUT", "/api/dashboards/capture", document, map[string]string{"If-None-Match": "*"})
	require.Equal(t, 200, response.Code, response.Body.String())
	reopened, err := OpenStore(store.dir)
	require.NoError(t, err)
	saved, _, err := reopened.Get("capture")
	require.NoError(t, err)
	require.JSONEq(t, string(document), string(saved))
}

func TestTraceCaptureCollection(t *testing.T) {
	first := json.RawMessage(`{"traceId":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","title":"one","source":"test","description":"run","spans":[{"spanId":"1111111111111111","service":"client","operation":"apply","status":"ok","startTime":1,"durationMs":1}]}`)
	second := bytes.Replace(first, []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), []byte("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"), 1)
	check := func(items ...json.RawMessage) error {
		raw, err := json.Marshal(items)
		require.NoError(t, err)
		return validateTraceCapture(raw)
	}
	require.NoError(t, check(first, second))
	open := func(item json.RawMessage, flag string) json.RawMessage {
		return bytes.Replace(item, []byte(`"title"`), []byte(`"openOnLoad":`+flag+`,"title"`), 1)
	}
	require.NoError(t, check(open(first, "false"), open(second, "true")))
	require.Error(t, check(open(first, "true"), open(second, "true")))
	require.Error(t, check(open(first, "null")))
	require.Error(t, check(open(first, `"true"`)))
	require.Error(t, check(first, first))
	require.Error(t, validateTraceCapture(json.RawMessage("[]")))
}
