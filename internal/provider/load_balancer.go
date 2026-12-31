package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/stratocloud/terraform-provider-strato/internal/client"
)

type loadBalancerResource struct {
	base
	importByID
}

func newLoadBalancerResource() resource.Resource { return &loadBalancerResource{} }

type loadBalancerModel struct {
	ID          types.String `tfsdk:"id"`
	ProjectID   types.String `tfsdk:"project_id"`
	NetworkID   types.String `tfsdk:"network_id"`
	Name        types.String `tfsdk:"name"`
	Protocol    types.String `tfsdk:"protocol"`
	VIP         types.String `tfsdk:"vip"`
	HealthCheck types.Object `tfsdk:"health_check"`
	Labels      types.Map    `tfsdk:"labels"`
	Annotations types.Map    `tfsdk:"annotations"`
}

type healthCheckModel struct {
	Enabled          types.Bool  `tfsdk:"enabled"`
	IntervalSeconds  types.Int64 `tfsdk:"interval_seconds"`
	TimeoutSeconds   types.Int64 `tfsdk:"timeout_seconds"`
	SuccessThreshold types.Int64 `tfsdk:"success_threshold"`
	FailureThreshold types.Int64 `tfsdk:"failure_threshold"`
}

var healthCheckTypes = map[string]attr.Type{
	"enabled":           types.BoolType,
	"interval_seconds":  types.Int64Type,
	"timeout_seconds":   types.Int64Type,
	"success_threshold": types.Int64Type,
	"failure_threshold": types.Int64Type,
}

var defaultHealthCheck = client.HealthCheck{IntervalSeconds: 5, TimeoutSeconds: 2, SuccessThreshold: 1, FailureThreshold: 3}

func healthCheckValue(h client.HealthCheck) types.Object {
	return types.ObjectValueMust(healthCheckTypes, map[string]attr.Value{
		"enabled":           types.BoolValue(h.Enabled),
		"interval_seconds":  types.Int64Value(h.IntervalSeconds),
		"timeout_seconds":   types.Int64Value(h.TimeoutSeconds),
		"success_threshold": types.Int64Value(h.SuccessThreshold),
		"failure_threshold": types.Int64Value(h.FailureThreshold),
	})
}

func (r *loadBalancerResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "strato_load_balancer"
}

func (r *loadBalancerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	number := func(value int64, description string) schema.Int64Attribute {
		return schema.Int64Attribute{
			Optional: true, Computed: true, Default: int64default.StaticInt64(value), MarkdownDescription: description,
			Validators: []validator.Int64{int64validator.AtLeast(1)},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A TCP or UDP load balancer with an address in a network that has IPv4. Give it ports with " +
			"`strato_load_balancer_listener` and targets with `strato_load_balancer_backend`.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("load balancer"),
			"network_id": fixedID("Network that the load balancer's address is in."),
			"project_id": fixedID("Project that the load balancer belongs to, which has to be the network's."),
			"name":       nameAttribute(),
			"protocol": schema.StringAttribute{
				Required: true, MarkdownDescription: "`tcp` or `udp`.",
				Validators: []validator.String{stringvalidator.OneOf("tcp", "udp")},
			},
			"vip": schema.StringAttribute{
				Computed: true, MarkdownDescription: "Address of the load balancer.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"health_check": schema.SingleNestedAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "How to find out which backends work. Off unless `enabled` is `true`.",
				Default:             objectdefault.StaticValue(healthCheckValue(defaultHealthCheck)),
				Attributes: map[string]schema.Attribute{
					"enabled": schema.BoolAttribute{
						Optional: true, Computed: true, Default: booldefault.StaticBool(false),
						MarkdownDescription: "Whether to check. Defaults to `false`.",
					},
					"interval_seconds":  number(defaultHealthCheck.IntervalSeconds, "Time between two checks. Defaults to `5`."),
					"timeout_seconds":   number(defaultHealthCheck.TimeoutSeconds, "How long a backend may take to answer. Defaults to `2`."),
					"success_threshold": number(defaultHealthCheck.SuccessThreshold, "Good checks until a backend gets traffic again. Defaults to `1`."),
					"failure_threshold": number(defaultHealthCheck.FailureThreshold, "Failed checks until a backend gets no more traffic. Defaults to `3`."),
				},
			},
			"labels":      labelsAttribute(),
			"annotations": annotationsAttribute(),
		},
	}
}

func (m *loadBalancerModel) set(lb *client.LoadBalancer) {
	m.ID = types.StringValue(lb.ID)
	m.ProjectID = id(m.ProjectID, lb.ProjectID)
	m.NetworkID = id(m.NetworkID, lb.LogicalNetworkID)
	m.Name = types.StringValue(lb.Name)
	m.Protocol = types.StringValue(lb.Protocol)
	m.VIP = types.StringValue(lb.VIP)
	m.HealthCheck = healthCheckValue(lb.HealthCheck)
	m.Labels = labelMap(lb.Labels)
	m.Annotations = labelMap(lb.Annotations)
}

func (m *loadBalancerModel) healthCheck(ctx context.Context, diags *diag.Diagnostics) *client.HealthCheck {
	var h healthCheckModel
	diags.Append(m.HealthCheck.As(ctx, &h, basetypes.ObjectAsOptions{})...)
	return &client.HealthCheck{
		Enabled:          h.Enabled.ValueBool(),
		IntervalSeconds:  h.IntervalSeconds.ValueInt64(),
		TimeoutSeconds:   h.TimeoutSeconds.ValueInt64(),
		SuccessThreshold: h.SuccessThreshold.ValueInt64(),
		FailureThreshold: h.FailureThreshold.ValueInt64(),
	}
}

func (r *loadBalancerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan loadBalancerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in := client.CreateLoadBalancer{
		Name:             plan.Name.ValueString(),
		ProjectID:        plan.ProjectID.ValueString(),
		LogicalNetworkID: plan.NetworkID.ValueString(),
		Protocol:         plan.Protocol.ValueString(),
		HealthCheck:      plan.healthCheck(ctx, &resp.Diagnostics),
		Labels:           labelsFrom(ctx, plan.Labels, &resp.Diagnostics),
		Annotations:      labelsFrom(ctx, plan.Annotations, &resp.Diagnostics),
	}
	if resp.Diagnostics.HasError() {
		return
	}
	lb, err := r.client.CreateLoadBalancer(ctx, in)
	if err != nil {
		addError(&resp.Diagnostics, "Creating the load balancer", err)
		return
	}
	plan.set(lb)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *loadBalancerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state loadBalancerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	lb, err := r.client.GetLoadBalancer(ctx, state.ID.ValueString())
	if gone(ctx, err, "Reading the load balancer", &resp.State, &resp.Diagnostics) {
		return
	}
	state.set(lb)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *loadBalancerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state loadBalancerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in := client.UpdateLoadBalancer{
		Name:        changedString(plan.Name, state.Name),
		Protocol:    changedString(plan.Protocol, state.Protocol),
		Labels:      changedLabels(ctx, plan.Labels, state.Labels, &resp.Diagnostics),
		Annotations: changedLabels(ctx, plan.Annotations, state.Annotations, &resp.Diagnostics),
	}
	if !plan.HealthCheck.Equal(state.HealthCheck) {
		in.HealthCheck = plan.healthCheck(ctx, &resp.Diagnostics)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	lb, err := r.client.UpdateLoadBalancer(ctx, state.ID.ValueString(), in)
	if err != nil {
		addError(&resp.Diagnostics, "Updating the load balancer", err)
		return
	}
	plan.set(lb)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *loadBalancerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state loadBalancerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteLoadBalancer(ctx, state.ID.ValueString()); err != nil {
		addError(&resp.Diagnostics, "Deleting the load balancer", err)
	}
}
