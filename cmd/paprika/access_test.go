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
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fakeAccessClient struct {
	v1connect.PaprikaServiceClient
	request  *paprikav1.GetMyAccessRequest
	response *paprikav1.GetMyAccessResponse
	err      error
}

func (f *fakeAccessClient) GetMyAccess(_ context.Context, req *connect.Request[paprikav1.GetMyAccessRequest]) (*connect.Response[paprikav1.GetMyAccessResponse], error) {
	f.request = req.Msg
	if f.err != nil {
		return nil, f.err
	}
	return connect.NewResponse(f.response), nil
}

func runAccess(t *testing.T, client *fakeAccessClient, output string, args ...string) (string, error) {
	t.Helper()
	cmd := newAccessCmd(context.Background(),
		func() (v1connect.PaprikaServiceClient, error) { return client, nil },
		func() string { return "prod" }, &output)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

const rollbackReason = "You're a Viewer on application prod/web. Rolling back a release needs Deployer. Ask sam@example.com."

func viewerOnWeb(mode string) *paprikav1.GetMyAccessResponse {
	return &paprikav1.GetMyAccessResponse{
		Mode: mode, Subject: "1234", Email: "pat@example.com",
		Roles:  []string{"viewer"},
		Owners: []string{"sam@example.com", "the group leads"},
		Permissions: []*paprikav1.AccessPermission{
			{Permission: "applications.view", Label: "Seeing an application", Allowed: true, Role: "viewer"},
			{Permission: "releases.rollback", Label: "Rolling back a release", Role: "deployer", Reason: rollbackReason},
		},
	}
}

func TestAccessList(t *testing.T) {
	grants := []*paprikav1.AccessGrant{
		{Role: "deployer", Namespaces: []string{"prod"}, Projects: []string{"checkout"}, Applications: []string{"web", "pay-*"}},
		{Role: "viewer", Limited: true},
	}
	tests := []struct {
		name   string
		answer *paprikav1.GetMyAccessResponse
		want   []string
		absent []string
	}{
		{
			name:   "roles decide",
			answer: &paprikav1.GetMyAccessResponse{Mode: "enforce", Email: "pat@example.com", Grants: grants},
			want: []string{
				"Signed in as pat@example.com\n", "ROLE ", "deployer  prod        checkout  web, pay-*",
				"viewer*   all         all       all", "* An install rule allows less",
			},
			absent: []string{"don't decide"},
		},
		{
			name:   "roles are only reported on",
			answer: &paprikav1.GetMyAccessResponse{Mode: "report", Email: "pat@example.com", Grants: grants[:1]},
			want:   []string{"Roles don't decide yet.", "deployer"},
			absent: []string{"* An install rule"},
		},
		{
			name:   "no role",
			answer: &paprikav1.GetMyAccessResponse{Mode: "enforce", Subject: "1234"},
			want:   []string{"Signed in as 1234\n", "You have no role yet."},
			absent: []string{"ROLE"},
		},
		{
			name:   "older rules decide",
			answer: &paprikav1.GetMyAccessResponse{Mode: "legacy", Email: "pat@example.com"},
			want:   []string{"doesn't use roles"},
			absent: []string{"You have no role", "ROLE"},
		},
		{
			name:   "no sign-in",
			answer: &paprikav1.GetMyAccessResponse{Mode: "off"},
			want:   []string{"everyone can do everything"},
			absent: []string{"Signed in"},
		},
		{
			name: "through an agent",
			answer: &paprikav1.GetMyAccessResponse{
				Mode: "enforce", Email: "pat@example.com", Agent: "Helper\x1b[2J", AgentRole: "approver", Grants: grants[:1],
			},
			want:   []string{`through the agent Helper\u001B[2J. Agents stop at approver.`},
			absent: []string{"\x1b"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeAccessClient{response: tt.answer}
			out, err := runAccess(t, client, outputTable, "list")
			if err != nil {
				t.Fatal(err)
			}
			if client.request.Application != "" || client.request.Namespace != "" {
				t.Errorf("asked about %v, want everything", client.request)
			}
			assertAccessOutput(t, out, tt.want, tt.absent)
		})
	}
}

func assertAccessOutput(t *testing.T, out string, want, absent []string) {
	t.Helper()
	for _, text := range want {
		if !strings.Contains(out, text) {
			t.Errorf("output lacks %q:\n%s", text, out)
		}
	}
	for _, text := range absent {
		if strings.Contains(out, text) {
			t.Errorf("output holds %q:\n%s", text, out)
		}
	}
}

func TestAccessCheckListsEveryPermission(t *testing.T) {
	client := &fakeAccessClient{response: viewerOnWeb("enforce")}
	out, err := runAccess(t, client, outputTable, "check", "web")
	if err != nil {
		t.Fatal(err)
	}
	if client.request.Namespace != "prod" || client.request.Application != "web" {
		t.Errorf("asked about %v, want prod/web", client.request)
	}
	assertAccessOutput(t, out, []string{
		"Your roles here: viewer", "applications.view  yes      viewer", "releases.rollback  no       deployer",
		"Who can give a role here: sam@example.com, the group leads",
	}, nil)
}

func TestAccessCheckAnswersOnePermission(t *testing.T) {
	tests := []struct {
		name       string
		answer     *paprikav1.GetMyAccessResponse
		output     string
		permission string
		want       string
		code       int
	}{
		{"allowed", viewerOnWeb("enforce"), outputTable, "applications.view", "yes\n", 0},
		{"refused", viewerOnWeb("enforce"), outputTable, "Releases.Rollback", "no: " + rollbackReason + "\n", exitAccessRefused},
		{
			"refused by the report", viewerOnWeb("report"), outputTable, "releases.rollback",
			"no: " + rollbackReason + "\nRoles don't decide yet. This is what they would allow.\n", exitAccessRefused,
		},
		{
			"no roles in use", &paprikav1.GetMyAccessResponse{Mode: "legacy"}, outputTable, "releases.rollback",
			"This Paprika doesn't use roles. Its older access rules decide.\n", exitAccessNoRoles,
		},
		{"refused as YAML", viewerOnWeb("enforce"), outputYAML, "releases.rollback", "", exitAccessRefused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := runAccess(t, &fakeAccessClient{response: tt.answer}, tt.output, "check", "web", tt.permission)
			var exit exitCodeError
			if errors.As(err, &exit); exit.code != tt.code {
				t.Errorf("ends with %d (%v), want %d", exit.code, err, tt.code)
			}
			if tt.output == outputYAML {
				assertAccessOutput(t, out, []string{"permission: releases.rollback", "role: deployer", "reason: "}, nil)
			} else if out != tt.want {
				t.Errorf("says %q, want %q", out, tt.want)
			}
		})
	}
}

func TestAccessCheckFails(t *testing.T) {
	var exit exitCodeError

	_, err := runAccess(t, &fakeAccessClient{response: viewerOnWeb("enforce")}, outputTable, "check", "web", "releases.undo")
	if err == nil || errors.As(err, &exit) || !strings.Contains(err.Error(), "applications.view, releases.rollback") {
		t.Errorf("an unknown permission gives %v, want the ones to choose from", err)
	}

	notFound := connect.NewError(connect.CodeNotFound, errors.New("application prod/web not found"))
	_, err = runAccess(t, &fakeAccessClient{err: notFound}, outputTable, "check", "web", "releases.rollback")
	if err == nil || errors.As(err, &exit) || !strings.Contains(err.Error(), "prod/web not found") {
		t.Errorf("an application that can't be seen gives %v, want not found", err)
	}

	if _, err = runAccess(t, &fakeAccessClient{response: viewerOnWeb("enforce")}, "xml", "check", "web"); err == nil {
		t.Error("an unknown output format is accepted")
	}
}
