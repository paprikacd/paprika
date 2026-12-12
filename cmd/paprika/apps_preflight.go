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
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func preflightAppCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var stage, releaseName string
	var includeAdmission bool

	cmd := &cobra.Command{
		Use:   "preflight NAME",
		Short: "Run a read-only, target-aware deployment plan and preflight check",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.GetDeploymentPreflight(ctx, connect.NewRequest(&paprikav1.GetDeploymentPreflightRequest{
				Namespace:        nsFn(),
				Name:             args[0],
				Stage:            stage,
				ReleaseName:      releaseName,
				IncludeAdmission: includeAdmission,
			}))
			if err != nil {
				return fmt.Errorf("run deployment preflight for %s: %w", args[0], friendlyError(err))
			}
			return writeDeploymentPreflight(cmd.OutOrStdout(), *output, res.Msg)
		},
	}

	cmd.Flags().StringVar(&stage, "stage", "", "Target stage name override (defaults to the application's active stage)")
	cmd.Flags().StringVar(&releaseName, "release", "", "Candidate release name override (defaults to the application's active release)")
	cmd.Flags().BoolVar(&includeAdmission, "include-admission", true, "Run authorized server-side dryRun=All admission checks on direct target clusters")
	return cmd
}

func writeDeploymentPreflight(w io.Writer, output string, p *paprikav1.GetDeploymentPreflightResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, p)
	}
	if err := writePreflightHeader(w, p); err != nil {
		return err
	}
	if err := writePreflightCapabilities(w, p); err != nil {
		return err
	}
	if err := writePreflightResources(w, p.Resources); err != nil {
		return err
	}
	if err := writePreflightHooks(w, p.Hooks); err != nil {
		return err
	}
	if err := writePreflightLocalPolicies(w, p.LocalPolicyFindings); err != nil {
		return err
	}
	return writePreflightFooter(w, p)
}

func preflightPrintf(w io.Writer, format string, args ...any) error {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		return fmt.Errorf("write preflight output: %w", err)
	}
	return nil
}

func preflightPrintln(w io.Writer, args ...any) error {
	if _, err := fmt.Fprintln(w, args...); err != nil {
		return fmt.Errorf("write preflight output: %w", err)
	}
	return nil
}

func flushPreflightTable(tw *tabwriter.Writer) error {
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush preflight table: %w", err)
	}
	return nil
}

func writePreflightHeader(w io.Writer, p *paprikav1.GetDeploymentPreflightResponse) error {
	appNS, appName := "", ""
	if p.Application != nil {
		appNS, appName = p.Application.Namespace, p.Application.Name
	}
	if err := preflightPrintf(w, "Deployment preflight: %s/%s (%s) — No changes applied\n",
		emptyOrValue(appNS, "-"), emptyOrValue(appName, "-"), emptyOrValue(p.CandidateVersion, "-")); err != nil {
		return err
	}
	if p.State == paprikav1.DataState_DATA_STATE_NOT_CONFIGURED {
		return preflightPrintf(w, "Status: NOT CONFIGURED (%s)\n", p.UnavailableReason)
	}
	if err := preflightPrintf(w, "Plan: %s  Content: %s  Config: %s\n",
		emptyOrValue(p.PlanId, "-"), abbreviateDigest(p.ContentHash), abbreviateDigest(p.ConfigHash)); err != nil {
		return err
	}
	if p.Target != nil {
		if err := preflightPrintf(w, "Target: %s / %s (mode=%s, namespace=%s)\n",
			emptyOrValue(p.Target.ClusterLabel, "-"),
			emptyOrValue(p.Target.StageName, "-"),
			emptyOrValue(p.Target.ClusterMode, "-"),
			emptyOrValue(p.Target.TargetNamespace, "-")); err != nil {
			return err
		}
	}
	if p.ObservedAtUnixMs > 0 {
		obs := time.UnixMilli(p.ObservedAtUnixMs).UTC().Format(time.RFC3339)
		exp := time.UnixMilli(p.ExpiresAtUnixMs).UTC().Format(time.RFC3339)
		if err := preflightPrintf(w, "Observed: %s  Expires: %s\n", obs, exp); err != nil {
			return err
		}
	}
	return nil
}

func writePreflightCapabilities(w io.Writer, p *paprikav1.GetDeploymentPreflightResponse) error {
	caps := []*paprikav1.PreflightCapability{
		p.ApplyCapability,
		p.ReadCapability,
		p.VerificationCapability,
		p.HooksCapability,
		p.RolloutCapability,
		p.AdmissionCapability,
	}
	if err := preflightPrintln(w, "\nCapabilities:"); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if err := preflightPrintln(tw, "OPERATION\tSTATE\tDETAIL"); err != nil {
		return err
	}
	for _, c := range caps {
		if c == nil {
			continue
		}
		if err := preflightPrintf(tw, "%s\t%s\t%s\n",
			c.Operation, formatPreflightCapabilityState(c.State), c.Detail); err != nil {
			return err
		}
	}
	return flushPreflightTable(tw)
}

func writePreflightResources(w io.Writer, resources []*paprikav1.PreflightResourceEntry) error {
	if err := preflightPrintf(w, "\nResource Plan (%d):\n", len(resources)); err != nil {
		return err
	}
	if len(resources) == 0 {
		return preflightPrintln(w, "  (none)")
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if err := preflightPrintln(tw, "ACTION\tRESOURCE\tNAME\tNAMESPACE\tSTATUS\tADMISSION\tCHANGES"); err != nil {
		return err
	}
	for _, r := range resources {
		changes := "-"
		if r.ChangedFieldCount > 0 {
			changes = fmt.Sprintf("%d (%d actionable)", r.ChangedFieldCount, r.ActionableFieldCount)
		} else if r.PruneProtected {
			changes = "protected"
		}
		if err := preflightPrintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			formatPreflightAction(r.Action),
			r.Kind,
			r.Name,
			emptyOrValue(r.Namespace, "-"),
			formatPreflightResourceStatus(r.Status),
			formatPreflightCapabilityState(r.AdmissionState),
			changes,
		); err != nil {
			return err
		}
	}
	return flushPreflightTable(tw)
}

func writePreflightHooks(w io.Writer, hooks []*paprikav1.PreflightHookEntry) error {
	if len(hooks) == 0 {
		return nil
	}
	if err := preflightPrintf(w, "\nDeclared Hooks (%d):\n", len(hooks)); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if err := preflightPrintln(tw, "PHASE\tKIND\tNAME\tCAPABILITY\tDETAIL"); err != nil {
		return err
	}
	for _, h := range hooks {
		if err := preflightPrintf(tw, "%s\t%s\t%s\t%s\t%s\n",
			h.Phase, h.Kind, h.Name, formatPreflightCapabilityState(h.CapabilityState), h.CapabilityDetail); err != nil {
			return err
		}
	}
	return flushPreflightTable(tw)
}

func writePreflightLocalPolicies(w io.Writer, findings []*paprikav1.PreflightPolicyFinding) error {
	if len(findings) == 0 {
		return nil
	}
	if err := preflightPrintf(w, "\nLocal Policy Findings (%d):\n", len(findings)); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if err := preflightPrintln(tw, "POLICY\tSEVERITY\tACTION\tRESULT\tMESSAGE"); err != nil {
		return err
	}
	for _, f := range findings {
		res := "PASS"
		if !f.Passed {
			res = "FAIL"
		}
		if err := preflightPrintf(tw, "%s\t%s\t%s\t%s\t%s\n",
			f.PolicyName, emptyOrValue(f.Severity, "-"), emptyOrValue(f.Action, "-"), res, emptyOrValue(f.Message, "-")); err != nil {
			return err
		}
	}
	return flushPreflightTable(tw)
}

func writePreflightFooter(w io.Writer, p *paprikav1.GetDeploymentPreflightResponse) error {
	if len(p.Blockers) > 0 {
		if err := preflightPrintf(w, "\nBlockers (%d):\n", len(p.Blockers)); err != nil {
			return err
		}
		for _, b := range p.Blockers {
			if err := preflightPrintf(w, "  - %s\n", b); err != nil {
				return err
			}
		}
	}
	if strings.TrimSpace(p.PointInTimeNotice) != "" {
		if err := preflightPrintf(w, "\nNotice: %s\n", p.PointInTimeNotice); err != nil {
			return err
		}
	}
	if strings.TrimSpace(p.RevalidationNotice) != "" {
		if err := preflightPrintf(w, "Binding: %s\n", p.RevalidationNotice); err != nil {
			return err
		}
	}
	return nil
}

func formatPreflightCapabilityState(s paprikav1.PreflightCapabilityState) string {
	switch s {
	case paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED:
		return "Supported"
	case paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNSUPPORTED:
		return "Unsupported"
	case paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNREACHABLE:
		return "Unreachable"
	case paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_NOT_CHECKED:
		return "Not checked"
	case paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_FAILED:
		return "Failed"
	case paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNSPECIFIED:
		return "Unknown"
	default:
		return "Unknown"
	}
}

func formatPreflightAction(a paprikav1.PreflightOperationAction) string {
	switch a {
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_CREATE:
		return "Create"
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UPDATE:
		return "Update"
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_PROPOSED_PRUNE:
		return "Proposed prune"
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_PRUNE_PROTECTED:
		return "Prune protected"
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UNCHANGED:
		return "Unchanged"
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_HOOK:
		return "Hook"
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UNKNOWN:
		return "Unknown"
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UNSPECIFIED:
		return "Unknown"
	default:
		return "Unknown"
	}
}

func formatPreflightResourceStatus(s paprikav1.PreflightResourceStatus) string {
	switch s {
	case paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_ADMISSION_PASSED:
		return "Admission passed"
	case paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_REVIEW:
		return "Review"
	case paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_BLOCKED:
		return "Blocked"
	case paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_UNCHANGED:
		return "Unchanged"
	case paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_UNKNOWN:
		return "Unknown"
	case paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_UNSPECIFIED:
		return "Unknown"
	default:
		return "Unknown"
	}
}
