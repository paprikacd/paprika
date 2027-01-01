package workflows

import (
	"strings"
	"testing"

	"github.com/benebsworth/paprika/internal/testutil"
)

func TestCompileCachedActionPattern_BoundsAndZeroAllocHit(t *testing.T) {
	tooLong := strings.Repeat("a", maxActionPatternLen+1)
	if _, err := compileCachedActionPattern(tooLong); err == nil {
		t.Fatalf("expected pattern exceeding %d bytes to be rejected", maxActionPatternLen)
	}

	const pattern = `^[a-z0-9][a-z0-9._-]{1,63}$`
	if issue := checkStringPattern("input.service", pattern, "checkout-api"); issue != nil {
		t.Fatalf("unexpected mismatch: %+v", issue)
	}
	if issue := checkStringPattern("input.service", pattern, "BAD/NAME"); issue == nil {
		t.Fatal("expected mismatch for invalid input")
	}

	testutil.SkipIfRace(t, "allocation counts are not stable under -race instrumentation")
	testutil.AssertMaxAllocs(t, 50, 0, "checkStringPattern(cached)", func() {
		if issue := checkStringPattern("input.service", pattern, "checkout-api"); issue != nil {
			t.Fatalf("unexpected mismatch: %+v", issue)
		}
	})
}

func BenchmarkCheckStringPattern_Cached(b *testing.B) {
	const pattern = `^[a-z0-9][a-z0-9._-]{1,63}$`
	_ = checkStringPattern("input.service", pattern, "checkout-api")
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if issue := checkStringPattern("input.service", pattern, "checkout-api"); issue != nil {
			b.Fatalf("unexpected mismatch: %+v", issue)
		}
	}
}
