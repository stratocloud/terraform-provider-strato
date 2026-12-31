package provider

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"go.yaml.in/yaml/v3"

	"github.com/stratocloud/terraform-provider-strato/internal/client"
)

// These tests run against a real control plane: see test/control-plane.

var factories = map[string]func() (tfprotov6.ProviderServer, error){
	"strato": providerserver.NewProtocol6WithError(New("test")()),
}

func acceptance(t *testing.T, steps ...resource.TestStep) {
	t.Helper()
	resource.ParallelTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: steps})
}

// call uses the API without the provider.
func call(t *testing.T, method, path string, in, out any) {
	t.Helper()
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(method, os.Getenv("STRATO_ENDPOINT")+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+os.Getenv("STRATO_TOKEN"))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatal(err)
		}
	}
}

// inProject returns a configuration with a project of its own around body.
// "NAME" in body becomes a name that no other test uses.
func inProject(name, body string) string {
	return strings.ReplaceAll(`
data "strato_organization" "o" {}
data "strato_site" "s" {}
resource "strato_project" "p" {
  name            = "NAME"
  organization_id = data.strato_organization.o.id
}
`+body, "NAME", name)
}

func withImage(name, body string) string {
	return inProject(name, fmt.Sprintf(`
resource "strato_image" "i" {
  project_id         = strato_project.p.id
  name               = "disk"
  source_url         = "%s/disk.img"
  architecture       = "x86_64"
  default_cpu        = 1
  default_memory_mib = 256
}
resource "strato_network" "n" {
  project_id = strato_project.p.id
  site_id    = data.strato_site.s.id
  name       = "net"
  subnet     = "10.20.0.0/24"
}
`, os.Getenv("STRATO_ACC_FILES"))+body)
}

func newName() string { return acctest.RandomWithPrefix("tf") }

func action(address string, action plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, action)}}
}

func has(address, attribute string, value knownvalue.Check) statecheck.StateCheck {
	return statecheck.ExpectKnownValue(address, tfjsonpath.New(attribute), value)
}

func importStep(address string, ignore ...string) resource.TestStep {
	return resource.TestStep{ResourceName: address, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: ignore}
}

// importChild is importStep for a resource whose import ID names its parent too.
func importChild(address, parent string, ignore ...string) resource.TestStep {
	step := importStep(address, ignore...)
	step.ImportStateIdFunc = func(s *terraform.State) (string, error) {
		r := s.RootModule().Resources[address].Primary
		return r.Attributes[parent] + "/" + r.ID, nil
	}
	return step
}

func idOf(address string, into *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		r, ok := s.RootModule().Resources[address]
		if !ok {
			return fmt.Errorf("%s isn't in the state", address)
		}
		*into = r.Primary.ID
		return nil
	}
}

func TestAccOpenAPI(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("needs a control plane")
	}
	c, err := client.New(os.Getenv("STRATO_ENDPOINT"), client.StaticToken(os.Getenv("STRATO_TOKEN")), "test")
	if err != nil {
		t.Fatal(err)
	}
	data, err := c.OpenAPI(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	type schema struct {
		Ref        string         `yaml:"$ref"`
		AllOf      []schema       `yaml:"allOf"`
		Properties map[string]any `yaml:"properties"`
		Required   []string       `yaml:"required"`
	}
	var document struct {
		Components struct {
			Schemas map[string]schema `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	var flatten func(schema, *schema)
	flatten = func(part schema, whole *schema) {
		if name, ok := strings.CutPrefix(part.Ref, "#/components/schemas/"); ok {
			part = document.Components.Schemas[name]
		}
		maps.Copy(whole.Properties, part.Properties)
		whole.Required = append(whole.Required, part.Required...)
		for _, nested := range part.AllOf {
			flatten(nested, whole)
		}
	}
	var fields func(reflect.Type) []string
	fields = func(of reflect.Type) (names []string) {
		for i := range of.NumField() {
			field := of.Field(i)
			if field.Anonymous {
				names = append(names, fields(field.Type)...)
				continue
			}
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			names = append(names, name)
		}
		return names
	}
	for name, value := range client.Schemas {
		found, ok := document.Components.Schemas[name]
		if !ok {
			t.Errorf("Strato no longer describes %s", name)
			continue
		}
		described := schema{Properties: map[string]any{}}
		flatten(found, &described)
		used := map[string]bool{}
		for _, field := range fields(reflect.TypeOf(value)) {
			used[field] = true
			if _, ok := described.Properties[field]; !ok {
				t.Errorf("%s has no field %s", name, field)
			}
		}
		if strings.HasSuffix(name, "Request") {
			for _, field := range described.Required {
				if !used[field] {
					t.Errorf("%s needs the field %s, which the provider never sends", name, field)
				}
			}
		}
	}
}

func TestAccProject(t *testing.T) {
	name := newName()
	config := func(name, body string) string {
		return fmt.Sprintf(`
data "strato_organization" "o" {}
resource "strato_project" "p" {
  name            = %q
  organization_id = data.strato_organization.o.id
  %s
}
data "strato_project" "found" {
  name = strato_project.p.name
}
`, name, body)
	}
	var folder string
	inFolder := resource.TestStep{
		PreConfig: func() {
			var organizations []client.Organization
			call(t, "GET", "/api/organizations", nil, &organizations)
			var created struct{ ID string }
			call(t, "POST", "/api/organizations/"+organizations[0].ID+"/ous", map[string]string{"name": name, "description": ""}, &created)
			folder = created.ID
			t.Setenv("TF_VAR_folder", strings.ToLower(folder))
		},
		Config:           `variable "folder" { type = string }` + config(name+"-b", "folder_id = var.folder"),
		ConfigPlanChecks: action("strato_project.p", plancheck.ResourceActionUpdate),
		Check: resource.TestCheckResourceAttrPair("data.strato_project.found", "organization_id",
			"data.strato_organization.o", "id"),
	}
	// t.Setenv doesn't go with parallel tests.
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{
			Config: config(name, `labels = { team = "infra" }`),
			ConfigStateChecks: []statecheck.StateCheck{
				has("strato_project.p", "default_environment", knownvalue.StringExact("development")),
				has("data.strato_project.found", "labels", knownvalue.MapExact(map[string]knownvalue.Check{"team": knownvalue.StringExact("infra")})),
			},
		},
		importStep("strato_project.p"),
		{
			Config: config(name+"-b", `
				description         = "More"
				environments        = ["test", "live"]
				default_environment = "live"`),
			ConfigPlanChecks: action("strato_project.p", plancheck.ResourceActionUpdate),
			ConfigStateChecks: []statecheck.StateCheck{
				has("strato_project.p", "labels", knownvalue.MapSizeExact(0)),
				has("data.strato_project.found", "default_environment", knownvalue.StringExact("live")),
			},
		},
		inFolder,
		{
			Config:           config(name+"-b", ""),
			ConfigPlanChecks: action("strato_project.p", plancheck.ResourceActionUpdate),
			ConfigStateChecks: []statecheck.StateCheck{
				has("data.strato_project.found", "folder_id", knownvalue.Null()),
			},
		},
	}})
}

func TestAccImage(t *testing.T) {
	config := func(file, body string) string {
		return fmt.Sprintf(`
resource "strato_image" "i" {
  project_id = strato_project.p.id
  name       = "disk"
  source_url = "%s/%s"
  %s
}
data "strato_image" "found" {
  project_id = strato_project.p.id
  name       = strato_image.i.name
}
`, os.Getenv("STRATO_ACC_FILES"), file, body)
	}
	name := newName()
	acceptance(t,
		resource.TestStep{
			Config: inProject(name, config("disk.img?signature=secret", `
				checksum           = "30E14955EBF1352266DC2FF8067E68104607E750ABB9D3B36582B8AF909FCB58"
				default_memory_mib = 512`)),
			ConfigStateChecks: []statecheck.StateCheck{
				has("data.strato_image.found", "status", knownvalue.StringExact("ready")),
				has("strato_image.i", "size_bytes", knownvalue.Int64Exact(1<<20)),
				has("strato_image.i", "format", knownvalue.StringExact("raw")),
			},
		},
		importChild("strato_image.i", "project_id", "source_url", "checksum"),
		resource.TestStep{
			Config: inProject(name, config("disk.img?signature=secret", `
				description        = "More"
				default_memory_mib = 1024`)),
			ConfigPlanChecks: action("strato_image.i", plancheck.ResourceActionUpdate),
		},
		resource.TestStep{
			Config:      inProject(name, config("missing.img", "")),
			ExpectError: regexp.MustCompile(`Importing the image failed`),
		},
		// The failed image is tainted, and gives way to a new one.
		resource.TestStep{
			Config:           inProject(name, config("disk.img", "")),
			ConfigPlanChecks: action("strato_image.i", plancheck.ResourceActionReplace),
		},
	)
}

// Strato never returns an image's full address, so after an import Terraform has
// to believe the configuration instead of replacing the image.
func TestAccImportedImageStays(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("needs a control plane")
	}
	source := os.Getenv("STRATO_ACC_FILES") + "/disk.img?signature=secret"
	var organizations []client.Organization
	call(t, "GET", "/api/organizations", nil, &organizations)
	var project, image struct{ ID string }
	call(t, "POST", "/api/organizations/"+organizations[0].ID+"/projects", map[string]string{"name": newName(), "description": ""}, &project)
	t.Cleanup(func() { call(t, "DELETE", "/api/projects/"+project.ID, nil, nil) })
	call(t, "POST", "/api/projects/"+project.ID+"/images", map[string]string{"name": "disk", "description": "", "sourceURL": source}, &image)
	config := func(source string) string {
		return fmt.Sprintf(`
resource "strato_image" "i" {
  project_id = %q
  name       = "disk"
  source_url = %q
}`, strings.ToLower(project.ID), source)
	}
	acceptance(t,
		resource.TestStep{
			Config: config(source), ResourceName: "strato_image.i",
			ImportState: true, ImportStatePersist: true, ImportStateId: project.ID + "/" + image.ID,
		},
		resource.TestStep{Config: config(source), ConfigPlanChecks: action("strato_image.i", plancheck.ResourceActionUpdate)},
		resource.TestStep{Config: config(source + "2"), ConfigPlanChecks: action("strato_image.i", plancheck.ResourceActionReplace)},
	)
}

func TestAccNetwork(t *testing.T) {
	name := newName()
	config := func(body string) string {
		return inProject(name, `
resource "strato_network" "n" {
  project_id = strato_project.p.id
  site_id    = data.strato_site.s.id
  name       = "net"
  `+body+`
}
data "strato_network" "found" {
  project_id = strato_project.p.id
  id         = strato_network.n.id
}`)
	}
	acceptance(t,
		resource.TestStep{
			Config: config(""),
			ConfigStateChecks: []statecheck.StateCheck{
				has("strato_network.n", "subnet", knownvalue.Null()),
				has("strato_network.n", "subnet6", knownvalue.NotNull()),
			},
		},
		// Adding IPv4 changes the network in place. The server writes some of these values differently.
		resource.TestStep{
			Config: config(`
				subnet      = "10.1.0.9/16"
				dns_servers = ["9.9.9.9", "2620:00FE::FE"]
				domain_name = "Corp.Example.com."`),
			ConfigPlanChecks: action("strato_network.n", plancheck.ResourceActionUpdate),
			ConfigStateChecks: []statecheck.StateCheck{
				has("strato_network.n", "gateway", knownvalue.StringExact("10.1.0.1")),
				has("data.strato_network.found", "subnet", knownvalue.StringExact("10.1.0.0/16")),
			},
		},
		importStep("strato_network.n", "subnet", "dns_servers", "domain_name"),
		// Another subnet moves the gateway along.
		resource.TestStep{
			Config: config(`
				subnet          = "10.2.0.0/16"
				subnet6         = "FD00:1::/64"
				external_access = false
				domain_name     = ""
				labels          = { a = "b" }`),
			ConfigPlanChecks: action("strato_network.n", plancheck.ResourceActionUpdate),
			ConfigStateChecks: []statecheck.StateCheck{
				has("strato_network.n", "gateway", knownvalue.StringExact("10.2.0.1")),
				has("strato_network.n", "gateway6", knownvalue.StringExact("fd00:1::1")),
			},
		},
		resource.TestStep{
			Config: config(`
				subnet       = "10.2.0.0/16"
				ipv6_enabled = false`),
			ConfigPlanChecks:  action("strato_network.n", plancheck.ResourceActionUpdate),
			ConfigStateChecks: []statecheck.StateCheck{has("strato_network.n", "subnet6", knownvalue.Null())},
		},
		resource.TestStep{
			Config:            config(`subnet = "10.2.0.0/16"`),
			ConfigPlanChecks:  action("strato_network.n", plancheck.ResourceActionUpdate),
			ConfigStateChecks: []statecheck.StateCheck{has("strato_network.n", "subnet6", knownvalue.NotNull())},
		},
		resource.TestStep{
			Config:           config(""),
			ConfigPlanChecks: action("strato_network.n", plancheck.ResourceActionReplace),
		},
	)
}

func TestAccSecurityGroup(t *testing.T) {
	name := newName()
	config := func(ports string) string {
		return inProject(name, `
data "strato_security_group" "default" {
  project_id = strato_project.p.id
  name       = "default"
}
resource "strato_security_group" "web" {
  project_id  = strato_project.p.id
  name        = "web"
  description = "Web servers"
}
resource "strato_security_group_rule" "http" {
  security_group_id = strato_security_group.web.id
  direction         = "ingress"
  ethertype         = "ipv4"
  protocol          = "tcp"
  `+ports+`
  remote_cidr       = "10.0.0.7/8"
}
resource "strato_security_group_rule" "inside" {
  security_group_id = strato_security_group.web.id
  direction         = "ingress"
  ethertype         = "ipv6"
  remote_group_id   = lower(data.strato_security_group.default.id)
  description       = "From the others"
}`)
	}
	acceptance(t,
		resource.TestStep{Config: config("port_min = 80\nport_max = 80")},
		importStep("strato_security_group.web"),
		importChild("strato_security_group_rule.http", "security_group_id", "remote_cidr"),
		importChild("strato_security_group_rule.inside", "security_group_id", "remote_group_id"),
		resource.TestStep{
			Config:           config("port_min = 80\nport_max = 443"),
			ConfigPlanChecks: action("strato_security_group_rule.http", plancheck.ResourceActionReplace),
		},
	)
}

func TestAccVM(t *testing.T) {
	name := newName()
	config := func(groups, body string) string {
		return withImage(name, `
data "strato_security_group" "default" {
  project_id = strato_project.p.id
  name       = "default"
}
resource "strato_security_group" "g" {
  count      = 6
  project_id = strato_project.p.id
  name       = "g${count.index}"
}
resource "strato_vm" "v" {
  project_id         = strato_project.p.id
  image_id           = strato_image.i.id
  name               = "one"
  user_data          = "#cloud-config\n{}"
  network_interfaces = [{
    network_id = strato_network.n.id
    `+groups+`
  }]
  `+body+`
}`)
	}
	vm := "strato_vm.v"
	acceptance(t,
		resource.TestStep{
			Config: config("", `
				max_cpu  = 4
				disk_gib = 1`),
			ConfigStateChecks: []statecheck.StateCheck{
				has(vm, "running", knownvalue.Bool(true)),
				has(vm, "cpu", knownvalue.Int64Exact(1)),
				has(vm, "memory_mib", knownvalue.Int64Exact(256)),
				has(vm, "hostname", knownvalue.StringExact("one")),
				statecheck.ExpectKnownValue(vm, tfjsonpath.New("network_interfaces").AtSliceIndex(0).AtMapKey("ipv4_address"),
					knownvalue.StringExact("10.20.0.2")),
				statecheck.ExpectKnownValue(vm, tfjsonpath.New("network_interfaces").AtSliceIndex(0).AtMapKey("security_group_ids"),
					knownvalue.SetSizeExact(1)),
			},
		},
		importStep(vm, "user_data", "disk_gib"),
		// More vCPUs while it runs, and five other security groups than the default one.
		resource.TestStep{
			Config: config("security_group_ids = slice(strato_security_group.g[*].id, 0, 5)", `
				max_cpu     = 4
				cpu         = 3
				disk_gib    = 1
				description = "More"
				annotations = { note = "hello" }`),
			ConfigPlanChecks: action(vm, plancheck.ResourceActionUpdate),
		},
		// At the limit of five groups, replacing one of them.
		resource.TestStep{
			Config: config("security_group_ids = slice(strato_security_group.g[*].id, 1, 6)", `
				max_cpu  = 4
				cpu      = 3`),
			ConfigPlanChecks: action(vm, plancheck.ResourceActionUpdate),
		},
		resource.TestStep{
			Config:      config("security_group_ids = [strato_security_group.g[0].id]", "cpu = 2"),
			ExpectError: regexp.MustCompile(`needs a stopped VM`),
		},
		resource.TestStep{
			Config: config("security_group_ids = [strato_security_group.g[0].id]", `
				cpu                       = 2
				memory_mib                = 512
				allow_stopping_for_update = true`),
			ConfigPlanChecks: action(vm, plancheck.ResourceActionUpdate),
			ConfigStateChecks: []statecheck.StateCheck{
				has(vm, "running", knownvalue.Bool(true)), has(vm, "max_cpu", knownvalue.Int64Exact(4)),
				has(vm, "max_memory_mib", knownvalue.Int64Exact(512)),
			},
		},
		resource.TestStep{
			Config:            config("security_group_ids = [strato_security_group.g[0].id]", "running = false"),
			ConfigPlanChecks:  action(vm, plancheck.ResourceActionUpdate),
			ConfigStateChecks: []statecheck.StateCheck{has(vm, "running", knownvalue.Bool(false))},
		},
		resource.TestStep{
			Config:           config("security_group_ids = [strato_security_group.g[0].id]", "disk_gib = 2"),
			ConfigPlanChecks: action(vm, plancheck.ResourceActionReplace),
		},
	)
}

func TestAccVMStoppedOutsideTerraformStartsAgain(t *testing.T) {
	config := withImage(newName(), `
resource "strato_vm" "v" {
  project_id         = strato_project.p.id
  image_id           = strato_image.i.id
  name               = "one"
  network_interfaces = [{ network_id = strato_network.n.id }]
}`)
	var vm string
	acceptance(t,
		resource.TestStep{Config: config, Check: idOf("strato_vm.v", &vm)},
		resource.TestStep{
			PreConfig: func() {
				c, _ := client.New(os.Getenv("STRATO_ENDPOINT"), client.StaticToken(os.Getenv("STRATO_TOKEN")), "test")
				if err := c.VMAction(context.Background(), vm, "stop"); err != nil {
					t.Fatal(err)
				}
			},
			Config:            config,
			ConfigPlanChecks:  action("strato_vm.v", plancheck.ResourceActionUpdate),
			ConfigStateChecks: []statecheck.StateCheck{has("strato_vm.v", "running", knownvalue.Bool(true))},
		},
		resource.TestStep{
			PreConfig: func() {
				c, _ := client.New(os.Getenv("STRATO_ENDPOINT"), client.StaticToken(os.Getenv("STRATO_TOKEN")), "test")
				if err := c.DeleteVM(context.Background(), vm); err != nil {
					t.Fatal(err)
				}
			},
			Config:           config,
			ConfigPlanChecks: action("strato_vm.v", plancheck.ResourceActionCreate),
		},
	)
}

func TestAccVMThatNoHostCanTakeIsReplaced(t *testing.T) {
	name := newName()
	config := func(cpu int) string {
		return withImage(name, fmt.Sprintf(`
resource "strato_vm" "v" {
  project_id         = strato_project.p.id
  image_id           = strato_image.i.id
  name               = "one"
  cpu                = %d
  network_interfaces = [{ network_id = strato_network.n.id }]
}`, cpu))
	}
	acceptance(t,
		resource.TestStep{Config: config(500), ExpectError: regexp.MustCompile(`Creating the VM failed`)},
		resource.TestStep{Config: config(1), ConfigPlanChecks: action("strato_vm.v", plancheck.ResourceActionReplace)},
	)
}

func TestAccVolume(t *testing.T) {
	name := newName()
	config := func(body string) string {
		return inProject(name, `
resource "strato_volume" "v" {
  project_id = lower(strato_project.p.id)
  name       = "data"
  `+body+`
}`)
	}
	acceptance(t,
		resource.TestStep{
			Config:            config("size_gib = 1"),
			ConfigStateChecks: []statecheck.StateCheck{has("strato_volume.v", "size_bytes", knownvalue.Int64Exact(1<<30))},
		},
		importStep("strato_volume.v", "project_id"),
		resource.TestStep{
			Config:            config("size_gib = 2\ndescription = \"More\""),
			ConfigPlanChecks:  action("strato_volume.v", plancheck.ResourceActionUpdate),
			ConfigStateChecks: []statecheck.StateCheck{has("strato_volume.v", "size_bytes", knownvalue.Int64Exact(2<<30))},
		},
		resource.TestStep{Config: config("size_gib = 1"), ExpectError: regexp.MustCompile(`can't shrink`)},
		resource.TestStep{
			Config:           config("size_gib = 2\nformat = \"raw\""),
			ConfigPlanChecks: action("strato_volume.v", plancheck.ResourceActionReplace),
		},
	)
}

func TestAccVolumeAttachment(t *testing.T) {
	name := newName()
	config := func(attached bool, readOnly bool) string {
		attachment := ""
		if attached {
			attachment = fmt.Sprintf(`
resource "strato_volume_attachment" "a" {
  volume_id = strato_volume.v.id
  vm_id     = strato_vm.v.id
  read_only = %t
}`, readOnly)
		}
		return withImage(name, `
resource "strato_vm" "v" {
  project_id         = strato_project.p.id
  image_id           = strato_image.i.id
  name               = "one"
  network_interfaces = [{ network_id = strato_network.n.id }]
}
resource "strato_volume" "v" {
  project_id = strato_project.p.id
  name       = "data"
  size_gib   = 1
}`+attachment)
	}
	var volume string
	attachment := "strato_volume_attachment.a"
	// See up.sh for why the host needs a restart.
	restartWhenAttaching := func() {
		command := os.Getenv("STRATO_ACC_RESTART_AGENT")
		if command == "" {
			return
		}
		// The next test needs a host that things can be placed on.
		t.Cleanup(func() {
			for range 60 {
				var agents struct {
					Items []struct{ Resources struct{ AvailableDisk int64 } }
				}
				call(t, "GET", "/api/agents", nil, &agents)
				if len(agents.Items) > 0 && agents.Items[0].Resources.AvailableDisk > 0 {
					return
				}
				time.Sleep(time.Second)
			}
			t.Error("the host reports no free disk space after its restart")
		})
		c, _ := client.New(os.Getenv("STRATO_ENDPOINT"), client.StaticToken(os.Getenv("STRATO_TOKEN")), "test")
		go func() {
			for range 300 {
				if v, err := c.GetVolume(context.Background(), volume); err == nil && v.VMID != "" {
					time.Sleep(2 * time.Second)
					_ = exec.Command("sh", "-c", command).Run()
					return
				}
				time.Sleep(200 * time.Millisecond)
			}
		}()
	}
	// The restart would disturb the other tests, so this one runs alone.
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{
		{Config: config(false, false), Check: idOf("strato_volume.v", &volume)},
		{
			PreConfig: restartWhenAttaching,
			Config:    config(true, true),
			ConfigStateChecks: []statecheck.StateCheck{
				has(attachment, "read_only", knownvalue.Bool(true)), has(attachment, "device_name", knownvalue.NotNull()),
			},
		},
		importStep(attachment),
		{
			PreConfig: func() { call(t, "POST", "/api/volumes/"+volume+"/detach", nil, nil) },
			Config:    config(false, false),
		},
	}})
}

func TestAccLoadBalancerAndFloatingIP(t *testing.T) {
	name := newName()
	if os.Getenv("TF_ACC") != "" {
		var sites struct{ Items []client.Site }
		call(t, "GET", "/api/sites", nil, &sites)
		var pool struct{ ID string }
		call(t, "POST", "/api/floating-ip-pools", map[string]string{
			"name": name, "cidr": "203.0.113.0/28", "siteId": sites.Items[0].ID, "organizationId": sites.Items[0].OrganizationID,
		}, &pool)
		t.Cleanup(func() { call(t, "DELETE", "/api/floating-ip-pools/"+pool.ID, nil, nil) })
	}
	config := func(lb, target string) string {
		return withImage(name, `
resource "strato_vm" "v" {
  project_id         = strato_project.p.id
  image_id           = strato_image.i.id
  name               = "one"
  running            = false
  network_interfaces = [{ network_id = strato_network.n.id }]
}
resource "strato_load_balancer" "l" {
  project_id = strato_project.p.id
  network_id = strato_network.n.id
  name       = "web"
  protocol   = "tcp"
  `+lb+`
}
resource "strato_load_balancer_listener" "http" {
  load_balancer_id = strato_load_balancer.l.id
  port             = 80
  backend_port     = 8080
}
resource "strato_load_balancer_backend" "vm" {
  load_balancer_id = strato_load_balancer.l.id
  vm_id            = strato_vm.v.id
}
resource "strato_load_balancer_backend" "address" {
  load_balancer_id = strato_load_balancer.l.id
  ip_address       = "10.20.0.200"
}
data "strato_floating_ip_pool" "f" {
  name = "NAME"
}
resource "strato_floating_ip" "f" {
  project_id = strato_project.p.id
  pool_id    = data.strato_floating_ip_pool.f.id
}
resource "strato_floating_ip_attachment" "f" {
  floating_ip_id = strato_floating_ip.f.id
  `+target+`
}`)
	}
	acceptance(t,
		resource.TestStep{
			Config: config("", "load_balancer_id = strato_load_balancer.l.id"),
			ConfigStateChecks: []statecheck.StateCheck{
				has("strato_load_balancer.l", "vip", knownvalue.NotNull()),
				statecheck.ExpectKnownValue("strato_load_balancer.l", tfjsonpath.New("health_check").AtMapKey("interval_seconds"), knownvalue.Int64Exact(5)),
				has("strato_floating_ip.f", "address", knownvalue.StringRegexp(regexp.MustCompile(`^203\.0\.113\.`))),
			},
		},
		importStep("strato_load_balancer.l"),
		importChild("strato_load_balancer_listener.http", "load_balancer_id"),
		importChild("strato_load_balancer_backend.vm", "load_balancer_id"),
		importChild("strato_load_balancer_backend.address", "load_balancer_id"),
		importStep("strato_floating_ip.f"),
		importStep("strato_floating_ip_attachment.f"),
		resource.TestStep{
			Config: config("health_check = { enabled = true, interval_seconds = 10 }", "vm_id = strato_vm.v.id"),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("strato_load_balancer.l", plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction("strato_floating_ip_attachment.f", plancheck.ResourceActionReplace),
			}},
			ConfigStateChecks: []statecheck.StateCheck{has("strato_floating_ip_attachment.f", "interface_id", knownvalue.NotNull())},
		},
		importStep("strato_floating_ip_attachment.f"),
	)
}

func TestAccSignInAsServiceAccount(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("needs a control plane")
	}
	name := newName()
	var organizations []client.Organization
	call(t, "GET", "/api/organizations", nil, &organizations)
	var project, account struct{ ID string }
	call(t, "POST", "/api/organizations/"+organizations[0].ID+"/projects", map[string]string{"name": name, "description": ""}, &project)
	t.Cleanup(func() { call(t, "DELETE", "/api/projects/"+project.ID, nil, nil) })
	call(t, "POST", "/api/projects/"+project.ID+"/service-accounts", map[string]string{"name": "ci"}, &account)
	issuer := os.Getenv("STRATO_ACC_FILES")
	call(t, "POST", "/api/service-accounts/"+account.ID+"/oidc-trusts",
		map[string]string{"name": "ci", "issuer": issuer, "subject": "repo"}, nil)
	call(t, "POST", "/api/policies", map[string]any{
		"name": name, "effect": "allow",
		"permissions": []string{"project:read", "network:create", "network:read", "network:update", "network:delete", "site:read"},
		"who":         []map[string]string{{"type": "service_account", "id": account.ID}},
		"where":       []map[string]string{{"type": "project", "id": project.ID}},
	}, nil)
	var sites struct{ Items []client.Site }
	call(t, "GET", "/api/sites", nil, &sites)

	file := filepath.Join(t.TempDir(), "token")
	config := func(token string) string {
		return fmt.Sprintf(`
provider "strato" {
  service_account_id = %q
  oidc_token_file    = %q
}
data "strato_project" "p" {
  name = %q
}
resource "strato_network" "n" {
  project_id = data.strato_project.p.id
  site_id    = %q
  name       = "net"
}`, strings.ToLower(account.ID), token, name, sites.Items[0].ID)
	}
	if err := os.WriteFile(file, []byte(outsideToken(t, issuer, "repo")), 0o600); err != nil {
		t.Fatal(err)
	}
	stranger := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(stranger, []byte(outsideToken(t, issuer, "another-repo")), 0o600); err != nil {
		t.Fatal(err)
	}
	acceptance(t,
		resource.TestStep{Config: config(stranger), ExpectError: regexp.MustCompile(`(?s)signing in as service account.*invalid_grant`)},
		resource.TestStep{Config: config(file)},
	)
}

// outsideToken signs a token like an OIDC issuer does.
func outsideToken(t *testing.T, issuer, subject string) string {
	t.Helper()
	data, err := os.ReadFile(os.Getenv("STRATO_ACC_ISSUER_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	encode := func(v any) string {
		data, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(data)
	}
	now := time.Now().Unix()
	signed := encode(map[string]string{"alg": "RS256", "typ": "JWT", "kid": "acceptance"}) + "." + encode(map[string]any{
		"iss": issuer, "sub": subject, "aud": os.Getenv("STRATO_ENDPOINT"), "iat": now, "nbf": now, "exp": now + 600, "jti": acctest.RandString(16),
	})
	hash := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key.(*rsa.PrivateKey), crypto.SHA256, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(signature)
}
