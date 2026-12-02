package kubeagent

import (
	"context"
	"fmt"
	"slices"

	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

// Kubernetes NetworkPolicy allowances are additive. Check every policy that
// selects the workload, including policies alongside the namespace default.
func (p *Provider) isolated(ctx context.Context, podLabels labels.Set) (bool, error) {
	policies, err := p.kube.NetworkingV1().NetworkPolicies(p.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return false, fmt.Errorf("read workload network policies: %w", err)
	}
	ingress, egress := false, false
	for i := range policies.Items {
		spec := &policies.Items[i].Spec
		selector, err := metav1.LabelSelectorAsSelector(&spec.PodSelector)
		if err != nil {
			return false, fmt.Errorf("read network policy selector: %w", err)
		}
		if !selector.Matches(podLabels) {
			continue
		}
		if slices.Contains(spec.PolicyTypes, netv1.PolicyTypeIngress) {
			if len(spec.Ingress) > 0 {
				return false, nil
			}
			ingress = true
		}
		if slices.Contains(spec.PolicyTypes, netv1.PolicyTypeEgress) {
			if len(spec.Egress) > 0 {
				return false, nil
			}
			egress = true
		}
	}
	return ingress && egress, nil
}
