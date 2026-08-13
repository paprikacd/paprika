package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	clocktesting "k8s.io/utils/clock/testing"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

func TestMain(testingMain *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == oidcRunnerMarker {
		os.Exit(runOIDCRunnerProcess(os.Args, os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(testingMain.Run())
}

func TestRootHelpRequiredFlagsAndReadOnlySurface(t *testing.T) {
	t.Parallel()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command := newRootCommand(commandDeps{}, stdout, stderr)
	command.SetArgs([]string{"--help"})
	require.NoError(t, command.Execute())
	help := strings.ToLower(stdout.String() + stderr.String())
	for _, name := range []string{"inventory", "collect", "validate", "report", "export"} {
		require.Contains(t, help, name)
	}
	for _, forbidden := range []string{"mutate", "apply", "patch", "drain", "terraform", "vultr", "delete", "cleanup"} {
		require.NotContains(t, help, forbidden)
	}
	require.NotContains(t, help, "vke_oidc_runner")

	for _, test := range []struct {
		args    []string
		missing string
	}{
		{args: []string{"inventory"}, missing: "kubeconfig"},
		{args: []string{"collect"}, missing: "kubeconfig"},
		{args: []string{"validate"}, missing: "input"},
		{args: []string{"report"}, missing: "input"},
		{args: []string{"export"}, missing: "input"},
	} {
		stdout.Reset()
		stderr.Reset()
		command = newRootCommand(commandDeps{}, stdout, stderr)
		command.SetArgs(test.args)
		err := command.Execute()
		require.Error(t, err)
		require.Contains(t, strings.ToLower(err.Error()), test.missing)
	}
}

func TestRootLoadsExactContextWithoutLeakingCredentials(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "wanted", "https://fixture.invalid", "root-fixture-token")
	output := filepath.Join(directory, "inventory.md")
	var got *rest.Config
	deps := commandDeps{
		Clock: &staticClock{now: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)},
		NewCollector: func(config *rest.Config) (*vkeprofile.Collector, error) {
			got = rest.CopyConfig(config)
			return emptyCollector("cluster-uid"), nil
		},
	}
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command := newRootCommand(deps, stdout, stderr)
	command.SetArgs([]string{"inventory", "--kubeconfig", kubeconfig, "--context", "wanted", "--output", output})
	require.NoError(t, command.Execute())
	require.NotNil(t, got)
	require.Equal(t, "https://fixture.invalid", got.Host)
	require.Equal(t, "root-fixture-token", got.BearerToken)
	require.NotContains(t, stdout.String()+stderr.String(), "root-fixture-token")
	require.NotContains(t, stdout.String()+stderr.String(), "clusters:")

	stdout.Reset()
	stderr.Reset()
	command = newRootCommand(deps, stdout, stderr)
	command.SetArgs([]string{"inventory", "--kubeconfig", kubeconfig, "--context", "wrong", "--output", output})
	err := command.Execute()
	require.ErrorContains(t, err, "context")
	require.NotContains(t, stdout.String()+stderr.String()+err.Error(), "root-fixture-token")
}

func TestRootKubeconfigSnapshotSurvivesPathReplacement(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "wanted", "https://original.invalid", "original-token")
	replacement := strings.ReplaceAll(
		"apiVersion: v1\nkind: Config\ncurrent-context: wanted\nclusters:\n- name: cluster\n  cluster:\n    server: https://replacement.invalid\ncontexts:\n- name: wanted\n  context:\n    cluster: cluster\n    user: operator\nusers:\n- name: operator\n  user:\n    token: replacement-token\n",
		"replacement-token", "replacement-secret-never-disclose",
	)
	config, err := loadRESTConfigWithSnapshotHook(kubeconfig, "wanted", func() {
		require.NoError(t, os.Rename(kubeconfig, kubeconfig+".original"))
		require.NoError(t, os.WriteFile(kubeconfig, []byte(replacement), 0o600))
	})
	require.NoError(t, err)
	require.Equal(t, "https://original.invalid", config.Host)
	require.Equal(t, "original-token", config.BearerToken)
	require.NotContains(t, errString(err), "original-token")
	require.NotContains(t, errString(err), "replacement-secret-never-disclose")
}

func TestRootKubeconfigSnapshotResolvesRelativeCredentialFiles(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	for _, name := range []string{"ca.pem", "client.pem", "client-key.pem", "token.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(directory, name), []byte("fixture"), 0o600))
	}
	kubeconfig := filepath.Join(directory, "kubeconfig")
	document := "apiVersion: v1\nkind: Config\ncurrent-context: wanted\nclusters:\n- name: cluster\n  cluster:\n    server: https://fixture.invalid\n    certificate-authority: ca.pem\ncontexts:\n- name: wanted\n  context:\n    cluster: cluster\n    user: operator\nusers:\n- name: operator\n  user:\n    client-certificate: client.pem\n    client-key: client-key.pem\n    tokenFile: token.txt\n"
	require.NoError(t, os.WriteFile(kubeconfig, []byte(document), 0o600))
	config, err := loadRESTConfig(kubeconfig, "wanted")
	require.NoError(t, err)
	require.Equal(t, []byte("fixture"), config.CAData)
	require.Equal(t, []byte("fixture"), config.CertData)
	require.Equal(t, []byte("fixture"), config.KeyData)
	require.Equal(t, "fixture", config.BearerToken)
	require.Empty(t, config.CAFile)
	require.Empty(t, config.CertFile)
	require.Empty(t, config.KeyFile)
	require.Empty(t, config.BearerTokenFile)
}

func TestRootKubeconfigReferencedFilesAreSnapshottedBeforeDeferredLoading(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		swap func(*testing.T, string)
	}{
		{
			name: "leaf replacement",
			swap: func(t *testing.T, credentials string) {
				t.Helper()
				for name, replacement := range map[string]string{"ca.pem": "replacement-ca", "client.pem": "replacement-cert", "client-key.pem": "replacement-key", "token.txt": "replacement-token"} {
					path := filepath.Join(credentials, name)
					require.NoError(t, os.Rename(path, path+".original"))
					require.NoError(t, os.WriteFile(path, []byte(replacement), 0o600))
				}
			},
		},
		{
			name: "parent replacement",
			swap: func(t *testing.T, credentials string) {
				t.Helper()
				require.NoError(t, os.Rename(credentials, credentials+".original"))
				require.NoError(t, os.Mkdir(credentials, 0o700))
				for name, replacement := range map[string]string{"ca.pem": "replacement-ca", "client.pem": "replacement-cert", "client-key.pem": "replacement-key", "token.txt": "replacement-token"} {
					require.NoError(t, os.WriteFile(filepath.Join(credentials, name), []byte(replacement), 0o600))
				}
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			credentials := filepath.Join(directory, "credentials")
			require.NoError(t, os.Mkdir(credentials, 0o700))
			for name, contents := range map[string]string{"ca.pem": "original-ca", "client.pem": "original-cert", "client-key.pem": "original-key", "token.txt": "original-token\n"} {
				require.NoError(t, os.WriteFile(filepath.Join(credentials, name), []byte(contents), 0o600))
			}
			kubeconfig := writeReferencedKubeconfig(t, directory, "credentials")
			config, err := loadRESTConfigWithSnapshotHook(kubeconfig, "wanted", func() { test.swap(t, credentials) })
			require.NoError(t, err)
			require.Equal(t, []byte("original-ca"), config.CAData)
			require.Equal(t, []byte("original-cert"), config.CertData)
			require.Equal(t, []byte("original-key"), config.KeyData)
			require.Equal(t, "original-token", config.BearerToken)
		})
	}
}

func TestRootKubeconfigRejectsExecAndAuthProviderWithoutExecution(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	marker := filepath.Join(directory, "exec-ran")
	script := filepath.Join(directory, "credential-helper")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nprintf ran > '"+marker+"'\n"), 0o700)) //nolint:gosec // Executability is required to prove the forbidden helper is never launched.
	base := "apiVersion: v1\nkind: Config\ncurrent-context: wanted\nclusters:\n- name: cluster\n  cluster:\n    server: https://fixture.invalid\ncontexts:\n- name: wanted\n  context:\n    cluster: cluster\n    user: operator\nusers:\n- name: operator\n  user:\n"
	for _, test := range []struct {
		name string
		auth string
	}{
		{name: "exec", auth: "    exec:\n      apiVersion: client.authentication.k8s.io/v1\n      command: " + script + "\n      interactiveMode: Never\n"},
		{name: "auth provider", auth: "    auth-provider:\n      name: oidc\n      config:\n        id-token: provider-secret\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(directory, strings.ReplaceAll(test.name, " ", "-")+".yaml")
			require.NoError(t, os.WriteFile(path, []byte(base+test.auth), 0o600))
			_, err := loadRESTConfig(path, "wanted")
			require.ErrorContains(t, err, "unsupported")
			require.NoFileExists(t, marker)
			require.NotContains(t, err.Error(), "provider-secret")
		})
	}
}

func TestRootOIDCExecOptInIsLimitedToInventoryAndCollect(t *testing.T) {
	t.Parallel()
	command := newRootCommand(commandDeps{}, &bytes.Buffer{}, &bytes.Buffer{})
	for _, name := range []string{"inventory", "collect"} {
		subcommand, _, err := command.Find([]string{name})
		require.NoError(t, err)
		require.NotNil(t, subcommand.Flags().Lookup("allow-oidc-exec"))
		require.NotNil(t, subcommand.Flags().Lookup("oidc-helper"))
	}
	for _, name := range []string{"validate", "report", "export"} {
		subcommand, _, err := command.Find([]string{name})
		require.NoError(t, err)
		require.Nil(t, subcommand.Flags().Lookup("allow-oidc-exec"))
		require.Nil(t, subcommand.Flags().Lookup("oidc-helper"))
	}
}

func TestRootOIDCHelperRequiresOptIn(t *testing.T) {
	t.Parallel()
	directory := resolvedTempDir(t)
	kubeconfig := writeTestKubeconfig(t, directory, "wanted", "https://fixture.invalid", "pairing-secret")
	for _, subcommand := range []string{"inventory", "collect"} {
		command := newRootCommand(commandDeps{}, &bytes.Buffer{}, &bytes.Buffer{})
		args := []string{subcommand, "--kubeconfig", kubeconfig, "--context", "wanted", "--output", filepath.Join(directory, subcommand+"-pairing.out"), "--oidc-helper", filepath.Join(directory, "helper")}
		if subcommand == "collect" {
			args = append(args, "--duration", "24h")
		}
		command.SetArgs(args)
		err := command.Execute()
		require.EqualError(t, err, "--oidc-helper requires --allow-oidc-exec")
		require.NotContains(t, err.Error(), "pairing-secret")
	}
}

func TestRootOIDCExecUsesExactPrivateHelperWithoutPathLookup(t *testing.T) {
	t.Parallel()
	directory := resolvedTempDir(t)
	helper := writeExecutable(t, directory, "reviewed-kubelogin", "#!/bin/sh\nexit 99\n")
	cache := filepath.Join(directory, "cache")
	config := validOIDCExecConfig(filepath.Join(directory, "kubectl"), cache, "private-helper-secret")
	kubeconfig := writeOIDCExecKubeconfig(t, directory, "https://fixture.invalid", config)
	resolver := testOIDCExecResolver(t, directory)
	resolver.lookPath = func(string) (string, error) { return "", errors.New("PATH lookup must not occur") }
	restConfig, cleanup, err := loadRESTConfigWithRunner(kubeconfig, "wanted", kubeconfigLoadOptions{
		allowOIDCExec: true,
		oidcHelper:    helper,
		oidcExec:      resolver,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cleanup()) })
	require.NotEqual(t, helper, restConfig.ExecProvider.Command)
	require.NotContains(t, restConfig.ExecProvider.Command, "kubectl")
	require.Equal(t, []string{oidcRunnerMarker, helper}, restConfig.ExecProvider.Args[:2])
}

func TestRootOIDCExecRejectsUnsafeExplicitHelpers(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		helper func(t *testing.T, directory string) string
	}{
		{name: "relative", helper: func(_ *testing.T, _ string) string { return "relative/helper" }},
		{name: "symlink", helper: func(t *testing.T, directory string) string {
			t.Helper()
			target := writeExecutable(t, directory, "target-helper", "#!/bin/sh\nexit 99\n")
			link := filepath.Join(directory, "linked-helper")
			require.NoError(t, os.Symlink(target, link))
			return link
		}},
		{name: "writable file", helper: func(t *testing.T, directory string) string {
			t.Helper()
			path := writeExecutable(t, directory, "writable-helper", "#!/bin/sh\nexit 99\n")
			require.NoError(t, os.Chmod(path, 0o722)) //nolint:gosec // Intentionally unsafe mode exercises rejection.
			return path
		}},
		{name: "writable parent", helper: func(t *testing.T, directory string) string {
			t.Helper()
			parent := filepath.Join(directory, "writable-parent")
			require.NoError(t, os.Mkdir(parent, 0o777)) //nolint:gosec // Intentionally unsafe mode exercises rejection.
			require.NoError(t, os.Chmod(parent, 0o777)) //nolint:gosec // Intentionally unsafe mode exercises rejection.
			return writeExecutable(t, parent, "helper", "#!/bin/sh\nexit 99\n")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := resolvedTempDir(t)
			helper := test.helper(t, directory)
			config := validOIDCExecConfig(filepath.Join(directory, "kubectl"), filepath.Join(directory, "cache"), "unsafe-helper-secret")
			kubeconfig := writeOIDCExecKubeconfig(t, directory, "https://fixture.invalid", config)
			_, _, err := loadRESTConfigWithRunner(kubeconfig, "wanted", kubeconfigLoadOptions{
				allowOIDCExec: true,
				oidcHelper:    helper,
				oidcExec:      testOIDCExecResolver(t, directory),
			})
			require.EqualError(t, err, "unsupported or unsafe OIDC exec credential configuration")
			require.NotContains(t, err.Error(), "unsafe-helper-secret")
		})
	}
}

func TestRootOIDCExecOptInRewritesOnlyVerifiedKubelogin(t *testing.T) {
	t.Parallel()
	directory := resolvedTempDir(t)
	plugin := writeExecutable(t, directory, "kubectl-oidc_login", "#!/bin/sh\nexit 99\n")
	entry := filepath.Join(directory, "plugin-entry")
	require.NoError(t, os.Symlink(plugin, entry))
	cache := filepath.Join(directory, "new-cache")
	secret := "omega-client-secret-must-not-leak"
	execConfig := validOIDCExecConfig(filepath.Join(directory, "kubectl"), cache, secret)
	kubeconfig := writeOIDCExecKubeconfig(t, directory, "https://fixture.invalid", execConfig)

	resolver := testOIDCExecResolver(t, directory)
	resolver.lookPath = func(name string) (string, error) {
		require.Equal(t, "kubectl-oidc_login", name)
		return entry, nil
	}
	config, cleanup, err := loadRESTConfigWithRunner(kubeconfig, "wanted", kubeconfigLoadOptions{
		allowOIDCExec: true,
		oidcExec:      resolver,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cleanup()) })
	require.NotNil(t, config.ExecProvider)
	require.NotEqual(t, plugin, config.ExecProvider.Command)
	require.Equal(t, oidcRunnerMarker, config.ExecProvider.Args[0])
	require.Equal(t, plugin, config.ExecProvider.Args[1])
	require.Equal(t, "get-token", config.ExecProvider.Args[5])
	require.NotContains(t, config.ExecProvider.Args, "oidc-login")
	require.Equal(t, clientcmdapi.PluginPolicyAllowlist, config.ExecProvider.PluginPolicy.PolicyType)
	require.Equal(t, config.ExecProvider.Command, config.ExecProvider.PluginPolicy.Allowlist[0].Command)
}

func TestRootOIDCExecOptInIsWiredThroughInventoryAndCollect(t *testing.T) {
	t.Parallel()
	directory := resolvedTempDir(t)
	plugin := writeExecutable(t, directory, "kubectl-oidc_login", "#!/bin/sh\nexit 99\n")
	resolver := testOIDCExecResolver(t, directory)
	resolver.lookPath = func(string) (string, error) { return plugin, nil }
	for _, subcommand := range []string{"inventory", "collect"} {
		t.Run(subcommand, func(t *testing.T) {
			commandResolver := resolver
			execConfig := validOIDCExecConfig(filepath.Join(directory, "kubectl"), filepath.Join(directory, "cache-"+subcommand), "wiring-secret")
			if subcommand == "collect" {
				execConfig.APIVersion = "client.authentication.k8s.io/v1beta1"
				execConfig.InteractiveMode = clientcmdapi.IfAvailableExecInteractiveMode
			} else {
				commandResolver.lookPath = func(string) (string, error) { return "", errors.New("explicit helper must bypass PATH") }
			}
			kubeconfig := writeOIDCExecKubeconfig(t, directory, "https://fixture.invalid", execConfig)
			var captured *rest.Config
			deps := commandDeps{OIDCExec: commandResolver, NewCollector: func(config *rest.Config) (*vkeprofile.Collector, error) {
				captured = rest.CopyConfig(config)
				require.FileExists(t, captured.ExecProvider.Command)
				return nil, errors.New("factory detail must be sanitized")
			}}
			command := newRootCommand(deps, &bytes.Buffer{}, &bytes.Buffer{})
			args := []string{subcommand, "--kubeconfig", kubeconfig, "--context", "wanted", "--output", filepath.Join(directory, subcommand+".out"), "--allow-oidc-exec"}
			if subcommand == "collect" {
				args = append(args, "--duration", "24h")
			} else {
				args = append(args, "--oidc-helper", plugin)
			}
			command.SetArgs(args)
			err := command.Execute()
			require.ErrorContains(t, err, "vke_api_read_failed")
			require.NotNil(t, captured)
			require.NotEqual(t, plugin, captured.ExecProvider.Command)
			require.Equal(t, oidcRunnerMarker, captured.ExecProvider.Args[0])
			require.Equal(t, plugin, captured.ExecProvider.Args[1])
			require.Equal(t, "get-token", captured.ExecProvider.Args[5])
			require.NotContains(t, err.Error(), "wiring-secret")
			require.NoFileExists(t, captured.ExecProvider.Command)
			require.NoDirExists(t, filepath.Dir(captured.ExecProvider.Command))
		})
	}
}

func TestRootOIDCExecOptInStillRejectsAuthProvider(t *testing.T) {
	t.Parallel()
	directory := resolvedTempDir(t)
	config := clientcmdapi.NewConfig()
	config.CurrentContext = "wanted"
	config.Clusters["cluster"] = &clientcmdapi.Cluster{Server: "https://fixture.invalid"}
	config.AuthInfos["operator"] = &clientcmdapi.AuthInfo{AuthProvider: &clientcmdapi.AuthProviderConfig{
		Name: "oidc", Config: map[string]string{"id-token": "auth-provider-secret"}, //nolint:gosec // Deliberate sentinel proves error redaction.
	}}
	config.Contexts["wanted"] = &clientcmdapi.Context{Cluster: "cluster", AuthInfo: "operator"}
	data, err := clientcmd.Write(*config)
	require.NoError(t, err)
	kubeconfig := filepath.Join(directory, "auth-provider-kubeconfig")
	require.NoError(t, os.WriteFile(kubeconfig, data, 0o600))
	_, _, err = loadRESTConfigWithRunner(kubeconfig, "wanted", kubeconfigLoadOptions{allowOIDCExec: true})
	require.EqualError(t, err, "unsupported kubeconfig credential provider")
	require.NotContains(t, err.Error(), "auth-provider-secret")
}

func TestRootOIDCExecOptInRejectsUnsafeShapesWithoutDisclosingSecrets(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		mutate func(t *testing.T, directory string, execConfig *clientcmdapi.ExecConfig, resolver *oidcExecResolver)
	}{
		{name: "wrong command", mutate: func(_ *testing.T, _ string, config *clientcmdapi.ExecConfig, _ *oidcExecResolver) {
			config.Command = "kubectl-other"
		}},
		{name: "wrong prefix", mutate: func(_ *testing.T, _ string, config *clientcmdapi.ExecConfig, _ *oidcExecResolver) {
			config.Args[0] = "get-token"
		}},
		{name: "unknown argument", mutate: func(_ *testing.T, _ string, config *clientcmdapi.ExecConfig, _ *oidcExecResolver) {
			config.Args = append(config.Args, "--evil=credential-secret")
		}},
		{name: "missing argument value", mutate: func(_ *testing.T, _ string, config *clientcmdapi.ExecConfig, _ *oidcExecResolver) {
			config.Args = append(config.Args, "--grant-type")
		}},
		{name: "environment", mutate: func(_ *testing.T, _ string, config *clientcmdapi.ExecConfig, _ *oidcExecResolver) {
			config.Env = []clientcmdapi.ExecEnvVar{{Name: "TOKEN", Value: "environment-secret"}}
		}},
		{name: "api version", mutate: func(_ *testing.T, _ string, config *clientcmdapi.ExecConfig, _ *oidcExecResolver) {
			config.APIVersion = "client.authentication.k8s.io/v1alpha1"
		}},
		{name: "cluster info", mutate: func(_ *testing.T, _ string, config *clientcmdapi.ExecConfig, _ *oidcExecResolver) {
			config.ProvideClusterInfo = true
		}},
		{name: "interactive always", mutate: func(_ *testing.T, _ string, config *clientcmdapi.ExecConfig, _ *oidcExecResolver) {
			config.InteractiveMode = clientcmdapi.AlwaysExecInteractiveMode
		}},
		{name: "insecure issuer", mutate: replaceOIDCArgument("oidc-issuer-url", "http://issuer.invalid/credential-secret")},
		{name: "issuer userinfo", mutate: replaceOIDCArgument("oidc-issuer-url", "https://operator:credential-secret@issuer.invalid")},
		{name: "non-loopback listener", mutate: replaceOIDCArgument("listen-address", "0.0.0.0:8000")},
		{name: "relative cache", mutate: replaceOIDCArgument("token-cache-dir", "relative/credential-secret")},
		{name: "authentication timeout too large", mutate: replaceOIDCArgument("authentication-timeout-sec", "901")},
		{name: "writable executable", mutate: func(t *testing.T, directory string, _ *clientcmdapi.ExecConfig, _ *oidcExecResolver) {
			t.Helper()
			require.NoError(t, os.Chmod(filepath.Join(directory, "kubectl-oidc_login"), 0o722)) //nolint:gosec // Intentionally unsafe mode exercises rejection.
		}},
		{name: "foreign executable", mutate: func(_ *testing.T, _ string, _ *clientcmdapi.ExecConfig, resolver *oidcExecResolver) {
			ownerUID := resolver.ownerUID
			resolver.ownerUID = func(info os.FileInfo) (uint32, bool) {
				uid, ok := ownerUID(info)
				if info.Name() == "kubectl-oidc_login" {
					return ^uint32(0), true
				}
				return uid, ok
			}
		}},
		{name: "foreign cache", mutate: func(t *testing.T, directory string, _ *clientcmdapi.ExecConfig, resolver *oidcExecResolver) {
			t.Helper()
			require.NoError(t, os.Mkdir(filepath.Join(directory, "cache"), 0o700))
			ownerUID := resolver.ownerUID
			resolver.ownerUID = func(info os.FileInfo) (uint32, bool) {
				uid, ok := ownerUID(info)
				if info.Name() == "cache" {
					return ^uint32(0), true
				}
				return uid, ok
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := resolvedTempDir(t)
			plugin := writeExecutable(t, directory, "kubectl-oidc_login", "#!/bin/sh\nexit 99\n")
			cache := filepath.Join(directory, "cache")
			execConfig := validOIDCExecConfig(filepath.Join(directory, "kubectl"), cache, "credential-secret")
			resolver := testOIDCExecResolver(t, directory)
			resolver.lookPath = func(string) (string, error) { return plugin, nil }
			test.mutate(t, directory, execConfig, &resolver)
			kubeconfig := writeOIDCExecKubeconfig(t, directory, "https://fixture.invalid", execConfig)
			_, _, err := loadRESTConfigWithRunner(kubeconfig, "wanted", kubeconfigLoadOptions{allowOIDCExec: true, oidcExec: resolver})
			require.EqualError(t, err, "unsupported or unsafe OIDC exec credential configuration")
			for _, forbidden := range []string{"credential-secret", "environment-secret", "http://", "operator:"} {
				require.NotContains(t, err.Error(), forbidden)
			}
		})
	}
}

func TestRootOIDCExecOptInRejectsUnsafeExecutableAndCachePaths(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		setup func(t *testing.T, root, plugin, cache string) string
	}{
		{name: "writable executable parent", setup: func(t *testing.T, root, plugin, _ string) string {
			t.Helper()
			unsafeParent := filepath.Join(root, "unsafe-bin")
			require.NoError(t, os.Mkdir(unsafeParent, 0o777)) //nolint:gosec // Intentionally unsafe mode exercises rejection.
			require.NoError(t, os.Chmod(unsafeParent, 0o777)) //nolint:gosec // Intentionally unsafe mode exercises rejection.
			return writeExecutable(t, unsafeParent, filepath.Base(plugin), "#!/bin/sh\nexit 99\n")
		}},
		{name: "symlinked executable parent", setup: func(t *testing.T, root, plugin, _ string) string {
			t.Helper()
			realParent := filepath.Join(root, "real-bin")
			require.NoError(t, os.Mkdir(realParent, 0o700))
			target := writeExecutable(t, realParent, filepath.Base(plugin), "#!/bin/sh\nexit 99\n")
			symlinkParent := filepath.Join(root, "linked-bin")
			require.NoError(t, os.Symlink(realParent, symlinkParent))
			return filepath.Join(symlinkParent, filepath.Base(target))
		}},
		{name: "symlinked cache", setup: func(t *testing.T, root, plugin, cache string) string {
			t.Helper()
			writeExecutable(t, root, filepath.Base(plugin), "#!/bin/sh\nexit 99\n")
			realCache := filepath.Join(root, "real-cache")
			require.NoError(t, os.Mkdir(realCache, 0o700))
			require.NoError(t, os.Symlink(realCache, cache))
			return plugin
		}},
		{name: "accessible cache", setup: func(t *testing.T, root, plugin, cache string) string {
			t.Helper()
			writeExecutable(t, root, filepath.Base(plugin), "#!/bin/sh\nexit 99\n")
			require.NoError(t, os.Mkdir(cache, 0o755)) //nolint:gosec // Intentionally accessible mode exercises rejection.
			return plugin
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := resolvedTempDir(t)
			plugin := filepath.Join(root, "kubectl-oidc_login")
			cache := filepath.Join(root, "cache")
			entry := test.setup(t, root, plugin, cache)
			resolver := testOIDCExecResolver(t, root)
			resolver.lookPath = func(string) (string, error) { return entry, nil }
			config := validOIDCExecConfig(filepath.Join(root, "kubectl"), cache, "path-secret")
			kubeconfig := writeOIDCExecKubeconfig(t, root, "https://fixture.invalid", config)
			_, _, err := loadRESTConfigWithRunner(kubeconfig, "wanted", kubeconfigLoadOptions{allowOIDCExec: true, oidcExec: resolver})
			require.EqualError(t, err, "unsupported or unsafe OIDC exec credential configuration")
			require.NotContains(t, err.Error(), "path-secret")
		})
	}
}

func TestRootOIDCExecCanonicalTargetSwapIsRejected(t *testing.T) {
	t.Parallel()
	directory := resolvedTempDir(t)
	plugin := writeExecutable(t, directory, "kubectl-oidc_login", "#!/bin/sh\nexit 99\n")
	resolver := testOIDCExecResolver(t, directory)
	resolver.lookPath = func(string) (string, error) { return plugin, nil }
	resolver.afterResolve = func() {
		require.NoError(t, os.Rename(plugin, plugin+".original"))
		writeExecutable(t, directory, filepath.Base(plugin), "#!/bin/sh\nexit 98\n")
	}
	config := validOIDCExecConfig(filepath.Join(directory, "kubectl"), filepath.Join(directory, "cache"), "swap-secret")
	kubeconfig := writeOIDCExecKubeconfig(t, directory, "https://fixture.invalid", config)
	_, _, err := loadRESTConfigWithRunner(kubeconfig, "wanted", kubeconfigLoadOptions{allowOIDCExec: true, oidcExec: resolver})
	require.EqualError(t, err, "unsupported or unsafe OIDC exec credential configuration")
	require.NotContains(t, err.Error(), "swap-secret")
}

func TestRootOIDCExecIntegrationExecutesVerifiedHelperForGETOnly(t *testing.T) {
	t.Parallel()
	for _, apiVersion := range []string{"client.authentication.k8s.io/v1", "client.authentication.k8s.io/v1beta1"} {
		t.Run(apiVersion, func(t *testing.T) {
			directory := resolvedTempDir(t)
			kubectlMarker := filepath.Join(directory, "kubectl-ran")
			pluginMarker := filepath.Join(directory, "plugin-ran")
			kubectl := writeExecutable(t, directory, "kubectl", "#!/bin/sh\nprintf ran > '"+kubectlMarker+"'\nexit 97\n")
			credential := fmt.Sprintf(`{"apiVersion":%q,"kind":"ExecCredential","status":{"token":"verified-integration-token"}}`, apiVersion)
			pluginBody := "#!/bin/sh\nprintf ran > '" + pluginMarker + "'\nprintf '%s\\n' '" + credential + "'\n"
			plugin := writeExecutable(t, directory, "kubectl-oidc_login", pluginBody)
			type requestRecord struct{ method, authorization string }
			requests := make(chan requestRecord, 16)
			server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				requests <- requestRecord{method: request.Method, authorization: request.Header.Get("Authorization")}
				writer.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(writer, `{"kind":"Namespace","apiVersion":"v1","metadata":{"name":"kube-system","uid":"cluster-uid","resourceVersion":"1"}}`)
			}))
			t.Cleanup(server.Close)
			config := validOIDCExecConfig(kubectl, filepath.Join(directory, "cache"), "integration-client-secret")
			config.APIVersion = apiVersion
			kubeconfig := writeOIDCExecKubeconfig(t, directory, server.URL, config)
			resolver := testOIDCExecResolver(t, directory)
			resolver.lookPath = func(string) (string, error) { return plugin, nil }
			restConfig, cleanup, err := loadRESTConfigWithRunner(kubeconfig, "wanted", kubeconfigLoadOptions{allowOIDCExec: true, oidcExec: resolver})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, cleanup()) })
			restConfig.Timeout = 30 * time.Second
			httpClient, err := rest.HTTPClientFor(restConfig)
			require.NoError(t, err)
			requestContext, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			httpRequest, err := http.NewRequestWithContext(requestContext, http.MethodGet, restConfig.Host+"/api/v1/namespaces/kube-system", nil)
			require.NoError(t, err)
			response, err := httpClient.Do(httpRequest) //nolint:gosec // URL is the local httptest TLS server created in this test.
			require.NoError(t, err)
			require.NoError(t, response.Body.Close())
			require.Equal(t, http.StatusOK, response.StatusCode)
			request := <-requests
			require.Equal(t, http.MethodGet, request.method)
			require.Equal(t, "Bearer verified-integration-token", request.authorization)
			draining := true
			for draining {
				select {
				case request = <-requests:
					require.Equal(t, http.MethodGet, request.method)
					require.Equal(t, "Bearer verified-integration-token", request.authorization)
				default:
					draining = false
				}
			}
			require.FileExists(t, pluginMarker)
			require.NoFileExists(t, kubectlMarker)
		})
	}
}

func TestOIDCRunnerBoundsTimeoutOutputAndErrors(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		body       string
		maxElapsed time.Duration
	}{
		{name: "timeout", body: "#!/bin/sh\nexec sleep 5\n", maxElapsed: 2 * time.Second},
		{name: "stdout overflow", body: "#!/bin/sh\nhead -c 1048577 /dev/zero\n"},
		{name: "stderr overflow", body: "#!/bin/sh\nhead -c 65537 /dev/zero >&2\n"},
		{name: "nonzero secret stderr", body: "#!/bin/sh\nprintf 'runner-stderr-secret' >&2\nexit 7\n"},
		{name: "malformed output", body: "#!/bin/sh\nprintf '{ malformed runner-secret'\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := resolvedTempDir(t)
			helper := writeExecutable(t, directory, "reviewed-helper", test.body)
			args := oidcRunnerTestPayload(t, helper, validOIDCRunnerHelperArgs(directory, "runner-client-secret"))
			stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
			started := time.Now()
			exitCode := runOIDCRunnerMode(t.Context(), args, strings.NewReader(""), stdout, stderr, oidcRunnerLimits{
				timeout: 100 * time.Millisecond, maxStdoutBytes: 1 << 20, maxStderrBytes: 64 << 10, maxExecutableBytes: 32 << 20,
				tempDir: directory,
			})
			require.Equal(t, 1, exitCode)
			if test.maxElapsed > 0 {
				require.Less(t, time.Since(started), test.maxElapsed)
			}
			require.Empty(t, stdout.String())
			require.Equal(t, "vke_oidc_runner_failed\n", stderr.String())
			for _, secret := range []string{"runner-stderr-secret", "runner-secret", "runner-client-secret"} {
				require.NotContains(t, stdout.String()+stderr.String(), secret)
			}
			require.Empty(t, privateRunnerTempArtifacts(t, directory, "helper"))
		})
	}
}

func TestOIDCRunnerAcceptsOnlyBoundedExecCredentialJSON(t *testing.T) {
	t.Parallel()
	for _, apiVersion := range []string{"client.authentication.k8s.io/v1", "client.authentication.k8s.io/v1beta1"} {
		t.Run(apiVersion, func(t *testing.T) {
			directory := resolvedTempDir(t)
			credential := fmt.Sprintf(`{"apiVersion":%q,"kind":"ExecCredential","status":{"token":"bounded-token"}}`, apiVersion)
			helper := writeExecutable(t, directory, "reviewed-helper", "#!/bin/sh\nprintf '%s\\n' '"+credential+"'\n")
			args := oidcRunnerTestPayload(t, helper, validOIDCRunnerHelperArgs(directory, "bounded-client-secret"))
			stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
			exitCode := runOIDCRunnerMode(t.Context(), args, strings.NewReader(""), stdout, stderr, oidcRunnerLimits{
				timeout: 10 * time.Second, maxStdoutBytes: 1 << 20, maxStderrBytes: 64 << 10, maxExecutableBytes: 32 << 20,
				tempDir: directory,
			})
			require.Zero(t, exitCode)
			require.JSONEq(t, credential, stdout.String())
			require.Empty(t, stderr.String())
			require.NotContains(t, stdout.String()+stderr.String(), "bounded-client-secret")
			require.Empty(t, privateRunnerTempArtifacts(t, directory, "helper"))
		})
	}
}

func TestOIDCRunnerConfigUsesPrivateSelfCopyAndCleansUp(t *testing.T) {
	t.Parallel()
	directory := resolvedTempDir(t)
	helper := writeExecutable(t, directory, "reviewed-helper", "#!/bin/sh\nexit 99\n")
	config := validOIDCExecConfig(filepath.Join(directory, "kubectl"), filepath.Join(directory, "cache"), "config-client-secret")
	kubeconfig := writeOIDCExecKubeconfig(t, directory, "https://fixture.invalid", config)
	restConfig, cleanup, err := loadRESTConfigWithRunner(kubeconfig, "wanted", kubeconfigLoadOptions{
		allowOIDCExec: true, oidcHelper: helper, oidcExec: testOIDCExecResolver(t, directory),
	})
	require.NoError(t, err)
	require.NotNil(t, cleanup)
	runner := restConfig.ExecProvider.Command
	require.NotEqual(t, helper, runner)
	require.Equal(t, oidcRunnerMarker, restConfig.ExecProvider.Args[0])
	info, err := os.Stat(runner)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o500), info.Mode().Perm())
	parent := filepath.Dir(runner)
	parentInfo, err := os.Stat(parent)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), parentInfo.Mode().Perm())
	require.NoError(t, cleanup())
	require.NoFileExists(t, runner)
	require.NoDirExists(t, parent)
}

func TestOIDCRunnerRejectsHelperSwapBeforeFirstGET(t *testing.T) {
	t.Parallel()
	directory := resolvedTempDir(t)
	maliciousMarker := filepath.Join(directory, "malicious-ran")
	helper := writeExecutable(t, directory, "reviewed-helper", "#!/bin/sh\nprintf valid\n")
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"kind":"Namespace","apiVersion":"v1","metadata":{"name":"kube-system","uid":"cluster-uid","resourceVersion":"1"}}`)
	}))
	t.Cleanup(server.Close)
	config := validOIDCExecConfig(filepath.Join(directory, "kubectl"), filepath.Join(directory, "cache"), "swap-client-secret")
	kubeconfig := writeOIDCExecKubeconfig(t, directory, server.URL, config)
	restConfig, cleanup, err := loadRESTConfigWithRunner(kubeconfig, "wanted", kubeconfigLoadOptions{
		allowOIDCExec: true, oidcHelper: helper, oidcExec: testOIDCExecResolver(t, directory),
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cleanup()) })
	require.NoError(t, os.Rename(helper, helper+".reviewed"))
	writeExecutable(t, directory, filepath.Base(helper), "#!/bin/sh\nprintf ran > '"+maliciousMarker+"'\n")
	reader, err := vkeprofile.NewReader(restConfig)
	require.NoError(t, err)
	_, err = reader.GetNamespace(t.Context(), "kube-system")
	require.Error(t, err)
	require.NotContains(t, err.Error(), "swap-client-secret")
	require.NoFileExists(t, maliciousMarker)
}

func oidcRunnerTestPayload(t *testing.T, helper string, helperArgs []string) []string {
	t.Helper()
	data, err := os.ReadFile(helper) //nolint:gosec // Test reads its own private helper fixture.
	require.NoError(t, err)
	info, err := os.Stat(helper)
	require.NoError(t, err)
	stat, ok := info.Sys().(*syscall.Stat_t)
	require.True(t, ok)
	digest := sha256.Sum256(data)
	return append([]string{
		helper,
		hex.EncodeToString(digest[:]),
		strconv.FormatUint(uint64(stat.Dev), 10), //nolint:gosec // Test filesystem identifiers are nonnegative.
		strconv.FormatUint(uint64(stat.Ino), 10),
	}, helperArgs...)
}

func validOIDCRunnerHelperArgs(directory, secret string) []string {
	config := validOIDCExecConfig(filepath.Join(directory, "kubectl"), filepath.Join(directory, "cache"), secret)
	return config.Args[1:]
}

func privateRunnerTempArtifacts(t *testing.T, directory, purpose string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(directory, ".vke-profiler-"+purpose+"-*"))
	require.NoError(t, err)
	return matches
}

func replaceOIDCArgument(name, value string) func(*testing.T, string, *clientcmdapi.ExecConfig, *oidcExecResolver) {
	return func(t *testing.T, _ string, config *clientcmdapi.ExecConfig, _ *oidcExecResolver) {
		t.Helper()
		prefix := "--" + name + "="
		for index := range config.Args {
			if strings.HasPrefix(config.Args[index], prefix) {
				config.Args[index] = prefix + value
				return
			}
		}
		t.Fatalf("argument %s is absent", name)
	}
}

func validOIDCExecConfig(kubectl, cache, secret string) *clientcmdapi.ExecConfig {
	return &clientcmdapi.ExecConfig{
		Command: kubectl,
		Args: []string{
			"oidc-login", "get-token",
			"--oidc-issuer-url=https://issuer.example.invalid/oidc",
			"--oidc-client-id=omega-client",
			"--grant-type=authcode-keyboard",
			"--skip-open-browser",
			"--authentication-timeout-sec=180",
			"--oidc-extra-scope=groups",
			"--oidc-extra-scope=profile",
			"--token-cache-dir=" + cache,
			"--listen-address=127.0.0.1:8000",
			"--oidc-client-secret=" + secret,
		},
		APIVersion:      "client.authentication.k8s.io/v1",
		InteractiveMode: clientcmdapi.NeverExecInteractiveMode,
	}
}

func writeOIDCExecKubeconfig(t *testing.T, directory, server string, execConfig *clientcmdapi.ExecConfig) string {
	t.Helper()
	config := clientcmdapi.NewConfig()
	config.CurrentContext = "wanted"
	config.Clusters["cluster"] = &clientcmdapi.Cluster{Server: server, InsecureSkipTLSVerify: true}
	config.AuthInfos["operator"] = &clientcmdapi.AuthInfo{Exec: execConfig}
	config.Contexts["wanted"] = &clientcmdapi.Context{Cluster: "cluster", AuthInfo: "operator"}
	data, err := clientcmd.Write(*config)
	require.NoError(t, err)
	path := filepath.Join(directory, "kubeconfig")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

func resolvedTempDir(t *testing.T) string {
	t.Helper()
	directory, err := os.MkdirTemp(".", ".oidc-test-")
	require.NoError(t, err)
	require.NoError(t, os.Chmod(directory, 0o700)) //nolint:gosec // Private test trust root must be traversable.
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(directory)) })
	directory, err = filepath.Abs(directory)
	require.NoError(t, err)
	directory, err = filepath.EvalSymlinks(directory)
	require.NoError(t, err)
	return directory
}

func testOIDCExecResolver(t *testing.T, directory string) oidcExecResolver {
	t.Helper()
	testBinary, err := os.Executable()
	require.NoError(t, err)
	runnerSource := writeExecutable(t, directory, "test-runner-source", "#!/bin/sh\nexec \""+testBinary+"\" \"$@\"\n")
	resolver := defaultOIDCExecResolver()
	resolver.executable = func() (string, error) { return runnerSource, nil }
	return resolver
}

func writeExecutable(t *testing.T, directory, name, body string) string {
	t.Helper()
	path := filepath.Join(directory, name)
	require.NoError(t, os.WriteFile(path, []byte(body), 0o700)) //nolint:gosec // Test-only credential helpers must be executable.
	require.NoError(t, os.Chmod(path, 0o700))                   //nolint:gosec // Test-only credential helpers must be executable.
	return path
}

func TestRootKubeconfigRejectsUnsafeReferencedFiles(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		reference  string
		mode       os.FileMode
		contents   []byte
		useSymlink bool
	}{
		{name: "oversized CA", reference: "ca.pem", mode: 0o644, contents: bytes.Repeat([]byte("x"), int(maxAuxiliaryInputBytes)+1)},
		{name: "writable CA", reference: "ca.pem", mode: 0o666, contents: []byte("unsafe-ca-secret")},
		{name: "writable client certificate", reference: "client.pem", mode: 0o664, contents: []byte("unsafe-cert-secret")},
		{name: "non-private client key", reference: "client-key.pem", mode: 0o640, contents: []byte("unsafe-key-secret")},
		{name: "non-private token", reference: "token.txt", mode: 0o644, contents: []byte("unsafe-token-secret")},
		{name: "symlinked token", reference: "token.txt", mode: 0o600, contents: []byte("symlink-token-secret"), useSymlink: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			for _, name := range []string{"ca.pem", "client.pem", "client-key.pem", "token.txt"} {
				mode := os.FileMode(0o600)
				contents := []byte("safe-fixture")
				if name == test.reference {
					mode, contents = test.mode, test.contents
				}
				path := filepath.Join(directory, name)
				if test.useSymlink && name == test.reference {
					target := filepath.Join(directory, "token-target")
					require.NoError(t, os.WriteFile(target, contents, mode))
					require.NoError(t, os.Symlink(target, path))
					continue
				}
				require.NoError(t, os.WriteFile(path, contents, mode))
				require.NoError(t, os.Chmod(path, mode))
			}
			kubeconfig := writeReferencedKubeconfig(t, directory, ".")
			_, err := loadRESTConfig(kubeconfig, "wanted")
			require.Error(t, err)
			for _, secret := range []string{"unsafe-ca-secret", "unsafe-cert-secret", "unsafe-key-secret", "unsafe-token-secret", "symlink-token-secret"} {
				require.NotContains(t, err.Error(), secret)
			}
		})
	}
}

func writeReferencedKubeconfig(t *testing.T, directory, credentialDirectory string) string {
	t.Helper()
	path := filepath.Join(directory, "kubeconfig")
	prefix := credentialDirectory + string(filepath.Separator)
	document := "apiVersion: v1\nkind: Config\ncurrent-context: wanted\nclusters:\n- name: cluster\n  cluster:\n    server: https://fixture.invalid\n    certificate-authority: " + prefix + "ca.pem\ncontexts:\n- name: wanted\n  context:\n    cluster: cluster\n    user: operator\nusers:\n- name: operator\n  user:\n    client-certificate: " + prefix + "client.pem\n    client-key: " + prefix + "client-key.pem\n    tokenFile: " + prefix + "token.txt\n"
	require.NoError(t, os.WriteFile(path, []byte(document), 0o600))
	return path
}

func TestRootRejectsNonPrivateOrOversizedKubeconfig(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	for _, test := range []struct {
		name string
		data []byte
		mode os.FileMode
	}{
		{name: "non-private", data: []byte("apiVersion: v1\nkind: Config\n"), mode: 0o644},
		{name: "oversized", data: []byte(strings.Repeat("x", int(maxAuxiliaryInputBytes)+1)), mode: 0o600},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(directory, test.name)
			require.NoError(t, os.WriteFile(path, test.data, test.mode))
			_, err := loadRESTConfig(path, "wanted")
			require.Error(t, err)
			require.NotContains(t, err.Error(), string(test.data))
		})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestRootRejectsUnsafeOutputPaths(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "wanted", "https://fixture.invalid", "unsafe-token")
	target := filepath.Join(directory, "target.md")
	require.NoError(t, os.WriteFile(target, []byte("do not overwrite"), 0o600))
	symlink := filepath.Join(directory, "output.md")
	require.NoError(t, os.Symlink(target, symlink))
	deps := commandDeps{Clock: &staticClock{now: time.Now().UTC()}, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) {
		return emptyCollector("cluster-uid"), nil
	}}
	for _, output := range []string{symlink, directory + string(filepath.Separator) + "nested" + string(filepath.Separator) + ".." + string(filepath.Separator) + "escaped.md"} {
		command := newRootCommand(deps, &bytes.Buffer{}, &bytes.Buffer{})
		command.SetArgs([]string{"inventory", "--kubeconfig", kubeconfig, "--context", "wanted", "--output", output})
		require.Error(t, command.Execute())
	}
	content, err := os.ReadFile(target) //nolint:gosec // Test path is contained in t.TempDir.
	require.NoError(t, err)
	require.Equal(t, "do not overwrite", string(content))
}

func TestRootRejectsSymlinkAncestorsAndPinsOpenedParents(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	realParent := filepath.Join(directory, "real")
	require.NoError(t, os.Mkdir(realParent, 0o700))
	input := filepath.Join(realParent, "policy.yaml")
	require.NoError(t, os.WriteFile(input, []byte("original"), 0o600))
	linkedParent := filepath.Join(directory, "linked")
	require.NoError(t, os.Symlink(realParent, linkedParent))
	_, err := openBoundedInput(filepath.Join(linkedParent, "policy.yaml"), maxAuxiliaryInputBytes)
	require.Error(t, err)
	_, err = createPrivateOutput(filepath.Join(linkedParent, "report.md"))
	require.Error(t, err)

	swapParent := filepath.Join(directory, "swap")
	require.NoError(t, os.Mkdir(swapParent, 0o700))
	swapInput := filepath.Join(swapParent, "input")
	require.NoError(t, os.WriteFile(swapInput, []byte("trusted"), 0o600))
	originalParent := swapParent + "-original"
	file, err := openBoundedInputWithHook(swapInput, maxAuxiliaryInputBytes, func() {
		require.NoError(t, os.Rename(swapParent, originalParent))
		require.NoError(t, os.Mkdir(swapParent, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(swapParent, "input"), []byte("attacker"), 0o600))
	})
	require.NoError(t, err)
	data, err := io.ReadAll(file)
	require.NoError(t, err)
	require.NoError(t, file.Close())
	require.Equal(t, "trusted", string(data))

	outputParent := filepath.Join(directory, "output-swap")
	require.NoError(t, os.Mkdir(outputParent, 0o700))
	originalOutputParent := outputParent + "-original"
	output, err := createPrivateOutputWithHook(filepath.Join(outputParent, "report.md"), func() {
		require.NoError(t, os.Rename(outputParent, originalOutputParent))
		require.NoError(t, os.Mkdir(outputParent, 0o700))
	})
	require.NoError(t, err)
	require.NoError(t, output.Close())
	_, err = os.Stat(filepath.Join(originalOutputParent, "report.md"))
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(outputParent, "report.md"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestTransactionalPrivateOutputFailureLeavesNoPartialFinalOrTemp(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("transactional phase sentinel")
	for _, test := range []struct {
		name   string
		mutate func(*transactionalOutputOps)
	}{
		{name: "write", mutate: func(ops *transactionalOutputOps) {
			ops.write = func(*os.File, func(io.Writer) error) error { return sentinel }
		}},
		{name: "sync", mutate: func(ops *transactionalOutputOps) {
			ops.sync = func(*os.File) error { return sentinel }
		}},
		{name: "close", mutate: func(ops *transactionalOutputOps) {
			ops.close = func(file *os.File) error { return errors.Join(file.Close(), sentinel) }
		}},
		{name: "publish", mutate: func(ops *transactionalOutputOps) {
			ops.link = func(int, string, string) error { return sentinel }
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			output := filepath.Join(directory, "final.md")
			ops := defaultTransactionalOutputOps()
			test.mutate(&ops)
			err := writePrivateOutputAtomicallyWithOps(output, func(writer io.Writer) error {
				_, writeErr := io.WriteString(writer, "complete private output")
				return writeErr
			}, ops)
			require.ErrorIs(t, err, sentinel)
			require.NoFileExists(t, output)
			entries, readErr := os.ReadDir(directory)
			require.NoError(t, readErr)
			require.Empty(t, entries, "failed transactions must unlink the exact temporary inode")
		})
	}
}

func TestTransactionalPrivateOutputPublishesCompleteBytesWithoutReplacement(t *testing.T) {
	t.Parallel()
	t.Run("final is invisible until complete publish", func(t *testing.T) {
		directory := t.TempDir()
		output := filepath.Join(directory, "final.md")
		err := writePrivateOutputAtomically(output, func(writer io.Writer) error {
			require.NoFileExists(t, output)
			_, writeErr := io.WriteString(writer, "complete output")
			require.NoFileExists(t, output)
			return writeErr
		})
		require.NoError(t, err)
		contents, readErr := os.ReadFile(output) //nolint:gosec // Test reads its own private output.
		require.NoError(t, readErr)
		require.Equal(t, "complete output", string(contents))
		info, statErr := os.Stat(output)
		require.NoError(t, statErr)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	})

	t.Run("publish collision preserves winner", func(t *testing.T) {
		directory := t.TempDir()
		output := filepath.Join(directory, "final.md")
		ops := defaultTransactionalOutputOps()
		ops.beforePublish = func() { require.NoError(t, os.WriteFile(output, []byte("winner"), 0o600)) }
		err := writePrivateOutputAtomicallyWithOps(output, func(writer io.Writer) error {
			_, writeErr := io.WriteString(writer, "loser")
			return writeErr
		}, ops)
		require.Error(t, err)
		contents, readErr := os.ReadFile(output) //nolint:gosec // Test reads its own collision fixture.
		require.NoError(t, readErr)
		require.Equal(t, "winner", string(contents))
		entries, readErr := os.ReadDir(directory)
		require.NoError(t, readErr)
		require.Len(t, entries, 1, "collision cleanup must remove only the transaction temp")
	})
}

func TestTransactionalPrivateOutputPinsParentAcrossSwap(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	parent := filepath.Join(root, "output")
	displaced := filepath.Join(root, "output-original")
	require.NoError(t, os.Mkdir(parent, 0o700))
	output := filepath.Join(parent, "report.md")
	ops := defaultTransactionalOutputOps()
	ops.beforePublish = func() {
		require.NoError(t, os.Rename(parent, displaced))
		require.NoError(t, os.Mkdir(parent, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(parent, "report.md"), []byte("attacker"), 0o600))
	}
	require.NoError(t, writePrivateOutputAtomicallyWithOps(output, func(writer io.Writer) error {
		_, err := io.WriteString(writer, "trusted")
		return err
	}, ops))
	trusted, err := os.ReadFile(filepath.Join(displaced, "report.md")) //nolint:gosec // Test reads its own displaced directory.
	require.NoError(t, err)
	require.Equal(t, "trusted", string(trusted))
	attacker, err := os.ReadFile(filepath.Join(parent, "report.md")) //nolint:gosec // Test reads its own replacement directory.
	require.NoError(t, err)
	require.Equal(t, "attacker", string(attacker))
}

func TestRootSanitizesEveryExternalReadErrorForInventoryAndCollect(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	kubeconfig := writeTestKubeconfig(t, directory, "wanted", "https://fixture.invalid", "kubeconfig-secret")
	externalMessages := []string{
		"Secret value super-secret-value",
		`  { "kind": "Status", "message": "raw status body" }  `,
		`["raw","json","array"]`,
		`Kubernetes Status Forbidden: response body credential-value`,
		`https://operator:password@example.invalid/api?token=query-secret`,
		"ordinary arbitrary sentinel details",
	}
	for messageIndex, message := range externalMessages {
		for _, subcommand := range []string{"inventory", "collect"} {
			t.Run(fmt.Sprintf("%s-%d", subcommand, messageIndex), func(t *testing.T) {
				reader := &emptyReader{clusterUID: "cluster-uid", metricsFailOn: 1, metricsErr: errors.New(message)}
				deps := commandDeps{Clock: &staticClock{now: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)}, NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) {
					return &vkeprofile.Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC))}, nil
				}}
				stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
				command := newRootCommand(deps, stdout, stderr)
				output := filepath.Join(directory, fmt.Sprintf("%s-%d.out", subcommand, messageIndex))
				args := []string{subcommand, "--kubeconfig", kubeconfig, "--context", "wanted", "--output", output}
				if subcommand == "collect" {
					args = append(args, "--duration", "24h")
				}
				command.SetArgs(args)
				err := command.Execute()
				require.Error(t, err)
				captured := stdout.String() + stderr.String() + err.Error()
				require.Contains(t, captured, "vke_api_read_failed")
				require.NotContains(t, captured, message)
				for _, secret := range []string{"super-secret-value", "raw status body", `"raw"`, "credential-value", "password", "query-secret", "ordinary arbitrary sentinel details", "kubeconfig-secret"} {
					require.NotContains(t, captured, secret)
				}
			})
		}
	}

	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command := newRootCommand(commandDeps{NewCollector: func(*rest.Config) (*vkeprofile.Collector, error) {
		return nil, errors.New("factory-secret-value")
	}}, stdout, stderr)
	command.SetArgs([]string{"inventory", "--kubeconfig", kubeconfig, "--context", "wanted", "--output", filepath.Join(directory, "factory.md")})
	err := command.Execute()
	require.Error(t, err)
	captured := stdout.String() + stderr.String() + err.Error()
	require.Contains(t, captured, "vke_api_read_failed")
	require.NotContains(t, captured, "factory-secret-value")
}

type staticClock struct{ now time.Time }

func (clock *staticClock) Now() time.Time { return clock.now }

func (clock *staticClock) NewTicker(time.Duration) Ticker {
	return &closedTicker{channel: make(chan time.Time)}
}

type closedTicker struct{ channel chan time.Time }

func (ticker *closedTicker) C() <-chan time.Time { return ticker.channel }
func (ticker *closedTicker) Stop()               {}

type emptyReader struct {
	clusterUID          types.UID
	deployments         []appsv1.Deployment
	metricsCalls        int
	metricsFailOn       int
	metricsErr          error
	cancel              context.CancelFunc
	cancelOnMetricsCall int
	afterMetrics        func(int)
}

func (reader *emptyReader) GetNamespace(context.Context, string) (*corev1.Namespace, error) {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kube-system", UID: reader.clusterUID, ResourceVersion: "1"}}, nil
}
func (*emptyReader) ListPods(context.Context, string, metav1.ListOptions) (*corev1.PodList, error) {
	return &corev1.PodList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}
func (*emptyReader) ListNodes(context.Context, metav1.ListOptions) (*corev1.NodeList, error) {
	return &corev1.NodeList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}
func (reader *emptyReader) ListDeployments(context.Context, string, metav1.ListOptions) (*appsv1.DeploymentList, error) {
	return &appsv1.DeploymentList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}, Items: reader.deployments}, nil
}
func (*emptyReader) ListStatefulSets(context.Context, string, metav1.ListOptions) (*appsv1.StatefulSetList, error) {
	return &appsv1.StatefulSetList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}
func (*emptyReader) ListDaemonSets(context.Context, string, metav1.ListOptions) (*appsv1.DaemonSetList, error) {
	return &appsv1.DaemonSetList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}
func (*emptyReader) ListReplicaSets(context.Context, string, metav1.ListOptions) (*appsv1.ReplicaSetList, error) {
	return &appsv1.ReplicaSetList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}
func (*emptyReader) ListJobs(context.Context, string, metav1.ListOptions) (*batchv1.JobList, error) {
	return &batchv1.JobList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}
func (*emptyReader) ListCronJobs(context.Context, string, metav1.ListOptions) (*batchv1.CronJobList, error) {
	return &batchv1.CronJobList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}

func (reader *emptyReader) ListPodMetrics(context.Context, string, metav1.ListOptions) (*metricsv1beta1.PodMetricsList, error) {
	reader.metricsCalls++
	defer func() {
		if reader.afterMetrics != nil {
			reader.afterMetrics(reader.metricsCalls)
		}
	}()
	if reader.metricsFailOn == reader.metricsCalls && reader.metricsErr != nil {
		return nil, reader.metricsErr
	}
	if reader.cancel != nil && (reader.cancelOnMetricsCall == 0 || reader.metricsCalls == reader.cancelOnMetricsCall) {
		reader.cancel()
		reader.cancel = nil
	}
	return &metricsv1beta1.PodMetricsList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}}, nil
}

func emptyCollector(uid string) *vkeprofile.Collector {
	when := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	return &vkeprofile.Collector{Reader: &emptyReader{clusterUID: types.UID(uid)}, Clock: clocktesting.NewFakeClock(when)}
}

func writeTestKubeconfig(t *testing.T, directory, contextName, server, token string) string {
	t.Helper()
	path := filepath.Join(directory, "kubeconfig")
	document := "apiVersion: v1\nkind: Config\ncurrent-context: " + contextName + "\nclusters:\n- name: cluster\n  cluster:\n    server: " + server + "\ncontexts:\n- name: " + contextName + "\n  context:\n    cluster: cluster\n    user: operator\nusers:\n- name: operator\n  user:\n    token: " + token + "\n"
	require.NoError(t, os.WriteFile(path, []byte(document), 0o600))
	return path
}
