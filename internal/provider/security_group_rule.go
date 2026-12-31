package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stratocloud/terraform-provider-strato/internal/client"
)

type securityGroupRuleResource struct{ base }

func newSecurityGroupRuleResource() resource.Resource { return &securityGroupRuleResource{} }

type securityGroupRuleModel struct {
	ID              types.String `tfsdk:"id"`
	SecurityGroupID types.String `tfsdk:"security_group_id"`
	Direction       types.String `tfsdk:"direction"`
	Ethertype       types.String `tfsdk:"ethertype"`
	Protocol        types.String `tfsdk:"protocol"`
	PortMin         types.Int64  `tfsdk:"port_min"`
	PortMax         types.Int64  `tfsdk:"port_max"`
	RemoteCIDR      types.String `tfsdk:"remote_cidr"`
	RemoteGroupID   types.String `tfsdk:"remote_group_id"`
	Log             types.Bool   `tfsdk:"log"`
	Description     types.String `tfsdk:"description"`
}

func (r *securityGroupRuleResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "strato_security_group_rule"
}

func (r *securityGroupRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	port := func(description string, other string) schema.Int64Attribute {
		return schema.Int64Attribute{
			Optional: true, MarkdownDescription: description,
			Validators: []validator.Int64{
				int64validator.Between(0, 65535), int64validator.AlsoRequires(path.MatchRoot(other), path.MatchRoot("protocol")),
			},
			PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A rule of a security group. It allows traffic. Strato can't change a rule, so every change replaces it.",
		Attributes: map[string]schema.Attribute{
			"id":                idAttribute("rule"),
			"security_group_id": fixedID("Security group that the rule belongs to."),
			"direction": schema.StringAttribute{
				Required: true, MarkdownDescription: "`ingress` for traffic to the VMs, `egress` for traffic from them.",
				Validators:    []validator.String{stringvalidator.OneOf("ingress", "egress")},
				PlanModifiers: []planmodifier.String{replaceIfChanged(sameText)},
			},
			"ethertype": schema.StringAttribute{
				Required: true, MarkdownDescription: "`ipv4` or `ipv6`.",
				Validators:    []validator.String{stringvalidator.OneOf("ipv4", "ipv6")},
				PlanModifiers: []planmodifier.String{replaceIfChanged(sameText)},
			},
			"protocol": schema.StringAttribute{
				Optional: true, MarkdownDescription: "`tcp`, `udp` or `icmp`. Leave it out for all protocols.",
				Validators:    []validator.String{stringvalidator.OneOf("tcp", "udp", "icmp")},
				PlanModifiers: []planmodifier.String{replaceIfChanged(sameText)},
			},
			"port_min": port("First port. With `icmp`, the ICMP type. Leave both ports out for all of them.", "port_max"),
			"port_max": port("Last port. The same as `port_min` for a single port. With `icmp`, the ICMP code.", "port_min"),
			"remote_cidr": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Network at the other end. Without it and `remote_group_id`, any address.",
				Validators:    append([]validator.String{stringvalidator.ConflictsWith(path.MatchRoot("remote_group_id"))}, isPrefix...),
				PlanModifiers: []planmodifier.String{replaceIfChanged(samePrefix)},
			},
			"remote_group_id": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Security group of the VMs at the other end.",
				Validators:    isUUID,
				PlanModifiers: []planmodifier.String{replaceIfChanged(sameID)},
			},
			"log": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Whether to log the connections that the rule allows. Defaults to `false`.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"description": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Description.",
				Validators:    isNotEmpty,
				PlanModifiers: []planmodifier.String{replaceIfChanged(sameText)},
			},
		},
	}
}

func (m *securityGroupRuleModel) set(rule *client.SecurityGroupRule) {
	m.ID = types.StringValue(rule.ID)
	m.Direction = types.StringValue(rule.Direction)
	m.Ethertype = types.StringValue(rule.Ethertype)
	m.Protocol = text(m.Protocol, rule.ProtocolName, sameText)
	m.PortMin = int64Value(rule.PortRangeMin, 1)
	m.PortMax = int64Value(rule.PortRangeMax, 1)
	m.RemoteCIDR = text(m.RemoteCIDR, rule.RemoteCIDR, samePrefix)
	m.RemoteGroupID = id(m.RemoteGroupID, rule.RemoteGroupID)
	m.Log = types.BoolValue(rule.Log != nil && *rule.Log)
	m.Description = text(m.Description, rule.Description, sameText)
}

func (r *securityGroupRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan securityGroupRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rule, err := r.client.CreateSecurityGroupRule(ctx, plan.SecurityGroupID.ValueString(), client.CreateSecurityGroupRule{
		Direction:     plan.Direction.ValueString(),
		Ethertype:     plan.Ethertype.ValueString(),
		ProtocolName:  plan.Protocol.ValueString(),
		PortRangeMin:  intPointer(plan.PortMin, 1),
		PortRangeMax:  intPointer(plan.PortMax, 1),
		RemoteCIDR:    plan.RemoteCIDR.ValueString(),
		RemoteGroupID: plan.RemoteGroupID.ValueString(),
		Log:           boolPointer(plan.Log),
		Description:   plan.Description.ValueString(),
	})
	if err != nil {
		addError(&resp.Diagnostics, "Creating the security group rule", err)
		return
	}
	plan.set(rule)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *securityGroupRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state securityGroupRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	group, err := r.client.GetSecurityGroup(ctx, state.SecurityGroupID.ValueString())
	if gone(ctx, err, "Reading the security group rule", &resp.State, &resp.Diagnostics) {
		return
	}
	for i := range group.Rules {
		if sameID(group.Rules[i].ID, state.ID.ValueString()) {
			state.set(&group.Rules[i])
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

// Update never runs, because every attribute replaces the rule.
func (r *securityGroupRuleResource) Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse) {
}

func (r *securityGroupRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state securityGroupRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteSecurityGroupRule(ctx, state.SecurityGroupID.ValueString(), state.ID.ValueString()); err != nil {
		addError(&resp.Diagnostics, "Deleting the security group rule", err)
	}
}

func (r *securityGroupRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importByTwoIDs(ctx, "security_group_id", req, resp)
}
