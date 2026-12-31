package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/stratocloud/terraform-provider-strato/internal/client"
)

// lookup is a data source that finds one object by its ID or its name.
type lookup[T any] struct {
	client *client.Client

	typeName    string
	description string
	// kind is what messages call the object.
	kind string
	// scope is the attribute that narrows the search, such as project_id.
	scope            string
	scopeRequired    bool
	scopeDescription string
	// onlyOne lets a search without ID and name find the only object there is.
	onlyOne bool
	// extra are the attributes besides id, name and the scope.
	extra map[string]schema.Attribute

	list func(ctx context.Context, c *client.Client, scope string) ([]T, error)
	// key returns an object's ID, name and scope.
	key func(*T) (id, name, scope string)
	// values returns the extra attributes.
	values func(*T) map[string]any
}

func (l *lookup[T]) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = l.typeName
}

func (l *lookup[T]) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	l.client, _ = req.ProviderData.(*client.Client)
}

func (l *lookup[T]) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	either := stringvalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name"))
	hint := " Set either this or `name`."
	if l.onlyOne {
		either = stringvalidator.ConflictsWith(path.MatchRoot("name"))
		hint = " Leave out this and `name` if there is only one."
	}
	attributes := map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Optional: true, Computed: true, MarkdownDescription: "ID of the " + l.kind + "." + hint,
			Validators: append([]validator.String{either}, isUUID...),
		},
		"name": schema.StringAttribute{
			Optional: true, Computed: true, MarkdownDescription: "Name of the " + l.kind + ".",
			Validators: isNotEmpty,
		},
	}
	if l.scope != "" {
		attributes[l.scope] = schema.StringAttribute{
			Required: l.scopeRequired, Optional: !l.scopeRequired, Computed: !l.scopeRequired,
			MarkdownDescription: l.scopeDescription, Validators: isUUID,
		}
	}
	for name, attribute := range l.extra {
		attributes[name] = attribute
	}
	resp.Schema = schema.Schema{MarkdownDescription: l.description, Attributes: attributes}
}

func (l *lookup[T]) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var wantID, wantName, wantScope types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &wantID)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("name"), &wantName)...)
	if l.scope != "" {
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(l.scope), &wantScope)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	all, err := l.list(ctx, l.client, wantScope.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Looking for the "+l.kind, err)
		return
	}
	var found []*T
	for i := range all {
		itemID, name, scope := l.key(&all[i])
		if (wantID.IsNull() || sameID(itemID, wantID.ValueString())) &&
			(wantName.IsNull() || name == wantName.ValueString()) &&
			(wantScope.IsNull() || sameID(scope, wantScope.ValueString())) {
			found = append(found, &all[i])
		}
	}
	what := l.kind
	switch {
	case !wantID.IsNull():
		what += " with the ID " + wantID.ValueString()
	case !wantName.IsNull():
		what += fmt.Sprintf(" with the name %q", wantName.ValueString())
	}
	switch len(found) {
	case 0:
		resp.Diagnostics.AddError("Not found", "Strato shows you no "+what+". It may not exist, or you may not have access to it.")
		return
	case 1:
	default:
		ids := make([]string, len(found))
		for i, item := range found {
			itemID, name, _ := l.key(item)
			ids[i] = itemID + " (" + name + ")"
		}
		resp.Diagnostics.AddError("More than one found",
			fmt.Sprintf("There are %d of %s. Set id to the one you mean:\n%s", len(found), what, strings.Join(ids, "\n")))
		return
	}
	itemID, name, scope := l.key(found[0])
	set := func(attribute string, value any) {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attribute), value)...)
	}
	set("id", id(wantID, itemID))
	set("name", name)
	if l.scope != "" {
		set(l.scope, id(wantScope, scope))
	}
	if l.values != nil {
		for attribute, value := range l.values(found[0]) {
			set(attribute, value)
		}
	}
}

func readText(description string) schema.StringAttribute {
	return schema.StringAttribute{Computed: true, MarkdownDescription: description}
}

func readLabels() schema.MapAttribute {
	return schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Labels."}
}

func newOrganizationDataSource() datasource.DataSource {
	return &lookup[client.Organization]{
		typeName: "strato_organization", kind: "organization", onlyOne: true,
		description: "Finds an organization.",
		extra:       map[string]schema.Attribute{"description": readText("Description.")},
		list: func(ctx context.Context, c *client.Client, _ string) ([]client.Organization, error) {
			return c.ListOrganizations(ctx)
		},
		key:    func(o *client.Organization) (string, string, string) { return o.ID, o.Name, "" },
		values: func(o *client.Organization) map[string]any { return map[string]any{"description": o.Description} },
	}
}

func newSiteDataSource() datasource.DataSource {
	return &lookup[client.Site]{
		typeName: "strato_site", kind: "site", onlyOne: true,
		description: "Finds a site: a place with hosts, which networks belong to.",
		extra:       map[string]schema.Attribute{"description": readText("Description.")},
		list: func(ctx context.Context, c *client.Client, _ string) ([]client.Site, error) {
			return c.ListSites(ctx)
		},
		key:    func(s *client.Site) (string, string, string) { return s.ID, s.Name, "" },
		values: func(s *client.Site) map[string]any { return map[string]any{"description": s.Description} },
	}
}

func newProjectDataSource() datasource.DataSource {
	return &lookup[client.Project]{
		typeName: "strato_project", kind: "project",
		description: "Finds a project.",
		scope:       "organization_id", scopeDescription: "Organization that the project belongs to. Needed only if the name isn't unique.",
		extra: map[string]schema.Attribute{
			"description":         readText("Description."),
			"folder_id":           readText("Folder that the project is in, if any."),
			"default_environment": readText("Environment for VMs and volumes that don't name one."),
			"environments": schema.SetAttribute{
				Computed: true, ElementType: types.StringType, MarkdownDescription: "Names of the project's environments.",
			},
			"labels": readLabels(),
		},
		list: func(ctx context.Context, c *client.Client, _ string) ([]client.Project, error) {
			return c.ListProjects(ctx)
		},
		key: func(p *client.Project) (string, string, string) { return p.ID, p.Name, projectOrganization(p) },
		values: func(p *client.Project) map[string]any {
			return map[string]any{
				"description":         p.Description,
				"folder_id":           id(types.StringNull(), p.OrganizationalUnitID),
				"default_environment": p.DefaultEnvironment,
				"environments":        stringSet(p.Environments),
				"labels":              labelMap(p.Labels),
			}
		},
	}
}

const projectScope = "Project that it belongs to."

func newImageDataSource() datasource.DataSource {
	return &lookup[client.Image]{
		typeName: "strato_image", kind: "image",
		description: "Finds an image, such as one that was uploaded.",
		scope:       "project_id", scopeRequired: true, scopeDescription: projectScope,
		extra: map[string]schema.Attribute{
			"description":  readText("Description."),
			"architecture": readText("CPU that the image is for."),
			"checksum":     readText("SHA-256 of the file."),
			"format":       readText("Disk format of the file."),
			"status":       readText("`ready` once VMs can use it."),
			"labels":       readLabels(),
		},
		list: func(ctx context.Context, c *client.Client, project string) ([]client.Image, error) {
			return c.ListImages(ctx, project)
		},
		key: func(i *client.Image) (string, string, string) { return i.ID, i.Name, i.ProjectID },
		values: func(i *client.Image) map[string]any {
			return map[string]any{
				"description": i.Description, "architecture": i.Architecture, "checksum": i.Checksum,
				"format": i.Format, "status": i.Status, "labels": labelMap(i.Labels),
			}
		},
	}
}

func newNetworkDataSource() datasource.DataSource {
	return &lookup[client.Network]{
		typeName: "strato_network", kind: "network",
		description: "Finds a network.",
		scope:       "project_id", scopeRequired: true, scopeDescription: projectScope,
		extra: map[string]schema.Attribute{
			"site_id":  readText("Site that the network is at."),
			"subnet":   readText("IPv4 network, if it has one."),
			"gateway":  readText("IPv4 address of the gateway."),
			"subnet6":  readText("IPv6 network, if it has one."),
			"gateway6": readText("IPv6 address of the gateway."),
			"labels":   readLabels(),
		},
		list: func(ctx context.Context, c *client.Client, project string) ([]client.Network, error) {
			return c.ListNetworks(ctx, project)
		},
		key: func(n *client.Network) (string, string, string) { return n.ID, n.Name, n.ProjectID },
		values: func(n *client.Network) map[string]any {
			optional := func(s string) types.String { return text(types.StringNull(), s, sameText) }
			return map[string]any{
				"site_id": n.SiteID, "subnet": optional(n.Subnet), "gateway": optional(n.Gateway),
				"subnet6": optional(n.Subnet6), "gateway6": optional(n.Gateway6), "labels": labelMap(n.Labels),
			}
		},
	}
}

func newSecurityGroupDataSource() datasource.DataSource {
	return &lookup[client.SecurityGroup]{
		typeName: "strato_security_group", kind: "security group",
		description: "Finds a security group. Every project has one with the name `default`, for VMs that don't name another.",
		scope:       "project_id", scopeRequired: true, scopeDescription: projectScope,
		extra: map[string]schema.Attribute{
			"description": readText("Description."),
			"labels":      readLabels(),
		},
		list: func(ctx context.Context, c *client.Client, project string) ([]client.SecurityGroup, error) {
			return c.ListSecurityGroups(ctx, project)
		},
		key: func(g *client.SecurityGroup) (string, string, string) { return g.ID, g.Name, g.ProjectID },
		values: func(g *client.SecurityGroup) map[string]any {
			return map[string]any{"description": g.Description, "labels": labelMap(g.Labels)}
		},
	}
}

func newFloatingIPPoolDataSource() datasource.DataSource {
	return &lookup[client.FloatingIPPool]{
		typeName: "strato_floating_ip_pool", kind: "floating IP pool",
		description: "Finds a pool of floating IPs.",
		scope:       "site_id", scopeDescription: "Site of the pool. Needed only if the name isn't unique.",
		extra: map[string]schema.Attribute{"cidr": readText("Network that the addresses are from.")},
		list: func(ctx context.Context, c *client.Client, _ string) ([]client.FloatingIPPool, error) {
			return c.ListFloatingIPPools(ctx)
		},
		key:    func(p *client.FloatingIPPool) (string, string, string) { return p.ID, p.Name, p.SiteID },
		values: func(p *client.FloatingIPPool) map[string]any { return map[string]any{"cidr": p.CIDR} },
	}
}
