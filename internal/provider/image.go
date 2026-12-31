package provider

import (
	"context"
	"strings"
	"time"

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

type imageResource struct{ base }

func newImageResource() resource.Resource { return &imageResource{} }

type imageModel struct {
	ID               types.String   `tfsdk:"id"`
	ProjectID        types.String   `tfsdk:"project_id"`
	Name             types.String   `tfsdk:"name"`
	Description      types.String   `tfsdk:"description"`
	SourceURL        types.String   `tfsdk:"source_url"`
	Checksum         types.String   `tfsdk:"checksum"`
	Architecture     types.String   `tfsdk:"architecture"`
	Format           types.String   `tfsdk:"format"`
	SizeBytes        types.Int64    `tfsdk:"size_bytes"`
	DefaultCPU       types.Int64    `tfsdk:"default_cpu"`
	DefaultMemoryMiB types.Int64    `tfsdk:"default_memory_mib"`
	DefaultDiskGiB   types.Int64    `tfsdk:"default_disk_gib"`
	DefaultCmdline   types.String   `tfsdk:"default_cmdline"`
	Labels           types.Map      `tfsdk:"labels"`
	Annotations      types.Map      `tfsdk:"annotations"`
	Timeouts         timeouts.Value `tfsdk:"timeouts"`
}

func (r *imageResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "strato_image"
}

func (r *imageResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	defaultFor := func(what string) schema.Int64Attribute {
		return schema.Int64Attribute{
			Optional: true, Computed: true,
			MarkdownDescription: what + " for VMs that don't say.",
			Validators:          []validator.Int64{int64validator.AtLeast(1)},
			PlanModifiers:       keptInt(),
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A disk image that Strato downloads from a URL. Creating it waits until VMs can use it. " +
			"For an image that was uploaded, use the data source `strato_image`.",
		Attributes: map[string]schema.Attribute{
			"id":          idAttribute("image"),
			"project_id":  fixedID("Project that the image belongs to."),
			"name":        nameAttribute(),
			"description": descriptionAttribute(),
			"source_url": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Address to download the image from. The control plane has to reach it, not the machine " +
					"that runs Terraform. Changing it replaces the image.",
				Validators:    isNotEmpty,
				PlanModifiers: []planmodifier.String{replaceIfChangedUnread()},
			},
			"checksum": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "SHA-256 of the file. Strato refuses a download that doesn't match. Changing it replaces the image.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown(), replaceIfChanged(sameID)},
			},
			"architecture": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "CPU that the image is for: `x86_64` or `arm64`. Changing it replaces the image.",
				Validators:          []validator.String{stringvalidator.OneOf("x86_64", "arm64")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown(), replaceIfChanged(sameText)},
			},
			"format": schema.StringAttribute{
				Computed: true, MarkdownDescription: "Disk format of the file.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"size_bytes": schema.Int64Attribute{
				Computed: true, MarkdownDescription: "Size of the file.", PlanModifiers: keptInt(),
			},
			"default_cpu":        defaultFor("Number of vCPUs"),
			"default_memory_mib": defaultFor("Memory in MiB"),
			"default_disk_gib":   defaultFor("Disk size in GiB"),
			"default_cmdline": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Kernel command line for Firecracker VMs that don't say.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"labels":      labelsAttribute(),
			"annotations": annotationsAttribute(),
			"timeouts":    timeouts.Attributes(ctx, timeouts.Opts{Create: true, CreateDescription: "How long to wait for the download. Defaults to `60m`."}),
		},
	}
}

func (m *imageModel) set(i *client.Image) {
	m.ID = types.StringValue(i.ID)
	m.ProjectID = id(m.ProjectID, i.ProjectID)
	m.Name = types.StringValue(i.Name)
	m.Description = types.StringValue(i.Description)
	m.Checksum = text(m.Checksum, i.Checksum, sameChecksum)
	m.Architecture = types.StringValue(i.Architecture)
	m.Format = text(m.Format, i.Format, sameText)
	m.SizeBytes = types.Int64Value(i.Size)
	m.DefaultCPU = int64Value(i.DefaultCPU, 1)
	m.DefaultMemoryMiB = int64Value(i.DefaultMemory, mib)
	m.DefaultDiskGiB = int64Value(i.DefaultDisk, gib)
	m.DefaultCmdline = text(m.DefaultCmdline, i.DefaultCmdline, sameText)
	m.Labels = labelMap(i.Labels)
	m.Annotations = labelMap(i.Annotations)
}

func sameChecksum(a, b string) bool {
	return strings.EqualFold(strings.TrimPrefix(a, "sha256:"), strings.TrimPrefix(b, "sha256:"))
}

func (r *imageResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan imageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	timeout, diags := plan.Timeouts.Create(ctx, time.Hour)
	resp.Diagnostics.Append(diags...)
	in := client.CreateImage{
		Name:           plan.Name.ValueString(),
		Description:    plan.Description.ValueString(),
		SourceURL:      plan.SourceURL.ValueString(),
		Checksum:       plan.Checksum.ValueString(),
		Architecture:   plan.Architecture.ValueString(),
		DefaultCPU:     intPointer(plan.DefaultCPU, 1),
		DefaultMemory:  intPointer(plan.DefaultMemoryMiB, mib),
		DefaultDisk:    intPointer(plan.DefaultDiskGiB, gib),
		DefaultCmdline: plan.DefaultCmdline.ValueString(),
		Labels:         labelsFrom(ctx, plan.Labels, &resp.Diagnostics),
		Annotations:    labelsFrom(ctx, plan.Annotations, &resp.Diagnostics),
	}
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	image, err := r.client.CreateImage(ctx, plan.ProjectID.ValueString(), in)
	if err != nil {
		addError(&resp.Diagnostics, "Creating the image", err)
		return
	}
	// From here on the image exists, so a failure must leave it in the state.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), image.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), plan.ProjectID)...)
	if image, err = r.client.WaitForImage(ctx, plan.ProjectID.ValueString(), image.ID); err != nil {
		addError(&resp.Diagnostics, "Importing the image", err)
		return
	}
	plan.set(image)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *imageResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state imageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	image, err := r.client.GetImage(ctx, state.ProjectID.ValueString(), state.ID.ValueString())
	if gone(ctx, err, "Reading the image", &resp.State, &resp.Diagnostics) {
		return
	}
	state.set(image)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *imageResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state imageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	in := client.UpdateImage{
		Name:           changedString(plan.Name, state.Name),
		Description:    changedString(plan.Description, state.Description),
		DefaultCPU:     changedInt(plan.DefaultCPU, state.DefaultCPU, 1),
		DefaultMemory:  changedInt(plan.DefaultMemoryMiB, state.DefaultMemoryMiB, mib),
		DefaultDisk:    changedInt(plan.DefaultDiskGiB, state.DefaultDiskGiB, gib),
		DefaultCmdline: changedString(plan.DefaultCmdline, state.DefaultCmdline),
		Labels:         changedLabels(ctx, plan.Labels, state.Labels, &resp.Diagnostics),
		Annotations:    changedLabels(ctx, plan.Annotations, state.Annotations, &resp.Diagnostics),
	}
	if resp.Diagnostics.HasError() {
		return
	}
	image, err := r.client.UpdateImage(ctx, state.ProjectID.ValueString(), state.ID.ValueString(), in)
	if err != nil {
		addError(&resp.Diagnostics, "Updating the image", err)
		return
	}
	plan.set(image)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, importedKey, nil)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *imageResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state imageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteImage(ctx, state.ProjectID.ValueString(), state.ID.ValueString()); err != nil {
		addError(&resp.Diagnostics, "Deleting the image", err)
	}
}

func (r *imageResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importByTwoIDs(ctx, "project_id", req, resp)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, importedKey, []byte("true"))...)
}
