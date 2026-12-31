package provider

import (
	"context"
	"fmt"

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

type floatingIPResource struct {
	base
	importByID
}

func newFloatingIPResource() resource.Resource { return &floatingIPResource{} }

type floatingIPModel struct {
	ID          types.String `tfsdk:"id"`
	ProjectID   types.String `tfsdk:"project_id"`
	PoolID      types.String `tfsdk:"pool_id"`
	Address     types.String `tfsdk:"address"`
	Labels      types.Map    `tfsdk:"labels"`
	Annotations types.Map    `tfsdk:"annotations"`
}

func (r *floatingIPResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "strato_floating_ip"
}

func (r *floatingIPResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An address from a pool, for reaching a VM or load balancer from outside. " +
			"Attach it with `strato_floating_ip_attachment`.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("floating IP"),
			"project_id": fixedID("Project that the address belongs to."),
			"pool_id":    fixedID("Pool to take the address from."),
			"address": schema.StringAttribute{
				Computed: true, MarkdownDescription: "The address.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"labels":      labelsAttribute(),
			"annotations": annotationsAttribute(),
		},
	}
}

func (m *floatingIPModel) set(f *client.FloatingIP) {
	m.ID = types.StringValue(f.ID)
	m.ProjectID = id(m.ProjectID, f.ProjectID)
	m.PoolID = id(m.PoolID, f.PoolID)
	m.Address = types.StringValue(f.Address)
	m.Labels = labelMap(f.Labels)
	m.Annotations = labelMap(f.Annotations)
}

func (r *floatingIPResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan floatingIPModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	in := client.CreateFloatingIP{
		PoolID:      plan.PoolID.ValueString(),
		ProjectID:   plan.ProjectID.ValueString(),
		Labels:      labelsFrom(ctx, plan.Labels, &resp.Diagnostics),
		Annotations: labelsFrom(ctx, plan.Annotations, &resp.Diagnostics),
	}
	if resp.Diagnostics.HasError() {
		return
	}
	address, err := r.client.CreateFloatingIP(ctx, in)
	if err != nil {
		addError(&resp.Diagnostics, "Allocating the floating IP", err)
		return
	}
	plan.set(address)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *floatingIPResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state floatingIPModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	address, err := r.client.GetFloatingIP(ctx, state.ID.ValueString())
	if gone(ctx, err, "Reading the floating IP", &resp.State, &resp.Diagnostics) {
		return
	}
	state.set(address)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *floatingIPResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state floatingIPModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	in := client.UpdateFloatingIP{
		Labels:      changedLabels(ctx, plan.Labels, state.Labels, &resp.Diagnostics),
		Annotations: changedLabels(ctx, plan.Annotations, state.Annotations, &resp.Diagnostics),
	}
	if resp.Diagnostics.HasError() {
		return
	}
	address, err := r.client.UpdateFloatingIP(ctx, state.ID.ValueString(), in)
	if err != nil {
		addError(&resp.Diagnostics, "Updating the floating IP", err)
		return
	}
	plan.set(address)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *floatingIPResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state floatingIPModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteFloatingIP(ctx, state.ID.ValueString()); err != nil {
		addError(&resp.Diagnostics, "Releasing the floating IP", err)
	}
}

// The attachment

type floatingIPAttachmentResource struct {
	base
	importByID
}

func newFloatingIPAttachmentResource() resource.Resource { return &floatingIPAttachmentResource{} }

type floatingIPAttachmentModel struct {
	ID             types.String `tfsdk:"id"`
	FloatingIPID   types.String `tfsdk:"floating_ip_id"`
	VMID           types.String `tfsdk:"vm_id"`
	InterfaceID    types.String `tfsdk:"interface_id"`
	LoadBalancerID types.String `tfsdk:"load_balancer_id"`
}

func (r *floatingIPAttachmentResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "strato_floating_ip_attachment"
}

func (r *floatingIPAttachmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attachmentID := idAttribute("floating IP")
	attachmentID.MarkdownDescription = "ID of the attachment, which is the floating IP's."
	resp.Schema = schema.Schema{
		MarkdownDescription: "Points a floating IP at a VM or a load balancer. The target's network needs `external_access`. " +
			"Every change replaces the attachment.",
		Attributes: map[string]schema.Attribute{
			"id":             attachmentID,
			"floating_ip_id": fixedID("Floating IP to attach."),
			"vm_id": schema.StringAttribute{
				Optional: true, MarkdownDescription: "VM that gets the traffic. Set either this or `load_balancer_id`.",
				Validators: append([]validator.String{
					stringvalidator.ExactlyOneOf(path.MatchRoot("vm_id"), path.MatchRoot("load_balancer_id")),
				}, isUUID...),
				PlanModifiers: []planmodifier.String{replaceIfChanged(sameID)},
			},
			"interface_id": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Network interface of the VM that gets it. Defaults to the VM's first.",
				Validators:          append([]validator.String{stringvalidator.AlsoRequires(path.MatchRoot("vm_id"))}, isUUID...),
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown(), replaceIfChanged(sameID)},
			},
			"load_balancer_id": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Load balancer that gets the traffic.",
				Validators: isUUID, PlanModifiers: []planmodifier.String{replaceIfChanged(sameID)},
			},
		},
	}
}

func (m *floatingIPAttachmentModel) set(f *client.FloatingIP) {
	m.ID = types.StringValue(f.ID)
	m.FloatingIPID = id(m.FloatingIPID, f.ID)
	m.LoadBalancerID = id(m.LoadBalancerID, f.LoadBalancerID)
	m.VMID = id(m.VMID, f.VMID)
	m.InterfaceID = id(m.InterfaceID, f.InterfaceID)
}

// matches reports whether f is still attached to what m says.
func (m *floatingIPAttachmentModel) matches(f *client.FloatingIP) bool {
	switch {
	case !m.LoadBalancerID.IsNull():
		return sameID(m.LoadBalancerID.ValueString(), f.LoadBalancerID)
	case !m.VMID.IsNull():
		return sameID(m.VMID.ValueString(), f.VMID)
	default:
		// After an import, any target is right.
		return f.VMID != "" || f.LoadBalancerID != ""
	}
}

func (r *floatingIPAttachmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan floatingIPAttachmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	addressID := plan.FloatingIPID.ValueString()
	current, err := r.client.GetFloatingIP(ctx, addressID)
	if err != nil {
		addError(&resp.Diagnostics, "Attaching the floating IP", err)
		return
	}
	if (current.VMID != "" || current.LoadBalancerID != "") && !plan.matches(current) {
		addError(&resp.Diagnostics, "Attaching the floating IP",
			fmt.Errorf("%s is attached to something else already. Detach it there first", current.Address))
		return
	}
	address, err := r.client.AttachFloatingIP(ctx, addressID, client.AttachFloatingIP{
		VMID:           plan.VMID.ValueString(),
		InterfaceID:    plan.InterfaceID.ValueString(),
		LoadBalancerID: plan.LoadBalancerID.ValueString(),
	})
	if err != nil {
		addError(&resp.Diagnostics, "Attaching the floating IP", err)
		return
	}
	plan.set(address)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *floatingIPAttachmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state floatingIPAttachmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	address, err := r.client.GetFloatingIP(ctx, state.ID.ValueString())
	if gone(ctx, err, "Reading the floating IP", &resp.State, &resp.Diagnostics) {
		return
	}
	if !state.matches(address) {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(address)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update never runs, because every attribute replaces the attachment.
func (r *floatingIPAttachmentResource) Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse) {
}

func (r *floatingIPAttachmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state floatingIPAttachmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	address, err := r.client.GetFloatingIP(ctx, state.ID.ValueString())
	if client.IsNotFound(err) {
		return
	}
	if err == nil && state.matches(address) {
		err = r.client.DetachFloatingIP(ctx, state.ID.ValueString())
	}
	if err != nil {
		addError(&resp.Diagnostics, "Detaching the floating IP", err)
	}
}
