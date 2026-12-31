package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stratocloud/terraform-provider-strato/internal/client"
)

type volumeAttachmentResource struct {
	base
	importByID
}

func newVolumeAttachmentResource() resource.Resource { return &volumeAttachmentResource{} }

type volumeAttachmentModel struct {
	ID         types.String   `tfsdk:"id"`
	VolumeID   types.String   `tfsdk:"volume_id"`
	VMID       types.String   `tfsdk:"vm_id"`
	DeviceName types.String   `tfsdk:"device_name"`
	BootOrder  types.Int64    `tfsdk:"boot_order"`
	ReadOnly   types.Bool     `tfsdk:"read_only"`
	Timeouts   timeouts.Value `tfsdk:"timeouts"`
}

func (r *volumeAttachmentResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "strato_volume_attachment"
}

func (r *volumeAttachmentResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attachmentID := idAttribute("volume")
	attachmentID.MarkdownDescription = "ID of the attachment, which is the volume's, because a volume has one VM at most."
	resp.Schema = schema.Schema{
		MarkdownDescription: "Attaches a volume to a VM. Both have to be in the same project and environment, and the VM has to use QEMU. " +
			"Every change detaches the volume and attaches it again, so unmount it in the guest first.",
		Attributes: map[string]schema.Attribute{
			"id":        attachmentID,
			"volume_id": fixedID("Volume to attach."),
			"vm_id":     fixedID("VM to attach it to."),
			"device_name": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Name for the device on the host, such as `disk1`. Defaults to the next free one. The guest may call it something else.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown(), replaceIfChanged(sameText)},
			},
			"boot_order": schema.Int64Attribute{
				Optional: true, MarkdownDescription: "Position in the VM's boot order. Leave it out for a disk that the VM doesn't boot from.",
				Validators:    []validator.Int64{int64validator.AtLeast(0)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"read_only": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Whether the guest can only read. Defaults to `false`.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"timeouts": timeouts.Attributes(ctx, timeouts.Opts{
				Create: true, Delete: true,
				CreateDescription: "How long to wait for the volume to be attached. Defaults to `20m`.",
				DeleteDescription: "How long to wait for the volume to be detached. Defaults to `20m`.",
			}),
		},
	}
}

func (m *volumeAttachmentModel) set(v *client.Volume) {
	m.ID = types.StringValue(v.ID)
	m.VolumeID = id(m.VolumeID, v.ID)
	m.VMID = id(m.VMID, v.VMID)
	m.DeviceName = text(m.DeviceName, v.DeviceName, sameText)
	m.BootOrder = int64Value(v.BootOrder, 1)
	m.ReadOnly = types.BoolValue(v.ReadOnly)
}

func (r *volumeAttachmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan volumeAttachmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	timeout, diags := plan.Timeouts.Create(ctx, hostTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	volumeID := plan.VolumeID.ValueString()
	operation, err := r.client.AttachVolume(ctx, volumeID, client.AttachVolume{
		VMID:       plan.VMID.ValueString(),
		DeviceName: plan.DeviceName.ValueString(),
		BootOrder:  intPointer(plan.BootOrder, 1),
		ReadOnly:   boolPointer(plan.ReadOnly),
	})
	if err != nil {
		addError(&resp.Diagnostics, "Attaching the volume", err)
		return
	}
	// From here on the volume belongs to the VM, so a failure must leave the
	// attachment in the state.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), volumeID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("volume_id"), volumeID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vm_id"), plan.VMID)...)
	if err := r.client.Wait(ctx, operation); err != nil {
		addError(&resp.Diagnostics, "Attaching the volume", err)
		return
	}
	volume, err := r.client.GetVolume(ctx, volumeID)
	if err != nil {
		addError(&resp.Diagnostics, "Reading the volume", err)
		return
	}
	if !sameID(volume.VMID, plan.VMID.ValueString()) {
		addError(&resp.Diagnostics, "Attaching the volume", fmt.Errorf("something else detached volume %s in the meantime", volumeID))
		return
	}
	plan.set(volume)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *volumeAttachmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state volumeAttachmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	volume, err := r.client.GetVolume(ctx, state.ID.ValueString())
	if gone(ctx, err, "Reading the volume", &resp.State, &resp.Diagnostics) {
		return
	}
	// On another VM it is another attachment. After an import, any VM is right.
	if volume.VMID == "" || (!state.VMID.IsNull() && !sameID(volume.VMID, state.VMID.ValueString())) {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(volume)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update only has a new timeout to save.
func (r *volumeAttachmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan volumeAttachmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *volumeAttachmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state volumeAttachmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	timeout, diags := state.Timeouts.Delete(ctx, hostTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	volume, err := r.client.GetVolume(ctx, state.ID.ValueString())
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Detaching the volume", err)
		return
	}
	if !sameID(volume.VMID, state.VMID.ValueString()) {
		return
	}
	if err := r.client.DetachVolume(ctx, volume.ID); err != nil {
		addError(&resp.Diagnostics, "Detaching the volume", err)
	}
}
