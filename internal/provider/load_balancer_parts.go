package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stratocloud/terraform-provider-strato/internal/client"
)

// The listener

type loadBalancerListenerResource struct{ base }

func newLoadBalancerListenerResource() resource.Resource { return &loadBalancerListenerResource{} }

type loadBalancerListenerModel struct {
	ID             types.String `tfsdk:"id"`
	LoadBalancerID types.String `tfsdk:"load_balancer_id"`
	Port           types.Int64  `tfsdk:"port"`
	BackendPort    types.Int64  `tfsdk:"backend_port"`
}

func (r *loadBalancerListenerResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "strato_load_balancer_listener"
}

func (r *loadBalancerListenerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	port := func(description string) schema.Int64Attribute {
		return schema.Int64Attribute{
			Required: true, MarkdownDescription: description,
			Validators: []validator.Int64{int64validator.Between(1, 65535)},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A port that a load balancer listens on.",
		Attributes: map[string]schema.Attribute{
			"id":               idAttribute("listener"),
			"load_balancer_id": fixedID("Load balancer that the listener belongs to."),
			"port":             port("Port of the load balancer."),
			"backend_port":     port("Port of the backends that gets the traffic."),
		},
	}
}

func (m *loadBalancerListenerModel) set(l *client.Listener) {
	m.ID = types.StringValue(l.ID)
	m.Port = types.Int64Value(l.Port)
	m.BackendPort = types.Int64Value(l.BackendPort)
}

func (m *loadBalancerListenerModel) ports() client.ListenerPorts {
	return client.ListenerPorts{Port: m.Port.ValueInt64(), BackendPort: m.BackendPort.ValueInt64()}
}

func (r *loadBalancerListenerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan loadBalancerListenerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	listener, err := r.client.CreateListener(ctx, plan.LoadBalancerID.ValueString(), plan.ports())
	if err != nil {
		addError(&resp.Diagnostics, "Creating the listener", err)
		return
	}
	plan.set(listener)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *loadBalancerListenerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state loadBalancerListenerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	lb, err := r.client.GetLoadBalancer(ctx, state.LoadBalancerID.ValueString())
	if gone(ctx, err, "Reading the listener", &resp.State, &resp.Diagnostics) {
		return
	}
	for i := range lb.Listeners {
		if sameID(lb.Listeners[i].ID, state.ID.ValueString()) {
			state.set(&lb.Listeners[i])
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *loadBalancerListenerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan loadBalancerListenerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	listener, err := r.client.UpdateListener(ctx, plan.LoadBalancerID.ValueString(), plan.ID.ValueString(), plan.ports())
	if err != nil {
		addError(&resp.Diagnostics, "Updating the listener", err)
		return
	}
	plan.set(listener)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *loadBalancerListenerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state loadBalancerListenerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteListener(ctx, state.LoadBalancerID.ValueString(), state.ID.ValueString()); err != nil {
		addError(&resp.Diagnostics, "Deleting the listener", err)
	}
}

func (r *loadBalancerListenerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importByTwoIDs(ctx, "load_balancer_id", req, resp)
}

// The backend

type loadBalancerBackendResource struct{ base }

func newLoadBalancerBackendResource() resource.Resource { return &loadBalancerBackendResource{} }

type loadBalancerBackendModel struct {
	ID             types.String `tfsdk:"id"`
	LoadBalancerID types.String `tfsdk:"load_balancer_id"`
	VMID           types.String `tfsdk:"vm_id"`
	NICIndex       types.Int64  `tfsdk:"nic_index"`
	IPAddress      types.String `tfsdk:"ip_address"`
}

func (r *loadBalancerBackendResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "strato_load_balancer_backend"
}

func (r *loadBalancerBackendResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A target of a load balancer: a VM, or an address. Every change replaces it.",
		Attributes: map[string]schema.Attribute{
			"id":               idAttribute("backend"),
			"load_balancer_id": fixedID("Load balancer that the backend belongs to."),
			"vm_id": schema.StringAttribute{
				Optional: true, MarkdownDescription: "VM that gets traffic. Set either this or `ip_address`.",
				Validators: append([]validator.String{
					stringvalidator.ExactlyOneOf(path.MatchRoot("vm_id"), path.MatchRoot("ip_address")),
				}, isUUID...),
				PlanModifiers: []planmodifier.String{replaceIfChanged(sameID)},
			},
			"nic_index": schema.Int64Attribute{
				Optional: true, MarkdownDescription: "Which of the VM's network interfaces gets it, counted from 0. Defaults to the first.",
				Validators:    []validator.Int64{int64validator.Between(0, 7), int64validator.AlsoRequires(path.MatchRoot("vm_id"))},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"ip_address": schema.StringAttribute{
				Optional: true, MarkdownDescription: "IPv4 address that gets traffic.",
				Validators: isIPv4, PlanModifiers: []planmodifier.String{replaceIfChanged(sameAddress)},
			},
		},
	}
}

func (m *loadBalancerBackendModel) set(b *client.Backend) {
	m.ID = types.StringValue(b.ID)
	if b.VMID == "" {
		m.VMID, m.NICIndex = types.StringNull(), types.Int64Null()
		m.IPAddress = text(m.IPAddress, b.IPAddress, sameAddress)
		return
	}
	// Strato also says which address the VM has. That isn't what was asked for.
	m.VMID, m.IPAddress = id(m.VMID, b.VMID), types.StringNull()
	if b.NICIndex != nil && (*b.NICIndex != 0 || !m.NICIndex.IsNull()) {
		m.NICIndex = types.Int64Value(*b.NICIndex)
	}
}

func (r *loadBalancerBackendResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan loadBalancerBackendModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in := client.CreateBackend{
		VMID:      plan.VMID.ValueString(),
		NICIndex:  intPointer(plan.NICIndex, 1),
		IPAddress: plan.IPAddress.ValueString(),
	}
	if in.VMID != "" && in.NICIndex == nil {
		in.NICIndex = new(int64)
	}
	backend, err := r.client.CreateBackend(ctx, plan.LoadBalancerID.ValueString(), in)
	if err != nil {
		addError(&resp.Diagnostics, "Creating the backend", err)
		return
	}
	plan.set(backend)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *loadBalancerBackendResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state loadBalancerBackendModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	lb, err := r.client.GetLoadBalancer(ctx, state.LoadBalancerID.ValueString())
	if gone(ctx, err, "Reading the backend", &resp.State, &resp.Diagnostics) {
		return
	}
	for i := range lb.Backends {
		if sameID(lb.Backends[i].ID, state.ID.ValueString()) {
			state.set(&lb.Backends[i])
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

// Update never runs, because every attribute replaces the backend.
func (r *loadBalancerBackendResource) Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse) {
}

func (r *loadBalancerBackendResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state loadBalancerBackendModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteBackend(ctx, state.LoadBalancerID.ValueString(), state.ID.ValueString()); err != nil {
		addError(&resp.Diagnostics, "Deleting the backend", err)
	}
}

func (r *loadBalancerBackendResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importByTwoIDs(ctx, "load_balancer_id", req, resp)
}
