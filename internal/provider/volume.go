package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stratocloud/terraform-provider-strato/internal/client"
)

type volumeResource struct {
	base
	importByID
}

func newVolumeResource() resource.Resource { return &volumeResource{} }

type volumeModel struct {
	ID               types.String   `tfsdk:"id"`
	ProjectID        types.String   `tfsdk:"project_id"`
	Name             types.String   `tfsdk:"name"`
	Description      types.String   `tfsdk:"description"`
	SizeGiB          types.Int64    `tfsdk:"size_gib"`
	SizeBytes        types.Int64    `tfsdk:"size_bytes"`
	Environment      types.String   `tfsdk:"environment"`
	PoolID           types.String   `tfsdk:"pool_id"`
	Format           types.String   `tfsdk:"format"`
	BlockMode        types.String   `tfsdk:"block_mode"`
	SourceImageID    types.String   `tfsdk:"source_image_id"`
	SourceSnapshotID types.String   `tfsdk:"source_snapshot_id"`
	IOPSLimit        types.Int64    `tfsdk:"iops_limit"`
	BPSLimit         types.Int64    `tfsdk:"bytes_per_second_limit"`
	Labels           types.Map      `tfsdk:"labels"`
	Annotations      types.Map      `tfsdk:"annotations"`
	Timeouts         timeouts.Value `tfsdk:"timeouts"`
}

func (r *volumeResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "strato_volume"
}

func (r *volumeResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	fixedText := func(description string, same sameFunc, checks ...validator.String) schema.StringAttribute {
		return schema.StringAttribute{
			Optional: true, Computed: true, MarkdownDescription: description + " Changing it replaces the volume.", Validators: checks,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), replaceIfChanged(same)},
		}
	}
	source := func(description, other string) schema.StringAttribute {
		return schema.StringAttribute{
			Optional: true, MarkdownDescription: description + " Changing it replaces the volume.",
			Validators:    append([]validator.String{stringvalidator.ConflictsWith(path.MatchRoot(other))}, isUUID...),
			PlanModifiers: []planmodifier.String{replaceIfChanged(sameID)},
		}
	}
	limit := func(description string) schema.Int64Attribute {
		return schema.Int64Attribute{
			Optional: true, MarkdownDescription: description + " Unlimited if left out.",
			Validators: []validator.Int64{int64validator.AtLeast(1)},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A disk that lives on its own. Attach it to a VM with `strato_volume_attachment`.",
		Attributes: map[string]schema.Attribute{
			"id":          idAttribute("volume"),
			"project_id":  fixedID("Project that the volume belongs to."),
			"name":        nameAttribute(),
			"description": descriptionAttribute(),
			"size_gib": schema.Int64Attribute{
				Required: true,
				MarkdownDescription: "Smallest size in GiB. The volume is larger if its source is. It can grow, also while a VM uses it, " +
					"but never shrink. The guest has to grow its file system itself.",
				Validators: []validator.Int64{int64validator.AtLeast(1)},
			},
			"size_bytes": schema.Int64Attribute{
				Computed: true, MarkdownDescription: "Actual size.", PlanModifiers: keptInt(),
			},
			"environment": environmentAttribute(),
			"pool_id":     fixedText("Storage pool. Defaults to the hosts' own disks.", sameID, isUUID...),
			"format":      fixedText("`qcow2` or `raw`.", sameText, stringvalidator.OneOf("qcow2", "raw")),
			"block_mode": fixedText("How the host caches the volume: `conservative`, `direct` or `cachedShared`.", sameText,
				stringvalidator.OneOf("conservative", "direct", "cachedShared")),
			"source_image_id":        source("Image to copy into the volume.", "source_snapshot_id"),
			"source_snapshot_id":     source("Volume snapshot to copy into the volume.", "source_image_id"),
			"iops_limit":             limit("Most I/O operations per second."),
			"bytes_per_second_limit": limit("Most bytes per second, reading and writing together."),
			"labels":                 labelsAttribute(),
			"annotations":            annotationsAttribute(),
			"timeouts": timeouts.Attributes(ctx, timeouts.Opts{
				Create: true, Update: true, Delete: true,
				CreateDescription: "How long to wait for the volume to be created. Defaults to `20m`.",
				UpdateDescription: "How long to wait for a change. Defaults to `20m`.",
				DeleteDescription: "How long to wait for the volume to be deleted. Defaults to `20m`.",
			}),
		},
	}
}

func (r *volumeResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || len(resp.RequiresReplace) > 0 {
		return
	}
	var plan, state volumeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.SizeGiB.IsUnknown() || plan.SizeGiB.ValueInt64()*gib > state.SizeBytes.ValueInt64() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("size_bytes"), types.Int64Unknown())...)
	} else if plan.SizeGiB.ValueInt64() < state.SizeGiB.ValueInt64() {
		resp.Diagnostics.AddAttributeError(path.Root("size_gib"), "Volumes can't shrink",
			fmt.Sprintf("The volume has %d GiB, and size_gib asks for %d. To get a smaller one, create another volume and copy the data.",
				state.SizeGiB.ValueInt64(), plan.SizeGiB.ValueInt64()))
	}
}

func (m *volumeModel) set(v *client.Volume) {
	m.ID = types.StringValue(v.ID)
	m.ProjectID = id(m.ProjectID, v.ProjectID)
	m.Name = types.StringValue(v.Name)
	m.Description = types.StringValue(v.Description)
	m.SizeBytes = types.Int64Value(v.Size)
	// size_gib is a minimum. After an import, or if the volume is smaller than
	// it, it has to say what is there.
	if m.SizeGiB.IsNull() || m.SizeGiB.ValueInt64()*gib > v.Size {
		m.SizeGiB = types.Int64Value(v.Size / gib)
	}
	m.Environment = text(m.Environment, v.Environment, sameText)
	m.PoolID = id(m.PoolID, v.PoolID)
	m.Format = text(m.Format, v.Format, sameText)
	m.BlockMode = text(m.BlockMode, v.BlockMode, sameText)
	m.SourceImageID = id(m.SourceImageID, v.SourceImageID)
	m.SourceSnapshotID = id(m.SourceSnapshotID, v.SourceSnapshotID)
	m.IOPSLimit, m.BPSLimit = types.Int64Null(), types.Int64Null()
	if v.IOLimits != nil {
		m.IOPSLimit = int64Value(v.IOLimits.IOPSTotal, 1)
		m.BPSLimit = int64Value(v.IOLimits.BPSTotal, 1)
	}
	m.Labels = labelMap(v.Labels)
	m.Annotations = labelMap(v.Annotations)
}

func (m *volumeModel) limits() client.VolumeIOLimits {
	return client.VolumeIOLimits{IOPSTotal: intPointer(m.IOPSLimit, 1), BPSTotal: intPointer(m.BPSLimit, 1)}
}

func (r *volumeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan volumeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	timeout, diags := plan.Timeouts.Create(ctx, hostTimeout)
	resp.Diagnostics.Append(diags...)
	in := client.CreateVolume{
		Name:             plan.Name.ValueString(),
		Description:      plan.Description.ValueString(),
		ProjectID:        plan.ProjectID.ValueString(),
		PoolID:           plan.PoolID.ValueString(),
		Environment:      plan.Environment.ValueString(),
		SizeGB:           plan.SizeGiB.ValueInt64(),
		Format:           plan.Format.ValueString(),
		SourceImageID:    plan.SourceImageID.ValueString(),
		SourceSnapshotID: plan.SourceSnapshotID.ValueString(),
		BlockMode:        plan.BlockMode.ValueString(),
		VolumeIOLimits:   plan.limits(),
		Labels:           labelsFrom(ctx, plan.Labels, &resp.Diagnostics),
		Annotations:      labelsFrom(ctx, plan.Annotations, &resp.Diagnostics),
	}
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	volumeID, operation, err := r.client.CreateVolume(ctx, in)
	if err != nil {
		addError(&resp.Diagnostics, "Creating the volume", err)
		return
	}
	// From here on the volume exists, so a failure must leave it in the state.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), volumeID)...)
	if err := r.client.Wait(ctx, operation); err != nil {
		addError(&resp.Diagnostics, "Creating the volume", err)
		return
	}
	volume, err := r.client.GetVolume(ctx, volumeID)
	if err != nil {
		addError(&resp.Diagnostics, "Reading the volume", err)
		return
	}
	plan.set(volume)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *volumeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state volumeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	volume, err := r.client.GetVolume(ctx, state.ID.ValueString())
	if gone(ctx, err, "Reading the volume", &resp.State, &resp.Diagnostics) {
		return
	}
	state.set(volume)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *volumeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state volumeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	timeout, diags := plan.Timeouts.Update(ctx, hostTimeout)
	resp.Diagnostics.Append(diags...)
	in := client.UpdateVolume{
		Name:        changedString(plan.Name, state.Name),
		Description: changedString(plan.Description, state.Description),
		Labels:      changedLabels(ctx, plan.Labels, state.Labels, &resp.Diagnostics),
		Annotations: changedLabels(ctx, plan.Annotations, state.Annotations, &resp.Diagnostics),
	}
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	volumeID := state.ID.ValueString()
	if in != (client.UpdateVolume{}) {
		if err := r.client.UpdateVolume(ctx, volumeID, in); err != nil {
			addError(&resp.Diagnostics, "Updating the volume", err)
			return
		}
	}
	if plan.SizeGiB.ValueInt64()*gib > state.SizeBytes.ValueInt64() {
		if err := r.client.ResizeVolume(ctx, volumeID, client.ResizeVolume{SizeGB: plan.SizeGiB.ValueInt64()}); err != nil {
			addError(&resp.Diagnostics, "Growing the volume", err)
			return
		}
	}
	if !plan.IOPSLimit.Equal(state.IOPSLimit) || !plan.BPSLimit.Equal(state.BPSLimit) {
		if err := r.client.SetVolumeIOLimits(ctx, volumeID, plan.limits()); err != nil {
			addError(&resp.Diagnostics, "Changing the volume's I/O limits", err)
			return
		}
	}
	volume, err := r.client.GetVolume(ctx, volumeID)
	if err != nil {
		addError(&resp.Diagnostics, "Reading the volume", err)
		return
	}
	plan.set(volume)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *volumeResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state volumeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	timeout, diags := state.Timeouts.Delete(ctx, hostTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := r.client.DeleteVolume(ctx, state.ID.ValueString()); err != nil {
		addError(&resp.Diagnostics, "Deleting the volume", err)
	}
}
