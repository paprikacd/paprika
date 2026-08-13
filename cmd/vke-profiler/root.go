package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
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
	maxAuxiliaryInputBytes   int64 = 4 << 20
	allNamespacesScope             = "*"
	oidcRunnerMarker               = "__vke_profiler_oidc_runner_v1"
	oidcRunnerFailure              = "vke_oidc_runner_failed\n"
	maxRunnerExecutableBytes       = 256 << 20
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
	OIDCExec     oidcExecResolver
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
		OIDCExec: defaultOIDCExecResolver(),
	}
}

func newRootCommand(deps commandDeps, stdout, stderr io.Writer) *cobra.Command {
	if deps.Clock == nil {
		deps.Clock = defaultClock()
	}
	if deps.NewCollector == nil {
		deps.NewCollector = defaultDeps().NewCollector
	}
	deps.OIDCExec = normalizeOIDCExecResolver(deps.OIDCExec)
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
		newExportCommand(),
	)
	return command
}

func loadRESTConfig(kubeconfigPath, contextName string) (*rest.Config, error) {
	config, cleanup, err := loadRESTConfigWithOptionsAndSnapshotHook(kubeconfigPath, contextName, kubeconfigLoadOptions{}, nil)
	if cleanup != nil {
		err = errors.Join(err, cleanup())
	}
	return config, err
}

func loadRESTConfigWithSnapshotHook(kubeconfigPath, contextName string, afterSnapshot func()) (*rest.Config, error) {
	config, cleanup, err := loadRESTConfigWithOptionsAndSnapshotHook(kubeconfigPath, contextName, kubeconfigLoadOptions{}, afterSnapshot)
	if cleanup != nil {
		err = errors.Join(err, cleanup())
	}
	return config, err
}

type kubeconfigLoadOptions struct {
	allowOIDCExec bool
	oidcHelper    string
	oidcExec      oidcExecResolver
}

func loadRESTConfigWithRunner(kubeconfigPath, contextName string, options kubeconfigLoadOptions) (*rest.Config, func() error, error) {
	return loadRESTConfigWithOptionsAndSnapshotHook(kubeconfigPath, contextName, options, nil)
}

//nolint:cyclop,gocyclo // The kubeconfig trust boundary keeps same-fd, bounds, permissions, and deferred loading explicit.
func loadRESTConfigWithOptionsAndSnapshotHook(kubeconfigPath, contextName string, options kubeconfigLoadOptions, afterSnapshot func()) (*rest.Config, func() error, error) {
	if options.oidcHelper != "" && !options.allowOIDCExec {
		return nil, nil, errors.New("--oidc-helper requires --allow-oidc-exec")
	}
	if contextName == "" || contextName != strings.TrimSpace(contextName) {
		return nil, nil, errors.New("context must be an exact non-empty name")
	}
	cleanPath, err := validateExplicitPath(kubeconfigPath, true)
	if err != nil {
		return nil, nil, fmt.Errorf("validate kubeconfig path: %w", err)
	}
	file, err := openBoundedInput(cleanPath, maxAuxiliaryInputBytes)
	if err != nil {
		return nil, nil, errors.New("open private kubeconfig")
	}
	info, statErr := file.Stat()
	if statErr != nil || info.Mode().Perm()&0o077 != 0 {
		return nil, nil, errors.Join(errors.New("kubeconfig must be private"), file.Close())
	}
	data, readErr := io.ReadAll(io.LimitReader(file, maxAuxiliaryInputBytes+1))
	closeErr := file.Close()
	if readErr != nil || closeErr != nil || int64(len(data)) > maxAuxiliaryInputBytes {
		return nil, nil, errors.Join(errors.New("read bounded kubeconfig"), readErr, closeErr)
	}
	rawSnapshot, err := clientcmd.Load(data)
	if err != nil {
		return nil, nil, errors.New("parse kubeconfig")
	}
	for _, cluster := range rawSnapshot.Clusters {
		cluster.LocationOfOrigin = cleanPath
	}
	for _, authInfo := range rawSnapshot.AuthInfos {
		authInfo.LocationOfOrigin = cleanPath
	}
	if resolveErr := clientcmd.ResolveLocalPaths(rawSnapshot); resolveErr != nil {
		return nil, nil, errors.New("resolve kubeconfig file references")
	}
	runnerCleanup, snapshotErr := snapshotKubeconfigReferences(rawSnapshot, options)
	if snapshotErr != nil {
		return nil, nil, snapshotErr
	}
	cleanupOnError := func(loadErr error) (*rest.Config, func() error, error) {
		if runnerCleanup != nil {
			loadErr = errors.Join(loadErr, runnerCleanup())
		}
		return nil, nil, loadErr
	}
	if afterSnapshot != nil {
		afterSnapshot()
	}
	loadingRules := &snapshotConfigLoader{config: rawSnapshot}
	overrides := &clientcmd.ConfigOverrides{CurrentContext: contextName}
	loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, overrides)
	raw, err := loader.RawConfig()
	if err != nil {
		return cleanupOnError(errors.New("load kubeconfig"))
	}
	if _, ok := raw.Contexts[contextName]; !ok {
		return cleanupOnError(fmt.Errorf("context %q is not present in kubeconfig", contextName))
	}
	config, err := loader.ClientConfig()
	if err != nil {
		return cleanupOnError(errors.New("build Kubernetes client configuration"))
	}
	return config, runnerCleanup, nil
}

//nolint:cyclop,gocognit,gocyclo,nestif // Each supported credential reference has distinct mode, inlining, and path-clearing rules.
func snapshotKubeconfigReferences(config *clientcmdapi.Config, options kubeconfigLoadOptions) (func() error, error) {
	for _, cluster := range config.Clusters {
		if cluster.CertificateAuthority == "" {
			continue
		}
		data, err := readKubeconfigReference(cluster.CertificateAuthority, false)
		if err != nil {
			return nil, errors.New("load bounded kubeconfig certificate authority")
		}
		if len(cluster.CertificateAuthorityData) == 0 {
			cluster.CertificateAuthorityData = data
		}
		cluster.CertificateAuthority = ""
	}
	var runner *privateExecutable
	cleanupRunner := func() error {
		if runner == nil {
			return nil
		}
		if err := runner.cleanup(); err != nil {
			return errors.New("cleanup private OIDC runner")
		}
		return nil
	}
	for _, authInfo := range config.AuthInfos {
		if authInfo.AuthProvider != nil {
			return nil, errors.Join(errors.New("unsupported kubeconfig credential provider"), cleanupRunner())
		}
		if authInfo.Exec != nil {
			if !options.allowOIDCExec {
				return nil, errors.Join(errors.New("unsupported kubeconfig credential provider"), cleanupRunner())
			}
			if runner == nil {
				var runnerErr error
				runner, runnerErr = copyCurrentExecutableToPrivateRunner(options.oidcExec)
				if runnerErr != nil {
					return nil, errors.New("create private OIDC credential runner")
				}
			}
			if err := rewriteVerifiedOIDCExec(authInfo.Exec, options.oidcExec, options.oidcHelper, runner.path); err != nil {
				return nil, errors.Join(errors.New("unsupported or unsafe OIDC exec credential configuration"), cleanupRunner())
			}
		}
		if authInfo.ClientCertificate != "" {
			data, err := readKubeconfigReference(authInfo.ClientCertificate, false)
			if err != nil {
				return nil, errors.Join(errors.New("load bounded kubeconfig client certificate"), cleanupRunner())
			}
			if len(authInfo.ClientCertificateData) == 0 {
				authInfo.ClientCertificateData = data
			}
			authInfo.ClientCertificate = ""
		}
		if authInfo.ClientKey != "" {
			data, err := readKubeconfigReference(authInfo.ClientKey, true)
			if err != nil {
				return nil, errors.Join(errors.New("load private kubeconfig client key"), cleanupRunner())
			}
			if len(authInfo.ClientKeyData) == 0 {
				authInfo.ClientKeyData = data
			}
			authInfo.ClientKey = ""
		}
		if authInfo.TokenFile != "" {
			data, err := readKubeconfigReference(authInfo.TokenFile, true)
			if err != nil {
				return nil, errors.Join(errors.New("load private kubeconfig token file"), cleanupRunner())
			}
			if authInfo.Token == "" {
				authInfo.Token = strings.TrimSpace(string(data))
			}
			authInfo.TokenFile = ""
		}
	}
	if runner == nil {
		return nil, nil
	}
	return cleanupRunner, nil
}

type oidcExecResolver struct {
	lookPath     func(string) (string, error)
	evalSymlinks func(string) (string, error)
	currentUID   func() uint32
	ownerUID     func(os.FileInfo) (uint32, bool)
	executable   func() (string, error)
	afterResolve func()
}

func defaultOIDCExecResolver() oidcExecResolver {
	return oidcExecResolver{
		lookPath:     exec.LookPath,
		evalSymlinks: filepath.EvalSymlinks,
		currentUID:   func() uint32 { return uint32(os.Getuid()) }, //nolint:gosec // POSIX Getuid is nonnegative and UID-width bounded.
		ownerUID:     fileOwnerUID,
		executable:   os.Executable,
	}
}

func normalizeOIDCExecResolver(resolver oidcExecResolver) oidcExecResolver {
	defaults := defaultOIDCExecResolver()
	if resolver.lookPath == nil {
		resolver.lookPath = defaults.lookPath
	}
	if resolver.evalSymlinks == nil {
		resolver.evalSymlinks = defaults.evalSymlinks
	}
	if resolver.currentUID == nil {
		resolver.currentUID = defaults.currentUID
	}
	if resolver.ownerUID == nil {
		resolver.ownerUID = defaults.ownerUID
	}
	if resolver.executable == nil {
		resolver.executable = defaults.executable
	}
	return resolver
}

//nolint:cyclop,gocyclo // Every accepted exec field and filesystem property is an explicit security gate.
func rewriteVerifiedOIDCExec(config *clientcmdapi.ExecConfig, resolver oidcExecResolver, explicitHelper, runnerPath string) error {
	resolver = normalizeOIDCExecResolver(resolver)
	if filepath.Base(config.Command) != "kubectl" || len(config.Args) < 2 || config.Args[0] != "oidc-login" || config.Args[1] != "get-token" {
		return errors.New("invalid OIDC exec command")
	}
	if config.APIVersion != "client.authentication.k8s.io/v1" && config.APIVersion != "client.authentication.k8s.io/v1beta1" {
		return errors.New("invalid OIDC exec API version")
	}
	if len(config.Env) != 0 || config.ProvideClusterInfo || (config.InteractiveMode != clientcmdapi.NeverExecInteractiveMode && config.InteractiveMode != clientcmdapi.IfAvailableExecInteractiveMode) {
		return errors.New("invalid OIDC exec process options")
	}
	if err := validateOIDCExecArguments(config.Args[2:], resolver); err != nil {
		return err
	}
	entry := explicitHelper
	var err error
	if entry == "" {
		entry, err = resolver.lookPath("kubectl-oidc_login")
		if err != nil {
			return errors.New("resolve OIDC exec helper")
		}
		entry, err = filepath.Abs(entry)
	} else if !filepath.IsAbs(entry) {
		return errors.New("explicit OIDC exec helper is not absolute")
	}
	if err != nil || filepath.Clean(entry) != entry || validateTrustedExecutableParents(entry, resolver) != nil {
		return errors.New("validate OIDC exec helper path")
	}
	resolved := entry
	if explicitHelper == "" {
		resolved, err = resolver.evalSymlinks(entry)
		if err != nil {
			return errors.New("resolve OIDC exec helper symlinks")
		}
		resolved, err = filepath.Abs(resolved)
		if err != nil || filepath.Clean(resolved) != resolved || validateTrustedExecutableParents(resolved, resolver) != nil {
			return errors.New("validate resolved OIDC exec helper path")
		}
	}
	metadata, err := readVerifiedHelperMetadata(resolved, resolver, 128<<20)
	if err != nil {
		return err
	}
	if resolver.afterResolve != nil {
		resolver.afterResolve()
	}
	verified, err := readVerifiedHelperMetadata(resolved, resolver, 128<<20)
	if err != nil || metadata != verified {
		return errors.New("OIDC exec helper changed during validation")
	}
	config.Command = runnerPath
	config.Args = append([]string{oidcRunnerMarker, metadata.path, metadata.sha256, metadata.device, metadata.inode, "get-token"}, config.Args[2:]...)
	config.InstallHint = ""
	config.PluginPolicy = clientcmdapi.PluginPolicy{
		PolicyType: clientcmdapi.PluginPolicyAllowlist,
		Allowlist:  []clientcmdapi.AllowlistEntry{{Command: runnerPath}},
	}
	return nil
}

type verifiedHelperMetadata struct {
	path, sha256, device, inode string
}

//nolint:cyclop // Same-descriptor type, mode, ownership, identity, size, hash, and close checks are intentionally fail closed.
func readVerifiedHelperMetadata(path string, resolver oidcExecResolver, maxBytes int64) (verifiedHelperMetadata, error) {
	fd, err := openPathNoFollow(path, unix.O_RDONLY|unix.O_CLOEXEC, 0, nil)
	if err != nil {
		return verifiedHelperMetadata{}, errors.New("open verified OIDC exec helper")
	}
	file := os.NewFile(uintptr(fd), path) //nolint:gosec // openPathNoFollow returned a valid descriptor.
	if file == nil {
		return verifiedHelperMetadata{}, closeDescriptorAfterError(fd, errors.New("open verified OIDC exec helper"))
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 || info.Mode().Perm()&0o022 != 0 || info.Size() > maxBytes {
		return verifiedHelperMetadata{}, errors.Join(errors.New("OIDC exec helper is not a trusted bounded executable"), file.Close())
	}
	uid, ok := resolver.ownerUID(info)
	if !ok || (uid != 0 && uid != resolver.currentUID()) {
		return verifiedHelperMetadata{}, errors.Join(errors.New("OIDC exec helper has untrusted ownership"), file.Close())
	}
	device, inode, ok := fileDeviceInode(info)
	if !ok {
		return verifiedHelperMetadata{}, errors.Join(errors.New("inspect OIDC exec helper identity"), file.Close())
	}
	hash := sha256.New()
	written, copyErr := io.Copy(hash, io.LimitReader(file, maxBytes+1))
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil || written > maxBytes {
		return verifiedHelperMetadata{}, errors.Join(errors.New("hash bounded OIDC exec helper"), copyErr, closeErr)
	}
	return verifiedHelperMetadata{
		path: path, sha256: hex.EncodeToString(hash.Sum(nil)), device: device, inode: inode,
	}, nil
}

func fileDeviceInode(info os.FileInfo) (device, inode string, ok bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", "", false
	}
	return strconv.FormatUint(uint64(stat.Dev), 10), strconv.FormatUint(uint64(stat.Ino), 10), true //nolint:gosec // Filesystem device and inode identifiers are nonnegative.
}

func validateTrustedExecutableParents(path string, resolver oidcExecResolver) error {
	parent := filepath.Dir(path)
	for {
		info, err := os.Lstat(parent)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
			return errors.New("OIDC exec helper has an untrusted parent")
		}
		uid, ok := resolver.ownerUID(info)
		if !ok || (uid != 0 && uid != resolver.currentUID()) {
			return errors.New("OIDC exec helper parent has untrusted ownership")
		}
		next := filepath.Dir(parent)
		if next == parent {
			return nil
		}
		parent = next
	}
}

func fileOwnerUID(info os.FileInfo) (uint32, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return stat.Uid, true
}

type oidcArgument struct {
	name  string
	value string
}

//nolint:cyclop // Strict flag parsing rejects every unrecognized or ambiguous token.
func validateOIDCExecArguments(arguments []string, resolver oidcExecResolver) error {
	allowed := map[string]bool{
		"oidc-issuer-url": true, "oidc-client-id": true, "grant-type": true, "skip-open-browser": true,
		"authentication-timeout-sec": true, "oidc-extra-scope": true, "token-cache-dir": true,
		"listen-address": true, "oidc-client-secret": true,
	}
	parsed := make([]oidcArgument, 0, len(arguments))
	seen := make(map[string]struct{}, len(allowed))
	for index := 0; index < len(arguments); index++ {
		token := arguments[index]
		if !strings.HasPrefix(token, "--") || strings.ContainsAny(token, "\x00\r\n") {
			return errors.New("invalid OIDC exec argument")
		}
		nameValue := strings.SplitN(strings.TrimPrefix(token, "--"), "=", 2)
		name := nameValue[0]
		if !allowed[name] {
			return errors.New("unknown OIDC exec argument")
		}
		var value string
		if len(nameValue) == 2 {
			value = nameValue[1]
		} else if name == "skip-open-browser" {
			value = "true"
		} else {
			index++
			if index >= len(arguments) || strings.HasPrefix(arguments[index], "--") {
				return errors.New("missing OIDC exec argument value")
			}
			value = arguments[index]
		}
		if value == "" || strings.ContainsAny(value, "\x00\r\n") {
			return errors.New("invalid OIDC exec argument value")
		}
		if _, duplicate := seen[name]; duplicate && name != "oidc-extra-scope" {
			return errors.New("duplicate OIDC exec argument")
		}
		seen[name] = struct{}{}
		parsed = append(parsed, oidcArgument{name: name, value: value})
	}
	if _, ok := seen["oidc-issuer-url"]; !ok {
		return errors.New("missing OIDC issuer")
	}
	if _, ok := seen["oidc-client-id"]; !ok {
		return errors.New("missing OIDC client ID")
	}
	for _, argument := range parsed {
		if err := validateOIDCArgumentValue(argument, resolver); err != nil {
			return err
		}
	}
	return nil
}

//nolint:cyclop,gocyclo // Per-flag validation deliberately keeps each allowlisted security rule explicit.
func validateOIDCArgumentValue(argument oidcArgument, resolver oidcExecResolver) error {
	switch argument.name {
	case "oidc-issuer-url":
		issuer, err := url.Parse(argument.value)
		if err != nil || issuer.Scheme != "https" || issuer.Host == "" || issuer.User != nil || issuer.Fragment != "" {
			return errors.New("invalid OIDC issuer")
		}
	case "listen-address":
		host, port, err := net.SplitHostPort(argument.value)
		portNumber, portErr := strconv.Atoi(port)
		if err != nil || portErr != nil || portNumber < 1 || portNumber > 65535 || (host != "localhost" && (net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback())) {
			return errors.New("invalid OIDC listener")
		}
	case "token-cache-dir":
		if err := validateOIDCTokenCachePath(argument.value, resolver); err != nil {
			return err
		}
	case "authentication-timeout-sec":
		seconds, err := strconv.ParseUint(argument.value, 10, 32)
		if err != nil || seconds == 0 || seconds > 900 {
			return errors.New("invalid OIDC authentication timeout")
		}
	case "skip-open-browser":
		if _, err := strconv.ParseBool(argument.value); err != nil {
			return errors.New("invalid OIDC browser option")
		}
	}
	return nil
}

//nolint:cyclop // Component-by-component cache validation keeps the private-anchor boundary explicit.
func validateOIDCTokenCachePath(path string, resolver oidcExecResolver) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("invalid OIDC token cache path")
	}
	privateAnchor := false
	current := string(filepath.Separator)
	components := strings.Split(strings.TrimPrefix(path, string(filepath.Separator)), string(filepath.Separator))
	for index, component := range components {
		current = filepath.Join(current, component)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if !privateAnchor {
				return errors.New("OIDC token cache has no private user-owned ancestor")
			}
			for _, remaining := range components[index+1:] {
				if remaining == "" {
					return errors.New("invalid OIDC token cache path")
				}
			}
			return nil
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("unsafe OIDC token cache path")
		}
		uid, ok := resolver.ownerUID(info)
		if !ok {
			return errors.New("inspect OIDC token cache ownership")
		}
		if privateAnchor {
			if uid != resolver.currentUID() || info.Mode().Perm()&0o077 != 0 {
				return errors.New("OIDC token cache is not private")
			}
		} else if uid == resolver.currentUID() && info.Mode().Perm()&0o077 == 0 {
			privateAnchor = true
		} else if info.Mode().Perm()&0o022 != 0 {
			return errors.New("OIDC token cache ancestor is writable")
		}
	}
	if !privateAnchor {
		return errors.New("OIDC token cache has no private user-owned ancestor")
	}
	return nil
}

type oidcRunnerLimits struct {
	timeout            time.Duration
	maxStdoutBytes     int64
	maxStderrBytes     int64
	maxExecutableBytes int64
	tempDir            string
}

func defaultOIDCRunnerLimits() oidcRunnerLimits {
	return oidcRunnerLimits{
		timeout: 120 * time.Second, maxStdoutBytes: 1 << 20, maxStderrBytes: 64 << 10, maxExecutableBytes: 128 << 20,
		tempDir: os.TempDir(),
	}
}

func runOIDCRunnerProcess(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) < 2 || args[1] != oidcRunnerMarker {
		return 1
	}
	return runOIDCRunnerMode(context.Background(), args[2:], stdin, stdout, stderr, defaultOIDCRunnerLimits())
}

func runOIDCRunnerMode(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, limits oidcRunnerLimits) int {
	if err := executeOIDCRunner(ctx, args, stdin, stdout, limits); err != nil {
		if _, writeErr := io.WriteString(stderr, oidcRunnerFailure); writeErr != nil {
			return 1
		}
		return 1
	}
	return 0
}

//nolint:cyclop,gocyclo // Runner parsing, revalidation, bounded execution, and cleanup are one fail-closed boundary.
func executeOIDCRunner(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, limits oidcRunnerLimits) (returnErr error) {
	if limits.timeout <= 0 || limits.timeout > 120*time.Second || limits.maxStdoutBytes <= 0 || limits.maxStderrBytes <= 0 || limits.maxExecutableBytes <= 0 {
		return errors.New("invalid OIDC runner limits")
	}
	if len(args) < 6 {
		return errors.New("invalid OIDC runner arguments")
	}
	expected := verifiedHelperMetadata{path: args[0], sha256: args[1], device: args[2], inode: args[3]}
	if !filepath.IsAbs(expected.path) || filepath.Clean(expected.path) != expected.path || !isLowerHexSHA256(expected.sha256) || !isCanonicalUint(expected.device) || !isCanonicalUint(expected.inode) {
		return errors.New("invalid OIDC runner metadata")
	}
	helperArgs := args[4:]
	if helperArgs[0] != "get-token" {
		return errors.New("invalid OIDC runner helper command")
	}
	resolver := defaultOIDCExecResolver()
	if err := validateTrustedExecutableParents(expected.path, resolver); err != nil {
		return errors.New("unsafe OIDC runner helper parent")
	}
	if err := validateOIDCExecArguments(helperArgs[1:], resolver); err != nil {
		return errors.New("unsafe OIDC runner helper arguments")
	}
	file, info, err := openRunnerHelper(expected, resolver, limits.maxExecutableBytes)
	if err != nil {
		return err
	}
	helperCopy, digest, err := copyOpenFileToPrivateExecutable(file, info.Size(), limits.maxExecutableBytes, "helper", limits.tempDir)
	if err != nil {
		return err
	}
	defer func() {
		if cleanupErr := helperCopy.cleanup(); cleanupErr != nil {
			returnErr = errors.Join(returnErr, errors.New("cleanup private OIDC helper copy"))
		}
	}()
	if subtle.ConstantTimeCompare([]byte(digest), []byte(expected.sha256)) != 1 {
		return errors.New("OIDC runner helper hash changed")
	}
	stdoutCapture := &boundedCapture{max: limits.maxStdoutBytes}
	stderrCapture := &boundedDiscard{max: limits.maxStderrBytes}
	waitDelay := limits.timeout / 10
	if waitDelay > time.Second {
		waitDelay = time.Second
	}
	if waitDelay <= 0 {
		return errors.New("invalid OIDC runner wait delay")
	}
	execCtx, cancel := context.WithTimeout(ctx, limits.timeout-waitDelay)
	defer cancel()
	command := exec.CommandContext(execCtx, helperCopy.path, helperArgs...) //nolint:gosec // Command is a private same-byte copy; args passed an exact allowlist.
	command.Stdin = stdin
	command.Stdout = stdoutCapture
	command.Stderr = stderrCapture
	command.WaitDelay = waitDelay
	if err := command.Run(); err != nil || stdoutCapture.overflow || stderrCapture.overflow || execCtx.Err() != nil {
		return errors.New("bounded OIDC helper execution failed")
	}
	output := stdoutCapture.Bytes()
	if err := validateExecCredentialOutput(output); err != nil {
		return err
	}
	if _, err := stdout.Write(output); err != nil {
		return errors.New("write bounded OIDC runner output")
	}
	return nil
}

//nolint:cyclop // Same-descriptor helper mode, ownership, identity, and size checks are intentionally fail closed.
func openRunnerHelper(expected verifiedHelperMetadata, resolver oidcExecResolver, maxBytes int64) (*os.File, os.FileInfo, error) {
	fd, err := openPathNoFollow(expected.path, unix.O_RDONLY|unix.O_CLOEXEC, 0, nil)
	if err != nil {
		return nil, nil, errors.New("open OIDC runner helper")
	}
	file := os.NewFile(uintptr(fd), expected.path) //nolint:gosec // openPathNoFollow returned a valid descriptor.
	if file == nil {
		return nil, nil, closeDescriptorAfterError(fd, errors.New("open OIDC runner helper"))
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 || info.Mode().Perm()&0o022 != 0 || info.Size() > maxBytes {
		return nil, nil, errors.Join(errors.New("OIDC runner helper is unsafe"), file.Close())
	}
	uid, ok := resolver.ownerUID(info)
	device, inode, identityOK := fileDeviceInode(info)
	if !ok || (uid != 0 && uid != resolver.currentUID()) || !identityOK || device != expected.device || inode != expected.inode {
		return nil, nil, errors.Join(errors.New("OIDC runner helper identity changed"), file.Close())
	}
	return file, info, nil
}

func isLowerHexSHA256(value string) bool {
	if len(value) != sha256.Size*2 || strings.ToLower(value) != value {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func isCanonicalUint(value string) bool {
	parsed, err := strconv.ParseUint(value, 10, 64)
	return err == nil && strconv.FormatUint(parsed, 10) == value
}

type execCredentialEnvelope struct {
	APIVersion string                `json:"apiVersion"`
	Kind       string                `json:"kind"`
	Status     *execCredentialStatus `json:"status"`
}

type execCredentialStatus struct {
	Token                 string `json:"token"`
	ClientCertificateData string `json:"clientCertificateData"`
	ClientKeyData         string `json:"clientKeyData"`
}

func validateExecCredentialOutput(output []byte) error {
	var credential execCredentialEnvelope
	if err := json.Unmarshal(output, &credential); err != nil {
		return errors.New("malformed OIDC ExecCredential output")
	}
	if credential.Kind != "ExecCredential" || (credential.APIVersion != "client.authentication.k8s.io/v1" && credential.APIVersion != "client.authentication.k8s.io/v1beta1") || credential.Status == nil {
		return errors.New("invalid OIDC ExecCredential output")
	}
	if credential.Status.Token == "" && (credential.Status.ClientCertificateData == "" || credential.Status.ClientKeyData == "") {
		return errors.New("OIDC ExecCredential has no credential")
	}
	return nil
}

var errBoundedWriterOverflow = errors.New("bounded writer overflow")

type boundedCapture struct {
	buffer   bytes.Buffer
	max      int64
	overflow bool
}

func (writer *boundedCapture) Write(data []byte) (int, error) {
	remaining := writer.max - int64(writer.buffer.Len())
	if int64(len(data)) > remaining {
		writer.overflow = true
		if remaining > 0 {
			if _, err := writer.buffer.Write(data[:remaining]); err != nil {
				return 0, errors.New("buffer bounded OIDC helper output")
			}
		}
		return 0, errBoundedWriterOverflow
	}
	written, err := writer.buffer.Write(data)
	if err != nil {
		return written, errors.New("buffer bounded OIDC helper output")
	}
	return written, nil
}

func (writer *boundedCapture) Bytes() []byte { return writer.buffer.Bytes() }

type boundedDiscard struct {
	written  int64
	max      int64
	overflow bool
}

func (writer *boundedDiscard) Write(data []byte) (int, error) {
	if int64(len(data)) > writer.max-writer.written {
		writer.overflow = true
		return 0, errBoundedWriterOverflow
	}
	writer.written += int64(len(data))
	return len(data), nil
}

type privateExecutable struct {
	baseFD, dirFD  int
	directoryLeaf  string
	executableLeaf string
	path           string
	cleaned        bool
}

func copyCurrentExecutableToPrivateRunner(resolver oidcExecResolver) (*privateExecutable, error) {
	resolver = normalizeOIDCExecResolver(resolver)
	executable, err := resolver.executable()
	if err != nil {
		return nil, errors.New("locate current profiler executable")
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return nil, errors.New("resolve current profiler executable")
	}
	fd, err := openPathNoFollow(executable, unix.O_RDONLY|unix.O_CLOEXEC, 0, nil)
	if err != nil {
		return nil, errors.New("open current profiler executable")
	}
	file := os.NewFile(uintptr(fd), executable) //nolint:gosec // openPathNoFollow returned a valid descriptor.
	if file == nil {
		return nil, closeDescriptorAfterError(fd, errors.New("open current profiler executable"))
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxRunnerExecutableBytes {
		return nil, errors.Join(errors.New("current profiler executable is not bounded"), file.Close())
	}
	runner, _, err := copyOpenFileToPrivateExecutable(file, info.Size(), maxRunnerExecutableBytes, "runner", os.TempDir())
	return runner, err
}

func copyOpenFileToPrivateExecutable(source *os.File, expectedSize, maxBytes int64, purpose, tempDir string) (*privateExecutable, string, error) {
	artifact, destination, err := createPrivateExecutable(purpose, tempDir)
	if err != nil {
		return nil, "", errors.Join(err, source.Close())
	}
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(destination, hash), io.LimitReader(source, maxBytes+1))
	sourceCloseErr := source.Close()
	syncErr := destination.Sync()
	destinationCloseErr := destination.Close()
	if copyErr != nil || sourceCloseErr != nil || syncErr != nil || destinationCloseErr != nil || written > maxBytes || written != expectedSize {
		return nil, "", errors.Join(errors.New("copy bounded private executable"), artifact.cleanup())
	}
	return artifact, hex.EncodeToString(hash.Sum(nil)), nil
}

func createPrivateExecutable(purpose, tempDir string) (*privateExecutable, *os.File, error) {
	if tempDir == "" {
		return nil, nil, errors.New("private executable temp directory is empty")
	}
	basePath := canonicalDarwinRootAlias(filepath.Clean(tempDir))
	baseFD, err := openPathNoFollow(basePath, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0, nil)
	if err != nil {
		return nil, nil, errors.New("open private executable temp parent")
	}
	for range 16 {
		var entropy [16]byte
		if _, err := rand.Read(entropy[:]); err != nil {
			return nil, nil, closeDescriptorAfterError(baseFD, errors.New("generate private executable name"))
		}
		directoryLeaf := ".vke-profiler-" + purpose + "-" + hex.EncodeToString(entropy[:])
		if err := unix.Mkdirat(baseFD, directoryLeaf, 0o700); errors.Is(err, unix.EEXIST) {
			continue
		} else if err != nil {
			return nil, nil, closeDescriptorAfterError(baseFD, errors.New("create private executable directory"))
		}
		dirFD, err := unix.Openat(baseFD, directoryLeaf, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		if err != nil {
			cleanupErr := unix.Unlinkat(baseFD, directoryLeaf, unix.AT_REMOVEDIR)
			return nil, nil, errors.Join(
				closeDescriptorAfterError(baseFD, errors.New("open private executable directory")),
				fixedCleanupError(cleanupErr),
			)
		}
		executableLeaf := "vke-profiler-" + purpose
		fileFD, err := unix.Openat(dirFD, executableLeaf, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o500)
		if err != nil {
			dirCloseErr := unix.Close(dirFD)
			directoryErr := unix.Unlinkat(baseFD, directoryLeaf, unix.AT_REMOVEDIR)
			return nil, nil, errors.Join(
				closeDescriptorAfterError(baseFD, errors.New("create private executable copy")),
				fixedCleanupError(dirCloseErr), fixedCleanupError(directoryErr),
			)
		}
		path := filepath.Join(basePath, directoryLeaf, executableLeaf)
		artifact := &privateExecutable{baseFD: baseFD, dirFD: dirFD, directoryLeaf: directoryLeaf, executableLeaf: executableLeaf, path: path}
		file := os.NewFile(uintptr(fileFD), path) //nolint:gosec // Openat returned a valid descriptor.
		if file == nil {
			return nil, nil, errors.Join(
				errors.New("open private executable copy"),
				fixedCleanupError(unix.Close(fileFD)), artifact.cleanup(),
			)
		}
		return artifact, file, nil
	}
	return nil, nil, closeDescriptorAfterError(baseFD, errors.New("allocate private executable directory"))
}

func fixedCleanupError(err error) error {
	if err == nil {
		return nil
	}
	return errors.New("cleanup private executable")
}

func (artifact *privateExecutable) cleanup() error {
	if artifact == nil || artifact.cleaned {
		return nil
	}
	artifact.cleaned = true
	unlinkErr := unix.Unlinkat(artifact.dirFD, artifact.executableLeaf, 0)
	dirCloseErr := unix.Close(artifact.dirFD)
	directoryErr := unix.Unlinkat(artifact.baseFD, artifact.directoryLeaf, unix.AT_REMOVEDIR)
	baseCloseErr := unix.Close(artifact.baseFD)
	if unlinkErr != nil || dirCloseErr != nil || directoryErr != nil || baseCloseErr != nil {
		return errors.New("cleanup private executable")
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
