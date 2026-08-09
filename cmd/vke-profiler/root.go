package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	clockutil "k8s.io/utils/clock"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

const (
	maxAuxiliaryInputBytes int64 = 4 << 20
	allNamespacesScope           = "*"
)

type Ticker interface {
	C() <-chan time.Time
	Stop()
}

type Clock interface {
	Now() time.Time
	NewTicker(time.Duration) Ticker
}

type collectorFactory func(*rest.Config) (*vkeprofile.Collector, error)

type commandDeps struct {
	Clock        Clock
	NewCollector collectorFactory
}

func defaultDeps() commandDeps {
	return commandDeps{
		Clock: defaultClock(),
		NewCollector: func(config *rest.Config) (*vkeprofile.Collector, error) {
			reader, err := vkeprofile.NewReader(config)
			if err != nil {
				return nil, errors.New("create read-only Kubernetes reader")
			}
			return &vkeprofile.Collector{Reader: reader, Clock: clockutil.RealClock{}}, nil
		},
	}
}

func newRootCommand(deps commandDeps, stdout, stderr io.Writer) *cobra.Command {
	if deps.Clock == nil {
		deps.Clock = defaultClock()
	}
	if deps.NewCollector == nil {
		deps.NewCollector = defaultDeps().NewCollector
	}
	command := &cobra.Command{
		Use:           "vke-profiler",
		Short:         "Read-only VKE rightsizing evidence profiler",
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	command.SetOut(stdout)
	command.SetErr(stderr)
	command.AddCommand(
		newInventoryCommand(deps),
		newCollectCommand(deps),
		newValidateCommand(),
		newReportCommand(),
	)
	return command
}

func loadRESTConfig(kubeconfigPath, contextName string) (*rest.Config, error) {
	return loadRESTConfigWithSnapshotHook(kubeconfigPath, contextName, nil)
}

//nolint:cyclop // The kubeconfig trust boundary keeps same-fd, bounds, permissions, and deferred loading explicit.
func loadRESTConfigWithSnapshotHook(kubeconfigPath, contextName string, afterSnapshot func()) (*rest.Config, error) {
	if contextName == "" || contextName != strings.TrimSpace(contextName) {
		return nil, errors.New("context must be an exact non-empty name")
	}
	cleanPath, err := validateExplicitPath(kubeconfigPath, true)
	if err != nil {
		return nil, fmt.Errorf("validate kubeconfig path: %w", err)
	}
	file, err := openBoundedInput(cleanPath, maxAuxiliaryInputBytes)
	if err != nil {
		return nil, errors.New("open private kubeconfig")
	}
	info, statErr := file.Stat()
	if statErr != nil || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.Join(errors.New("kubeconfig must be private"), file.Close())
	}
	data, readErr := io.ReadAll(io.LimitReader(file, maxAuxiliaryInputBytes+1))
	closeErr := file.Close()
	if readErr != nil || closeErr != nil || int64(len(data)) > maxAuxiliaryInputBytes {
		return nil, errors.Join(errors.New("read bounded kubeconfig"), readErr, closeErr)
	}
	rawSnapshot, err := clientcmd.Load(data)
	if err != nil {
		return nil, errors.New("parse kubeconfig")
	}
	for _, cluster := range rawSnapshot.Clusters {
		cluster.LocationOfOrigin = cleanPath
	}
	for _, authInfo := range rawSnapshot.AuthInfos {
		authInfo.LocationOfOrigin = cleanPath
	}
	if resolveErr := clientcmd.ResolveLocalPaths(rawSnapshot); resolveErr != nil {
		return nil, errors.New("resolve kubeconfig file references")
	}
	if snapshotErr := snapshotKubeconfigReferences(rawSnapshot); snapshotErr != nil {
		return nil, snapshotErr
	}
	if afterSnapshot != nil {
		afterSnapshot()
	}
	loadingRules := &snapshotConfigLoader{config: rawSnapshot}
	overrides := &clientcmd.ConfigOverrides{CurrentContext: contextName}
	loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, overrides)
	raw, err := loader.RawConfig()
	if err != nil {
		return nil, errors.New("load kubeconfig")
	}
	if _, ok := raw.Contexts[contextName]; !ok {
		return nil, fmt.Errorf("context %q is not present in kubeconfig", contextName)
	}
	config, err := loader.ClientConfig()
	if err != nil {
		return nil, errors.New("build Kubernetes client configuration")
	}
	return config, nil
}

//nolint:cyclop,gocognit // Each supported credential reference has distinct mode, inlining, and path-clearing rules.
func snapshotKubeconfigReferences(config *clientcmdapi.Config) error {
	for _, cluster := range config.Clusters {
		if cluster.CertificateAuthority == "" {
			continue
		}
		data, err := readKubeconfigReference(cluster.CertificateAuthority, false)
		if err != nil {
			return errors.New("load bounded kubeconfig certificate authority")
		}
		if len(cluster.CertificateAuthorityData) == 0 {
			cluster.CertificateAuthorityData = data
		}
		cluster.CertificateAuthority = ""
	}
	for _, authInfo := range config.AuthInfos {
		if authInfo.Exec != nil || authInfo.AuthProvider != nil {
			return errors.New("unsupported kubeconfig credential provider")
		}
		if authInfo.ClientCertificate != "" {
			data, err := readKubeconfigReference(authInfo.ClientCertificate, false)
			if err != nil {
				return errors.New("load bounded kubeconfig client certificate")
			}
			if len(authInfo.ClientCertificateData) == 0 {
				authInfo.ClientCertificateData = data
			}
			authInfo.ClientCertificate = ""
		}
		if authInfo.ClientKey != "" {
			data, err := readKubeconfigReference(authInfo.ClientKey, true)
			if err != nil {
				return errors.New("load private kubeconfig client key")
			}
			if len(authInfo.ClientKeyData) == 0 {
				authInfo.ClientKeyData = data
			}
			authInfo.ClientKey = ""
		}
		if authInfo.TokenFile != "" {
			data, err := readKubeconfigReference(authInfo.TokenFile, true)
			if err != nil {
				return errors.New("load private kubeconfig token file")
			}
			if authInfo.Token == "" {
				authInfo.Token = strings.TrimSpace(string(data))
			}
			authInfo.TokenFile = ""
		}
	}
	return nil
}

func readKubeconfigReference(path string, private bool) ([]byte, error) {
	file, err := openBoundedInput(path, maxAuxiliaryInputBytes)
	if err != nil {
		return nil, errors.New("open kubeconfig referenced file")
	}
	info, statErr := file.Stat()
	if statErr != nil {
		return nil, errors.Join(errors.New("inspect kubeconfig referenced file"), file.Close())
	}
	permissions := info.Mode().Perm()
	if private && permissions != 0o600 {
		return nil, errors.Join(errors.New("kubeconfig referenced secret must have mode 0600"), file.Close())
	}
	if !private && permissions&0o022 != 0 {
		return nil, errors.Join(errors.New("kubeconfig referenced certificate is writable by group or other"), file.Close())
	}
	data, readErr := io.ReadAll(io.LimitReader(file, maxAuxiliaryInputBytes+1))
	closeErr := file.Close()
	if readErr != nil || closeErr != nil || int64(len(data)) > maxAuxiliaryInputBytes {
		return nil, errors.Join(errors.New("read bounded kubeconfig referenced file"), readErr, closeErr)
	}
	return data, nil
}

type snapshotConfigLoader struct {
	config *clientcmdapi.Config
}

func (loader *snapshotConfigLoader) Load() (*clientcmdapi.Config, error) {
	return loader.config.DeepCopy(), nil
}

func (loader *snapshotConfigLoader) GetStartingConfig() (*clientcmdapi.Config, error) {
	return loader.config.DeepCopy(), nil
}

func (*snapshotConfigLoader) GetLoadingPrecedence() []string { return nil }
func (*snapshotConfigLoader) GetDefaultFilename() string     { return "" }
func (*snapshotConfigLoader) IsExplicitFile() bool           { return false }
func (*snapshotConfigLoader) GetExplicitFile() string        { return "" }
func (*snapshotConfigLoader) IsDefaultConfig(*rest.Config) bool {
	return false
}

//nolint:cyclop,nestif // Explicit path validation keeps every no-follow trust-boundary check visible.
func validateExplicitPath(path string, mustExist bool) (string, error) {
	if path == "" || strings.ContainsRune(path, '\x00') {
		return "", errors.New("path must be non-empty")
	}
	if filepath.Clean(path) != path {
		return "", errors.New("path must be explicit and clean")
	}
	for _, component := range strings.Split(filepath.ToSlash(path), "/") {
		if component == ".." {
			return "", errors.New("path traversal is forbidden")
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", errors.New("resolve path")
	}
	if mustExist {
		info, err := os.Lstat(abs)
		if err != nil {
			return "", errors.New("path is not accessible")
		}
		if !info.Mode().IsRegular() {
			return "", errors.New("path is not a regular file")
		}
	} else if parent, err := os.Stat(filepath.Dir(abs)); err != nil || !parent.IsDir() {
		return "", errors.New("output parent is not an accessible directory")
	} else if _, err := os.Lstat(abs); err == nil {
		return "", errors.New("output already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("inspect output path")
	}
	return abs, nil
}

func openBoundedInput(path string, maxBytes int64) (*os.File, error) {
	return openBoundedInputWithHook(path, maxBytes, nil)
}

func openBoundedInputWithHook(path string, maxBytes int64, beforeLeaf func()) (*os.File, error) {
	cleanPath, err := validateExplicitPath(path, true)
	if err != nil {
		return nil, err
	}
	fd, err := openPathNoFollow(cleanPath, unix.O_RDONLY|unix.O_CLOEXEC, 0, beforeLeaf)
	if err != nil {
		return nil, errors.New("open input")
	}
	file := os.NewFile(uintptr(fd), cleanPath) //nolint:gosec // unix.Open returned a valid non-negative descriptor.
	if file == nil {
		if closeErr := unix.Close(fd); closeErr != nil {
			return nil, errors.Join(errors.New("open input"), fmt.Errorf("close input descriptor: %w", closeErr))
		}
		return nil, errors.New("open input")
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, errors.Join(errors.New("input is not a bounded regular file"), file.Close())
	}
	return file, nil
}

func createPrivateOutput(path string) (*os.File, error) {
	return createPrivateOutputWithHook(path, nil)
}

func createPrivateOutputWithHook(path string, beforeLeaf func()) (*os.File, error) {
	cleanPath, err := validateExplicitPath(path, false)
	if err != nil {
		return nil, err
	}
	fd, err := openPathNoFollow(cleanPath, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0o600, beforeLeaf)
	if err != nil {
		return nil, errors.New("create private output")
	}
	file := os.NewFile(uintptr(fd), cleanPath) //nolint:gosec // unix.Open returned a valid non-negative descriptor.
	if file == nil {
		if closeErr := unix.Close(fd); closeErr != nil {
			return nil, errors.Join(errors.New("create private output"), fmt.Errorf("close output descriptor: %w", closeErr))
		}
		return nil, errors.New("create private output")
	}
	return file, nil
}

type transactionalOutputOps struct {
	write         func(*os.File, func(io.Writer) error) error
	sync          func(*os.File) error
	close         func(*os.File) error
	link          func(int, string, string) error
	beforePublish func()
}

func defaultTransactionalOutputOps() transactionalOutputOps {
	return transactionalOutputOps{
		write: func(file *os.File, render func(io.Writer) error) error { return render(file) },
		sync:  func(file *os.File) error { return file.Sync() },
		close: func(file *os.File) error { return file.Close() },
		link: func(parentFD int, temporaryLeaf, finalLeaf string) error {
			return unix.Linkat(parentFD, temporaryLeaf, parentFD, finalLeaf, 0)
		},
	}
}

func writePrivateOutputAtomically(path string, render func(io.Writer) error) error {
	return writePrivateOutputAtomicallyWithOps(path, render, defaultTransactionalOutputOps())
}

//nolint:cyclop // Transaction phases keep exact temp cleanup and no-replace publication explicit.
func writePrivateOutputAtomicallyWithOps(path string, render func(io.Writer) error, ops transactionalOutputOps) (returnErr error) {
	cleanPath, err := validateExplicitPath(path, false)
	if err != nil {
		return err
	}
	parentFD, finalLeaf, err := openPathParentNoFollow(cleanPath)
	if err != nil {
		return errors.New("open transactional output parent")
	}
	defer func() {
		if closeErr := unix.Close(parentFD); closeErr != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close transactional output parent: %w", closeErr))
		}
	}()
	var finalStat unix.Stat_t
	if statErr := unix.Fstatat(parentFD, finalLeaf, &finalStat, unix.AT_SYMLINK_NOFOLLOW); statErr == nil {
		return errors.New("transactional output already exists")
	} else if !errors.Is(statErr, unix.ENOENT) {
		return errors.New("inspect transactional output")
	}
	temporaryLeaf, file, err := createTransactionalTemporary(parentFD, cleanPath)
	if err != nil {
		return err
	}
	temporaryExists := true
	fileOpen := true
	defer func() {
		if fileOpen {
			returnErr = errors.Join(returnErr, file.Close())
		}
		if temporaryExists {
			returnErr = errors.Join(returnErr, unix.Unlinkat(parentFD, temporaryLeaf, 0))
		}
	}()
	if ops.write == nil || ops.sync == nil || ops.close == nil || ops.link == nil {
		return errors.New("transactional output operations are incomplete")
	}
	if err := ops.write(file, render); err != nil {
		return fmt.Errorf("write transactional output: %w", err)
	}
	if err := ops.sync(file); err != nil {
		return fmt.Errorf("sync transactional output: %w", err)
	}
	if err := ops.close(file); err != nil {
		fileOpen = false
		return fmt.Errorf("close transactional output: %w", err)
	}
	fileOpen = false
	if ops.beforePublish != nil {
		ops.beforePublish()
	}
	if err := ops.link(parentFD, temporaryLeaf, finalLeaf); err != nil {
		return fmt.Errorf("publish transactional output without replacement: %w", err)
	}
	if err := unix.Unlinkat(parentFD, temporaryLeaf, 0); err != nil {
		return fmt.Errorf("unlink transactional output temporary file: %w", err)
	}
	temporaryExists = false
	if err := unix.Fsync(parentFD); err != nil {
		return fmt.Errorf("sync transactional output directory: %w", err)
	}
	return nil
}

func createTransactionalTemporary(parentFD int, displayPath string) (string, *os.File, error) {
	for range 16 {
		var entropy [16]byte
		if _, err := rand.Read(entropy[:]); err != nil {
			return "", nil, errors.New("generate transactional output name")
		}
		leaf := ".vke-profiler-output-" + hex.EncodeToString(entropy[:]) + ".tmp"
		fd, err := unix.Openat(parentFD, leaf, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return "", nil, errors.New("create transactional output temporary file")
		}
		file := os.NewFile(uintptr(fd), displayPath) //nolint:gosec // Openat returned a valid non-negative descriptor.
		if file == nil {
			cleanupErr := errors.Join(unix.Unlinkat(parentFD, leaf, 0), unix.Close(fd))
			return "", nil, errors.Join(errors.New("open transactional output temporary file"), cleanupErr)
		}
		return leaf, file, nil
	}
	return "", nil, errors.New("allocate unique transactional output temporary file")
}

func openPathNoFollow(path string, flags int, mode uint32, beforeLeaf func()) (int, error) {
	parentFD, leaf, err := openPathParentNoFollow(path)
	if err != nil {
		return -1, err
	}
	if beforeLeaf != nil {
		beforeLeaf()
	}
	leafFD, openErr := unix.Openat(parentFD, leaf, flags|unix.O_NOFOLLOW, mode)
	closeErr := unix.Close(parentFD)
	if openErr != nil || closeErr != nil {
		if openErr == nil {
			return -1, closeDescriptorAfterError(leafFD, closeErr)
		}
		return -1, errors.New("open no-follow path leaf")
	}
	return leafFD, nil
}

//nolint:cyclop // Descriptor traversal keeps every ancestor/open/close race gate explicit.
func openPathParentNoFollow(path string) (parentFD int, leaf string, returnErr error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return -1, "", errors.New("resolve path")
	}
	absolute = canonicalDarwinRootAlias(filepath.Clean(absolute))
	components := strings.Split(strings.TrimPrefix(absolute, string(filepath.Separator)), string(filepath.Separator))
	if len(components) == 0 || components[0] == "" {
		return -1, "", errors.New("path has no leaf")
	}
	parentFD, err = unix.Open(string(filepath.Separator), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return -1, "", errors.New("open filesystem root")
	}
	for _, component := range components[:len(components)-1] {
		if component == "" || component == "." || component == ".." {
			return -1, "", closeDescriptorAfterError(parentFD, errors.New("path has invalid ancestor"))
		}
		nextFD, openErr := unix.Openat(parentFD, component, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		closeErr := unix.Close(parentFD)
		if openErr != nil || closeErr != nil {
			if openErr == nil {
				return -1, "", closeDescriptorAfterError(nextFD, closeErr)
			}
			return -1, "", errors.New("open no-follow path ancestor")
		}
		parentFD = nextFD
	}
	return parentFD, components[len(components)-1], nil
}

func closeDescriptorAfterError(fd int, cause error) error {
	return errors.Join(cause, unix.Close(fd))
}

func canonicalDarwinRootAlias(path string) string {
	if runtime.GOOS != "darwin" {
		return path
	}
	for alias, target := range map[string]string{"/tmp": "/private/tmp", "/var": "/private/var", "/etc": "/private/etc"} {
		if path == alias {
			return target
		}
		if strings.HasPrefix(path, alias+string(filepath.Separator)) {
			return target + strings.TrimPrefix(path, alias)
		}
	}
	return path
}

func mustMarkFlagRequired(command *cobra.Command, name string) {
	if err := command.MarkFlagRequired(name); err != nil {
		panic(fmt.Sprintf("mark static flag %q required: %v", name, err))
	}
}

func publicError(err error) error {
	if err == nil {
		return nil
	}
	var sanitized *externalReadError
	if errors.As(err, &sanitized) {
		return sanitized
	}
	return &externalReadError{cause: err}
}

type externalReadError struct{ cause error }

func (*externalReadError) Error() string {
	return "read-only Kubernetes API operation failed (vke_api_read_failed)"
}
func (err *externalReadError) Unwrap() error { return err.cause }
