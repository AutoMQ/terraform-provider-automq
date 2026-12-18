package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

// Run with TF_ACC=1 go test ./internal/provider -run TestDeletionProtectionCLI.
func TestDeletionProtectionCLI(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run Terraform CLI")
	}
	var deletes, patches atomic.Int32
	var rejectPatch atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "DELETE":
			deletes.Add(1)
			fmt.Fprint(w, "{}")
		case r.Method == "PATCH":
			if rejectPatch.Load() {
				http.Error(w, `{"error":{"code":"Rejected","message":"test refusal"}}`, http.StatusBadRequest)
				return
			}
			patches.Add(1)
			fmt.Fprint(w, "{}")
		case deletes.Load() > 0:
			http.Error(w, "{}", 404)
		case strings.HasSuffix(r.URL.Path, "/endpoints"):
			fmt.Fprint(w, `{"list":[]}`)
		case r.Method == "GET":
			description := "original"
			if patches.Load() > 0 {
				description = "updated"
			}
			fmt.Fprintf(w, `{
"description":%q,"instanceId":"inst-test","name":"test-instance","version":"5.3.5","state":"Running",
"spec":{"pricingMode":"SubscriptionBased","reservedAku":6,"deployType":"IAAS","dnsZone":"example.org","networks":[{"zone":"us-east-1a","subnet":"subnet-a"}]},
"features":{"walMode":"EBSWAL","security":{"authenticationMethods":["anonymous"],"transitEncryptionModes":["plaintext"],"dataEncryptionMode":"NONE","tlsHostnameValidationEnabled":true}}
}`, description)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "terraform-provider-automq"), "../..")
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0600))
	}
	write("test.tfrc", fmt.Sprintf(`provider_installation {
 dev_overrides { "automq/automq" = %q }
}`, dir))
	write("provider.tf", fmt.Sprintf(`terraform {
 required_providers { automq = { source = "automq/automq" } }
}
provider "automq" {
 automq_byoc_endpoint = %q
 automq_byoc_access_key_id = "mock"
 automq_byoc_secret_key = "mock"
}`, server.URL))
	const instance = `resource "automq_kafka_instance" "test" {
 environment_id = "env-test"
 name = "test-instance"
description = "original"
 version = "5.3.5"
 deletion_protection = true
 compute_specs = {
   reserved_aku = 6
   deploy_type = "IAAS"
   dns_zone = "example.org"
   networks = [{zone="us-east-1a", subnets=["subnet-a"]}]
 }
 features = {
   wal_mode = "EBSWAL"
   security = { authentication_methods=["anonymous"], transit_encryption_modes=["plaintext"] }
 }
}
`
	run := func(wantError string, args ...string) string {
		t.Helper()
		cmd := exec.Command("terraform", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "TF_CLI_CONFIG_FILE="+filepath.Join(dir, "test.tfrc"), "CHECKPOINT_DISABLE=1", "TF_INPUT=0", "TF_CLI_ARGS=-no-color")
		output, err := cmd.CombinedOutput()
		log := string(output)
		if wantError != "" {
			require.Error(t, err, log)
			require.Contains(t, log, wantError)
			require.Zero(t, deletes.Load())
		} else {
			require.NoError(t, err, log)
		}
		return log
	}
	const blocked = "Kafka instance deletion blocked"
	const address = "automq_kafka_instance.test"
	// Read the persisted state, including after a failed apply.
	state := func() map[string]any {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, "terraform.tfstate"))
		require.NoError(t, err)
		var snapshot map[string]any
		require.NoError(t, json.Unmarshal(raw, &snapshot))
		return snapshot
	}
	attributes := func(snapshot map[string]any) map[string]any {
		t.Helper()
		resources, ok := snapshot["resources"].([]any)
		require.True(t, ok)
		require.Len(t, resources, 1)
		res, ok := resources[0].(map[string]any)
		require.True(t, ok)
		instances, ok := res["instances"].([]any)
		require.True(t, ok)
		require.Len(t, instances, 1)
		inst, ok := instances[0].(map[string]any)
		require.True(t, ok)
		attrs, ok := inst["attributes"].(map[string]any)
		require.True(t, ok)
		return attrs
	}
	protected := func(want bool) { t.Helper(); require.Equal(t, want, attributes(state())["deletion_protection"]) }
	const flag = "deletion_protection = true"
	const timeout = `timeouts { create = "90m" }`
	omitted := strings.Replace(instance, flag, "", 1)
	write("main.tf", omitted)
	run("", "import", address, "env-test@inst-test")
	protected(false)
	// Simulate pre-feature state with no protection attribute.
	legacy := state()
	delete(attributes(legacy), "deletion_protection")
	raw, err := json.Marshal(legacy)
	require.NoError(t, err)
	write("terraform.tfstate", string(raw))
	run("", "refresh")
	protected(false)
	run("", "plan", "-detailed-exitcode")
	write("main.tf", instance)
	run("", "apply", "-auto-approve")
	protected(true)
	write("main.tf", omitted)
	run("", "apply", "-auto-approve")
	protected(false)
	write("main.tf", instance)
	run("", "apply", "-auto-approve")
	protected(true)
	require.Zero(t, patches.Load())
	updated := strings.Replace(instance, "original", "updated", 1)
	disabled := strings.Replace(updated, flag, "deletion_protection = false", 1)
	rejectPatch.Store(true)
	write("main.tf", disabled)
	run("Unable to update Kafka instance", "apply", "-auto-approve")
	protected(true)
	run(blocked, "destroy", "-auto-approve")
	rejectPatch.Store(false)
	write("main.tf", strings.Replace(updated, flag, flag+"\n "+timeout, 1))
	run("", "apply", "-auto-approve")
	protected(true)
	require.Equal(t, int32(1), patches.Load())
	run(blocked, "destroy", "-auto-approve")
	write("main.tf", "")
	run(blocked, "apply", "-auto-approve")
	write("main.tf", strings.Replace(disabled, `"example.org"`, `timestamp() == "" ? "unused.org" : "example.org"`, 1))
	run("", "plan", "-out=replace.tfplan")
	var plan struct {
		ResourceChanges []struct {
			Address string
			Change  struct{ Actions []string }
		} `json:"resource_changes"`
	}
	require.NoError(t, json.Unmarshal([]byte(run("", "show", "-json", "replace.tfplan")), &plan))
	require.Len(t, plan.ResourceChanges, 1)
	require.Equal(t, address, plan.ResourceChanges[0].Address)
	require.Equal(t, []string{"delete", "create"}, plan.ResourceChanges[0].Change.Actions)
	run(blocked, "apply", "replace.tfplan")
	protected(true)
	// Remove only timeouts, then disable protection and add timeouts together.
	write("main.tf", updated)
	run("", "apply", "-auto-approve")
	protected(true)
	write("main.tf", strings.Replace(disabled, "deletion_protection = false", "deletion_protection = false\n "+timeout, 1))
	run("", "apply", "-auto-approve")
	protected(false)
	run("", "plan", "-detailed-exitcode")
	require.Equal(t, int32(1), patches.Load())
	run("", "destroy", "-auto-approve")
	require.Equal(t, int32(1), deletes.Load())
}
