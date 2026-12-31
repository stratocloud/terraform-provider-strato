// Package provider is Strato's Terraform provider.
package provider

import (
	"context"
	"fmt"
	"net"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stratocloud/terraform-provider-strato/internal/client"
)

type stratoProvider struct{ version string }

// New returns the provider for a version of this module.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &stratoProvider{version: version} }
}

type providerModel struct {
	Endpoint         types.String `tfsdk:"endpoint"`
	Token            types.String `tfsdk:"token"`
	ServiceAccountID types.String `tfsdk:"service_account_id"`
	OIDCAudience     types.String `tfsdk:"oidc_audience"`
	OIDCTokenFile    types.String `tfsdk:"oidc_token_file"`
	OIDCTokenEnv     types.String `tfsdk:"oidc_token_env"`
}

func (p *stratoProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "strato"
	resp.Version = p.version
}

func (p *stratoProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages [Strato](https://github.com/samcat116/strato), a private cloud: " +
			"projects, images, networks, security groups, VMs, volumes, load balancers and floating IPs.",
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Address of the control plane, such as `https://strato.example.com`. Or set `STRATO_ENDPOINT`.",
			},
			"token": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: "Strato API key to sign in with. Or set `STRATO_TOKEN`. " +
					"Not together with `service_account_id`.",
			},
			"service_account_id": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "ID of a service account to sign in as, with a token from an OIDC issuer that the " +
					"account trusts. No secret is stored anywhere. Or set `STRATO_SERVICE_ACCOUNT_ID`. In GitHub Actions the " +
					"provider asks for the token itself, if the job has the permission `id-token: write`. Elsewhere, " +
					"set `oidc_token_file` or `oidc_token_env`.",
				Validators: isUUID,
			},
			"oidc_audience": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Audience to ask GitHub Actions for. Or set `STRATO_OIDC_AUDIENCE`. " +
					"Defaults to `endpoint`, which is what Strato expects unless its trust says otherwise.",
			},
			"oidc_token_file": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "File that holds the OIDC token. Or set `STRATO_OIDC_TOKEN_FILE`. " +
					"It is read again for each sign-in.",
			},
			"oidc_token_env": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Name of the environment variable that holds the OIDC token, such as " +
					"`TFC_WORKLOAD_IDENTITY_TOKEN` in HCP Terraform. Or set `STRATO_OIDC_TOKEN_ENV`.",
			},
		},
	}
}

func (p *stratoProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	setting := func(name string, value types.String, env string) string {
		if value.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Setting isn't known yet",
				fmt.Sprintf("%s depends on something that Terraform has not created yet. Use a fixed value, or set %s.", name, env))
			return ""
		}
		if !value.IsNull() {
			return value.ValueString()
		}
		return os.Getenv(env)
	}
	endpoint := setting("endpoint", config.Endpoint, "STRATO_ENDPOINT")
	token := setting("token", config.Token, "STRATO_TOKEN")
	account := setting("service_account_id", config.ServiceAccountID, "STRATO_SERVICE_ACCOUNT_ID")
	audience := setting("oidc_audience", config.OIDCAudience, "STRATO_OIDC_AUDIENCE")
	tokenFile := setting("oidc_token_file", config.OIDCTokenFile, "STRATO_OIDC_TOKEN_FILE")
	tokenEnv := setting("oidc_token_env", config.OIDCTokenEnv, "STRATO_OIDC_TOKEN_ENV")
	if resp.Diagnostics.HasError() {
		return
	}

	// What the configuration says wins over the environment.
	if token != "" && account != "" {
		switch {
		case !config.Token.IsNull() && config.ServiceAccountID.IsNull():
			account = ""
		case config.Token.IsNull() && !config.ServiceAccountID.IsNull():
			token = ""
		default:
			resp.Diagnostics.AddError("Two ways to sign in",
				"Both a token and a service account are set. Remove one of them. "+
					"The environment variables STRATO_TOKEN and STRATO_SERVICE_ACCOUNT_ID count too.")
			return
		}
	}

	if endpoint == "" {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "No endpoint",
			"Set endpoint, or STRATO_ENDPOINT, to the address of your control plane, such as https://strato.example.com.")
		return
	}
	base, err := client.ParseEndpoint(endpoint)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Invalid endpoint", err.Error())
		return
	}
	if ip := net.ParseIP(base.Hostname()); base.Scheme == "http" && base.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		resp.Diagnostics.AddAttributeWarning(path.Root("endpoint"), "The connection isn't encrypted",
			"The endpoint uses http, so anyone on the way can read the token. Use https.")
	}

	userAgent := fmt.Sprintf("terraform-provider-strato/%s terraform/%s", p.version, req.TerraformVersion)
	var tokens client.TokenSource
	switch {
	case token != "":
		tokens = client.StaticToken(token)
	case account != "":
		if audience == "" {
			audience = base.Scheme + "://" + base.Host
		}
		var subject client.SubjectToken
		switch {
		case tokenFile != "" && tokenEnv != "":
			resp.Diagnostics.AddError("Two places for the OIDC token", "Set either oidc_token_file or oidc_token_env, not both.")
			return
		case tokenFile != "":
			subject = client.SubjectTokenFromFile(tokenFile)
		case tokenEnv != "":
			subject = client.SubjectTokenFromEnv(tokenEnv)
		case client.InGitHubActions():
			subject = client.SubjectTokenFromGitHubActions(audience)
		default:
			resp.Diagnostics.AddAttributeError(path.Root("service_account_id"), "No OIDC token to sign in with",
				"Signing in as a service account needs a token from an OIDC issuer that the account trusts. "+
					"In GitHub Actions, give the job the permission id-token: write. "+
					"Elsewhere, set oidc_token_file or oidc_token_env.")
			return
		}
		if tokens, err = client.NewExchange(endpoint, account, subject, userAgent); err != nil {
			addError(&resp.Diagnostics, "Signing in to Strato", err)
			return
		}
	default:
		resp.Diagnostics.AddError("No way to sign in",
			"Set service_account_id to sign in as a service account, or token to use an API key. "+
				"The environment variables STRATO_SERVICE_ACCOUNT_ID and STRATO_TOKEN do the same.")
		return
	}
	c, err := client.New(endpoint, tokens, userAgent)
	if err != nil {
		addError(&resp.Diagnostics, "Connecting to Strato", err)
		return
	}
	resp.ResourceData = c
	resp.DataSourceData = c
}

func (p *stratoProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		newProjectResource,
		newImageResource,
		newNetworkResource,
		newSecurityGroupResource,
		newSecurityGroupRuleResource,
		newVMResource,
		newVolumeResource,
		newVolumeAttachmentResource,
		newLoadBalancerResource,
		newLoadBalancerListenerResource,
		newLoadBalancerBackendResource,
		newFloatingIPResource,
		newFloatingIPAttachmentResource,
	}
}

func (p *stratoProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		newOrganizationDataSource,
		newSiteDataSource,
		newProjectDataSource,
		newImageDataSource,
		newNetworkDataSource,
		newSecurityGroupDataSource,
		newFloatingIPPoolDataSource,
	}
}

func addError(diags *diag.Diagnostics, doing string, err error) {
	diags.AddError(doing+" failed", err.Error())
}
