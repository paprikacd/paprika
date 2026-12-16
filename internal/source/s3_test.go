package source

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type testTarEntry struct {
	name     string
	typeflag byte
	body     string
	linkname string
	mode     int64
}

func writeTestTarGz(t *testing.T, entries []testTarEntry) string {
	t.Helper()
	archivePath := filepath.Join(t.TempDir(), "chart.tar.gz")
	// #nosec G304 -- test writes into t.TempDir()
	f, err := os.Create(archivePath)
	require.NoError(t, err)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		tf := entry.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		mode := entry.mode
		if mode == 0 {
			if tf == tar.TypeDir {
				mode = 0o755
			} else {
				mode = 0o644
			}
		}
		hdr := &tar.Header{
			Name:     entry.name,
			Typeflag: tf,
			Mode:     mode,
			Size:     int64(len(entry.body)),
			Linkname: entry.linkname,
		}
		require.NoError(t, tw.WriteHeader(hdr))
		if len(entry.body) > 0 {
			_, err = tw.Write([]byte(entry.body))
			require.NoError(t, err)
		}
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	require.NoError(t, f.Close())
	return archivePath
}

func TestUntarArchive_ExtractsNestedFilesAndInternalSymlink(t *testing.T) {
	t.Parallel()
	archive := writeTestTarGz(t, []testTarEntry{
		{name: "mychart/", typeflag: tar.TypeDir},
		{name: "mychart/Chart.yaml", body: "apiVersion: v2\nname: mychart\n"},
		{name: "mychart/templates/deploy.yaml", body: "kind: Deployment\n"},
		{name: "mychart/latest.yaml", typeflag: tar.TypeSymlink, linkname: "Chart.yaml"},
	})
	dest := t.TempDir()
	require.NoError(t, untarArchive(context.Background(), archive, dest))

	// #nosec G304 -- test reads extracted file from t.TempDir()
	chartData, err := os.ReadFile(filepath.Join(dest, "mychart", "Chart.yaml"))
	require.NoError(t, err)
	require.Contains(t, string(chartData), "name: mychart")

	// #nosec G304 -- test reads extracted file from t.TempDir()
	deployData, err := os.ReadFile(filepath.Join(dest, "mychart", "templates", "deploy.yaml"))
	require.NoError(t, err)
	require.Equal(t, "kind: Deployment\n", string(deployData))

	linkTarget, err := os.Readlink(filepath.Join(dest, "mychart", "latest.yaml"))
	require.NoError(t, err)
	require.Equal(t, "Chart.yaml", linkTarget)
}

func TestUntarArchive_RejectsTraversalAndUnsafeEntries(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		entries []testTarEntry
		wantErr string
	}{
		{
			name:    "relative parent traversal",
			entries: []testTarEntry{{name: "../escape.txt", body: "pwned"}},
			wantErr: "escapes destination",
		},
		{
			name:    "nested traversal",
			entries: []testTarEntry{{name: "chart/../../escape.txt", body: "pwned"}},
			wantErr: "escapes destination",
		},
		{
			name:    "absolute path",
			entries: []testTarEntry{{name: "/etc/passwd", body: "pwned"}},
			wantErr: "absolute path",
		},
		{
			name:    "escaping relative symlink",
			entries: []testTarEntry{{name: "chart/badlink", typeflag: tar.TypeSymlink, linkname: "../../etc/passwd"}},
			wantErr: "escapes destination",
		},
		{
			name:    "absolute symlink",
			entries: []testTarEntry{{name: "chart/abslink", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}},
			wantErr: "unsafe target",
		},
		{
			name: "write through symlink",
			entries: []testTarEntry{
				{name: "chart/link", typeflag: tar.TypeSymlink, linkname: "target.txt"},
				{name: "chart/link", body: "overwrite"},
			},
			wantErr: "existing symlink",
		},
		{
			name:    "unsupported hardlink",
			entries: []testTarEntry{{name: "chart/hard", typeflag: tar.TypeLink, linkname: "chart/other"}},
			wantErr: "unsupported tar entry type",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			archive := writeTestTarGz(t, tc.entries)
			err := untarArchive(context.Background(), archive, t.TempDir())
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestUntarArchive_EnforcesLimitsAndContextCancel(t *testing.T) {
	t.Parallel()
	archive := writeTestTarGz(t, []testTarEntry{
		{name: "a.txt", body: strings.Repeat("A", 1024)},
		{name: "b.txt", body: strings.Repeat("B", 1024)},
	})

	err := untarArchiveWithLimits(context.Background(), archive, t.TempDir(), 1, maxTarTotalBytes)
	require.Error(t, err)
	require.Contains(t, err.Error(), "entry count")

	err = untarArchiveWithLimits(context.Background(), archive, t.TempDir(), maxTarEntries, 512)
	require.Error(t, err)
	require.Contains(t, err.Error(), "size limit")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = untarArchive(ctx, archive, t.TempDir())
	require.ErrorIs(t, err, context.Canceled)
}
