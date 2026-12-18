package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func newObservabilityCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "observability",
		Aliases: []string{"obs"},
		Short:   "Manage observability providers, connector catalog, validation, and gateway usage",
	}
	cmd.AddCommand(
		obsListCmd(ctx, clientFn, nsFn, output),
		obsTypesCmd(ctx, clientFn, output),
		obsValidateCmd(ctx, clientFn, output),
		obsCreateCmd(ctx, clientFn, nsFn, output),
		obsUsageCmd(ctx, clientFn, output),
	)
	return cmd
}

func obsListCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List configured ObservabilityProvider resources",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.ListObservabilityProviders(ctx, connect.NewRequest(&paprikav1.ListObservabilityProvidersRequest{
				Namespace: stringPtr(nsFn()),
			}))
			if err != nil {
				return fmt.Errorf("list observability providers: %w", friendlyError(err))
			}
			return writeObsProvidersList(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}
}

func writeObsProvidersList(w io.Writer, output string, resp *paprikav1.ListObservabilityProvidersResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, resp)
	}
	if output != outputTable {
		return fmt.Errorf("unknown output format %q", output)
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "NAMESPACE\tNAME\tTYPE\tSTATE\tSIGNALS\tENDPOINT"); err != nil {
		return fmt.Errorf("write providers header: %w", err)
	}
	for _, p := range resp.GetItems() {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			p.GetNamespace(), p.GetName(), p.GetType(), p.GetState(),
			strings.Join(p.GetSignals(), ","), p.GetEndpoint()); err != nil {
			return fmt.Errorf("write provider row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush providers table: %w", err)
	}
	return nil
}

func obsTypesCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "types",
		Short: "List supported observability provider connector types",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.ListObservabilityProviderTypes(ctx, connect.NewRequest(&paprikav1.ListObservabilityProviderTypesRequest{}))
			if err != nil {
				return fmt.Errorf("list observability provider types: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, resp.Msg)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			if _, err := fmt.Fprintln(tw, "TYPE\tVENDOR\tCATEGORY\tSIGNALS\tDISPLAY NAME"); err != nil {
				return fmt.Errorf("write types header: %w", err)
			}
			for _, t := range resp.Msg.GetTypes() {
				if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
					t.GetType(), t.GetVendor(), t.GetCategory(),
					strings.Join(t.GetSignals(), ","), t.GetDisplayName()); err != nil {
					return fmt.Errorf("write type row: %w", err)
				}
			}
			if err := tw.Flush(); err != nil {
				return fmt.Errorf("flush types table: %w", err)
			}
			return nil
		},
	}
}

func obsValidateCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	output *string,
) *cobra.Command {
	var providerType, configJSON, credFile string
	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Probe an observability provider configuration before creating it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if providerType == "" {
				return errors.New("--type is required")
			}
			creds, err := readOptionalCredentialFile(credFile)
			if err != nil {
				return err
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.ValidateObservabilityProvider(ctx, connect.NewRequest(&paprikav1.ValidateObservabilityProviderRequest{
				Type:        providerType,
				ConfigJson:  []byte(configJSON),
				Credentials: creds,
			}))
			if err != nil {
				return fmt.Errorf("validate observability provider: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, resp.Msg)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "State: %s  Connector: %s  Reason: %s\n",
				resp.Msg.GetState().String(), resp.Msg.GetConnectorState(), resp.Msg.GetReason()); err != nil {
				return fmt.Errorf("write validate result: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&providerType, "type", "", "Connector type (e.g. prometheus, loki, tempo) (required)")
	cmd.Flags().StringVar(&configJSON, "config", "{}", "JSON connector configuration document")
	cmd.Flags().StringVar(&credFile, "credentials-file", "", "Optional path to raw credential document file")
	return cmd
}

func obsCreateCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var providerType, configJSON, credFile, secretName string
	cmd := &cobra.Command{
		Use:   "create NAME",
		Short: "Create an ObservabilityProvider resource and optional credential Secret",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if providerType == "" {
				return errors.New("--type is required")
			}
			creds, err := readOptionalCredentialFile(credFile)
			if err != nil {
				return err
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.CreateObservabilityProvider(ctx, connect.NewRequest(&paprikav1.CreateObservabilityProviderRequest{
				Name:                 args[0],
				Namespace:            nsFn(),
				Type:                 providerType,
				ConfigJson:           []byte(configJSON),
				CredentialSecretName: secretName,
				CredentialDocument:   creds,
			}))
			if err != nil {
				return fmt.Errorf("create observability provider: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, resp.Msg)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Created ObservabilityProvider %s/%s\n",
				resp.Msg.GetNamespace(), resp.Msg.GetName()); err != nil {
				return fmt.Errorf("write create result: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&providerType, "type", "", "Connector type (e.g. prometheus, loki, tempo) (required)")
	cmd.Flags().StringVar(&configJSON, "config", "{}", "JSON connector configuration document")
	cmd.Flags().StringVar(&credFile, "credentials-file", "", "Optional path to raw credential document file")
	cmd.Flags().StringVar(&secretName, "secret-name", "", "Optional credential Secret name (defaults to <name>-credentials)")
	return cmd
}

func obsUsageCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "usage",
		Short: "Inspect observability gateway per-tool usage counters",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.GetObservabilityUsage(ctx, connect.NewRequest(&paprikav1.GetObservabilityUsageRequest{}))
			if err != nil {
				return fmt.Errorf("get observability usage: %w", friendlyError(err))
			}
			return writeObsUsage(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}
}

func writeObsUsage(w io.Writer, output string, resp *paprikav1.GetObservabilityUsageResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, resp)
	}
	if resp.GetUnavailableReason() != "" {
		if _, err := fmt.Fprintln(w, resp.GetUnavailableReason()); err != nil {
			return fmt.Errorf("write usage reason: %w", err)
		}
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "TOOL\tCALLS\tERRORS"); err != nil {
		return fmt.Errorf("write usage header: %w", err)
	}
	for _, tool := range resp.GetTools() {
		if _, err := fmt.Fprintf(tw, "%s\t%d\t%d\n", tool.GetName(), tool.GetCalls(), tool.GetErrors()); err != nil {
			return fmt.Errorf("write usage row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush usage table: %w", err)
	}
	return nil
}

func readOptionalCredentialFile(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", nil
	}
	raw, err := os.ReadFile(path) //nolint:gosec // G304: explicit operator CLI flag path for credentials file.
	if err != nil {
		return "", fmt.Errorf("read credentials file: %w", err)
	}
	return string(raw), nil
}
