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
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type artifactCLIFlags struct {
	repo           string
	revision       string
	version        string
	images         []string
	manifestsFile  string
	configMapName  string
	upstream       string
	idempotencyKey string
	yes            bool
}

func artifactAppCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "artifact",
		Short: "Inspect, review, and publish immutable versioned inline artifacts",
	}
	cmd.AddCommand(artifactInspectCmd(ctx, clientFn, nsFn, output))
	cmd.AddCommand(artifactReviewCmd(ctx, clientFn, nsFn, output))
	cmd.AddCommand(artifactPublishCmd(ctx, clientFn, nsFn, output))
	return cmd
}

func artifactInspectCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "inspect NAME",
		Short: "Inspect shared artifact identity and per-target manifest summaries",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.GetArtifactComposer(ctx, connect.NewRequest(&paprikav1.GetArtifactComposerRequest{
				Namespace: nsFn(),
				Name:      args[0],
			}))
			if err != nil {
				return fmt.Errorf("inspect artifact composer for %s: %w", args[0], friendlyError(err))
			}
			return writeArtifactComposer(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
}

func artifactReviewCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var flags artifactCLIFlags
	cmd := &cobra.Command{
		Use:   "review NAME",
		Short: "Validate a candidate versioned artifact and compute a bound publication review token",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			req, err := buildArtifactReviewRequest(nsFn(), args[0], &flags)
			if err != nil {
				return err
			}
			res, err := client.ReviewArtifactPublication(ctx, connect.NewRequest(req))
			if err != nil {
				return fmt.Errorf("review artifact publication for %s: %w", args[0], friendlyError(err))
			}
			return writeArtifactReview(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
	bindArtifactReviewFlags(cmd, &flags)
	return cmd
}

func artifactPublishCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var flags artifactCLIFlags
	cmd := &cobra.Command{
		Use:   "publish NAME",
		Short: "Review and explicitly publish an immutable versioned artifact (does not trigger deploy)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			return runArtifactPublish(ctx, client, cmd.OutOrStdout(), *output, nsFn(), args[0], &flags)
		},
	}
	bindArtifactReviewFlags(cmd, &flags)
	cmd.Flags().StringVar(&flags.idempotencyKey, "idempotency-key", "", "Optional idempotency key for safe publication retries")
	cmd.Flags().BoolVar(&flags.yes, "yes", false, "Commit the reviewed publication (without --yes, previews only)")
	return cmd
}

func bindArtifactReviewFlags(cmd *cobra.Command, flags *artifactCLIFlags) {
	cmd.Flags().StringVar(&flags.repo, "repo", "", "Canonical HTTP(S) source repository URL")
	cmd.Flags().StringVar(&flags.revision, "revision", "", "Full 40-character hexadecimal source commit SHA")
	cmd.Flags().StringVar(&flags.version, "version", "", "Human version label (e.g. v2.8.1)")
	cmd.Flags().StringArrayVar(&flags.images, "image", nil, "Digest-pinned component image (component=repo@sha256:...); repeatable")
	cmd.Flags().StringVar(&flags.manifestsFile, "manifests", "", "Path to target-specific rendered YAML manifests file")
	cmd.Flags().StringVar(&flags.configMapName, "configmap", "", "Optional immutable ConfigMap name override")
	cmd.Flags().StringVar(&flags.upstream, "upstream", "", "Optional upstream Application reference (namespace/name or name)")
}

func buildArtifactReviewRequest(
	ns, appName string,
	flags *artifactCLIFlags,
) (*paprikav1.ReviewArtifactPublicationRequest, error) {
	if strings.TrimSpace(flags.manifestsFile) == "" {
		return nil, errors.New("--manifests file path is required")
	}
	raw, err := os.ReadFile(flags.manifestsFile)
	if err != nil {
		return nil, fmt.Errorf("read manifests file %s: %w", flags.manifestsFile, err)
	}
	components, err := parseArtifactImageFlags(flags.images)
	if err != nil {
		return nil, err
	}
	upNS, upName := splitUpstreamFlag(ns, flags.upstream)
	return &paprikav1.ReviewArtifactPublicationRequest{
		ApplicationNamespace: ns,
		ApplicationName:      appName,
		Artifact: &paprikav1.VersionedArtifactIdentity{
			Repository: flags.repo,
			Revision:   flags.revision,
			Version:    flags.version,
			Components: components,
		},
		ConfigMapName:     flags.configMapName,
		ManifestsYaml:     string(raw),
		UpstreamNamespace: upNS,
		UpstreamName:      upName,
	}, nil
}

func parseArtifactImageFlags(raw []string) ([]*paprikav1.ArtifactComponentImage, error) {
	out := make([]*paprikav1.ArtifactComponentImage, 0, len(raw))
	for _, entry := range raw {
		comp, img, ok := strings.Cut(entry, "=")
		comp = strings.TrimSpace(comp)
		img = strings.TrimSpace(img)
		if !ok || comp == "" || img == "" {
			return nil, fmt.Errorf("invalid --image %q: expected component=repo@sha256:<digest>", entry)
		}
		out = append(out, &paprikav1.ArtifactComponentImage{Name: comp, Image: img})
	}
	return out, nil
}

func splitUpstreamFlag(defaultNS, raw string) (ns, name string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	if left, right, ok := strings.Cut(raw, "/"); ok {
		return strings.TrimSpace(left), strings.TrimSpace(right)
	}
	return defaultNS, raw
}

func runArtifactPublish(
	ctx context.Context,
	client v1connect.PaprikaServiceClient,
	w io.Writer,
	output, ns, appName string,
	flags *artifactCLIFlags,
) error {
	reviewReq, err := buildArtifactReviewRequest(ns, appName, flags)
	if err != nil {
		return err
	}
	reviewRes, err := client.ReviewArtifactPublication(ctx, connect.NewRequest(reviewReq))
	if err != nil {
		return fmt.Errorf("review artifact publication for %s: %w", appName, friendlyError(err))
	}
	rev := reviewRes.Msg
	if !flags.yes {
		return writeArtifactReview(w, output, rev)
	}
	if !rev.ReadyToPublish {
		return fmt.Errorf("artifact publication blocked: %s", firstCLIBlockingIssue(rev.ValidationIssues))
	}
	pubRes, err := client.PublishVersionedArtifact(ctx, connect.NewRequest(&paprikav1.PublishVersionedArtifactRequest{
		ApplicationNamespace:        rev.ApplicationNamespace,
		ApplicationName:             rev.ApplicationName,
		Artifact:                    reviewReq.Artifact,
		ConfigMapName:               rev.ConfigMapName,
		ManifestsYaml:               reviewReq.ManifestsYaml,
		UpstreamNamespace:           reviewReq.UpstreamNamespace,
		UpstreamName:                reviewReq.UpstreamName,
		ReviewToken:                 rev.ReviewToken,
		ExpectedApplicationUid:      rev.ExpectedApplicationUid,
		ExpectedResourceVersion:     rev.ExpectedResourceVersion,
		ExpectedCurrentManifestHash: rev.ExpectedCurrentManifestHash,
		ExpectedCurrentConfigMap:    rev.ExpectedCurrentConfigMap,
		IdempotencyKey:              flags.idempotencyKey,
	}))
	if err != nil {
		return fmt.Errorf("publish versioned artifact for %s: %w", appName, friendlyError(err))
	}
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, pubRes.Msg)
	}
	p := pubRes.Msg
	if err := artifactPrintf(w, "Published immutable snapshot %s (%s) to %s/%s [idempotentReplay=%t]\n",
		p.ConfigMapName, abbreviateDigest(p.ManifestHash), p.ApplicationNamespace, p.ApplicationName, p.IdempotentReplay); err != nil {
		return err
	}
	return artifactPrintf(w, "Notice: %s\n", p.PublicationNotice)
}

func writeArtifactComposer(w io.Writer, output string, c *paprikav1.GetArtifactComposerResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, c)
	}
	appNS, appName := "", ""
	if c.Application != nil {
		appNS, appName = c.Application.Namespace, c.Application.Name
	}
	ver := ""
	if c.Artifact != nil {
		ver = c.Artifact.Version
	}
	if err := artifactPrintf(w, "Artifact composer: %s/%s %s\n",
		emptyOrValue(appNS, "-"), emptyOrValue(appName, "-"), emptyOrValue(ver, "(draft)")); err != nil {
		return err
	}
	if c.Artifact != nil {
		if err := artifactPrintf(w, "Repository: %s  Revision: %s\n",
			emptyOrValue(c.Artifact.Repository, "-"), emptyOrValue(c.Artifact.Revision, "-")); err != nil {
			return err
		}
		if err := writeArtifactComponentsTable(w, c.Artifact.Components); err != nil {
			return err
		}
	}
	if err := writeArtifactTargetsTable(w, c.Targets); err != nil {
		return err
	}
	return artifactPrintf(w, "\nNotice: %s\n%s\n", c.BindingNotice, c.PublicationNotice)
}

func writeArtifactReview(w io.Writer, output string, r *paprikav1.ReviewArtifactPublicationResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, r)
	}
	status := "READY TO PUBLISH"
	if !r.ReadyToPublish {
		status = "BLOCKED"
	} else if r.IdempotentNoop {
		status = "ALREADY PUBLISHED (NO-OP)"
	}
	if err := artifactPrintf(w, "Artifact publication review: %s/%s — %s\n", r.ApplicationNamespace, r.ApplicationName, status); err != nil {
		return err
	}
	if err := artifactPrintf(w, "ConfigMap: %s  ManifestHash: %s  Config: %s\n",
		r.ConfigMapName, abbreviateDigest(r.ManifestHash), r.ConfigId); err != nil {
		return err
	}
	if err := artifactPrintf(w, "ReviewToken: %s  AppUID: %s  RV: %s\n",
		r.ReviewToken, r.ExpectedApplicationUid, r.ExpectedResourceVersion); err != nil {
		return err
	}
	if err := writeArtifactComponentsTable(w, r.ComponentBindings); err != nil {
		return err
	}
	if err := writeArtifactValidationIssues(w, r.ValidationIssues); err != nil {
		return err
	}
	return artifactPrintf(w, "\nNotice: %s\n%s\n", r.BindingNotice, r.PublicationNotice)
}

func writeArtifactValidationIssues(w io.Writer, issues []*paprikav1.ArtifactValidationIssue) error {
	if len(issues) == 0 {
		return nil
	}
	if err := artifactPrintf(w, "\nValidation Issues (%d):\n", len(issues)); err != nil {
		return err
	}
	for _, issue := range issues {
		if err := artifactPrintf(w, "  - [%s] %s: %s\n", issue.Code, issue.Field, issue.Message); err != nil {
			return err
		}
	}
	return nil
}

func writeArtifactComponentsTable(w io.Writer, comps []*paprikav1.ArtifactComponentImage) error {
	if err := artifactPrintf(w, "\nComponents (%d):\n", len(comps)); err != nil {
		return err
	}
	if len(comps) == 0 {
		return artifactPrintln(w, "  (none)")
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if err := artifactPrintln(tw, "COMPONENT\tDIGEST\tBINDING"); err != nil {
		return err
	}
	for _, c := range comps {
		if err := artifactPrintf(tw, "%s\t%s\t%s\n",
			c.Name, emptyOrValue(c.Digest, c.Image), formatArtifactBindingState(c.BindingState)); err != nil {
			return err
		}
	}
	return flushArtifactTable(tw)
}

func writeArtifactTargetsTable(w io.Writer, targets []*paprikav1.ArtifactTargetManifestSummary) error {
	if err := artifactPrintf(w, "\nTarget Manifests (%d):\n", len(targets)); err != nil {
		return err
	}
	if len(targets) == 0 {
		return artifactPrintln(w, "  (none)")
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if err := artifactPrintln(tw, "TARGET\tAPPLICATION\tCONFIG\tCONFIGMAP\tHASH\tSTATUS"); err != nil {
		return err
	}
	for _, t := range targets {
		if err := artifactPrintf(tw, "%s\t%s/%s\t%s\t%s\t%s\t%s\n",
			t.TargetName,
			t.ApplicationNamespace, t.ApplicationName,
			emptyOrValue(t.ConfigId, "-"),
			emptyOrValue(t.ConfigMapName, "-"),
			abbreviateDigest(t.ManifestHash),
			formatArtifactPublicationState(t.PublicationState),
		); err != nil {
			return err
		}
	}
	return flushArtifactTable(tw)
}

func formatArtifactBindingState(s paprikav1.ArtifactComponentBindingState) string {
	switch s {
	case paprikav1.ArtifactComponentBindingState_ARTIFACT_COMPONENT_BINDING_STATE_MATCH:
		return "Match"
	case paprikav1.ArtifactComponentBindingState_ARTIFACT_COMPONENT_BINDING_STATE_MISMATCH:
		return "Mismatch"
	case paprikav1.ArtifactComponentBindingState_ARTIFACT_COMPONENT_BINDING_STATE_MISSING:
		return "Missing"
	case paprikav1.ArtifactComponentBindingState_ARTIFACT_COMPONENT_BINDING_STATE_UNVALIDATED:
		return "Unvalidated"
	case paprikav1.ArtifactComponentBindingState_ARTIFACT_COMPONENT_BINDING_STATE_UNSPECIFIED:
		return "Unknown"
	default:
		return "Unknown"
	}
}

func formatArtifactPublicationState(s paprikav1.ArtifactPublicationState) string {
	switch s {
	case paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_NOT_PUBLISHED:
		return "Not published"
	case paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_PUBLISHED:
		return "Published"
	case paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_DRIFTED:
		return "Drifted"
	case paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_UNAVAILABLE:
		return "Unavailable"
	case paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_UNSPECIFIED:
		return "Unknown"
	default:
		return "Unknown"
	}
}

func firstCLIBlockingIssue(issues []*paprikav1.ArtifactValidationIssue) string {
	for _, i := range issues {
		if i.Blocking {
			return i.Message
		}
	}
	return "validation failed"
}

func artifactPrintf(w io.Writer, format string, args ...any) error {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		return fmt.Errorf("write artifact output: %w", err)
	}
	return nil
}

func artifactPrintln(w io.Writer, args ...any) error {
	if _, err := fmt.Fprintln(w, args...); err != nil {
		return fmt.Errorf("write artifact output: %w", err)
	}
	return nil
}

func flushArtifactTable(tw *tabwriter.Writer) error {
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush artifact table: %w", err)
	}
	return nil
}
