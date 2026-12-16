// Package source provides source resolution for git, S3, and other sources.
package source

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const (
	maxTarEntries      = 10_000
	maxTarTotalBytes   = 256 << 20 // 256 MiB total extracted size guard
	maxTarFileBytes    = 64 << 20  // 64 MiB single file guard
	tarPermissionMask  = 0o777
	defaultTarDirMode  = 0o750
	defaultTarFileMode = 0o640
)

// S3Source represents an S3 object source.
type S3Source struct {
	Bucket    string
	Key       string
	Region    string
	Endpoint  string
	WorkDir   string
	AccessKey string
	SecretKey string
	Path      string
}

// Resolve downloads the S3 object and returns the local path.
func (s *S3Source) Resolve(ctx context.Context) (*ResolveResult, error) {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("load aws config: %w", err)
	}

	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		if s.Endpoint != "" {
			o.BaseEndpoint = aws.String(s.Endpoint)
			o.UsePathStyle = true
		}
	})

	headOut, err := client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(s.Key),
	})
	if err != nil {
		return nil, fmt.Errorf("head object s3://%s/%s: %w", s.Bucket, s.Key, err)
	}

	etag := ""
	if headOut.ETag != nil {
		etag = strings.Trim(*headOut.ETag, `"`)
	}

	localDir := filepath.Join(s.WorkDir, "s3-cache", SanitizeName(s.Bucket))
	// #nosec G301 -- s3 cache requires world-readable directories
	if mkdirErr := os.MkdirAll(localDir, 0o755); mkdirErr != nil {
		return nil, fmt.Errorf("create s3 cache dir: %w", mkdirErr)
	}

	localFile := filepath.Join(localDir, filepath.Base(s.Key))
	if dlErr := s.downloadObject(ctx, client, localFile); dlErr != nil {
		return nil, dlErr
	}

	chartPath := localDir
	if s.Path != "" {
		chartPath = filepath.Join(localDir, s.Path)
	}

	dirHash, err := ComputeDirHash(chartPath)
	if err != nil {
		return nil, fmt.Errorf("compute chart hash: %w", err)
	}

	revision := etag
	if revision == "" {
		revision = dirHash[:16]
	}

	return &ResolveResult{
		LocalPath: chartPath,
		Hash:      dirHash,
		Revision:  revision,
	}, nil
}

func (s *S3Source) downloadObject(ctx context.Context, client *s3.Client, localFile string) error {
	tmpFile := localFile + ".tmp"

	// #nosec G304 -- tmpFile is constructed from sanitized key
	f, createErr := os.Create(tmpFile)
	if createErr != nil {
		return fmt.Errorf("create temp file: %w", createErr)
	}

	getOut, err := client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(s.Key),
	})
	if err != nil {
		return errors.Join(
			fmt.Errorf("get object s3://%s/%s: %w", s.Bucket, s.Key, err),
			closeAndRemoveTmp(f, tmpFile),
		)
	}
	defer func() { _ = getOut.Body.Close() }() //nolint:errcheck // best-effort body close

	if _, copyErr := io.Copy(f, getOut.Body); copyErr != nil {
		return errors.Join(
			fmt.Errorf("download object: %w", copyErr),
			closeAndRemoveTmp(f, tmpFile),
		)
	}
	if closeErr := f.Close(); closeErr != nil {
		return errors.Join(
			fmt.Errorf("close temp file: %w", closeErr),
			removeTmp(tmpFile),
		)
	}

	if strings.HasSuffix(s.Key, ".tgz") || strings.HasSuffix(s.Key, ".tar.gz") {
		if tarErr := untarArchive(ctx, tmpFile, filepath.Dir(localFile)); tarErr != nil {
			return errors.Join(
				fmt.Errorf("extract chart archive: %w", tarErr),
				removeTmp(tmpFile),
			)
		}
		if rmErr := removeTmp(tmpFile); rmErr != nil {
			return rmErr
		}
	} else {
		if renameErr := os.Rename(tmpFile, localFile); renameErr != nil {
			return fmt.Errorf("rename temp file: %w", renameErr)
		}
	}
	return nil
}

func closeAndRemoveTmp(f *os.File, tmpFile string) error {
	var errs []error
	if closeErr := f.Close(); closeErr != nil {
		errs = append(errs, fmt.Errorf("close temp file: %w", closeErr))
	}
	if rmErr := os.Remove(tmpFile); rmErr != nil {
		errs = append(errs, fmt.Errorf("remove temp file: %w", rmErr))
	}
	return errors.Join(errs...)
}

func removeTmp(tmpFile string) error {
	if rmErr := os.Remove(tmpFile); rmErr != nil {
		return fmt.Errorf("remove temp file: %w", rmErr)
	}
	return nil
}

// loadConfig loads the AWS configuration.
func (s *S3Source) loadConfig(ctx context.Context) (aws.Config, error) {
	var opts []func(*awsconfig.LoadOptions) error
	if s.Region != "" {
		opts = append(opts, awsconfig.WithRegion(s.Region))
	}
	if s.Endpoint != "" && s.AccessKey != "" {
		opts = append(opts, awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(s.AccessKey, s.SecretKey, "")))
	} else if s.Endpoint != "" {
		opts = append(opts, awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return aws.Config{}, fmt.Errorf("loading AWS config: %w", err)
	}
	return cfg, nil
}

// untarArchive extracts a tar.gz archive to dest fully in-process using the Go
// standard library (no external tar binary required, enabling distroless images).
// It enforces path-traversal, symlink-escape, entry-count, and decompression-size limits.
func untarArchive(ctx context.Context, tarPath, dest string) error {
	return untarArchiveWithLimits(ctx, tarPath, dest, maxTarEntries, maxTarTotalBytes)
}

func untarArchiveWithLimits(ctx context.Context, tarPath, dest string, maxEntries int, maxBytes int64) error {
	absDest, err := canonicalTarDest(dest)
	if err != nil {
		return err
	}

	// #nosec G304 -- tarPath is created internally inside the source workdir
	f, err := os.Open(tarPath)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer func() { _ = f.Close() }() //nolint:errcheck // best-effort close after read

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip reader: %w", err)
	}
	defer func() { _ = gzr.Close() }() //nolint:errcheck // best-effort close after read

	return extractTarStream(ctx, absDest, tar.NewReader(gzr), maxEntries, maxBytes)
}

func canonicalTarDest(dest string) (string, error) {
	absDest, err := filepath.Abs(dest)
	if err != nil {
		return "", fmt.Errorf("resolve destination path: %w", err)
	}
	// Resolve symlinks on dest itself (e.g. macOS /var -> /private/var) so
	// subsequent symlink-escape checks compare canonical paths.
	if resolved, evalErr := filepath.EvalSymlinks(absDest); evalErr == nil {
		absDest = resolved
	}
	return absDest, nil
}

func extractTarStream(ctx context.Context, absDest string, tr *tar.Reader, maxEntries int, maxBytes int64) error {
	var totalBytes int64
	entries := 0
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("extracting archive: %w", err)
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read tar entry: %w", err)
		}
		entries++
		if entries > maxEntries {
			return fmt.Errorf("archive exceeds maximum entry count (%d)", maxEntries)
		}
		written, err := extractTarEntry(ctx, absDest, hdr, tr, maxBytes-totalBytes)
		if err != nil {
			return err
		}
		totalBytes += written
	}
}

func isMetadataTarEntry(typeflag byte) bool {
	switch typeflag {
	case tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
		return true
	default:
		return false
	}
}

func extractTarEntry(ctx context.Context, absDest string, hdr *tar.Header, r io.Reader, remainingBytes int64) (int64, error) {
	if isMetadataTarEntry(hdr.Typeflag) {
		return 0, nil
	}
	target, err := safeTarTarget(absDest, hdr.Name)
	if err != nil {
		return 0, err
	}
	switch hdr.Typeflag {
	case tar.TypeDir:
		return 0, extractTarDir(absDest, target, hdr)
	case tar.TypeReg:
		return extractTarRegularFile(ctx, absDest, target, hdr, r, remainingBytes)
	case tar.TypeSymlink:
		return 0, extractTarSymlink(absDest, target, hdr.Name, hdr.Linkname)
	default:
		return 0, fmt.Errorf("unsupported tar entry type %q for %q", hdr.Typeflag, hdr.Name)
	}
}

func extractTarDir(absDest, target string, hdr *tar.Header) error {
	if err := ensurePathWithinDest(absDest, filepath.Dir(target)); err != nil {
		return err
	}
	if err := os.MkdirAll(target, sanitizeDirMode(hdr.Mode)); err != nil {
		return fmt.Errorf("create directory %q: %w", hdr.Name, err)
	}
	return nil
}

func safeTarTarget(absDest, entryName string) (string, error) {
	if entryName == "" {
		return "", errors.New("empty tar entry name")
	}
	if filepath.IsAbs(entryName) || strings.HasPrefix(entryName, "/") || strings.HasPrefix(entryName, "\\") {
		return "", fmt.Errorf("tar entry %q uses absolute path", entryName)
	}
	cleaned := filepath.Clean(entryName)
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("tar entry %q escapes destination", entryName)
	}
	target := filepath.Join(absDest, cleaned)
	rel, err := filepath.Rel(absDest, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("tar entry %q escapes destination", entryName)
	}
	return target, nil
}

func ensurePathWithinDest(absDest, dir string) error {
	cur := dir
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			rel, relErr := filepath.Rel(absDest, resolved)
			if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("path %q resolves outside destination", dir)
			}
			return nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return nil
		}
		cur = parent
	}
}

func prepareTarFileTarget(absDest, target, entryName string) error {
	parent := filepath.Dir(target)
	if err := ensurePathWithinDest(absDest, parent); err != nil {
		return err
	}
	if err := os.MkdirAll(parent, defaultTarDirMode); err != nil {
		return fmt.Errorf("create parent dir for %q: %w", entryName, err)
	}
	if err := ensurePathWithinDest(absDest, parent); err != nil {
		return err
	}
	// Refuse overwriting an existing symlink to prevent symlink-following writes.
	if info, statErr := os.Lstat(target); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("tar entry %q targets existing symlink", entryName)
	}
	return nil
}

func extractTarRegularFile(ctx context.Context, absDest, target string, hdr *tar.Header, r io.Reader, remainingBytes int64) (int64, error) {
	if remainingBytes < 0 || hdr.Size > maxTarFileBytes || hdr.Size > remainingBytes {
		return 0, fmt.Errorf("tar entry %q exceeds size limit", hdr.Name)
	}
	if err := prepareTarFileTarget(absDest, target, hdr.Name); err != nil {
		return 0, err
	}
	// #nosec G304 -- target is validated to stay inside absDest
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, sanitizeFileMode(hdr.Mode))
	if err != nil {
		return 0, fmt.Errorf("create file %q: %w", hdr.Name, err)
	}
	limit := min(remainingBytes, maxTarFileBytes)
	written, copyErr := copyWithContext(ctx, out, io.LimitReader(r, limit+1))
	closeErr := out.Close()
	if copyErr != nil {
		return written, fmt.Errorf("write file %q: %w", hdr.Name, copyErr)
	}
	if closeErr != nil {
		return written, fmt.Errorf("close file %q: %w", hdr.Name, closeErr)
	}
	if written > limit {
		_ = os.Remove(target) //nolint:errcheck // best-effort cleanup of oversized file
		return written, fmt.Errorf("tar entry %q exceeds extracted size limit", hdr.Name)
	}
	return written, nil
}

func extractTarSymlink(absDest, target, entryName, linkTarget string) error {
	if linkTarget == "" || filepath.IsAbs(linkTarget) {
		return fmt.Errorf("symlink %q points to unsafe target %q", entryName, linkTarget)
	}
	parent := filepath.Dir(target)
	if err := ensurePathWithinDest(absDest, parent); err != nil {
		return err
	}
	resolvedLink := filepath.Clean(filepath.Join(parent, linkTarget))
	rel, err := filepath.Rel(absDest, resolvedLink)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("symlink %q escapes destination via %q", entryName, linkTarget)
	}
	if err := os.MkdirAll(parent, defaultTarDirMode); err != nil {
		return fmt.Errorf("create parent dir for symlink %q: %w", entryName, err)
	}
	if err := os.Symlink(linkTarget, target); err != nil {
		return fmt.Errorf("create symlink %q: %w", entryName, err)
	}
	return nil
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buf := make([]byte, 32*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, fmt.Errorf("copy cancelled: %w", err)
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			nw, writeErr := dst.Write(buf[:n])
			total += int64(nw)
			if writeErr != nil {
				return total, fmt.Errorf("write extracted bytes: %w", writeErr)
			}
		}
		if errors.Is(readErr, io.EOF) {
			return total, nil
		}
		if readErr != nil {
			return total, fmt.Errorf("read archive bytes: %w", readErr)
		}
	}
}

func sanitizeDirMode(raw int64) fs.FileMode {
	mode := fs.FileMode(raw & tarPermissionMask)
	if mode == 0 {
		return defaultTarDirMode
	}
	// Ensure owner can traverse/write while stripping setuid/setgid/sticky bits.
	return mode | 0o700
}

func sanitizeFileMode(raw int64) fs.FileMode {
	mode := fs.FileMode(raw & tarPermissionMask)
	if mode == 0 {
		return defaultTarFileMode
	}
	return mode | 0o600
}
