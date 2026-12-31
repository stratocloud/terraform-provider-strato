package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	testresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestSchemasAreValid(t *testing.T) {
	server := providerserver.NewProtocol6(New("test")())()
	schemas, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range schemas.Diagnostics {
		t.Errorf("%s: %s", d.Summary, d.Detail)
	}
	p := &stratoProvider{}
	for _, make := range p.Resources(context.Background()) {
		var resp resource.SchemaResponse
		r := make()
		r.Schema(context.Background(), resource.SchemaRequest{}, &resp)
		if d := resp.Schema.ValidateImplementation(context.Background()); d.HasError() {
			t.Errorf("%T: %v", r, d)
		}
		if _, ok := r.(resource.ResourceWithImportState); !ok {
			t.Errorf("%T can't be imported", r)
		}
		for name, attribute := range resp.Schema.Attributes {
			if name != "timeouts" && attribute.GetMarkdownDescription() == "" {
				t.Errorf("%T: %s has no description", r, name)
			}
		}
	}
	for _, make := range p.DataSources(context.Background()) {
		var resp datasource.SchemaResponse
		d := make()
		d.Schema(context.Background(), datasource.SchemaRequest{}, &resp)
		if diags := resp.Schema.ValidateImplementation(context.Background()); diags.HasError() {
			t.Errorf("%T: %v", d, diags)
		}
	}
}

func TestGroupSteps(t *testing.T) {
	for _, test := range []struct{ have, want string }{
		{"a", "a"}, {"a", "b"}, {"a", "A b"}, {"a b", "b"}, {"a b c d e", "f g h i j"}, {"a b c d e", "a b c d f"}, {"a b", "c d e f g"},
	} {
		t.Run(test.have+" to "+test.want, func(t *testing.T) {
			now := map[string]bool{}
			for _, g := range strings.Fields(test.have) {
				now[strings.ToLower(g)] = true
			}
			for _, step := range groupSteps(strings.Fields(test.have), strings.Fields(test.want)) {
				g := strings.ToLower(step.group)
				if now[g] == step.attach {
					t.Errorf("a useless step: %v", step)
				}
				if step.attach {
					now[g] = true
				} else {
					delete(now, g)
				}
				if len(now) < 1 || len(now) > maxSecurityGroups {
					t.Errorf("%d groups on the way: %v", len(now), now)
				}
			}
			want := strings.Fields(strings.ToLower(test.want))
			if len(now) != len(want) {
				t.Errorf("ended with %v", now)
			}
			for _, g := range want {
				if !now[g] {
					t.Errorf("%s is missing", g)
				}
			}
		})
	}
}

func TestSpellings(t *testing.T) {
	for _, test := range []struct {
		same sameFunc
		a, b string
		want bool
	}{
		{samePrefix, "10.0.0.5/8", "10.0.0.0/8", true},
		{samePrefix, "FD00:0::/64", "fd00::/64", true},
		{samePrefix, "10.0.0.0/8", "10.0.0.0/9", false},
		{sameAddress, "2620:00FE::FE", "2620:fe::fe", true},
		{sameAddress, "", "10.0.0.1", false},
		{sameDomain, "Corp.example.com.", "corp.example.com", true},
		{sameChecksum, "sha256:AB", "ab", true},
	} {
		if got := test.same(test.a, test.b); got != test.want {
			t.Errorf("%q and %q: %t", test.a, test.b, got)
		}
	}
}

// Configurations that must fail before anything reaches Strato.
func TestInvalidConfigurations(t *testing.T) {
	const uuid = "11111111-1111-1111-1111-111111111111"
	network := func(body string) string {
		return fmt.Sprintf("resource \"strato_network\" \"n\" {\nproject_id = %q\nsite_id = %q\nname = \"n\"\n%s\n}", uuid, uuid, body)
	}
	for name, test := range map[string]struct{ config, message string }{
		"no way to sign in": {`provider "strato" { endpoint = "http://localhost" }` + "\n" + network(""), `No way to sign in`},
		"no OIDC token": {`provider "strato" {
			endpoint = "http://localhost"
			service_account_id = "` + uuid + `"
		}` + "\n" + network(""), `No OIDC token`},
		"no endpoint": {`provider "strato" { token = "t" }` + "\n" + network(""), `No endpoint`},
		"both ways to sign in": {`provider "strato" {
			endpoint = "http://localhost"
			token = "t"
			service_account_id = "` + uuid + `"
		}` + "\n" + network(""), `Two ways to sign in`},
		"a gateway without a subnet": {network(`gateway = "10.0.0.1"`), `gateway needs subnet`},
		"no addresses":               {network(`ipv6_enabled = false`), `needs subnet`},
		"an IPv6 subnet as IPv4":     {network(`subnet = "fd00::/64"`), `must be an IPv4 network`},
		"a taken group name": {fmt.Sprintf(`resource "strato_security_group" "g" {
			project_id = %q
			name = "default"
		}`, uuid), `default`},
		"more vCPUs than the ceiling": {fmt.Sprintf(`resource "strato_vm" "v" {
			project_id = %[1]q
			image_id = %[1]q
			name = "v"
			cpu = 4
			max_cpu = 2
			network_interfaces = [{ network_id = %[1]q }]
		}`, uuid), `Above the ceiling`},
	} {
		t.Run(name, func(t *testing.T) {
			for _, variable := range []string{
				"STRATO_ENDPOINT", "STRATO_TOKEN", "STRATO_SERVICE_ACCOUNT_ID", "ACTIONS_ID_TOKEN_REQUEST_URL",
			} {
				t.Setenv(variable, "")
			}
			testresource.UnitTest(t, testresource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []testresource.TestStep{{
					Config: test.config, PlanOnly: true, ExpectError: regexp.MustCompile(test.message),
				}},
			})
		})
	}
}

// The simulated host of the acceptance tests has no I/O limits, so this uses a
// fake Strato.
func TestVolumeIOLimitsChangeTogether(t *testing.T) {
	const uuid = "11111111-1111-1111-1111-111111111111"
	volume := map[string]any{"id": uuid, "projectId": uuid, "size": gib, "format": "qcow2", "blockMode": "conservative"}
	var sent []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		var out any = map[string]any{"resource": volume, "mutationId": "op"}
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/operations/"):
			out = map[string]any{"status": "succeeded"}
		case r.Method == http.MethodGet:
			out = volume
		case r.Method == http.MethodDelete:
		case r.URL.Path == "/api/volumes":
			volume["name"] = in["name"]
			volume["ioLimits"] = map[string]any{"iopsTotal": in["iopsTotal"], "bpsTotal": in["bpsTotal"]}
		case strings.HasSuffix(r.URL.Path, "/io-limits"):
			sent = append(sent, string(body))
			volume["ioLimits"] = in
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer server.Close()
	step := func(limits string) testresource.TestStep {
		return testresource.TestStep{Config: fmt.Sprintf(`
provider "strato" {
  endpoint = %q
  token    = "t"
}
resource "strato_volume" "v" {
  project_id = %q
  name       = "data"
  size_gib   = 1
  %s
}`, server.URL, uuid, limits)}
	}
	testresource.UnitTest(t, testresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps:                    []testresource.TestStep{step("iops_limit = 5"), step("iops_limit = 5\nbytes_per_second_limit = 9"), step("")},
	})
	if want := []string{`{"iopsTotal":5,"bpsTotal":9}`, `{}`}; !slices.Equal(sent, want) {
		t.Errorf("sent %v, expected %v", sent, want)
	}
}
