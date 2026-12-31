package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stratocloud/terraform-provider-strato/internal/client"
)

type projectResource struct {
	base
	importByID
}

func newProjectResource() resource.Resource { return &projectResource{} }

type projectModel struct {
	ID                 types.String `tfsdk:"id"`
	Name               types.String `tfsdk:"name"`
	Description        types.String `tfsdk:"description"`
	OrganizationID     types.String `tfsdk:"organization_id"`
	FolderID           types.String `tfsdk:"folder_id"`
	DefaultEnvironment types.String `tfsdk:"default_environment"`
	Environments       types.Set    `tfsdk:"environments"`
	Labels             types.Map    `tfsdk:"labels"`
	Annotations        types.Map    `tfsdk:"annotations"`
}

func (r *projectResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "strato_project"
}

func (r *projectResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A project. It holds VMs, networks, volumes and everything else that belongs together, " +
			"in an organization or one of its folders. Strato refuses to delete a project that still has VMs or sandboxes.",
		Attributes: map[string]schema.Attribute{
			"id":              idAttribute("project"),
			"name":            nameAttribute(),
			"description":     descriptionAttribute(),
			"organization_id": fixedID("Organization that the project belongs to."),
			"folder_id": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Folder that the project is in. Leave it out for a project directly in the organization. " +
					"Changing it moves the project.",
				Validators:    isUUID,
				PlanModifiers: []planmodifier.String{keepSpelling(sameID)},
			},
			"default_environment": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Environment for VMs and volumes that don't name one. It must be one of `environments`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"environments": schema.SetAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				MarkdownDescription: "Names of the project's environments. Defaults to Strato's own list.",
				Validators:          []validator.Set{setvalidator.SizeAtLeast(1)},
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"labels":      labelsAttribute(),
			"annotations": annotationsAttribute(),
		},
	}
}

// projectOrganization reads the organization from a project's path, because a
// project in a folder names only the folder.
func projectOrganization(p *client.Project) string {
	if p.OrganizationID != "" {
		return p.OrganizationID
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(p.Path, "/"), "/")
	return first
}

func (m *projectModel) set(p *client.Project) {
	m.ID = types.StringValue(p.ID)
	m.Name = types.StringValue(p.Name)
	m.Description = types.StringValue(p.Description)
	m.OrganizationID = id(m.OrganizationID, projectOrganization(p))
	m.FolderID = id(m.FolderID, p.OrganizationalUnitID)
	m.DefaultEnvironment = types.StringValue(p.DefaultEnvironment)
	m.Environments = stringSet(p.Environments)
	m.Labels = labelMap(p.Labels)
	m.Annotations = labelMap(p.Annotations)
}

func (r *projectResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	in := client.CreateProject{
		Name:               plan.Name.ValueString(),
		Description:        plan.Description.ValueString(),
		DefaultEnvironment: plan.DefaultEnvironment.ValueString(),
		Environments:       stringsFrom(ctx, plan.Environments, &resp.Diagnostics),
		Labels:             labelsFrom(ctx, plan.Labels, &resp.Diagnostics),
		Annotations:        labelsFrom(ctx, plan.Annotations, &resp.Diagnostics),
	}
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.client.CreateProject(ctx, plan.OrganizationID.ValueString(), plan.FolderID.ValueString(), in)
	if err != nil {
		addError(&resp.Diagnostics, "Creating the project", err)
		return
	}
	plan.set(project)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.client.GetProject(ctx, state.ID.ValueString())
	if gone(ctx, err, "Reading the project", &resp.State, &resp.Diagnostics) {
		return
	}
	state.set(project)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *projectResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state projectModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	in := client.UpdateProject{
		Name:        changedString(plan.Name, state.Name),
		Description: changedString(plan.Description, state.Description),
		Labels:      changedLabels(ctx, plan.Labels, state.Labels, &resp.Diagnostics),
		Annotations: changedLabels(ctx, plan.Annotations, state.Annotations, &resp.Diagnostics),
	}
	if !plan.DefaultEnvironment.Equal(state.DefaultEnvironment) || !plan.Environments.Equal(state.Environments) {
		in.DefaultEnvironment = plan.DefaultEnvironment.ValueString()
		in.Environments = stringsFrom(ctx, plan.Environments, &resp.Diagnostics)
	}
	if !plan.FolderID.Equal(state.FolderID) {
		if plan.FolderID.IsNull() {
			in.OrganizationID = plan.OrganizationID.ValueString()
		} else {
			in.OrganizationalUnitID = plan.FolderID.ValueString()
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.client.UpdateProject(ctx, state.ID.ValueString(), in)
	if err != nil {
		addError(&resp.Diagnostics, "Updating the project", err)
		return
	}
	plan.set(project)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteProject(ctx, state.ID.ValueString()); err != nil {
		addError(&resp.Diagnostics, "Deleting the project", err)
	}
}

// gone handles the error of a read. It reports whether to stop: because the
// object no longer exists, which takes it out of the state, or because reading
// it failed.
func gone(ctx context.Context, err error, doing string, state interface{ RemoveResource(context.Context) }, diags *diag.Diagnostics) bool {
	if err == nil {
		return false
	}
	if client.IsNotFound(err) {
		state.RemoveResource(ctx)
	} else {
		addError(diags, doing, err)
	}
	return true
}
