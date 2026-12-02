// Package provider implements the Paprika Terraform provider: dashboards and saved queries that Insights
// stores, managed as Terraform resources through the API server's /api/insights routes.
package provider

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	envServer = "PAPRIKA_SERVER"
	envToken  = "PAPRIKA_TOKEN"
	// The source is written into every ownership record, so it is bounded the way the server bounds it.
	maxSourceLength = 200
)

type paprikaProvider struct {
	version string
}

type providerModel struct {
	Endpoint types.String `tfsdk:"endpoint"`
	Token    types.String `tfsdk:"token"`
	Source   types.String `tfsdk:"managed_source"`
}

// New returns the provider factory that the main package serves.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &paprikaProvider{version: version}
	}
}

func (p *paprikaProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "paprika"
	resp.Version = p.version
}

func (p *paprikaProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages Paprika Insights dashboards and saved queries.",
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{
				Optional:    true,
				Description: "The base URL of the Paprika API server. Defaults to the PAPRIKA_SERVER environment variable, then to the server in the Paprika CLI configuration file.",
			},
			"token": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: "The sign-in token. Defaults to the PAPRIKA_TOKEN environment variable, then to the sign-in in the Paprika CLI configuration file. A development server needs none.",
			},
			"managed_source": schema.StringAttribute{
				Required:    true,
				Description: "What the ownership record names as the source of what this configuration writes, such as a repository and path. 1 to 200 printable ASCII characters.",
			},
		},
	}
}

func (p *paprikaProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || cfg.Endpoint.IsUnknown() || cfg.Token.IsUnknown() || cfg.Source.IsUnknown() {
		return
	}
	signInPath := cliConfigPath()
	file, err := readCLIConfig(signInPath)
	if err != nil {
		resp.Diagnostics.AddError("Paprika CLI configuration", err.Error())
		return
	}
	endpoint, err := resolveEndpoint(cfg.Endpoint.ValueString(), signInPath, &file)
	if err == nil {
		err = checkEndpoint(endpoint)
	}
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Invalid endpoint", err.Error())
		return
	}
	if err = checkSource(cfg.Source.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("managed_source"), "Invalid managed_source", err.Error())
		return
	}
	creds, err := resolveCredentials(time.Now(), endpoint, cfg.Token.ValueString(), signInPath, &file)
	if err != nil {
		resp.Diagnostics.AddError("Sign-in expired", err.Error())
		return
	}
	c := newClient(endpoint, creds, cfg.Source.ValueString())
	resp.DataSourceData = c
	resp.ResourceData = c
}

func (p *paprikaProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{NewDashboardResource, NewSavedQueryResource}
}

func (p *paprikaProvider) DataSources(context.Context) []func() datasource.DataSource {
	return nil
}

// checkEndpoint accepts an http or https URL with a host. The endpoint is checked for shape only; a token is never
// part of it, so the endpoint is safe to echo in a message.
func checkEndpoint(endpoint string) error {
	if endpoint == "" {
		return errors.New("set endpoint in the provider block, or the " + envServer + " environment variable")
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("endpoint must be an http or https URL with a host")
	}
	return nil
}

// checkSource accepts 1 to 200 printable ASCII characters, the rule the server applies to the source header.
func checkSource(source string) error {
	if source == "" || len(source) > maxSourceLength {
		return fmt.Errorf("source must be 1 to %d characters", maxSourceLength)
	}
	for i := range len(source) {
		if c := source[i]; c < 0x20 || c > 0x7E {
			return errors.New("source must be printable ASCII")
		}
	}
	return nil
}
