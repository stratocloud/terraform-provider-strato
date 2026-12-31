package provider

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stratocloud/terraform-provider-strato/internal/client"
)

type vmResource struct{ base }

func newVMResource() resource.Resource { return &vmResource{} }

type vmModel struct {
	ID                     types.String   `tfsdk:"id"`
	ProjectID              types.String   `tfsdk:"project_id"`
	ImageID                types.String   `tfsdk:"image_id"`
	Name                   types.String   `tfsdk:"name"`
	Description            types.String   `tfsdk:"description"`
	Hostname               types.String   `tfsdk:"hostname"`
	Environment            types.String   `tfsdk:"environment"`
	Running                types.Bool     `tfsdk:"running"`
	AllowStoppingForUpdate types.Bool     `tfsdk:"allow_stopping_for_update"`
	CPU                    types.Int64    `tfsdk:"cpu"`
	MaxCPU                 types.Int64    `tfsdk:"max_cpu"`
	CPUType                types.String   `tfsdk:"cpu_type"`
	MemoryMiB              types.Int64    `tfsdk:"memory_mib"`
	MaxMemoryMiB           types.Int64    `tfsdk:"max_memory_mib"`
	DiskGiB                types.Int64    `tfsdk:"disk_gib"`
	DiskBytes              types.Int64    `tfsdk:"disk_bytes"`
	PoolID                 types.String   `tfsdk:"pool_id"`
	BlockMode              types.String   `tfsdk:"block_mode"`
	NetworkInterfaces      types.List     `tfsdk:"network_interfaces"`
	SSHPublicKey           types.String   `tfsdk:"ssh_public_key"`
	UserData               types.String   `tfsdk:"user_data"`
	Cmdline                types.String   `tfsdk:"cmdline"`
	HypervisorType         types.String   `tfsdk:"hypervisor_type"`
	SecureBoot             types.Bool     `tfsdk:"secure_boot"`
	TPM                    types.Bool     `tfsdk:"tpm"`
	GraphicsConsole        types.Bool     `tfsdk:"graphics_console"`
	GuestAgentEnabled      types.Bool     `tfsdk:"guest_agent_enabled"`
	GuestIdentityEnabled   types.Bool     `tfsdk:"guest_identity_enabled"`
	MetadataEnabled        types.Bool     `tfsdk:"metadata_enabled"`
	MetadataSource         types.String   `tfsdk:"metadata_source"`
	SpiffeID               types.String   `tfsdk:"spiffe_id"`
	Labels                 types.Map      `tfsdk:"labels"`
	Annotations            types.Map      `tfsdk:"annotations"`
	Timeouts               timeouts.Value `tfsdk:"timeouts"`
}

type vmInterfaceModel struct {
	ID               types.String `tfsdk:"id"`
	NetworkID        types.String `tfsdk:"network_id"`
	SecurityGroupIDs types.Set    `tfsdk:"security_group_ids"`
	MTU              types.Int64  `tfsdk:"mtu"`
	MACAddress       types.String `tfsdk:"mac_address"`
	IPv4Address      types.String `tfsdk:"ipv4_address"`
	IPv6Address      types.String `tfsdk:"ipv6_address"`
}

var vmInterfaceType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"id":                 types.StringType,
	"network_id":         types.StringType,
	"security_group_ids": types.SetType{ElemType: types.StringType},
	"mtu":                types.Int64Type,
	"mac_address":        types.StringType,
	"ipv4_address":       types.StringType,
	"ipv6_address":       types.StringType,
}}

func (r *vmResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "strato_vm"
}

func (r *vmResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	fixedText := func(description string, checks ...validator.String) schema.StringAttribute {
		return schema.StringAttribute{
			Optional: true, Computed: true, MarkdownDescription: description + " Changing it replaces the VM.", Validators: checks,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), replaceIfChanged(sameText)},
		}
	}
	unread := func(description string, checks ...validator.String) schema.StringAttribute {
		return schema.StringAttribute{
			Optional: true, MarkdownDescription: description + " Changing it replaces the VM.",
			Validators:    append(checks, isNotEmpty...),
			PlanModifiers: []planmodifier.String{replaceIfChangedUnread()},
		}
	}
	fixedToggle := func(description string) schema.BoolAttribute {
		return schema.BoolAttribute{
			Optional: true, Computed: true, Default: booldefault.StaticBool(false),
			MarkdownDescription: description + " Defaults to `false`. Changing it replaces the VM.",
			PlanModifiers:       []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
		}
	}
	nicText := func(description string) schema.StringAttribute {
		return schema.StringAttribute{
			Computed: true, MarkdownDescription: description,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
		}
	}
	positive := []validator.Int64{int64validator.AtLeast(1)}
	ceiling := func(description string) schema.Int64Attribute {
		return schema.Int64Attribute{
			Optional: true, Computed: true, MarkdownDescription: description, Validators: positive,
			PlanModifiers: []planmodifier.Int64{
				int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplaceIfConfigured(),
			},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A virtual machine. Creating it places it on a host and starts it.\n\n" +
			"Changes of the image, the disk, the networks or what the VM first boots with replace the VM, and its disk with it. " +
			"Keep data that has to outlive the VM on a `strato_volume`.",
		Attributes: map[string]schema.Attribute{
			"id":          idAttribute("VM"),
			"project_id":  fixedID("Project that the VM belongs to."),
			"image_id":    fixedID("Image that the VM's disk is made from."),
			"name":        nameAttribute(),
			"description": descriptionAttribute(),
			"hostname": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Name of the VM in DNS. Defaults to one made from `name`. Changing `name` later doesn't change it.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown(), keepSpelling(sameID)},
			},
			"environment": environmentAttribute(),
			"running": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Whether the VM runs. Terraform starts or stops it to match. Defaults to `true`.",
			},
			"allow_stopping_for_update": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Whether Terraform may stop and start a running VM for a change that needs it: fewer vCPUs, " +
					"more vCPUs than `max_cpu`, more memory than `max_memory_mib`, or another `cpu_type`. Defaults to `false`, " +
					"and such a plan then fails.",
			},
			"cpu": schema.Int64Attribute{
				Optional: true, Computed: true, Validators: positive, PlanModifiers: keptInt(),
				MarkdownDescription: "Number of vCPUs. Defaults to the image's. It can grow up to `max_cpu` while the VM runs.",
			},
			"max_cpu": ceiling("Most vCPUs that the VM can get while it runs. Defaults to `cpu`. Setting another value replaces the VM."),
			"cpu_type": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "CPU that the guest sees, such as `x86-64-v3` or `host`. Defaults to the deployment's choice.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"memory_mib": schema.Int64Attribute{
				Optional: true, Computed: true, Validators: positive, PlanModifiers: keptInt(),
				MarkdownDescription: "Memory in MiB. Defaults to the image's. It can grow up to `max_memory_mib` while the VM runs.",
			},
			"max_memory_mib": ceiling("Most memory in MiB that the VM can get while it runs. Defaults to `memory_mib`. " +
				"Setting another value replaces the VM."),
			"disk_gib": schema.Int64Attribute{
				Optional: true, Validators: positive,
				MarkdownDescription: "Smallest size of the disk in GiB. The disk is larger if the image is. Defaults to the image's. " +
					"Asking for more than the disk has replaces the VM.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplaceIf(diskTooSmall,
					"Replaces the VM if its disk is smaller.", "Replaces the VM if its disk is smaller.")},
			},
			"disk_bytes": schema.Int64Attribute{
				Computed: true, MarkdownDescription: "Actual size of the disk.", PlanModifiers: keptInt(),
			},
			"pool_id": unread("Storage pool for the disk. Defaults to the host's own disks.", isUUID...),
			"block_mode": unread("How the host caches the disk: `conservative`, `direct` or `cachedShared`.",
				stringvalidator.OneOf("conservative", "direct", "cachedShared")),
			"network_interfaces": schema.ListNestedAttribute{
				Required: true,
				MarkdownDescription: "Network interfaces, in the order that the guest sees them. Up to 8. " +
					"Adding, removing or reordering them replaces the VM. Their security groups can change in place.",
				Validators: []validator.List{listvalidator.SizeBetween(1, 8)},
				PlanModifiers: []planmodifier.List{listplanmodifier.RequiresReplaceIf(
					func(_ context.Context, req planmodifier.ListRequest, resp *listplanmodifier.RequiresReplaceIfFuncResponse) {
						resp.RequiresReplace = req.PlanValue.IsUnknown() || len(req.PlanValue.Elements()) != len(req.StateValue.Elements())
					}, "Another number of interfaces replaces the VM.", "Another number of interfaces replaces the VM.")},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"network_id": schema.StringAttribute{
						Required: true, MarkdownDescription: "Network to connect to. It has to be in the VM's project.",
						Validators: isUUID, PlanModifiers: []planmodifier.String{replaceIfChanged(sameID)},
					},
					"security_group_ids": schema.SetAttribute{
						Optional: true, Computed: true, ElementType: types.StringType,
						MarkdownDescription: "Security groups of the interface, up to 5. Defaults to the project's default group.",
						Validators: []validator.Set{
							setvalidator.SizeBetween(1, maxSecurityGroups), setvalidator.ValueStringsAre(isUUID...),
						},
						PlanModifiers: []planmodifier.Set{setplanmodifier.UseNonNullStateForUnknown()},
					},
					"mtu": schema.Int64Attribute{
						Optional: true, MarkdownDescription: "MTU. Defaults to the network's. Changing it replaces the VM.",
						Validators: positive, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
					},
					"id":           nicText("ID of the interface."),
					"mac_address":  nicText("MAC address."),
					"ipv4_address": nicText("IPv4 address, if the network has IPv4."),
					"ipv6_address": nicText("IPv6 address, if the network has IPv6."),
				}},
			},
			"ssh_public_key": unread("SSH public key that cloud-init installs for the image's default user."),
			"user_data": unread("cloud-init user data, up to 64 KiB. It is kept in Terraform's state as it is, " +
				"so don't put secrets in it."),
			"cmdline": unread("Kernel command line. Only for Firecracker VMs."),
			"hypervisor_type": fixedText("`qemu`, `firecracker` or `apple_virtualization`. Defaults to what fits the image.",
				stringvalidator.OneOf("qemu", "firecracker", "apple_virtualization")),
			"secure_boot":            fixedToggle("Whether the VM boots with UEFI Secure Boot. Only for QEMU."),
			"tpm":                    fixedToggle("Whether the VM has an emulated TPM 2.0. Only for QEMU."),
			"graphics_console":       fixedToggle("Whether the VM has a display that the web UI can show. Only for QEMU."),
			"guest_agent_enabled":    fixedToggle("Whether cloud-init installs the daemon that runs commands from Strato in the VM."),
			"guest_identity_enabled": fixedToggle("Whether cloud-init installs the daemon that gives programs in the VM its SPIFFE certificate."),
			"metadata_enabled": schema.BoolAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Whether the instance metadata service answers the VM. Defaults to `true` where the hypervisor has it.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"metadata_source": fixedText("Where cloud-init reads its configuration: `iso` or `imds`.", stringvalidator.OneOf("iso", "imds")),
			"spiffe_id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "SPIFFE ID of the VM.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"labels":      labelsAttribute(),
			"annotations": annotationsAttribute(),
			"timeouts": timeouts.Attributes(ctx, timeouts.Opts{
				Create: true, Update: true, Delete: true,
				CreateDescription: "How long to wait for the VM to be created and started. Defaults to `20m`.",
				UpdateDescription: "How long to wait for a change. Defaults to `20m`.",
				DeleteDescription: "How long to wait for the VM to be deleted. Defaults to `20m`.",
			}),
		},
	}
}

const (
	maxSecurityGroups = 5
	hostTimeout       = 20 * time.Minute
)

func diskTooSmall(ctx context.Context, req planmodifier.Int64Request, resp *int64planmodifier.RequiresReplaceIfFuncResponse) {
	if req.PlanValue.IsNull() {
		return
	}
	var have types.Int64
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("disk_bytes"), &have)...)
	resp.RequiresReplace = req.PlanValue.IsUnknown() || req.PlanValue.ValueInt64()*gib > have.ValueInt64()
}

func (r *vmResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config vmModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	check := func(name string, value, ceiling types.Int64) {
		if !value.IsNull() && !value.IsUnknown() && !ceiling.IsNull() && !ceiling.IsUnknown() && value.ValueInt64() > ceiling.ValueInt64() {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Above the ceiling",
				fmt.Sprintf("%s is %d, but max_%s is %d.", name, value.ValueInt64(), name, ceiling.ValueInt64()))
		}
	}
	check("cpu", config.CPU, config.MaxCPU)
	check("memory_mib", config.MemoryMiB, config.MaxMemoryMiB)
}

// stoppedChange returns why a change can't be made while the VM runs, or "".
func stoppedChange(plan, state *vmModel) string {
	known := func(v types.Int64) bool { return !v.IsUnknown() && !v.IsNull() }
	switch {
	case known(plan.CPU) && plan.CPU.ValueInt64() < state.CPU.ValueInt64():
		return fmt.Sprintf("A running VM can't give up vCPUs (cpu goes from %d to %d).", state.CPU.ValueInt64(), plan.CPU.ValueInt64())
	case known(plan.CPU) && plan.CPU.ValueInt64() > state.MaxCPU.ValueInt64():
		return fmt.Sprintf("The VM was started with room for %d vCPUs, and cpu asks for %d.", state.MaxCPU.ValueInt64(), plan.CPU.ValueInt64())
	case known(plan.MemoryMiB) && plan.MemoryMiB.ValueInt64() > state.MaxMemoryMiB.ValueInt64():
		return fmt.Sprintf("The VM was started with room for %d MiB of memory, and memory_mib asks for %d.",
			state.MaxMemoryMiB.ValueInt64(), plan.MemoryMiB.ValueInt64())
	case !plan.CPUType.IsUnknown() && !plan.CPUType.Equal(state.CPUType):
		return "A running VM can't change its cpu_type."
	}
	return ""
}

func (r *vmResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || len(resp.RequiresReplace) > 0 {
		return
	}
	var config, plan, state vmModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Growing a stopped VM past a ceiling raises the ceiling.
	raise := func(name string, set, value, ceiling types.Int64) {
		if set.IsNull() && (value.IsUnknown() || value.ValueInt64() > ceiling.ValueInt64()) {
			resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(name), types.Int64Unknown())...)
		}
	}
	raise("max_cpu", config.MaxCPU, plan.CPU, state.MaxCPU)
	raise("max_memory_mib", config.MaxMemoryMiB, plan.MemoryMiB, state.MaxMemoryMiB)

	if reason := stoppedChange(&plan, &state); reason != "" && state.Running.ValueBool() && plan.Running.ValueBool() &&
		!plan.AllowStoppingForUpdate.IsUnknown() && !plan.AllowStoppingForUpdate.ValueBool() {
		resp.Diagnostics.AddError("This change needs a stopped VM",
			reason+" Set allow_stopping_for_update = true to let Terraform stop the VM, change it and start it again.")
	}
}

func isRunning(status string, prior types.Bool) types.Bool {
	switch status {
	case "Running", "Starting":
		return types.BoolValue(true)
	case "Unknown":
		// The host doesn't answer. That says nothing about the VM.
		if !prior.IsNull() && !prior.IsUnknown() {
			return prior
		}
	}
	return types.BoolValue(false)
}

func (m *vmModel) set(ctx context.Context, vm *client.VM, diags *diag.Diagnostics) {
	m.ID = types.StringValue(vm.ID)
	m.ProjectID = id(m.ProjectID, vm.ProjectID)
	m.ImageID = id(m.ImageID, vm.ImageID)
	m.Name = types.StringValue(vm.Name)
	m.Description = types.StringValue(vm.Description)
	m.Hostname = text(m.Hostname, vm.Hostname, sameID)
	m.Environment = text(m.Environment, vm.Environment, sameText)
	m.Running = isRunning(vm.Status, m.Running)
	if m.AllowStoppingForUpdate.IsNull() || m.AllowStoppingForUpdate.IsUnknown() {
		m.AllowStoppingForUpdate = types.BoolValue(false)
	}
	m.CPU = types.Int64Value(vm.CPU)
	m.MaxCPU = types.Int64Value(vm.MaxCPU)
	m.CPUType = text(m.CPUType, vm.CPUType, sameText)
	m.MemoryMiB = types.Int64Value(vm.Memory / mib)
	m.MaxMemoryMiB = types.Int64Value(vm.MaxMemory / mib)
	m.DiskBytes = types.Int64Value(vm.Disk)
	m.HypervisorType = text(m.HypervisorType, vm.HypervisorType, sameText)
	m.SecureBoot = types.BoolValue(vm.SecureBoot)
	m.TPM = types.BoolValue(vm.TPMEnabled)
	m.GraphicsConsole = types.BoolValue(vm.GraphicsConsole)
	m.GuestAgentEnabled = types.BoolValue(vm.GuestAgentEnabled)
	m.GuestIdentityEnabled = types.BoolValue(vm.GuestIdentityEnabled)
	m.MetadataEnabled = types.BoolValue(vm.MetadataEnabled)
	m.MetadataSource = text(m.MetadataSource, vm.MetadataSource, sameText)
	m.SpiffeID = text(m.SpiffeID, vm.SpiffeID, sameText)
	m.Labels = labelMap(vm.Labels)
	m.Annotations = labelMap(vm.Annotations)

	prior := m.interfaces(ctx, diags)
	nics := sortedInterfaces(vm)
	models := make([]vmInterfaceModel, len(nics))
	for i, nic := range nics {
		var old vmInterfaceModel
		if i < len(prior) {
			old = prior[i]
		}
		models[i] = vmInterfaceModel{
			ID:               types.StringValue(nic.ID),
			NetworkID:        id(old.NetworkID, nic.NetworkID),
			SecurityGroupIDs: stringSet(texts(stringsFrom(ctx, old.SecurityGroupIDs, diags), nic.SecurityGroupIDs, sameID)),
			MTU:              int64Value(nic.MTU, 1),
			MACAddress:       types.StringValue(nic.MACAddress),
		}
		for _, address := range nic.Addresses {
			switch address.Family {
			case "ipv4":
				models[i].IPv4Address = types.StringValue(address.Address)
			case "ipv6":
				models[i].IPv6Address = types.StringValue(address.Address)
			}
		}
	}
	list, d := types.ListValueFrom(ctx, vmInterfaceType, models)
	diags.Append(d...)
	m.NetworkInterfaces = list
}

func (m *vmModel) interfaces(ctx context.Context, diags *diag.Diagnostics) []vmInterfaceModel {
	var out []vmInterfaceModel
	if !m.NetworkInterfaces.IsNull() && !m.NetworkInterfaces.IsUnknown() {
		diags.Append(m.NetworkInterfaces.ElementsAs(ctx, &out, false)...)
	}
	return out
}

func sortedInterfaces(vm *client.VM) []client.NetworkInterface {
	nics := slices.Clone(vm.NetworkInterfaces)
	sort.SliceStable(nics, func(i, j int) bool { return nics[i].OrderIndex < nics[j].OrderIndex })
	return nics
}

func (r *vmResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	timeout, diags := plan.Timeouts.Create(ctx, hostTimeout)
	resp.Diagnostics.Append(diags...)
	in := client.CreateVM{
		Name:                 plan.Name.ValueString(),
		Hostname:             plan.Hostname.ValueString(),
		Description:          plan.Description.ValueString(),
		ImageID:              plan.ImageID.ValueString(),
		ProjectID:            plan.ProjectID.ValueString(),
		PoolID:               plan.PoolID.ValueString(),
		BlockMode:            plan.BlockMode.ValueString(),
		Environment:          plan.Environment.ValueString(),
		CPU:                  intPointer(plan.CPU, 1),
		Memory:               intPointer(plan.MemoryMiB, mib),
		Disk:                 intPointer(plan.DiskGiB, gib),
		MaxCPU:               intPointer(plan.MaxCPU, 1),
		MaxMemory:            intPointer(plan.MaxMemoryMiB, mib),
		Cmdline:              plan.Cmdline.ValueString(),
		SSHPublicKey:         plan.SSHPublicKey.ValueString(),
		UserData:             plan.UserData.ValueString(),
		HypervisorType:       plan.HypervisorType.ValueString(),
		SecureBoot:           boolPointer(plan.SecureBoot),
		TPM:                  boolPointer(plan.TPM),
		GuestAgentEnabled:    boolPointer(plan.GuestAgentEnabled),
		GuestIdentityEnabled: boolPointer(plan.GuestIdentityEnabled),
		CPUType:              plan.CPUType.ValueString(),
		GraphicsConsole:      boolPointer(plan.GraphicsConsole),
		MetadataEnabled:      boolPointer(plan.MetadataEnabled),
		MetadataSource:       plan.MetadataSource.ValueString(),
		Labels:               labelsFrom(ctx, plan.Labels, &resp.Diagnostics),
		Annotations:          labelsFrom(ctx, plan.Annotations, &resp.Diagnostics),
	}
	for _, nic := range plan.interfaces(ctx, &resp.Diagnostics) {
		in.NetworkInterfaces = append(in.NetworkInterfaces, client.CreateVMNetworkInterface{
			NetworkID:        nic.NetworkID.ValueString(),
			SecurityGroupIDs: stringsFrom(ctx, nic.SecurityGroupIDs, &resp.Diagnostics),
			MTU:              intPointer(nic.MTU, 1),
		})
	}
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	vmID, operation, err := r.client.CreateVM(ctx, in)
	if err != nil {
		addError(&resp.Diagnostics, "Creating the VM", err)
		return
	}
	// From here on the VM exists, so a failure must leave it in the state.
	// Terraform then replaces it on the next apply.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), vmID)...)
	if err := r.client.Wait(ctx, operation); err != nil {
		addError(&resp.Diagnostics, "Creating the VM", err)
		return
	}
	if plan.Running.ValueBool() {
		if err := r.client.VMAction(ctx, vmID, "start"); err != nil {
			addError(&resp.Diagnostics, "Starting the VM", err)
			return
		}
	}
	r.save(ctx, vmID, &plan, &resp.State, &resp.Diagnostics)
}

// save reads the VM after a change and writes it to the state.
func (r *vmResource) save(ctx context.Context, vmID string, plan *vmModel, state interface {
	Set(context.Context, any) diag.Diagnostics
}, diags *diag.Diagnostics) {
	vm, err := r.client.GetVM(ctx, vmID)
	if err != nil {
		addError(diags, "Reading the VM", err)
		return
	}
	// The operations say that the VM is as planned. Its status can lag behind.
	running := plan.Running
	plan.set(ctx, vm, diags)
	plan.Running = running
	diags.Append(state.Set(ctx, plan)...)
}

func (r *vmResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vmModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	vm, err := r.client.GetVM(ctx, state.ID.ValueString())
	if gone(ctx, err, "Reading the VM", &resp.State, &resp.Diagnostics) {
		return
	}
	state.set(ctx, vm, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vmResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state vmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	timeout, diags := plan.Timeouts.Update(ctx, hostTimeout)
	resp.Diagnostics.Append(diags...)
	in := client.UpdateVM{
		Name:            changedString(plan.Name, state.Name),
		Hostname:        changedString(plan.Hostname, state.Hostname),
		Description:     changedString(plan.Description, state.Description),
		CPU:             changedInt(plan.CPU, state.CPU, 1),
		Memory:          changedInt(plan.MemoryMiB, state.MemoryMiB, mib),
		CPUType:         changedString(plan.CPUType, state.CPUType),
		MetadataEnabled: changedBool(plan.MetadataEnabled, state.MetadataEnabled),
		Labels:          changedLabels(ctx, plan.Labels, state.Labels, &resp.Diagnostics),
		Annotations:     changedLabels(ctx, plan.Annotations, state.Annotations, &resp.Diagnostics),
	}
	nics := plan.interfaces(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := r.update(ctx, &plan, &state, in, nics, &resp.Diagnostics); err != nil {
		addError(&resp.Diagnostics, "Updating the VM", err)
		return
	}
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, importedKey, nil)...)
	r.save(ctx, state.ID.ValueString(), &plan, &resp.State, &resp.Diagnostics)
}

func (r *vmResource) update(
	ctx context.Context, plan, state *vmModel, in client.UpdateVM, nics []vmInterfaceModel, diags *diag.Diagnostics,
) error {
	vmID := state.ID.ValueString()
	vm, err := r.client.GetVM(ctx, vmID)
	if err != nil {
		return err
	}
	if err := r.updateSecurityGroups(ctx, vm, nics, diags); err != nil {
		return err
	}

	up := vm.Status == "Running" || vm.Status == "Starting"
	paused := vm.Status == "Paused"
	if (up || paused) && (!plan.Running.ValueBool() || stoppedChange(plan, state) != "") {
		if plan.Running.ValueBool() && !plan.AllowStoppingForUpdate.ValueBool() {
			return fmt.Errorf("%s allow_stopping_for_update is false", stoppedChange(plan, state))
		}
		if err := r.client.VMAction(ctx, vmID, "stop"); err != nil {
			return fmt.Errorf("stopping the VM: %w", err)
		}
		up, paused = false, false
	}
	if in != (client.UpdateVM{}) {
		if err := r.client.UpdateVM(ctx, vmID, in); err != nil {
			return err
		}
	}
	switch {
	case !plan.Running.ValueBool() || up:
		return nil
	case paused:
		err = r.client.VMAction(ctx, vmID, "resume")
	default:
		err = r.client.VMAction(ctx, vmID, "start")
	}
	if err != nil {
		return fmt.Errorf("starting the VM: %w", err)
	}
	return nil
}

func (r *vmResource) updateSecurityGroups(
	ctx context.Context, vm *client.VM, planned []vmInterfaceModel, diags *diag.Diagnostics,
) error {
	for i, nic := range sortedInterfaces(vm) {
		if i >= len(planned) || planned[i].SecurityGroupIDs.IsUnknown() {
			continue
		}
		want := stringsFrom(ctx, planned[i].SecurityGroupIDs, diags)
		for _, step := range groupSteps(nic.SecurityGroupIDs, want) {
			attachment := client.SecurityGroupAttachment{VMID: vm.ID, InterfaceID: nic.ID}
			var err error
			if step.attach {
				err = r.client.AttachSecurityGroup(ctx, step.group, attachment)
			} else {
				err = r.client.DetachSecurityGroup(ctx, step.group, attachment)
			}
			if err != nil {
				return fmt.Errorf("changing the security groups of interface %d: %w", i, err)
			}
		}
	}
	return nil
}

type groupStep struct {
	group  string
	attach bool
}

// groupSteps returns how to get from one set of security groups to another.
// An interface always has at least one group and at most five, and it shouldn't
// lose access on the way, so new groups go in before old ones go out.
func groupSteps(have, want []string) []groupStep {
	missing := func(from, in []string) (out []string) {
		for _, g := range from {
			if !slices.ContainsFunc(in, func(other string) bool { return sameID(g, other) }) {
				out = append(out, g)
			}
		}
		return out
	}
	add, remove := missing(want, have), missing(have, want)
	count := len(have)
	var steps []groupStep
	for len(add)+len(remove) > 0 {
		if len(add) > 0 && (count < maxSecurityGroups || len(remove) == 0) {
			steps = append(steps, groupStep{add[0], true})
			add = add[1:]
			count++
		} else {
			steps = append(steps, groupStep{remove[0], false})
			remove = remove[1:]
			count--
		}
	}
	return steps
}

func (r *vmResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vmModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	timeout, diags := state.Timeouts.Delete(ctx, hostTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := r.client.DeleteVM(ctx, state.ID.ValueString()); err != nil {
		addError(&resp.Diagnostics, "Deleting the VM", err)
	}
}

func (r *vmResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importByID{}.ImportState(ctx, req, resp)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, importedKey, []byte("true"))...)
}
