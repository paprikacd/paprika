/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	apiserver "github.com/benebsworth/paprika/internal/api"
	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	"github.com/benebsworth/paprika/internal/stream"
)

func newTestStreamCLIServer(t *testing.T) (*stream.Engine, streamv1connect.StreamServiceClient) {
	t.Helper()
	eng := stream.NewEngine(&stream.Config{DiskSpillDir: t.TempDir()})
	t.Cleanup(eng.Close)

	eng.Ingest(&stream.Record{
		Signal:   stream.SignalK8sResource,
		Severity: stream.SeverityWarning,
		Entity: stream.EntityKey{
			Cluster: "prod-eu", Namespace: "edge", Application: "edge-gw",
			Kind: "Certificate", APIVersion: "cert-manager.io/v1", Name: "edge-tls",
		},
		Summary: "Certificate edge/edge-tls renewal pending",
	})
	eng.Ingest(&stream.Record{
		Signal:   stream.SignalK8sResource,
		Severity: stream.SeverityWarning,
		Entity: stream.EntityKey{
			Cluster: "staging-us", Namespace: "edge", Application: "edge-gw",
			Kind: "Certificate", APIVersion: "cert-manager.io/v1", Name: "staging-tls",
		},
		Summary: "Certificate edge/staging-tls renewal pending",
	})

	_, err := eng.RecordingTriggers().Upsert(&stream.RecordingTriggerRule{
		ID:         "trig-cert-warn",
		Name:       "Certificate warning",
		Expression: `kind == "Certificate" && severity_level >= 2`,
		Enabled:    true,
		Severity:   stream.SeverityWarning,
		PreWindow:  2 * time.Minute,
		PostWindow: time.Minute,
		Cooldown:   time.Minute,
	})
	require.NoError(t, err)

	srv := apiserver.NewPaprikaServer(nil, nil, apiserver.WithStreamEngine(eng))
	mux := http.NewServeMux()
	apiserver.StreamMuxRegistrar(srv)(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	client := streamv1connect.NewStreamServiceClient(ts.Client(), ts.URL)
	return eng, client
}

func runStreamCLI(t *testing.T, client streamv1connect.StreamServiceClient, output string, args ...string) (string, string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	outFmt := output
	cmd := newStreamCmd(
		context.Background(),
		nil,
		func() (streamv1connect.StreamServiceClient, error) { return client, nil },
		func() (streamv1connect.StreamServiceClient, error) { return client, nil },
		func() string { return "http://127.0.0.1:3100" },
		&outFmt,
	)
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(context.Background())
	return stdout.String(), stderr.String(), err
}

func TestStreamCLI_ViewsSaveListQueryTailFollowAndDelete(t *testing.T) {
	eng, client := newTestStreamCLIServer(t)

	// 1. Save a reusable CRD view with Kind@apiVersion shorthand
	out, _, err := runStreamCLI(t, client, outputTable,
		"views", "save",
		"--id", "tls-certs",
		"--name", "TLS Certificates",
		"--description", "Watch cert-manager Certificate warnings",
		"--kind", "Certificate@cert-manager.io/v1",
		"--severity", "warning",
		"--tag", "crd,tls",
		"--pinned",
		"--watch-background",
	)
	require.NoError(t, err)
	require.Contains(t, out, `Saved view "tls-certs"`)
	require.Contains(t, out, "Certificate@cert-manager.io/v1")
	require.Contains(t, out, "watch_background=true")

	// 2. List saved views filtered by tag + pinned
	out, _, err = runStreamCLI(t, client, outputTable, "views", "list", "--tag", "tls", "--pinned")
	require.NoError(t, err)
	require.Contains(t, out, "tls-certs")
	require.Contains(t, out, "TLS Certificates")
	require.Contains(t, out, "true")

	// 3. Query using saved view + inline --cluster narrowing
	out, _, err = runStreamCLI(t, client, outputTable,
		"query", "--saved", "tls-certs", "--cluster", "prod-eu", "--signal", "k8s_resource",
	)
	require.NoError(t, err)
	require.Contains(t, out, "edge-tls")
	require.NotContains(t, out, "staging-tls")

	// 4. Tail live events in --follow -o ndjson mode across 2 batches (snapshot + live pushed event)
	go func() {
		time.Sleep(80 * time.Millisecond)
		eng.Ingest(&stream.Record{
			Signal:   stream.SignalK8sResource,
			Severity: stream.SeverityError,
			Entity: stream.EntityKey{
				Cluster: "prod-eu", Namespace: "edge", Application: "edge-gw",
				Kind: "Certificate", APIVersion: "cert-manager.io/v1", Name: "payments-tls",
			},
			Summary: "Certificate edge/payments-tls ACME challenge failed",
		})
	}()

	out, _, err = runStreamCLI(t, client, outputNDJSON,
		"tail",
		"--saved", "tls-certs",
		"--cluster", "prod-eu",
		"--signal", "k8s_resource",
		"--follow",
		"--max-batches", "2",
		"--wait", "3",
	)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.Len(t, lines, 2, "expected 1 snapshot NDJSON line + 1 live pushed NDJSON line, got:\n%s", out)

	seenSeq := make(map[string]bool)
	summaries := make([]string, 0, len(lines))
	for _, line := range lines {
		var rec map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		seq, ok := rec["sequence"].(string)
		require.True(t, ok)
		require.NotEmpty(t, seq)
		require.False(t, seenSeq[seq], "duplicate sequence %s in tail output", seq)
		seenSeq[seq] = true
		summary, ok := rec["summary"].(string)
		require.True(t, ok)
		summaries = append(summaries, summary)
	}
	require.Contains(t, summaries[0], "edge-tls")
	require.Contains(t, summaries[1], "payments-tls")

	// 5. One-shot table tail prints cursor footer on stderr for manual continuation
	out, stderr, err := runStreamCLI(t, client, outputTable,
		"tail", "--saved", "tls-certs", "--wait", "0", "--cluster", "prod-eu", "--signal", "k8s_resource",
	)
	require.NoError(t, err)
	require.Contains(t, out, "payments-tls")
	require.Contains(t, stderr, "# cursor next_sequence=")

	// 6. List CEL triggers
	out, _, err = runStreamCLI(t, client, outputTable, "triggers", "list")
	require.NoError(t, err)
	require.Contains(t, out, "trig-cert-warn")
	require.Contains(t, out, "Certificate warning")

	// 7. Delete saved view and verify subsequent reuse fails cleanly
	out, _, err = runStreamCLI(t, client, outputTable, "views", "delete", "tls-certs")
	require.NoError(t, err)
	require.Contains(t, out, "deleted=true")

	_, _, err = runStreamCLI(t, client, outputTable, "query", "--saved", "tls-certs")
	require.Error(t, err)
	require.Contains(t, err.Error(), "not found")
}

func TestStreamCLI_FlagValidationAndRootRegistration(t *testing.T) {
	preserveCLIFlagState(t)
	root := newRootCmd(context.Background())
	cmd, _, err := root.Find([]string{"stream", "tail"})
	require.NoError(t, err)
	require.Equal(t, "tail", cmd.Name())

	_, client := newTestStreamCLIServer(t)
	_, _, err = runStreamCLI(t, client, outputTable, "views", "save")
	require.ErrorContains(t, err, "--name is required")

	_, _, err = runStreamCLI(t, client, outputTable, "tail", "--signal", "bogus")
	require.ErrorContains(t, err, "unknown --signal value")

	_, _, err = runStreamCLI(t, client, outputTable, "tail", "--severity", "catastrophic")
	require.ErrorContains(t, err, "unknown --severity value")
}
