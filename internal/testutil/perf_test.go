package testutil

import "testing"

func TestAssertMaxAllocs_ZeroAllocPasses(t *testing.T) {
	sink := 0
	AssertMaxAllocs(t, 20, 0, "integer add", func() {
		sink++
	})
	if sink == 0 {
		t.Fatal("expected callback to execute")
	}
}
