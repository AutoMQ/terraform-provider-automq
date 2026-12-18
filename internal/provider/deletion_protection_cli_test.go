package provider

import (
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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "DELETE":
			deletes.Add(1)
			fmt.Fprint(w, "{}")
		case r.Method == "PATCH":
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
	run := func(blocked bool, args ...string) string {
		t.Helper()
		cmd := exec.Command("terraform", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "TF_CLI_CONFIG_FILE="+filepath.Join(dir, "test.tfrc"), "CHECKPOINT_DISABLE=1", "TF_INPUT=0", "TF_CLI_ARGS=-no-color")
		output, err := cmd.CombinedOutput()
		log := string(output)
		if blocked {
			require.Error(t, err, log)
			require.Contains(t, log, "Kafka instance deletion blocked")
			require.Zero(t, deletes.Load())
		} else {
			require.NoError(t, err, log)
		}
		return log
	}
	write("main.tf", instance)
	run(false, "import", "automq_kafka_instance.test", "env-test@inst-test")
	run(false, "apply", "-auto-approve")
	require.Zero(t, patches.Load())
	instanceUpdated := strings.Replace(instance, "original", "updated", 1)
	write("main.tf", instanceUpdated)
	run(false, "apply", "-auto-approve")
	require.Equal(t, int32(1), patches.Load())
	run(true, "destroy", "-auto-approve")
	write("main.tf", "")
	run(true, "apply", "-auto-approve")
	disabled := strings.Replace(instanceUpdated, "deletion_protection = true", "deletion_protection = false", 1)
	write("main.tf", strings.Replace(disabled, `"example.org"`, `timestamp() == "" ? "unused.org" : "example.org"`, 1))
	require.Contains(t, run(true, "apply", "-auto-approve"), "forces replacement")
	write("main.tf", disabled)
	run(false, "apply", "-auto-approve")
	require.Equal(t, int32(1), patches.Load())
	run(false, "destroy", "-auto-approve")
	require.Equal(t, int32(1), deletes.Load())
}
