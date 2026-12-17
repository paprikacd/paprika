//go:build release_ui

package apiserver

import (
	"io/fs"
	"strings"
	"testing"
)

func TestReleaseEmbeddedUIBundleIncludesInsights(t *testing.T) {
	sub, err := uiStaticFS()
	if err != nil {
		t.Fatalf("open release embedded UI files: %v", err)
	}

	insightsHTML, err := fs.ReadFile(sub, "dashboard/insights/index.html")
	if err != nil {
		t.Fatalf("read embedded dashboard/insights/index.html: %v", err)
	}
	if len(insightsHTML) == 0 || !strings.Contains(string(insightsHTML), "<html") {
		t.Fatalf("embedded dashboard/insights/index.html does not contain valid HTML (len=%d)", len(insightsHTML))
	}
}
