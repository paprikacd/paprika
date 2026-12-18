package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/benebsworth/paprika/internal/journal"
	"github.com/benebsworth/paprika/internal/satellitecontrol"
)

func writeTempTokenFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestExecutionJournalConfigValidationAndWiring(t *testing.T) {
	t.Parallel()

	t.Run("parses execution journal flags", func(t *testing.T) {
		var stderr bytes.Buffer
		cfg, err := parseManagerConfig([]string{
			"--mode=operator",
			"--execution-journal-url=http://paprika-api-server.paprika-system.svc.cluster.local:8082",
			"--execution-journal-token-file=/etc/paprika-execution-journal/token",
		}, &stderr)
		require.NoError(t, err)
		require.Equal(t, "http://paprika-api-server.paprika-system.svc.cluster.local:8082", cfg.ExecutionJournalURL)
		require.Equal(t, "/etc/paprika-execution-journal/token", cfg.ExecutionJournalTokenFile)
		require.NoError(t, validateExecutionJournalConfig(cfg))
	})

	t.Run("rejects mutually exclusive dir and url", func(t *testing.T) {
		cfg := &cliConfig{
			Mode:                      "operator",
			ExecutionJournalDir:       "/var/lib/paprika/journal",
			ExecutionJournalURL:       "http://api-server:8082",
			ExecutionJournalTokenFile: "/etc/token",
		}
		err := validateExecutionJournalConfig(cfg)
		require.Error(t, err)
		require.Contains(t, err.Error(), "mutually exclusive")
	})

	t.Run("rejects url in api mode", func(t *testing.T) {
		cfg := &cliConfig{
			Mode:                      "api",
			ExecutionJournalURL:       "http://api-server:8082",
			ExecutionJournalTokenFile: "/etc/token",
		}
		err := validateExecutionJournalConfig(cfg)
		require.Error(t, err)
		require.Contains(t, err.Error(), "operator")
	})

	t.Run("rejects url without token file", func(t *testing.T) {
		cfg := &cliConfig{
			Mode:                "operator",
			ExecutionJournalURL: "http://api-server:8082",
		}
		err := validateExecutionJournalConfig(cfg)
		require.Error(t, err)
		require.Contains(t, err.Error(), "--execution-journal-token-file")
	})

	t.Run("builds local store in monolith mode", func(t *testing.T) {
		cfg := &cliConfig{
			Mode:                "operator",
			ExecutionJournalDir: t.TempDir(),
		}
		store, rec, err := buildOperatorExecutionJournal(t.Context(), cfg, nil)
		require.NoError(t, err)
		require.NotNil(t, store)
		require.Same(t, store, rec)
	})

	t.Run("builds ConfigMap-mirrored local store", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		cfg := &cliConfig{
			Mode:                         "api",
			OperatorNamespace:            "paprika-e2e",
			ExecutionJournalDir:          t.TempDir(),
			ExecutionJournalK8sConfigMap: "paprika-e2e-execution-journal",
		}
		require.NoError(t, validateExecutionJournalConfig(cfg))
		store, err := openLocalExecutionJournal(t.Context(), cfg, client)
		require.NoError(t, err)
		require.NotNil(t, store)

		_, err = store.RecordPipelineRun(t.Context(), &journal.EventRecord{
			EventID:     "evt-cm-1",
			Namespace:   "prod",
			Application: "web",
			Category:    journal.CategoryPipelineRun,
			Operation:   "pipeline.run",
			Title:       "ConfigMap mirrored run",
			Status:      journal.StatusPassed,
			PipelineRun: &journal.PipelineRunFacts{PipelineNamespace: "prod", PipelineName: "ci", RunName: "r1", Outcome: "succeeded"},
		})
		require.NoError(t, err)
		cm, err := client.CoreV1().ConfigMaps("paprika-e2e").Get(t.Context(), "paprika-e2e-execution-journal", metav1.GetOptions{})
		require.NoError(t, err)
		require.NotEmpty(t, cm.BinaryData["events.jsonl.gz"])
	})

	t.Run("rejects k8s configmap without dir", func(t *testing.T) {
		err := validateExecutionJournalConfig(&cliConfig{
			Mode:                         "api",
			ExecutionJournalK8sConfigMap: "paprika-e2e-execution-journal",
		})
		require.ErrorContains(t, err, "--execution-journal-dir")
	})

	t.Run("builds remote recorder in split mode", func(t *testing.T) {
		tokenFile := writeTempTokenFile(t, "token", "journal-secret-token\n")
		cfg := &cliConfig{
			Mode:                      "operator",
			ExecutionJournalURL:       "http://paprika-api-server.paprika-system.svc.cluster.local:8082",
			ExecutionJournalTokenFile: tokenFile,
		}
		store, rec, err := buildOperatorExecutionJournal(t.Context(), cfg, nil)
		require.NoError(t, err)
		require.Nil(t, store)
		require.NotNil(t, rec)
	})

	t.Run("rejects empty token file content for remote recorder", func(t *testing.T) {
		tokenFile := writeTempTokenFile(t, "empty", "   \n")
		cfg := &cliConfig{
			Mode:                      "operator",
			ExecutionJournalURL:       "http://paprika-api-server.paprika-system.svc.cluster.local:8082",
			ExecutionJournalTokenFile: tokenFile,
		}
		_, _, err := buildOperatorExecutionJournal(t.Context(), cfg, nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "non-empty")
	})
}

func TestBuildInternalDispatchHandler_RouteAndTokenIsolation(t *testing.T) {
	t.Parallel()

	samplePayload := `{"eventId":"pipeline-run/prod/ci/exec-1/succeeded","namespace":"prod","application":"web","category":"pipeline_run","operation":"pipeline.run","title":"Pipeline ci succeeded","status":"passed","pipelineRun":{"pipelineNamespace":"prod","pipelineName":"ci","runName":"exec-1","outcome":"succeeded"}}`

	t.Run("fails closed when no token files configured", func(t *testing.T) {
		_, err := buildInternalDispatchHandler(&cliConfig{InternalBindAddr: ":8082"}, satellitecontrol.NewHub(), nil)
		require.Error(t, err)
	})

	t.Run("journal-only listener isolates satellite dispatch", func(t *testing.T) {
		store, err := journal.Open(journal.StoreOptions{Dir: t.TempDir()})
		require.NoError(t, err)
		journalTokenFile := writeTempTokenFile(t, "journal-token", "only-journal-token")

		handler, err := buildInternalDispatchHandler(&cliConfig{
			InternalBindAddr:          ":8082",
			ExecutionJournalTokenFile: journalTokenFile,
		}, satellitecontrol.NewHub(), store)
		require.NoError(t, err)

		// Satellite route must remain unmounted (404).
		satReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, satellitecontrol.InternalDispatchPrefix+"links", http.NoBody)
		satReq.Header.Set("Authorization", "Bearer only-journal-token")
		satRec := httptest.NewRecorder()
		handler.ServeHTTP(satRec, satReq)
		require.Equal(t, http.StatusNotFound, satRec.Code)

		// Journal route accepts its token and persists run #1.
		jReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, journal.InternalIngestEventsPath, strings.NewReader(samplePayload))
		jReq.Header.Set("Authorization", "Bearer only-journal-token")
		jRec := httptest.NewRecorder()
		handler.ServeHTTP(jRec, jReq)
		require.Equal(t, http.StatusOK, jRec.Code)
		require.Contains(t, jRec.Body.String(), `"runNumber":1`)
	})

	t.Run("combined listener enforces separate tokens per surface", func(t *testing.T) {
		store, err := journal.Open(journal.StoreOptions{Dir: t.TempDir()})
		require.NoError(t, err)
		satTokenFile := writeTempTokenFile(t, "sat-token", "satellite-only-secret")
		journalTokenFile := writeTempTokenFile(t, "journal-token", "journal-only-secret")

		handler, err := buildInternalDispatchHandler(&cliConfig{
			InternalBindAddr:          ":8082",
			InternalTokenFile:         satTokenFile,
			ExecutionJournalTokenFile: journalTokenFile,
		}, satellitecontrol.NewHub(), store)
		require.NoError(t, err)

		// Satellite token works on satellite links, rejected on journal ingest.
		req1 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, satellitecontrol.InternalDispatchPrefix+"links", http.NoBody)
		req1.Header.Set("Authorization", "Bearer satellite-only-secret")
		rec1 := httptest.NewRecorder()
		handler.ServeHTTP(rec1, req1)
		require.Equal(t, http.StatusOK, rec1.Code)

		req2 := httptest.NewRequestWithContext(t.Context(), http.MethodPost, journal.InternalIngestEventsPath, strings.NewReader(samplePayload))
		req2.Header.Set("Authorization", "Bearer satellite-only-secret")
		rec2 := httptest.NewRecorder()
		handler.ServeHTTP(rec2, req2)
		require.Equal(t, http.StatusUnauthorized, rec2.Code)

		// Journal token works on journal ingest, rejected on satellite links.
		req3 := httptest.NewRequestWithContext(t.Context(), http.MethodPost, journal.InternalIngestEventsPath, strings.NewReader(samplePayload))
		req3.Header.Set("Authorization", "Bearer journal-only-secret")
		rec3 := httptest.NewRecorder()
		handler.ServeHTTP(rec3, req3)
		require.Equal(t, http.StatusOK, rec3.Code)

		req4 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, satellitecontrol.InternalDispatchPrefix+"links", http.NoBody)
		req4.Header.Set("Authorization", "Bearer journal-only-secret")
		rec4 := httptest.NewRecorder()
		handler.ServeHTTP(rec4, req4)
		require.Equal(t, http.StatusUnauthorized, rec4.Code)
	})

	t.Run("single internal token serves both surfaces when journal dir is attached", func(t *testing.T) {
		store, err := journal.Open(journal.StoreOptions{Dir: t.TempDir()})
		require.NoError(t, err)
		sharedTokenFile := writeTempTokenFile(t, "shared-token", "shared-internal-secret")

		handler, err := buildInternalDispatchHandler(&cliConfig{
			InternalBindAddr:  ":8082",
			InternalTokenFile: sharedTokenFile,
		}, satellitecontrol.NewHub(), store)
		require.NoError(t, err)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, journal.InternalIngestEventsPath, strings.NewReader(samplePayload))
		req.Header.Set("Authorization", "Bearer shared-internal-secret")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
	})
}
