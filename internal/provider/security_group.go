package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stratocloud/terraform-provider-strato/internal/client"
)

type securityGroupResource struct {
	base
	importByID
}

func newSecurityGroupResource() resource.Resource { return &securityGroupResource{} }

type securityGroupModel struct {
	ID          types.String `tfsdk:"id"`
	ProjectID   types.String `tfsdk:"project_id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Labels      types.Map    `tfsdk:"labels"`
	Annotations types.Map    `tfsdk:"annotations"`
}

func (r *securityGroupResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "strato_security_group"
}

func (r *securityGroupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	name := nameAttribute()
	name.MarkdownDescription = "Name. `default` is taken: every project has a group of that name, which the data source " +
		"`strato_security_group` finds."
	name.Validators = append(name.Validators, stringvalidator.NoneOf("default"))
	resp.Schema = schema.Schema{
		MarkdownDescription: "A security group: a set of rules for the traffic of the VMs in it. A new group has no rules, so it " +
			"allows nothing. Add them with `strato_security_group_rule`.",
		Attributes: map[string]schema.Attribute{
			"id":          idAttribute("security group"),
			"project_id":  fixedID("Project that the group belongs to."),
			"name":        name,
			"description": descriptionAttribute(),
			"labels":      labelsAttribute(),
			"annotations": annotationsAttribute(),
		},
	}
}

func (m *securityGroupModel) set(g *client.SecurityGroup) {
	m.ID = types.StringValue(g.ID)
	m.ProjectID = id(m.ProjectID, g.ProjectID)
	m.Name = types.StringValue(g.Name)
	m.Description = types.StringValue(g.Description)
	m.Labels = labelMap(g.Labels)
	m.Annotations = labelMap(g.Annotations)
}

func (r *securityGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan securityGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	in := client.CreateSecurityGroup{
		Name:        plan.Name.ValueString(),
		Description: plan.Description.ValueString(),
		ProjectID:   plan.ProjectID.ValueString(),
		Labels:      labelsFrom(ctx, plan.Labels, &resp.Diagnostics),
		Annotations: labelsFrom(ctx, plan.Annotations, &resp.Diagnostics),
	}
	if resp.Diagnostics.HasError() {
		return
	}
	group, err := r.client.CreateSecurityGroup(ctx, in)
	if err != nil {
		addError(&resp.Diagnostics, "Creating the security group", err)
		return
	}
	plan.set(group)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *securityGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state securityGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	group, err := r.client.GetSecurityGroup(ctx, state.ID.ValueString())
	if gone(ctx, err, "Reading the security group", &resp.State, &resp.Diagnostics) {
		return
	}
	state.set(group)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *securityGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state securityGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	in := client.UpdateSecurityGroup{
		Name:        changedString(plan.Name, state.Name),
		Description: changedString(plan.Description, state.Description),
		Labels:      changedLabels(ctx, plan.Labels, state.Labels, &resp.Diagnostics),
		Annotations: changedLabels(ctx, plan.Annotations, state.Annotations, &resp.Diagnostics),
	}
	if resp.Diagnostics.HasError() {
		return
	}
	group, err := r.client.UpdateSecurityGroup(ctx, state.ID.ValueString(), in)
	if err != nil {
		addError(&resp.Diagnostics, "Updating the security group", err)
		return
	}
	plan.set(group)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *securityGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state securityGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteSecurityGroup(ctx, state.ID.ValueString()); err != nil {
		addError(&resp.Diagnostics, "Deleting the security group", err)
	}
}
