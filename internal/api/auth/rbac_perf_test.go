package auth

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRBACAuthorizerAuthorizedProjectsMatchesAuthorize(t *testing.T) {
	t.Parallel()
	rules := []RBACRule{
		{Subjects: []string{"group:admins"}, Actions: []string{"admin"}, Resources: []string{"*"}, Namespaces: []string{"*"}},
		{Subjects: []string{"group:platform"}, Actions: []string{"write"}, Resources: []string{"applications", "compute"}, Namespaces: []string{"prod", "staging"}, Projects: []string{"core", "edge"}},
		{Subjects: []string{"alice"}, Actions: []string{"read"}, Resources: []string{"applications"}, Namespaces: []string{"dev"}, Projects: []string{"*"}},
		{Subjects: []string{"group:literal"}, Actions: []string{"read"}, Resources: []string{"applications"}, Namespaces: []string{"literal-ns"}},
	}
	authorizer := NewRBACAuthorizer(rules)
	candidates := []ProjectRef{
		{Namespace: "prod", Name: "core"},
		{Namespace: "prod", Name: "billing"},
		{Namespace: "staging", Name: "edge"},
		{Namespace: "dev", Name: "sandbox"},
		{Namespace: "literal-ns", Name: ""},
		{Namespace: "prod", Name: ""},
	}
	principals := []*Principal{
		{Subject: "root", Groups: []string{"admins"}},
		{Subject: "bob", Groups: []string{"platform"}},
		{Subject: "alice", Groups: []string{"users"}},
		{Subject: "group:literal", Groups: nil},
		{Subject: "nobody", Groups: []string{"guests"}},
	}
	ctx := context.Background()
	for _, p := range principals {
		for _, action := range []Action{ActionRead, ActionWrite, ActionAdmin} {
			for _, resource := range []Resource{ResourceApplications, ResourceCompute, ResourceReleases} {
				got, err := authorizer.AuthorizedProjects(ctx, p, action, resource, candidates)
				require.NoError(t, err)
				want, err := filterAuthorizedProjects(ctx, authorizer, p, action, resource, candidates)
				require.NoError(t, err)
				if len(want) == 0 {
					require.Empty(t, got, "principal=%s action=%s resource=%s", p.Subject, action, resource)
				} else {
					require.Equal(t, want, got, "principal=%s action=%s resource=%s", p.Subject, action, resource)
				}
			}
		}
	}
}

type reorderedAuthorizer struct {
	result []ProjectRef
}

func (r reorderedAuthorizer) Authorize(context.Context, *Principal, Action, Resource, string, string) error {
	return nil
}

func (r reorderedAuthorizer) AuthorizedProjects(context.Context, *Principal, Action, Resource, []ProjectRef) ([]ProjectRef, error) {
	return r.result, nil
}

func TestMultiAuthorizerAuthorizedProjectsFastPaths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := &Principal{Subject: "alice", Groups: []string{"dev"}}
	candidates := []ProjectRef{
		{Namespace: "ns1", Name: "p1"},
		{Namespace: "ns1", Name: "p2"},
		{Namespace: "ns1", Name: "p1"}, // duplicate
		{Namespace: "ns2", Name: "p3"},
	}

	// Fast-path 1: all unique candidates allowed in order.
	mFull := &multiAuthorizer{authorizers: []Authorizer{&AllowAllAuthorizer{}}}
	got, err := mFull.AuthorizedProjects(ctx, p, ActionRead, ResourceApplications, candidates)
	require.NoError(t, err)
	require.Equal(t, []ProjectRef{
		{Namespace: "ns1", Name: "p1"},
		{Namespace: "ns1", Name: "p2"},
		{Namespace: "ns2", Name: "p3"},
	}, got)

	// Fast-path 2: ordered subsequence.
	sub := NewRBACAuthorizer([]RBACRule{{
		Subjects: []string{"alice"}, Actions: []string{"read"},
		Resources: []string{"applications"}, Namespaces: []string{"ns1"}, Projects: []string{"p2"},
	}})
	mSub := &multiAuthorizer{authorizers: []Authorizer{&AllowAllAuthorizer{}, sub}}
	got, err = mSub.AuthorizedProjects(ctx, p, ActionRead, ResourceApplications, candidates)
	require.NoError(t, err)
	require.Equal(t, []ProjectRef{{Namespace: "ns1", Name: "p2"}}, got)

	// Fallback: reordered or extra results still preserve input order and drop unknown items.
	mReordered := &multiAuthorizer{authorizers: []Authorizer{
		reorderedAuthorizer{result: []ProjectRef{
			{Namespace: "ns2", Name: "p3"},
			{Namespace: "ns9", Name: "injected"},
			{Namespace: "ns1", Name: "p1"},
			{Namespace: "ns1", Name: "p1"},
		}},
	}}
	got, err = mReordered.AuthorizedProjects(ctx, p, ActionRead, ResourceApplications, candidates)
	require.NoError(t, err)
	require.Equal(t, []ProjectRef{
		{Namespace: "ns1", Name: "p1"},
		{Namespace: "ns2", Name: "p3"},
	}, got)
}

func makeBenchRBACSetup() (*RBACAuthorizer, *Principal, []ProjectRef) {
	rules := make([]RBACRule, 0, 32)
	for i := range 30 {
		rules = append(rules, RBACRule{
			Subjects:   []string{fmt.Sprintf("group:team-%d", i)},
			Actions:    []string{"write"},
			Resources:  []string{"applications", "releases", "rollouts"},
			Namespaces: []string{fmt.Sprintf("ns-%d", i)},
			Projects:   []string{fmt.Sprintf("proj-%d", i)},
		})
	}
	rules = append(rules, RBACRule{
		Subjects:   []string{"group:platform"},
		Actions:    []string{"read"},
		Resources:  []string{"applications"},
		Namespaces: []string{"ns-5", "ns-10", "ns-15", "ns-20"},
		Projects:   []string{"proj-5", "proj-10", "proj-15", "proj-20"},
	})
	candidates := make([]ProjectRef, 0, 100)
	for i := range 100 {
		candidates = append(candidates, ProjectRef{
			Namespace: fmt.Sprintf("ns-%d", i%25),
			Name:      fmt.Sprintf("proj-%d", i%25),
		})
	}
	principal := &Principal{Subject: "bench-user", Groups: []string{"users", "platform", "team-12"}}
	return NewRBACAuthorizer(rules), principal, candidates
}

func BenchmarkRBACAuthorizerAuthorize(b *testing.B) {
	authorizer, p, _ := makeBenchRBACSetup()
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := authorizer.Authorize(ctx, p, ActionRead, ResourceApplications, "ns-20", "proj-20"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRBACAuthorizerAuthorizedProjects(b *testing.B) {
	authorizer, p, candidates := makeBenchRBACSetup()
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := authorizer.AuthorizedProjects(ctx, p, ActionRead, ResourceApplications, candidates)
		if err != nil || len(got) == 0 {
			b.Fatalf("AuthorizedProjects failed: len=%d err=%v", len(got), err)
		}
	}
}

func BenchmarkRBACAuthorizerScopeDigest(b *testing.B) {
	authorizer, p, _ := makeBenchRBACSetup()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if d := authorizer.ScopeDigest(p); len(d) != 64 {
			b.Fatalf("unexpected digest len %d", len(d))
		}
	}
}

func BenchmarkMultiAuthorizerAuthorizedProjects(b *testing.B) {
	authorizer, p, candidates := makeBenchRBACSetup()
	multi := &multiAuthorizer{authorizers: []Authorizer{authorizer, &AllowAllAuthorizer{}}}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := multi.AuthorizedProjects(ctx, p, ActionRead, ResourceApplications, candidates)
		if err != nil || len(got) == 0 {
			b.Fatalf("multi AuthorizedProjects failed: len=%d err=%v", len(got), err)
		}
	}
}
