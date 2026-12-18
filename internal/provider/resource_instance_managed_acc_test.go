package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// Runs against a local CMP so the Terraform CLI can check state consistency in CI.
func TestAccInstanceManagedInputs(t *testing.T) {
	var mu sync.Mutex
	var creates, updates, deletes int
	var instance map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/instances":
			creates++
			if err := json.NewDecoder(r.Body).Decode(&instance); err != nil {
				t.Error(err)
				http.Error(w, "invalid create", 400)
				return
			}
			instance["instanceId"] = "kf-test"
			instance["state"] = "Running"
			instance["gmtCreate"] = "2026-01-01T00:00:00Z"
			instance["gmtModified"] = instance["gmtCreate"]
			spec, ok := instance["spec"].(map[string]any)
			if !ok {
				t.Error("missing spec")
				http.Error(w, "missing spec", 400)
				return
			}
			if spec["dnsZoneType"] != "PUBLIC" {
				t.Errorf("expected PUBLIC dnsZoneType, got %v", spec["dnsZoneType"])
			}
			for _, key := range []string{"dnsZone", "instanceRole", "keyPair", "dataBuckets"} {
				if _, sent := spec[key]; sent {
					t.Errorf("managed field %s must be omitted from POST", key)
				}
			}
			spec["dnsZone"] = "ZMANAGED"
			spec["keyPair"] = "managed-key"
			spec["instanceRole"] = "managed-role"
			spec["dataBuckets"] = []map[string]string{{"bucketName": "managed-bucket"}}
		case "PATCH /api/v1/instances/kf-test":
			updates++
			var patch map[string]any
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil || len(patch) != 1 || patch["description"] != "updated" {
				t.Errorf("unexpected PATCH %v (%v)", patch, err)
			}
			instance["description"] = patch["description"]
		case "GET /api/v1/instances/kf-test/endpoints":
			_, _ = w.Write([]byte(`{"list":[{"name":"default","networkType":"VPC","protocol":"PLAINTEXT","bootstrapServers":"test.local:9092"}]}`))
			return
		case "DELETE /api/v1/instances/kf-test":
			deletes++
			instance = nil
		case "GET /api/v1/instances/kf-test":
			if instance == nil {
				http.Error(w, `{"error":{"code":"NotFound"}}`, 404)
				return
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		if err := json.NewEncoder(w).Encode(instance); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	const address = "automq_kafka_instance.example"
	config := func(description, inputs string, protected bool) string {
		return fmt.Sprintf(`
provider "automq" {
 automq_byoc_endpoint = %q
 automq_byoc_access_key_id = "local"
 automq_byoc_secret_key = "local"
}
resource "automq_kafka_instance" "example" {
 environment_id = "env-local"
 name = "automq-example"
 version = "5.3.5"
 description = %q
 deletion_protection = %t
 compute_specs = {
   reserved_aku = 6
   pricing_mode = "SubscriptionBased"
   deploy_type = "IAAS"
   dns_zone_type = "PUBLIC"
   networks = [{zone="us-east-1a",subnets=["subnet-aaaaaa"]}]
   %s
 }
 features = {
   wal_mode = "EBSWAL"
   security = {authentication_methods=["anonymous"],transit_encryption_modes=["plaintext"]}
   schema_registry_enabled = true
 }
}`, server.URL, description, protected, inputs)
	}
	check := resource.ComposeTestCheckFunc(
		resource.TestCheckResourceAttr(address, "compute_specs.dns_zone", "ZMANAGED"),
		resource.TestCheckResourceAttr(address, "compute_specs.dns_zone_type", "PUBLIC"),
		resource.TestCheckResourceAttr(address, "compute_specs.instance_role", "managed-role"),
		resource.TestCheckResourceAttr(address, "compute_specs.key_pair", "managed-key"),
		resource.TestCheckResourceAttr(address, "compute_specs.data_buckets.0.bucket_name", "managed-bucket"))
	steps := []resource.TestStep{{Config: config("initial", "", true), Check: resource.ComposeTestCheckFunc(check, resource.TestCheckResourceAttr(address, "deletion_protection", "true"))}}
	for _, input := range []string{`dns_zone = ""`, `key_pair = "   "`, `instance_role = ""`, `data_buckets = []`} {
		steps = append(steps, resource.TestStep{Config: config("initial", input, true), PlanOnly: true, ExpectError: regexp.MustCompile("Invalid managed resource configuration")})
	}
	const managed = "dns_zone = null, instance_role = null, key_pair = null, data_buckets = null"
	updated := config("updated", managed, true)
	steps = append(steps, resource.TestStep{
		Config: updated,
		ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
		}},
		Check: resource.ComposeTestCheckFunc(check, resource.TestCheckResourceAttr(address, "deletion_protection", "true"), func(_ *terraform.State) error {
			mu.Lock()
			defer mu.Unlock()
			if creates != 1 || updates != 1 || deletes != 0 {
				return fmt.Errorf("expected one create and one in-place update, got POST=%d PATCH=%d DELETE=%d", creates, updates, deletes)
			}
			return nil
		}),
	}, resource.TestStep{Config: updated, PlanOnly: true}, resource.TestStep{
		Config: config("updated", managed, false), Check: resource.TestCheckResourceAttr(address, "deletion_protection", "false"),
	})
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Steps: steps})
}
