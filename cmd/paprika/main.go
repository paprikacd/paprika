/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package main implements the paprika CLI for interacting with the Paprika platform.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	"github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1/intelligencev1connect"
	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/api/paprika/workflows/v1/workflowsv1connect"
	"github.com/benebsworth/paprika/internal/version"
)

var (
	globalConfigPath string
	globalServer     string
	globalNamespace  string
	globalUsername   string
	globalPassword   string
	globalToken      string
	globalOutput     string
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr); err != nil {
		var exit exitCodeError
		if errors.As(err, &exit) {
			os.Exit(exit.code)
		}
		printErrorf("%v", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := newRootCmdWithEnv(ctx, getenv)
	cmd.SetArgs(args)
	cmd.SetIn(stdin)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	if err := cmd.ExecuteContext(ctx); err != nil {
		return fmt.Errorf("execute root command: %w", err)
	}
	return nil
}

func newRootCmd(ctx context.Context) *cobra.Command {
	return newRootCmdWithEnv(ctx, os.Getenv)
}

func newRootCmdWithEnv(ctx context.Context, getenv func(string) string) *cobra.Command {
	root := &cobra.Command{
		Use:   "paprika",
		Short: "Paprika CLI for intelligent Kubernetes deployments",
		Long: `paprika is the command-line interface for the Paprika application delivery platform.

It applies manifest bundles, lists applications, pipelines, releases and stages,
triggers syncs, approves gates, and renders templates against the Paprika API.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	root.PersistentFlags().StringVar(&globalConfigPath, "config", "", "Path to config file (default ~/.paprika/config.yaml)")
	root.PersistentFlags().StringVar(&globalServer, "server", "", "Paprika API server URL (overrides config)")
	root.PersistentFlags().StringVarP(&globalNamespace, "namespace", "n", "", "Default Kubernetes namespace (overrides config)")
	root.PersistentFlags().StringVar(&globalUsername, "username", "", "Basic auth username (overrides config)")
	root.PersistentFlags().StringVar(&globalPassword, "password", "", "Basic auth password (overrides config)")
	root.PersistentFlags().StringVar(&globalToken, "token", "", "OIDC bearer token (overrides config)")
	root.PersistentFlags().StringVarP(&globalOutput, "output", "o", outputTable, "Output format: table, json, yaml")

	clientFn := func() (v1connect.PaprikaServiceClient, error) {
		cfg, err := loadMergedConfig()
		if err != nil {
			return nil, fmt.Errorf("load config: %w", err)
		}
		return newClient(cfg)
	}
	wfClientFn := func() (workflowsv1connect.WorkflowPlatformServiceClient, error) {
		cfg, err := loadMergedConfig()
		if err != nil {
			return nil, fmt.Errorf("load config: %w", err)
		}
		return newWorkflowPlatformClient(cfg)
	}
	intelClientFn := func() (intelligencev1connect.IntelligenceServiceClient, error) {
		cfg, err := loadMergedConfig()
		if err != nil {
			return nil, fmt.Errorf("load config: %w", err)
		}
		return newIntelligenceClient(cfg)
	}
	streamClientFn := func() (streamv1connect.StreamServiceClient, error) {
		cfg, err := loadMergedConfig()
		if err != nil {
			return nil, fmt.Errorf("load config: %w", err)
		}
		return newStreamClient(cfg)
	}
	streamWatchClientFn := func() (streamv1connect.StreamServiceClient, error) {
		cfg, err := loadMergedConfig()
		if err != nil {
			return nil, fmt.Errorf("load config: %w", err)
		}
		return newStreamWatchClient(cfg)
	}
	serverURLFn := func() string {
		cfg, err := loadMergedConfig()
		if err != nil {
			return globalServer
		}
		return cfg.Server
	}
	nsFn := func() string {
		cfg, err := loadMergedConfig()
		if err != nil {
			return ""
		}
		return cfg.Namespace
	}

	registerRootCommands(ctx, root, getenv, clientFn, wfClientFn, intelClientFn, streamClientFn, streamWatchClientFn, serverURLFn, nsFn)
	return root
}

func registerRootCommands(
	ctx context.Context,
	root *cobra.Command,
	getenv func(string) string,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	wfClientFn func() (workflowsv1connect.WorkflowPlatformServiceClient, error),
	intelClientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	streamClientFn func() (streamv1connect.StreamServiceClient, error),
	streamWatchClientFn func() (streamv1connect.StreamServiceClient, error),
	serverURLFn func() string,
	nsFn func() string,
) {
	runsCmd := newRunsCmd(ctx, clientFn, nsFn, &globalOutput)
	attachRunInspectorSubcommands(ctx, runsCmd, wfClientFn, nsFn, &globalOutput)

	root.AddCommand(
		newApplyCmd(ctx, getenv),
		newConfigCmd(),
		newLoginCmd(ctx),
		newStatusCmd(ctx, clientFn, nsFn, &globalOutput),
		newHealthCmd(ctx, clientFn, &globalOutput),
		newVersionCmd(ctx, clientFn),
		newAccessCmd(ctx, clientFn, nsFn, &globalOutput),
		newAppsCmd(ctx, clientFn, nsFn, &globalOutput),
		newAppSetsCmd(ctx, clientFn, nsFn, &globalOutput),
		newClustersCmd(ctx, clientFn, nsFn, &globalOutput),
		newObservabilityCmd(ctx, clientFn, nsFn, &globalOutput),
		newWorkloadsCmd(ctx, clientFn, nsFn, &globalOutput),
		newPlansCmd(ctx, clientFn, nsFn, &globalOutput),
		newActionsCmd(ctx, clientFn, nsFn, &globalOutput),
		runsCmd,
		newAgentsCmd(ctx, wfClientFn, nsFn, &globalOutput),
		newWorkflowsCmd(ctx, wfClientFn, nsFn, &globalOutput),
		newEffectsCmd(ctx, wfClientFn, nsFn, &globalOutput),
		newIntelligenceCmd(ctx, intelClientFn, nsFn, &globalOutput),
		newStreamCmd(ctx, clientFn, streamClientFn, streamWatchClientFn, serverURLFn, &globalOutput),
		newSandboxesCmd(ctx, &globalOutput),
		newPipelinesCmd(ctx, clientFn, nsFn, &globalOutput),
		newReleasesCmd(ctx, clientFn, nsFn, &globalOutput),
		newRolloutsCmd(ctx, clientFn, nsFn, &globalOutput),
		newStagesCmd(ctx, clientFn, nsFn, &globalOutput),
		newGatesCmd(ctx, clientFn, nsFn, &globalOutput),
		newRenderCmd(ctx, clientFn, &globalOutput),
		newResolveCmd(ctx, clientFn, &globalOutput),
		newInsightsCmd(ctx, func() (*insightsREST, error) {
			cfg, err := loadMergedConfig()
			if err != nil {
				return nil, fmt.Errorf("load config: %w", err)
			}
			return newInsightsREST(cfg)
		}),
	)
}

func newVersionCmd(ctx context.Context, clientFn func() (v1connect.PaprikaServiceClient, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the Paprika CLI and server versions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			if _, err := fmt.Fprintf(out, "paprika client: %s  (commit=%s built=%s)\n",
				version.Version, version.Commit, version.Date); err != nil {
				return fmt.Errorf("write version: %w", err)
			}
			client, err := clientFn()
			if err != nil {
				if _, werr := fmt.Fprintf(out, "paprika server: unavailable (%v)\n", err); werr != nil {
					return fmt.Errorf("write version: %w", werr)
				}
				return nil
			}
			res, err := client.GetSystemStatus(ctx, connect.NewRequest(&paprikav1.GetSystemStatusRequest{}))
			if err != nil {
				if _, werr := fmt.Fprintf(out, "paprika server: unavailable (%v)\n", friendlyError(err)); werr != nil {
					return fmt.Errorf("write version: %w", werr)
				}
				return nil
			}
			if _, err := fmt.Fprintf(out, "paprika server: %s  (commit=%s built=%s)\n",
				res.Msg.ServerVersion, res.Msg.ServerGitCommit, res.Msg.ServerBuildDate); err != nil {
				return fmt.Errorf("write version: %w", err)
			}
			return nil
		},
	}
}

func loadMergedConfig() (*Config, error) {
	path := globalConfigPath
	if path == "" {
		path = defaultConfigPath()
	}

	cfg, err := loadConfig(path)
	if err != nil {
		return nil, err
	}

	if globalServer != "" {
		cfg.Server = globalServer
	}
	if globalNamespace != "" {
		cfg.Namespace = globalNamespace
	}
	if globalUsername != "" {
		cfg.Username = globalUsername
	}
	if globalPassword != "" {
		cfg.Password = globalPassword
	}
	if globalToken != "" {
		cfg.Token = globalToken
	}
	// Explicit basic-auth flags must take precedence over a stored token:
	// newClient prefers cfg.Token when both are set, so a stale saved token
	// would otherwise shadow --username/--password and fail signature checks
	// against servers with a different token secret.
	if globalUsername != "" || globalPassword != "" {
		cfg.Token = ""
	}

	return cfg, nil
}
