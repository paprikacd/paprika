package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/yaml"

	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	"github.com/benebsworth/paprika/internal/sandboxes"
)

func newSandboxesCmd(ctx context.Context, output *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sandboxes",
		Short: "Inspect sandbox policy negotiation, warm-pool benchmarks, and VK Pod subset gates",
	}
	cmd.AddCommand(newSandboxesCheckPolicyCmd(output))
	cmd.AddCommand(newSandboxesBenchmarkCmd(ctx, output))
	cmd.AddCommand(newSandboxesVKCheckCmd(output))
	return cmd
}

func newSandboxesCheckPolicyCmd(output *string) *cobra.Command {
	var project, namespace, image, cpu, mem, egress string
	var maxConcurrent int
	cmd := &cobra.Command{
		Use:   "check-policy",
		Short: "Verify AppProject sandbox policy and provider capability negotiation",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			provider := sandboxes.NewFaultInjectingFakeProvider("agent37")
			offer := provider.Offer()
			sbObj := &sandboxv1alpha1.Sandbox{
				ObjectMeta: metav1.ObjectMeta{Name: "preview-sandbox", Namespace: namespace},
				Spec: sandboxv1alpha1.SandboxSpec{
					ProjectRef: sandboxv1alpha1.LocalResourceName(project),
					Runtime: sandboxv1alpha1.SandboxRuntime{
						Image:  image,
						CPU:    intstr.FromString(cpu),
						Memory: intstr.FromString(mem),
					},
					Lifecycle: &sandboxv1alpha1.SandboxLifecycle{MaxLifetimeSeconds: 1800},
					Network:   &sandboxv1alpha1.SandboxNetwork{EgressPolicy: egress},
					Execution: &sandboxv1alpha1.SandboxExecution{AgentMode: "preferred"},
				},
			}
			enforcer := sandboxes.NewPolicyEnforcer(sandboxes.ProjectSandboxPolicy{
				Project:                project,
				AllowedNamespaces:      []string{namespace},
				AllowedProviders:       []string{offer.Adapter},
				AllowedEgressPolicies:  []string{"restricted", "deny"},
				MaxConcurrentSandboxes: maxConcurrent,
				MaxTotalCPU:            resource.MustParse("8"),
				MaxTotalMemory:         resource.MustParse("16Gi"),
				RequireDenyIngress:     true,
			})
			rejection := offer.Rejection(&sbObj.Spec)
			polErr := enforcer.AuthorizeSandbox(sbObj, &offer, &sandboxes.TenantUsageSnapshot{}, time.Now().UTC())
			result := policyCheckResult{
				Project:          project,
				Namespace:        namespace,
				Adapter:          offer.Adapter,
				OfferRejection:   rejection,
				PolicyAuthorized: rejection == "" && polErr == nil,
			}
			if polErr != nil {
				result.PolicyError = polErr.Error()
			}
			if err := writePolicyCheckOutput(cmd.OutOrStdout(), output, &result); err != nil {
				return err
			}
			if !result.PolicyAuthorized {
				return fmt.Errorf("sandbox placement rejected: %s %s", result.OfferRejection, result.PolicyError)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "default", "AppProject name")
	cmd.Flags().StringVar(&namespace, "ns", "default", "Target Kubernetes namespace")
	cmd.Flags().StringVar(&image, "image", "alpine:3.20", "Sandbox OCI image")
	cmd.Flags().StringVar(&cpu, "cpu", "500m", "Sandbox CPU quantity")
	cmd.Flags().StringVar(&mem, "memory", "512Mi", "Sandbox memory quantity")
	cmd.Flags().StringVar(&egress, "egress", "restricted", "Egress policy (restricted|deny)")
	cmd.Flags().IntVar(&maxConcurrent, "max-concurrent", 4, "Project concurrent sandbox limit")
	return cmd
}

type policyCheckResult struct {
	Project          string `json:"project"`
	Namespace        string `json:"namespace"`
	Adapter          string `json:"adapter"`
	OfferRejection   string `json:"offerRejection,omitempty"`
	PolicyAuthorized bool   `json:"policyAuthorized"`
	PolicyError      string `json:"policyError,omitempty"`
}

func writePolicyCheckOutput(w interface{ Write([]byte) (int, error) }, output *string, result *policyCheckResult) error {
	if output != nil && *output == outputJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(result); err != nil {
			return fmt.Errorf("encode policy check json: %w", err)
		}
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	detail := "ok"
	if result.OfferRejection != "" {
		detail = result.OfferRejection
	} else if result.PolicyError != "" {
		detail = result.PolicyError
	}
	if _, werr := fmt.Fprintln(tw, "PROJECT\tNAMESPACE\tADAPTER\tAUTHORIZED\tDETAIL"); werr != nil {
		return fmt.Errorf("write policy header: %w", werr)
	}
	if _, werr := fmt.Fprintf(tw, "%s\t%s\t%s\t%t\t%s\n", result.Project, result.Namespace, result.Adapter, result.PolicyAuthorized, detail); werr != nil {
		return fmt.Errorf("write policy row: %w", werr)
	}
	if ferr := tw.Flush(); ferr != nil {
		return fmt.Errorf("flush policy output: %w", ferr)
	}
	return nil
}

func newSandboxesBenchmarkCmd(ctx context.Context, output *string) *cobra.Command {
	var samples int
	var warmEnabled bool
	var targetSize int
	var budgetMicros int64
	cmd := &cobra.Command{
		Use:   "benchmark",
		Short: "Run reproducible cold-vs-warm sandbox pool latency and budget benchmark (#286)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			provider := sandboxes.NewFaultInjectingFakeProvider("benchmark-provider")
			report, err := sandboxes.RunWarmPoolBenchmark(ctx, provider, &sandboxes.WarmPoolConfig{
				Enabled:               warmEnabled,
				TargetSize:            targetSize,
				MaxHourlyBudgetMicros: budgetMicros,
				UnitHourlyCostMicros:  50_000,
				Project:               "benchmark",
				Namespace:             "default",
			}, samples, 2*time.Millisecond)
			if err != nil {
				return fmt.Errorf("run warm pool benchmark: %w", err)
			}
			if output != nil && *output == outputJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				if err := enc.Encode(report); err != nil {
					return fmt.Errorf("encode benchmark json: %w", err)
				}
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 2, 2, ' ', 0)
			if _, werr := fmt.Fprintln(tw, "SAMPLES\tWARM_ENABLED\tPOOL_CAP\tCOLD_P95_MS\tWARM_P95_MS\tHIT_RATE\tRECOMMENDATION"); werr != nil {
				return fmt.Errorf("write benchmark header: %w", werr)
			}
			if _, werr := fmt.Fprintf(tw, "%d\t%t\t%d\t%.2f\t%.2f\t%.2f\t%s\n",
				report.Samples, report.WarmPoolEnabled, report.EffectivePoolCapacity,
				report.ColdP95Ms, report.WarmP95Ms, report.WarmHitRate, report.Recommendation); werr != nil {
				return fmt.Errorf("write benchmark row: %w", werr)
			}
			if ferr := tw.Flush(); ferr != nil {
				return fmt.Errorf("flush benchmark output: %w", ferr)
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&samples, "samples", 6, "Benchmark sample count")
	cmd.Flags().BoolVar(&warmEnabled, "warm-enabled", true, "Enable feature-gated warm pool")
	cmd.Flags().IntVar(&targetSize, "target-size", 2, "Desired warm pool size")
	cmd.Flags().Int64Var(&budgetMicros, "budget-micros", 150_000, "Max hourly standby budget in micro-units")
	return cmd
}

func newSandboxesVKCheckCmd(output *string) *cobra.Command {
	return &cobra.Command{
		Use:   "vk-check <pod-manifest.yaml>",
		Short: "Validate whether a Pod fits the non-conformant Virtual Kubelet sandbox subset (#287)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := os.ReadFile(args[0])
			if err != nil {
				return fmt.Errorf("reading pod manifest %s: %w", args[0], err)
			}
			var pod corev1.Pod
			if err := yaml.Unmarshal(raw, &pod); err != nil {
				return fmt.Errorf("decoding pod manifest: %w", err)
			}
			reasons := sandboxes.ValidatePodSubset(&pod)
			res := vkCheckResult{
				Pod:      pod.Name,
				Eligible: len(reasons) == 0,
				Reasons:  reasons,
			}
			if err := writeVKCheckOutput(cmd.OutOrStdout(), output, &res); err != nil {
				return err
			}
			if !res.Eligible {
				return fmt.Errorf("pod %q is outside restricted sandbox subset: %s", pod.Name, strings.Join(reasons, "; "))
			}
			return nil
		},
	}
}

type vkCheckResult struct {
	Pod      string   `json:"pod"`
	Eligible bool     `json:"eligible"`
	Reasons  []string `json:"reasons,omitempty"`
}

func writeVKCheckOutput(w interface{ Write([]byte) (int, error) }, output *string, res *vkCheckResult) error {
	if output != nil && *output == outputJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			return fmt.Errorf("encode vk-check json: %w", err)
		}
		return nil
	}
	status := "ELIGIBLE"
	if !res.Eligible {
		status = "REJECTED"
	}
	if _, werr := fmt.Fprintf(w, "%s: %s\n", res.Pod, status); werr != nil {
		return fmt.Errorf("write vk-check status: %w", werr)
	}
	for _, r := range res.Reasons {
		if _, werr := fmt.Fprintf(w, "  - %s\n", r); werr != nil {
			return fmt.Errorf("write vk-check reason: %w", werr)
		}
	}
	return nil
}
