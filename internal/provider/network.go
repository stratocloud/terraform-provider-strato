package provider

import (
	"context"
	"net/netip"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stratocloud/terraform-provider-strato/internal/client"
)

type networkResource struct {
	base
	importByID
}

func newNetworkResource() resource.Resource { return &networkResource{} }

type networkModel struct {
	ID                   types.String `tfsdk:"id"`
	ProjectID            types.String `tfsdk:"project_id"`
	SiteID               types.String `tfsdk:"site_id"`
	Name                 types.String `tfsdk:"name"`
	Subnet               types.String `tfsdk:"subnet"`
	Gateway              types.String `tfsdk:"gateway"`
	IPv6Enabled          types.Bool   `tfsdk:"ipv6_enabled"`
	Subnet6              types.String `tfsdk:"subnet6"`
	Gateway6             types.String `tfsdk:"gateway6"`
	DHCPEnabled          types.Bool   `tfsdk:"dhcp_enabled"`
	DNSServers           types.List   `tfsdk:"dns_servers"`
	DomainName           types.String `tfsdk:"domain_name"`
	LeaseTime            types.Int64  `tfsdk:"lease_time_seconds"`
	ExternalAccess       types.Bool   `tfsdk:"external_access"`
	MetadataEnabled      types.Bool   `tfsdk:"metadata_enabled"`
	ResolverEnabled      types.Bool   `tfsdk:"resolver_enabled"`
	PrivateObjectStorage types.Bool   `tfsdk:"private_object_storage"`
	Labels               types.Map    `tfsdk:"labels"`
	Annotations          types.Map    `tfsdk:"annotations"`
}

func (r *networkResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "strato_network"
}

func (r *networkResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	toggle := func(on bool, description string) schema.BoolAttribute {
		return schema.BoolAttribute{
			Optional: true, Computed: true, Default: booldefault.StaticBool(on), MarkdownDescription: description,
		}
	}
	computed := func(description string, checks []validator.String, same sameFunc) schema.StringAttribute {
		return schema.StringAttribute{
			Optional: true, Computed: true, MarkdownDescription: description, Validators: checks,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), keepSpelling(same)},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A network of a project, at one site. Networks have IPv6 unless you turn it off, and IPv4 if you " +
			"give them a `subnet`. Strato refuses to change or remove addresses while a VM or load balancer uses them.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("network"),
			"project_id": fixedID("Project that the network belongs to."),
			"site_id":    fixedID("Site that the network is at."),
			"name":       nameAttribute(),
			"subnet": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "IPv4 network, from /8 to /30. Without it the network has only IPv6. It can be added later. " +
					"Removing it replaces the network.",
				Validators:    isIPv4Prefix,
				PlanModifiers: []planmodifier.String{replaceIfRemoved(samePrefix)},
			},
			"gateway":      computed("IPv4 address of the gateway. Defaults to the first address of `subnet`.", isIPv4, sameAddress),
			"ipv6_enabled": toggle(true, "Whether the network has IPv6. Defaults to `true`."),
			"subnet6":      computed("IPv6 network, a /64. Defaults to a private one that Strato picks.", isIPv6Prefix, samePrefix),
			"gateway6":     computed("IPv6 address of the gateway. Defaults to the first address of `subnet6`.", isIPv6, sameAddress),
			"dhcp_enabled": toggle(true, "Whether guests get their addresses over DHCP. Defaults to `true`."),
			"dns_servers": schema.ListAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				MarkdownDescription: "DNS servers. With `resolver_enabled` the network's resolver asks them, otherwise guests do.",
				Validators:          []validator.List{listvalidator.ValueStringsAre(isAddress...)},
				PlanModifiers:       []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			},
			"domain_name": computed("DNS search domain of the guests. Set it to `\"\"` to clear it.", nil, sameDomain),
			"lease_time_seconds": schema.Int64Attribute{
				Optional: true, Computed: true, MarkdownDescription: "How long a DHCP lease lasts.",
				Validators: []validator.Int64{int64validator.AtLeast(1)}, PlanModifiers: keptInt(),
			},
			"external_access":  toggle(true, "Whether guests reach addresses outside the project's networks. Defaults to `true`."),
			"metadata_enabled": toggle(true, "Whether the network has the instance metadata service. Defaults to `true`."),
			"resolver_enabled": toggle(true, "Whether the network has a DNS resolver of its own. Defaults to `true`."),
			"private_object_storage": toggle(false, "Whether guests reach the site's S3 gateway through the resolver's address, "+
				"also without external access. Defaults to `false`."),
			"labels":      labelsAttribute(),
			"annotations": annotationsAttribute(),
		},
	}
}

func (r *networkResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config networkModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !config.Gateway.IsNull() && config.Subnet.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("gateway"), "Gateway without a subnet", "gateway needs subnet.")
	}
	if !config.Gateway6.IsNull() && config.Subnet6.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("gateway6"), "Gateway without a subnet", "gateway6 needs subnet6.")
	}
	if config.IPv6Enabled.IsNull() || config.IPv6Enabled.IsUnknown() || config.IPv6Enabled.ValueBool() {
		return
	}
	if !config.Subnet6.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("subnet6"), "IPv6 is off", "subnet6 can't be set while ipv6_enabled is false.")
	}
	if config.Subnet.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("ipv6_enabled"), "No addresses left", "A network without IPv6 needs subnet.")
	}
}

// ModifyPlan plans the addresses that follow from another one.
func (r *networkResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var config, plan, state networkModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	set := func(name string, value types.String) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(name), value)...)
	}
	if config.Gateway.IsNull() && !plan.Subnet.Equal(state.Subnet) {
		set("gateway", types.StringUnknown())
	}
	switch {
	case plan.IPv6Enabled.IsUnknown():
		if config.Subnet6.IsNull() {
			set("subnet6", types.StringUnknown())
		}
		if config.Gateway6.IsNull() {
			set("gateway6", types.StringUnknown())
		}
	case !plan.IPv6Enabled.ValueBool():
		set("subnet6", types.StringNull())
		set("gateway6", types.StringNull())
	default:
		if config.Subnet6.IsNull() && state.Subnet6.IsNull() {
			plan.Subnet6 = types.StringUnknown()
			set("subnet6", plan.Subnet6)
		}
		if config.Gateway6.IsNull() && !plan.Subnet6.Equal(state.Subnet6) {
			set("gateway6", types.StringUnknown())
		}
	}
}

func (m *networkModel) set(ctx context.Context, n *client.Network) {
	m.ID = types.StringValue(n.ID)
	m.ProjectID = id(m.ProjectID, n.ProjectID)
	m.SiteID = id(m.SiteID, n.SiteID)
	m.Name = types.StringValue(n.Name)
	m.Subnet = text(m.Subnet, n.Subnet, samePrefix)
	m.Gateway = text(m.Gateway, n.Gateway, sameAddress)
	m.IPv6Enabled = types.BoolValue(n.Subnet6 != "")
	m.Subnet6 = text(m.Subnet6, n.Subnet6, samePrefix)
	m.Gateway6 = text(m.Gateway6, n.Gateway6, sameAddress)
	m.DHCPEnabled = types.BoolValue(n.DHCPEnabled)
	prior := stringsFrom(ctx, m.DNSServers, &diag.Diagnostics{})
	m.DNSServers = stringList(texts(prior, n.DNSServers, sameAddress))
	m.DomainName = text(m.DomainName, n.DomainName, sameDomain)
	m.LeaseTime = int64Value(n.LeaseTime, 1)
	m.ExternalAccess = types.BoolValue(n.ExternalAccess)
	m.MetadataEnabled = types.BoolValue(n.MetadataEnabled)
	m.ResolverEnabled = types.BoolValue(n.ResolverEnabled)
	m.PrivateObjectStorage = types.BoolValue(n.PrivateObjectStorage)
	m.Labels = labelMap(n.Labels)
	m.Annotations = labelMap(n.Annotations)
}

func (r *networkResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan networkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	labels := labelsFrom(ctx, plan.Labels, &resp.Diagnostics)
	annotations := labelsFrom(ctx, plan.Annotations, &resp.Diagnostics)
	in := client.CreateNetwork{
		ProjectID: plan.ProjectID.ValueString(),
		SiteID:    plan.SiteID.ValueString(),
		NetworkSettings: client.NetworkSettings{
			Name:                 plan.Name.ValueString(),
			Subnet:               plan.Subnet.ValueString(),
			Gateway:              plan.Gateway.ValueString(),
			Subnet6:              plan.Subnet6.ValueString(),
			Gateway6:             plan.Gateway6.ValueString(),
			IPv6Enabled:          boolPointer(plan.IPv6Enabled),
			DHCPEnabled:          boolPointer(plan.DHCPEnabled),
			LeaseTime:            intPointer(plan.LeaseTime, 1),
			ExternalAccess:       boolPointer(plan.ExternalAccess),
			MetadataEnabled:      boolPointer(plan.MetadataEnabled),
			ResolverEnabled:      boolPointer(plan.ResolverEnabled),
			PrivateObjectStorage: boolPointer(plan.PrivateObjectStorage),
			Labels:               &labels,
			Annotations:          &annotations,
		},
	}
	if servers := stringsFrom(ctx, plan.DNSServers, &resp.Diagnostics); servers != nil {
		in.DNSServers = &servers
	}
	if name := plan.DomainName.ValueString(); name != "" {
		in.DomainName = &name
	}
	if resp.Diagnostics.HasError() {
		return
	}
	network, err := r.client.CreateNetwork(ctx, in)
	if err != nil {
		addError(&resp.Diagnostics, "Creating the network", err)
		return
	}
	plan.set(ctx, network)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *networkResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state networkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	network, err := r.client.GetNetwork(ctx, state.ID.ValueString())
	if gone(ctx, err, "Reading the network", &resp.State, &resp.Diagnostics) {
		return
	}
	state.set(ctx, network)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *networkResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state networkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	in := client.NetworkSettings{
		IPv6Enabled:          changedBool(plan.IPv6Enabled, state.IPv6Enabled),
		DHCPEnabled:          changedBool(plan.DHCPEnabled, state.DHCPEnabled),
		DomainName:           changedString(plan.DomainName, state.DomainName),
		LeaseTime:            changedInt(plan.LeaseTime, state.LeaseTime, 1),
		ExternalAccess:       changedBool(plan.ExternalAccess, state.ExternalAccess),
		MetadataEnabled:      changedBool(plan.MetadataEnabled, state.MetadataEnabled),
		ResolverEnabled:      changedBool(plan.ResolverEnabled, state.ResolverEnabled),
		PrivateObjectStorage: changedBool(plan.PrivateObjectStorage, state.PrivateObjectStorage),
		Labels:               changedLabels(ctx, plan.Labels, state.Labels, &resp.Diagnostics),
		Annotations:          changedLabels(ctx, plan.Annotations, state.Annotations, &resp.Diagnostics),
	}
	if !plan.Name.Equal(state.Name) {
		in.Name = plan.Name.ValueString()
	}
	in.Subnet, in.Gateway = changedAddressing(plan.Subnet, plan.Gateway, state.Subnet, state.Gateway)
	in.Subnet6, in.Gateway6 = changedAddressing(plan.Subnet6, plan.Gateway6, state.Subnet6, state.Gateway6)
	if !plan.DNSServers.Equal(state.DNSServers) {
		servers := stringsFrom(ctx, plan.DNSServers, &resp.Diagnostics)
		in.DNSServers = &servers
	}
	if resp.Diagnostics.HasError() {
		return
	}
	network, err := r.client.UpdateNetwork(ctx, state.ID.ValueString(), in)
	if err != nil {
		addError(&resp.Diagnostics, "Updating the network", err)
		return
	}
	plan.set(ctx, network)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// changedAddressing returns what to send for a subnet and its gateway. Strato
// checks a new subnet against the old gateway, so they go together.
func changedAddressing(subnet, gateway, oldSubnet, oldGateway types.String) (string, string) {
	if subnet.IsNull() || subnet.IsUnknown() || (subnet.Equal(oldSubnet) && gateway.Equal(oldGateway)) {
		return "", ""
	}
	if !gateway.IsUnknown() && !gateway.IsNull() {
		return subnet.ValueString(), gateway.ValueString()
	}
	prefix, err := netip.ParsePrefix(subnet.ValueString())
	if err != nil {
		return subnet.ValueString(), ""
	}
	return subnet.ValueString(), prefix.Masked().Addr().Next().String()
}

func (r *networkResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state networkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteNetwork(ctx, state.ID.ValueString()); err != nil {
		addError(&resp.Diagnostics, "Deleting the network", err)
	}
}
