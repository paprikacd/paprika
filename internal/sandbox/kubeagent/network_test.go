package kubeagent

import (
	"testing"

	"github.com/stretchr/testify/require"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestWorkloadPolicyAccountsForAdditiveAllows(t *testing.T) {
	deny := &netv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "deny"},
		Spec:       netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress, netv1.PolicyTypeEgress}},
	}
	allow := &netv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "allow-egress"},
		Spec:       netv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": "selected"}}, PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeEgress}, Egress: []netv1.NetworkPolicyEgressRule{{}}},
	}
	p := Provider{namespace: namespace, kube: fake.NewClientset(deny, allow)}
	blocked, err := p.isolated(t.Context(), map[string]string{"app": "selected"})
	require.NoError(t, err)
	require.False(t, blocked)
	isolated, err := p.isolated(t.Context(), map[string]string{"app": "other"})
	require.NoError(t, err)
	require.True(t, isolated)
}
