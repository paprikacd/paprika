package insights

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckSavedQueryAcceptsAValidDocument(t *testing.T) {
	require.NoError(t, CheckSavedQuery(savedQueryJSON(t, savedQueryDocument("requests"))))
}

func TestCheckSavedQueryRefusesWhatASaveRefuses(t *testing.T) {
	bad := savedQueryDocument("requests")
	bad["query"] = "up{service={{missing}}}"
	cases := map[string]json.RawMessage{
		"not an object":   json.RawMessage(`[]`),
		"no id":           json.RawMessage(`{"schemaVersion":1}`),
		"non-string id":   json.RawMessage(`{"schemaVersion":1,"id":7}`),
		"undeclared name": savedQueryJSON(t, bad),
	}
	for name, document := range cases {
		t.Run(name, func(t *testing.T) {
			require.Error(t, CheckSavedQuery(document))
		})
	}
}
