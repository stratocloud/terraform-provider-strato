package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// spelling plans no change if only the spelling of a value differs from the
// state, as it can after an import.
type spelling struct {
	same sameFunc
	// replace says that Strato can't change the value in place. replaceRemoval
	// says that for removing it only.
	replace, replaceRemoval bool
	// unread marks a value that Strato never returns.
	unread bool
}

func keepSpelling(same sameFunc) planmodifier.String     { return spelling{same: same} }
func replaceIfChanged(same sameFunc) planmodifier.String { return spelling{same: same, replace: true} }
func replaceIfRemoved(same sameFunc) planmodifier.String {
	return spelling{same: same, replaceRemoval: true}
}

// replaceIfChangedUnread is for values that Strato takes but never returns. An
// import can't know them, so the first configuration after it is taken as true.
func replaceIfChangedUnread() planmodifier.String {
	return spelling{same: sameText, replace: true, unread: true}
}

// importedKey marks an imported object until its first update.
const importedKey = "imported"

func (m spelling) Description(context.Context) string {
	if m.replace {
		return "Changing this replaces the resource."
	}
	return "Another spelling of the same value isn't a change."
}

func (m spelling) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }

func (m spelling) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	// Creating and destroying change everything anyway.
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.PlanValue.Equal(req.StateValue) {
		return
	}
	known := func(v types.String) bool { return !v.IsNull() && !v.IsUnknown() }
	if known(req.PlanValue) && known(req.StateValue) && m.same(req.PlanValue.ValueString(), req.StateValue.ValueString()) {
		resp.PlanValue = req.StateValue
		return
	}
	if m.unread && req.StateValue.IsNull() {
		imported, diags := req.Private.GetKey(ctx, importedKey)
		resp.Diagnostics.Append(diags...)
		if len(imported) > 0 {
			resp.Diagnostics.AddAttributeWarning(req.Path, "Can't compare with the imported resource",
				"Strato doesn't return this value, so Terraform can't check that it is what the resource was created with. "+
					"It is now taken from the configuration, and changing it later replaces the resource.")
			return
		}
	}
	resp.RequiresReplace = m.replace || (m.replaceRemoval && req.PlanValue.IsNull())
}
