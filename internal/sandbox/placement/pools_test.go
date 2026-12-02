package placement

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestSelectAndRecoverPool(t *testing.T) {
	pools, err := Parse([]byte(`pools:
- name: local
- name: vm
  labels: {provider: hosted, region: mel}
  target: {nodeSelector: {arch: arm64}, runtimeClassName: sandboxed}
`))
	require.NoError(t, err)
	for _, selector := range []*metav1.LabelSelector{nil, {}, {MatchLabels: map[string]string{"provider": Agent}}} {
		got, selectErr := pools.Select(selector)
		require.NoError(t, selectErr)
		require.Equal(t, "local", got.Name)
	}
	got, err := pools.Select(&metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
		{Key: "region", Operator: metav1.LabelSelectorOpIn, Values: []string{"mel"}},
	}, MatchLabels: map[string]string{"provider": "hosted", "pool": "vm"}})
	require.NoError(t, err)
	require.Equal(t, &pools.Pools[1], got)
	digest := got.Target.Digest()
	got.Labels["region"] = "other"
	require.Equal(t, got, pools.Pinned("vm", digest))
	got.Target.NodeSelector["arch"] = "amd64"
	require.Nil(t, pools.Pinned("vm", digest))
	other, err := pools.Select(&metav1.LabelSelector{MatchLabels: map[string]string{"pool": "missing"}})
	require.NoError(t, err)
	require.Nil(t, other)
	_, err = pools.Select(&metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "region", Operator: "invalid"}}})
	require.Error(t, err)
}

func TestInvalidPoolConfiguration(t *testing.T) {
	for _, data := range []string{
		"pools: [{name: a}]\n---\npools: [{name: b}]",
		"pools: []", "pools: [{name: a}, {name: a}]", "pools: [{name: 'foo.bar'}]",
		"pools: [{name: a, target: {runtimeClassName: BAD}}]",
		"pools: [{name: a, labels: {pool: b}}]",
		"pools: [{name: a, target: {nodeSelector: {'#bad': b}}}]",
		"pools: [{name: a, target: {nodeSelectors: {arch: amd64}}}]",
		"pools: [{name: a, name: b}]",
	} {
		_, err := Parse([]byte(data))
		require.Error(t, err, data)
	}
}
