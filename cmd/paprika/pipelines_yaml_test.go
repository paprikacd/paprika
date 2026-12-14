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
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fakePipelinesV070Client struct {
	v1connect.PaprikaServiceClient
	listReq      *paprikav1.ListPipelinesRequest
	listResp     *paprikav1.ListPipelinesResponse
	validateReq  *paprikav1.ValidatePipelineYAMLRequest
	validateResp *paprikav1.ValidatePipelineYAMLResponse
	applyReq     *paprikav1.ApplyPipelineYAMLRequest
	applyResp    *paprikav1.ApplyPipelineYAMLResponse
	runsReq      *paprikav1.ListPipelineRunsRequest
	runsResp     *paprikav1.ListPipelineRunsResponse
}

func (f *fakePipelinesV070Client) ListPipelines(
	_ context.Context,
	req *connect.Request[paprikav1.ListPipelinesRequest],
) (*connect.Response[paprikav1.ListPipelinesResponse], error) {
	f.listReq = req.Msg
	return connect.NewResponse(f.listResp), nil
}

func (f *fakePipelinesV070Client) ValidatePipelineYAML(
	_ context.Context,
	req *connect.Request[paprikav1.ValidatePipelineYAMLRequest],
) (*connect.Response[paprikav1.ValidatePipelineYAMLResponse], error) {
	f.validateReq = req.Msg
	return connect.NewResponse(f.validateResp), nil
}

func (f *fakePipelinesV070Client) ApplyPipelineYAML(
	_ context.Context,
	req *connect.Request[paprikav1.ApplyPipelineYAMLRequest],
) (*connect.Response[paprikav1.ApplyPipelineYAMLResponse], error) {
	f.applyReq = req.Msg
	return connect.NewResponse(f.applyResp), nil
}

func (f *fakePipelinesV070Client) ListPipelineRuns(
	_ context.Context,
	req *connect.Request[paprikav1.ListPipelineRunsRequest],
) (*connect.Response[paprikav1.ListPipelineRunsResponse], error) {
	f.runsReq = req.Msg
	return connect.NewResponse(f.runsResp), nil
}

type fakePipelineStreamHandler struct {
	v1connect.UnimplementedPaprikaServiceHandler
	lastReq *paprikav1.StreamPipelineEventsRequest
	events  []*paprikav1.PipelineEvent
}

func (h *fakePipelineStreamHandler) StreamPipelineEvents(
	_ context.Context,
	req *connect.Request[paprikav1.StreamPipelineEventsRequest],
	stream *connect.ServerStream[paprikav1.PipelineEvent],
) error {
	h.lastReq = req.Msg
	for _, ev := range h.events {
		if err := stream.Send(ev); err != nil {
			return err
		}
	}
	return nil
}

type inMemoryHandlerTransport struct {
	handler http.Handler
}

func (t inMemoryHandlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.handler.ServeHTTP(rec, req)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

func TestPipelinesListCmd_ProjectFilter(t *testing.T) {
	t.Parallel()
	fc := &fakePipelinesV070Client{
		listResp: &paprikav1.ListPipelinesResponse{
			Pipelines: []*paprikav1.Pipeline{
				{Namespace: "ci", Name: "build-api", Phase: "Succeeded", MaxParallel: 4},
			},
		},
	}
	outFmt := outputTable
	cmd := newPipelinesCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "ci" },
		&outFmt,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"list", "--project", "platform"})

	require.NoError(t, cmd.Execute())
	require.NotNil(t, fc.listReq)
	require.Equal(t, "platform", fc.listReq.Project)
	require.Equal(t, "ci", fc.listReq.GetNamespace())
	require.Contains(t, buf.String(), "build-api")
}

func TestPipelinesValidateCmd_FileTableAndJSON(t *testing.T) {
	t.Parallel()
	yamlPath := filepath.Join(t.TempDir(), "pipeline.yaml")
	require.NoError(t, os.WriteFile(yamlPath, []byte("apiVersion: pipelines.paprika.io/v1alpha1\nkind: Pipeline\nmetadata:\n  name: build-api\n"), 0o600))

	fc := &fakePipelinesV070Client{
		validateResp: &paprikav1.ValidatePipelineYAMLResponse{
			Valid:             true,
			PipelineName:      "build-api",
			PipelineNamespace: "ci",
			MaxParallel:       4,
			Waves: []*paprikav1.PipelineExecutionWave{
				{WaveIndex: 1, StepNames: []string{"lint", "unit"}},
				{WaveIndex: 2, StepNames: []string{"build"}},
			},
			NormalizedYaml: "apiVersion: pipelines.paprika.io/v1alpha1\nkind: Pipeline\nmetadata:\n  name: build-api\n",
		},
	}

	outFmt := outputTable
	cmd := newPipelinesCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "ci" },
		&outFmt,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"validate", "-f", yamlPath, "--print-yaml"})
	require.NoError(t, cmd.Execute())

	require.Equal(t, "ci", fc.validateReq.Namespace)
	require.Contains(t, fc.validateReq.Yaml, "name: build-api")
	out := buf.String()
	require.Contains(t, out, "Status:       VALID")
	require.Contains(t, out, "Wave 1: lint, unit")
	require.Contains(t, out, "Wave 2: build")
	require.Contains(t, out, "Canonical YAML:")

	outFmt = outputJSON
	buf.Reset()
	cmd.SetArgs([]string{"validate", "-f", yamlPath})
	require.NoError(t, cmd.Execute())
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &decoded))
	require.Equal(t, true, decoded["valid"])
}

func TestPipelinesValidateCmd_InvalidReturnsExitCode1(t *testing.T) {
	t.Parallel()
	fc := &fakePipelinesV070Client{
		validateResp: &paprikav1.ValidatePipelineYAMLResponse{
			Valid: false,
			Issues: []*paprikav1.PipelineValidationIssue{
				{Field: "spec.steps", Severity: "error", Message: "cycle detected in DAG"},
			},
		},
	}
	outFmt := outputTable
	cmd := newPipelinesCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "ci" },
		&outFmt,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetIn(strings.NewReader("kind: Pipeline\n"))
	cmd.SetArgs([]string{"validate", "-f", "-"})

	err := cmd.Execute()
	var exitErr exitCodeError
	require.True(t, errors.As(err, &exitErr))
	require.Equal(t, 1, exitErr.code)
	require.Contains(t, buf.String(), "INVALID")
	require.Contains(t, buf.String(), "cycle detected in DAG")
}

func TestPipelinesValidateCmd_FromAndMutuallyExclusive(t *testing.T) {
	t.Parallel()
	fc := &fakePipelinesV070Client{
		validateResp: &paprikav1.ValidatePipelineYAMLResponse{
			Valid:             true,
			PipelineName:      "nightly",
			PipelineNamespace: "ci",
		},
	}
	outFmt := outputTable
	cmd := newPipelinesCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "ci" },
		&outFmt,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"validate", "--from", "nightly"})
	require.NoError(t, cmd.Execute())
	require.Equal(t, "nightly", fc.validateReq.LoadPipelineName)
	require.Empty(t, fc.validateReq.Yaml)

	cmd2 := newPipelinesCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "ci" },
		&outFmt,
	)
	cmd2.SetOut(io.Discard)
	cmd2.SetErr(io.Discard)
	cmd2.SetArgs([]string{"validate", "-f", "a.yaml", "--from", "nightly"})
	require.ErrorContains(t, cmd2.Execute(), "not both")
}

func TestPipelinesApplyCmd_DryRunAndConfirm(t *testing.T) {
	t.Parallel()
	yamlPath := filepath.Join(t.TempDir(), "pipeline.yaml")
	require.NoError(t, os.WriteFile(yamlPath, []byte("kind: Pipeline\nmetadata:\n  name: deploy-web\n"), 0o600))

	fc := &fakePipelinesV070Client{
		applyResp: &paprikav1.ApplyPipelineYAMLResponse{
			Applied: false,
			DryRun:  true,
			Action:  "create",
			Diff:    "--- live\n+++ proposed\n+name: deploy-web",
			Validation: &paprikav1.ValidatePipelineYAMLResponse{
				Valid: true,
				Waves: []*paprikav1.PipelineExecutionWave{{WaveIndex: 1, StepNames: []string{"build"}}},
			},
			Pipeline: &paprikav1.Pipeline{Namespace: "ci", Name: "deploy-web"},
		},
	}
	outFmt := outputTable
	cmd := newPipelinesCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "ci" },
		&outFmt,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"apply", "-f", yamlPath, "--project", "core"})
	require.NoError(t, cmd.Execute())
	require.False(t, fc.applyReq.Confirm)
	require.Equal(t, "core", fc.applyReq.Project)
	require.Contains(t, buf.String(), "DRY-RUN")
	require.Contains(t, buf.String(), "+name: deploy-web")
	require.Contains(t, buf.String(), "re-run with --yes to apply")

	// Execute with --yes.
	fc.applyResp = &paprikav1.ApplyPipelineYAMLResponse{
		Applied: true,
		DryRun:  false,
		Action:  "create",
		Validation: &paprikav1.ValidatePipelineYAMLResponse{
			Valid: true,
		},
		Pipeline: &paprikav1.Pipeline{Namespace: "ci", Name: "deploy-web"},
	}
	buf.Reset()
	cmd.SetArgs([]string{"apply", "-f", yamlPath, "--project", "core", "--yes"})
	require.NoError(t, cmd.Execute())
	require.True(t, fc.applyReq.Confirm)
	require.Contains(t, buf.String(), "APPLIED")
	require.Contains(t, buf.String(), "ci/deploy-web")
}

func TestPipelinesRunsCmd_TableAndJSON(t *testing.T) {
	t.Parallel()
	fc := &fakePipelinesV070Client{
		runsResp: &paprikav1.ListPipelineRunsResponse{
			State: paprikav1.DataState_DATA_STATE_OK,
			Runs: []*paprikav1.PipelineRunSummary{
				{
					RunNumber:       14,
					Pipeline:        &paprikav1.FleetObjectKey{Namespace: "ci", Name: "build-api"},
					Outcome:         paprikav1.PipelineRunOutcome_PIPELINE_RUN_OUTCOME_SUCCEEDED,
					StepsTotal:      3,
					StepsSucceeded:  3,
					DurationMs:      42500,
					TriggeredBy:     "webhook",
					StartedAtUnixMs: time.Date(2026, 12, 14, 9, 30, 0, 0, time.UTC).UnixMilli(),
				},
			},
		},
	}
	outFmt := outputTable
	cmd := newPipelinesCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "ci" },
		&outFmt,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"runs", "build-api", "--limit", "10"})
	require.NoError(t, cmd.Execute())
	require.Equal(t, "build-api", fc.runsReq.Pipeline.Name)
	require.EqualValues(t, 10, fc.runsReq.PageSize)
	out := buf.String()
	require.Contains(t, out, "#14")
	require.Contains(t, out, "ci/build-api")
	require.Contains(t, out, "Succeeded")
	require.Contains(t, out, "3/3")
	require.Contains(t, out, "42.5s")
}

func TestPipelinesWatchCmd_StreamsTableNDJSONAndFailOnError(t *testing.T) {
	t.Parallel()
	started := int64(1700000000)
	completed := int64(1700000015)
	handler := &fakePipelineStreamHandler{
		events: []*paprikav1.PipelineEvent{
			{
				PipelineNamespace: "ci",
				PipelineName:      "build-api",
				PipelinePhase:     "Running",
				TimestampUnixMs:   time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC).UnixMilli(),
			},
			{
				PipelineNamespace: "ci",
				PipelineName:      "build-api",
				PipelinePhase:     "Running",
				StepName:          "unit-test",
				StepPhase:         "Succeeded",
				StartedAt:         &started,
				CompletedAt:       &completed,
				TimestampUnixMs:   time.Date(2026, 12, 14, 10, 0, 15, 0, time.UTC).UnixMilli(),
			},
			{
				PipelineNamespace: "ci",
				PipelineName:      "build-api",
				PipelinePhase:     "Succeeded",
				TimestampUnixMs:   time.Date(2026, 12, 14, 10, 0, 16, 0, time.UTC).UnixMilli(),
			},
		},
	}

	mux := http.NewServeMux()
	path, h := v1connect.NewPaprikaServiceHandler(handler)
	mux.Handle(path, h)
	httpClient := &http.Client{Transport: inMemoryHandlerTransport{handler: mux}}
	client := v1connect.NewPaprikaServiceClient(httpClient, "http://in-memory.local")

	outFmt := outputTable
	cmd := newPipelinesCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return client, nil },
		func() string { return "ci" },
		&outFmt,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"watch", "build-api"})
	require.NoError(t, cmd.Execute())

	require.Equal(t, "ci", handler.lastReq.Namespace)
	require.Equal(t, "build-api", handler.lastReq.Name)
	out := buf.String()
	require.Contains(t, out, "pipeline ci/build-api phase=Running")
	require.Contains(t, out, "step unit-test")
	require.Contains(t, out, "(15s)")
	require.Contains(t, out, "phase=Succeeded")

	// NDJSON output.
	outFmt = outputJSON
	buf.Reset()
	cmd.SetArgs([]string{"watch", "build-api"})
	require.NoError(t, cmd.Execute())
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	require.Len(t, lines, 3)
	var ev map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &ev))
	require.Equal(t, "unit-test", ev["stepName"])

	// --fail-on-error exits non-zero on Failed terminal phase.
	handler.events = []*paprikav1.PipelineEvent{
		{
			PipelineNamespace: "ci",
			PipelineName:      "build-api",
			PipelinePhase:     "Failed",
			TimestampUnixMs:   time.Date(2026, 12, 14, 10, 1, 0, 0, time.UTC).UnixMilli(),
		},
	}
	outFmt = outputTable
	buf.Reset()
	cmd.SetArgs([]string{"watch", "build-api", "--fail-on-error"})
	require.ErrorContains(t, cmd.Execute(), "finished in phase Failed")
}
