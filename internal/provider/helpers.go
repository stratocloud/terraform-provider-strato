package provider

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stratocloud/terraform-provider-strato/internal/client"
)

const (
	mib = int64(1) << 20
	gib = int64(1) << 30
)

// base holds what every resource needs.
type base struct{ client *client.Client }

func (b *base) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	b.client, _ = req.ProviderData.(*client.Client)
}

// importByID is for resources whose ID says everything that reading them needs.
type importByID struct{}

func (importByID) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("%q is not a Strato ID. Expected a UUID.", req.ID))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// importByTwoIDs reads an import ID of the form "<parent>/<id>".
func importByTwoIDs(ctx context.Context, parent string, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	first, second, ok := strings.Cut(req.ID, "/")
	if !ok || !uuidPattern.MatchString(first) || !uuidPattern.MatchString(second) {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("%q is not of the form <%s>/<id>, with two UUIDs.", req.ID, parent))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(parent), first)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), second)...)
}

// Values that Strato writes differently from how a person may write them. The
// state keeps the person's spelling, so that Terraform sees no change.

type sameFunc func(a, b string) bool

func sameText(a, b string) bool { return a == b }

func sameID(a, b string) bool { return strings.EqualFold(a, b) }

func samePrefix(a, b string) bool {
	x, errX := netip.ParsePrefix(a)
	y, errY := netip.ParsePrefix(b)
	return a == b || (errX == nil && errY == nil && x.Masked() == y.Masked())
}

func sameAddress(a, b string) bool {
	x, errX := netip.ParseAddr(a)
	y, errY := netip.ParseAddr(b)
	return a == b || (errX == nil && errY == nil && x == y)
}

func sameDomain(a, b string) bool {
	return strings.EqualFold(strings.TrimSuffix(a, "."), strings.TrimSuffix(b, "."))
}

// text turns a string of Strato's into a value: prior, if that means the same,
// and null if it is empty.
func text(prior types.String, got string, same sameFunc) types.String {
	if !prior.IsNull() && !prior.IsUnknown() && same(prior.ValueString(), got) {
		return prior
	}
	if got == "" {
		return types.StringNull()
	}
	return types.StringValue(got)
}

func id(prior types.String, got string) types.String { return text(prior, got, sameID) }

// texts does the same for a list or set of strings.
func texts(prior, got []string, same sameFunc) []string {
	out := make([]string, 0, len(got))
	for _, g := range got {
		for _, p := range prior {
			if same(p, g) {
				g = p
				break
			}
		}
		out = append(out, g)
	}
	return out
}

func stringsFrom(ctx context.Context, value interface {
	attr.Value
	ElementsAs(context.Context, any, bool) diag.Diagnostics
}, diags *diag.Diagnostics) []string {
	if value.IsNull() || value.IsUnknown() {
		return nil
	}
	out := []string{}
	diags.Append(value.ElementsAs(ctx, &out, false)...)
	return out
}

func stringSet(values []string) types.Set {
	elements := make([]attr.Value, len(values))
	for i, v := range values {
		elements[i] = types.StringValue(v)
	}
	return types.SetValueMust(types.StringType, elements)
}

func stringList(values []string) types.List {
	elements := make([]attr.Value, len(values))
	for i, v := range values {
		elements[i] = types.StringValue(v)
	}
	return types.ListValueMust(types.StringType, elements)
}

func labelMap(labels client.Labels) types.Map {
	elements := make(map[string]attr.Value, len(labels))
	for k, v := range labels {
		elements[k] = types.StringValue(v)
	}
	return types.MapValueMust(types.StringType, elements)
}

func labelsFrom(ctx context.Context, value types.Map, diags *diag.Diagnostics) client.Labels {
	out := client.Labels{}
	if !value.IsNull() && !value.IsUnknown() {
		diags.Append(value.ElementsAs(ctx, &out, false)...)
	}
	return out
}

// The changed functions give an update only what differs, since some fields take
// a permission of their own.

func changedLabels(ctx context.Context, plan, state types.Map, diags *diag.Diagnostics) *client.Labels {
	if plan.Equal(state) {
		return nil
	}
	labels := labelsFrom(ctx, plan, diags)
	return &labels
}

func changedString(plan, state types.String) *string {
	if plan.IsUnknown() || plan.Equal(state) {
		return nil
	}
	value := plan.ValueString()
	return &value
}

func changedBool(plan, state types.Bool) *bool {
	if plan.IsUnknown() || plan.Equal(state) {
		return nil
	}
	return plan.ValueBoolPointer()
}

func changedInt(plan, state types.Int64, unit int64) *int64 {
	if plan.Equal(state) {
		return nil
	}
	return intPointer(plan, unit)
}

// intPointer returns nil for a value that isn't set.
func intPointer(value types.Int64, unit int64) *int64 {
	if value.IsNull() || value.IsUnknown() {
		return nil
	}
	n := value.ValueInt64() * unit
	return &n
}

func boolPointer(value types.Bool) *bool {
	if value.IsNull() || value.IsUnknown() {
		return nil
	}
	return value.ValueBoolPointer()
}

func int64Value(n *int64, unit int64) types.Int64 {
	if n == nil {
		return types.Int64Null()
	}
	return types.Int64Value(*n / unit)
}

// Parts of schemas that repeat

func idAttribute(of string) schema.StringAttribute {
	return schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: "ID of the " + of + ".",
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

// fixedID is a reference that can't change without a new object.
func fixedID(description string) schema.StringAttribute {
	return schema.StringAttribute{
		Required:            true,
		MarkdownDescription: description + " Changing it replaces the resource.",
		Validators:          isUUID,
		PlanModifiers:       []planmodifier.String{replaceIfChanged(sameID)},
	}
}

func descriptionAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true, Computed: true, Default: stringdefault.StaticString(""),
		MarkdownDescription: "Description.",
	}
}

func nameAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Required: true, MarkdownDescription: "Name.",
		Validators: []validator.String{stringvalidator.RegexMatches(trimmedPattern, "must not be empty, or start or end with a space")},
	}
}

func labelsAttribute() schema.MapAttribute {
	return schema.MapAttribute{
		Optional: true, Computed: true, ElementType: types.StringType,
		Default:             mapdefault.StaticValue(labelMap(nil)),
		MarkdownDescription: "Labels. Access policies can depend on them, so changing them takes the permission `label:manage`.",
	}
}

func annotationsAttribute() schema.MapAttribute {
	return schema.MapAttribute{
		Optional: true, Computed: true, ElementType: types.StringType,
		Default:             mapdefault.StaticValue(labelMap(nil)),
		MarkdownDescription: "Free-form notes. They never affect access.",
	}
}

func environmentAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true, Computed: true,
		MarkdownDescription: "One of the project's environments. Defaults to the project's default. Changing it replaces the resource.",
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown(), replaceIfChanged(sameText)},
	}
}

func keptInt() []planmodifier.Int64 {
	return []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}
}

var (
	uuidPattern    = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
	trimmedPattern = regexp.MustCompile(`^\S(.*\S)?$`)

	isUUID     = []validator.String{stringvalidator.RegexMatches(uuidPattern, "must be an ID (a UUID)")}
	isNotEmpty = []validator.String{stringvalidator.LengthAtLeast(1)}

	isIPv4Prefix = []validator.String{addressValidator{"an IPv4 network such as 10.0.0.0/24", func(s string) bool {
		p, err := netip.ParsePrefix(s)
		return err == nil && p.Addr().Is4()
	}}}
	isIPv6Prefix = []validator.String{addressValidator{"an IPv6 network such as fd00:1::/64", func(s string) bool {
		p, err := netip.ParsePrefix(s)
		return err == nil && p.Addr().Is6()
	}}}
	isPrefix = []validator.String{addressValidator{"a network such as 10.0.0.0/24 or fd00:1::/64", func(s string) bool {
		_, err := netip.ParsePrefix(s)
		return err == nil
	}}}
	isIPv4 = []validator.String{addressValidator{"an IPv4 address", func(s string) bool {
		a, err := netip.ParseAddr(s)
		return err == nil && a.Is4()
	}}}
	isIPv6 = []validator.String{addressValidator{"an IPv6 address", func(s string) bool {
		a, err := netip.ParseAddr(s)
		return err == nil && a.Is6()
	}}}
	isAddress = []validator.String{addressValidator{"an IP address", func(s string) bool {
		_, err := netip.ParseAddr(s)
		return err == nil
	}}}
)

type addressValidator struct {
	what string
	ok   func(string) bool
}

func (v addressValidator) Description(context.Context) string { return "must be " + v.what }
func (v addressValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v addressValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || v.ok(req.ConfigValue.ValueString()) {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Invalid address",
		fmt.Sprintf("%q %s.", req.ConfigValue.ValueString(), v.Description(ctx)))
}
