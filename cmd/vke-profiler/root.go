package main

import (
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

//nolint:cyclop // Descriptor traversal keeps every ancestor/open/close race gate explicit.
func openPathNoFollow(path string, flags int, mode uint32, beforeLeaf func()) (int, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return -1, errors.New("resolve path")
	}
	absolute = canonicalDarwinRootAlias(filepath.Clean(absolute))
	components := strings.Split(strings.TrimPrefix(absolute, string(filepath.Separator)), string(filepath.Separator))
	if len(components) == 0 || components[0] == "" {
		return -1, errors.New("path has no leaf")
	}
	parentFD, err := unix.Open(string(filepath.Separator), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return -1, errors.New("open filesystem root")
	}
	for _, component := range components[:len(components)-1] {
		if component == "" || component == "." || component == ".." {
			return -1, closeDescriptorAfterError(parentFD, errors.New("path has invalid ancestor"))
		}
		nextFD, openErr := unix.Openat(parentFD, component, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		closeErr := unix.Close(parentFD)
		if openErr != nil || closeErr != nil {
			if openErr == nil {
				return -1, closeDescriptorAfterError(nextFD, closeErr)
			}
			return -1, errors.New("open no-follow path ancestor")
		}
		parentFD = nextFD
	}
	if beforeLeaf != nil {
		beforeLeaf()
	}
	leafFD, openErr := unix.Openat(parentFD, components[len(components)-1], flags|unix.O_NOFOLLOW, mode)
	closeErr := unix.Close(parentFD)
	if openErr != nil || closeErr != nil {
		if openErr == nil {
			return -1, closeDescriptorAfterError(leafFD, closeErr)
		}
		return -1, errors.New("open no-follow path leaf")
	}
	return leafFD, nil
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
