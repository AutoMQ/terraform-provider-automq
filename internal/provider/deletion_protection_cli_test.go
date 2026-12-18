package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	bin := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(bin, "terraform-provider-automq"), "../..")
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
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
	const blocked = "Kafka instance deletion blocked"
	const separate = "Disable deletion protection separately"
	const address = "automq_kafka_instance.test"
	const flag = "deletion_protection = true"
	const timeout = `timeouts { create = "90m" }`
	omitted := strings.Replace(instance, flag, "", 1)
	disabled := strings.Replace(instance, flag, "deletion_protection = false", 1)
	updated := strings.Replace(instance, "original", "updated", 1)
	withTimeout := strings.Replace(instance, flag, flag+"\n"+timeout, 1)
	for _, scenario := range []string{"legacy", "omission", "destroy", "remove", "replacement", "lateDisable", "disableWithReplacement", "disableWithPatch", "disableWithTimeout", "patchFailure", "staleRead", "timeouts", "disableThenDestroy"} {
		t.Run(scenario, func(t *testing.T) {
			var deletes, patches atomic.Int32

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == "DELETE":
					deletes.Add(1)
					fmt.Fprint(w, "{}")
				case r.Method == "PATCH":
					if scenario == "patchFailure" {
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
					if patches.Load() > 0 && scenario != "staleRead" {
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
			write := func(name, content string) {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0600))
			}
			write("test.tfrc", fmt.Sprintf(`provider_installation {
 dev_overrides { "automq/automq" = %q }
}`, bin))
			write("provider.tf", fmt.Sprintf(`terraform {
 required_providers { automq = { source = "automq/automq" } }
}
provider "automq" {
 automq_byoc_endpoint = %q
 automq_byoc_access_key_id = "mock"
 automq_byoc_secret_key = "mock"
}`, server.URL))
			run := func(wantError string, args ...string) string {
				t.Helper()
				cmd := exec.Command("terraform", args...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "TF_CLI_CONFIG_FILE="+filepath.Join(dir, "test.tfrc"), "CHECKPOINT_DISABLE=1", "TF_INPUT=0", "TF_CLI_ARGS=-no-color")
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				output, err := cmd.Output()
				log := string(output) + stderr.String()
				if wantError != "" {
					require.Error(t, err, log)
					require.Contains(t, log, wantError)
					require.Zero(t, deletes.Load())
				} else {
					require.NoError(t, err, log)
				}
				return string(output)
			}
			protected := func(want bool) {
				t.Helper()
				var state struct {
					Values struct {
						Root struct {
							Resources []struct {
								Values struct {
									Protected *bool `json:"deletion_protection"`
								}
							}
						} `json:"root_module"`
					}
				}
				require.NoError(t, json.Unmarshal([]byte(run("", "show", "-json")), &state))
				require.Len(t, state.Values.Root.Resources, 1)
				require.NotNil(t, state.Values.Root.Resources[0].Values.Protected)
				require.Equal(t, want, *state.Values.Root.Resources[0].Values.Protected)
			}
			apply := func(config string) { t.Helper(); write("main.tf", config); run("", "apply", "-auto-approve") }
			write("main.tf", instance)
			run("", "import", address, "env-test@inst-test")
			protected(false)
			if scenario == "legacy" {
				write("main.tf", omitted)
				// Only the upgrade fixture needs the raw snapshot format.
				raw, err := os.ReadFile(filepath.Join(dir, "terraform.tfstate"))
				require.NoError(t, err)
				old := regexp.MustCompile(`"deletion_protection"[[:space:]]*:[[:space:]]*false,`).ReplaceAll(raw, nil)
				require.NotContains(t, string(old), "deletion_protection")
				write("terraform.tfstate", string(old))
				run("", "refresh")
				protected(false)
				run("", "plan", "-detailed-exitcode")
				return
			}
			apply(instance)
			protected(true)
			require.Zero(t, patches.Load())
			switch scenario {
			case "omission":
				apply(omitted)
				protected(false)
			case "destroy":
				run(blocked, "destroy", "-auto-approve")
			case "remove":
				write("main.tf", "")
				run(blocked, "apply", "-auto-approve")
			case "replacement":
				write("main.tf", strings.Replace(instance, `"example.org"`, `timestamp() == "" ? "unused.org" : "example.org"`, 1))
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
			case "lateDisable":
				write("main.tf", strings.Replace(updated, flag, `deletion_protection = timestamp() == ""`, 1))
				run(separate, "apply", "-auto-approve")
				protected(true)
			case "disableWithPatch", "disableWithTimeout", "disableWithReplacement":
				mixed := strings.Replace(disabled, "original", "updated", 1)
				if scenario == "disableWithTimeout" {
					mixed = strings.Replace(withTimeout, flag, "deletion_protection = false", 1)
				}
				if scenario == "disableWithReplacement" {
					mixed = strings.Replace(disabled, "example.org", "other.org", 1)
				}
				write("main.tf", mixed)
				run(separate, "plan")
				protected(true)
			case "patchFailure", "staleRead":
				write("main.tf", updated)
				message := "Unable to update Kafka instance"
				if scenario == "staleRead" {
					message = "inconsistent result"
				}
				run(message, "apply", "-auto-approve")
				protected(true)
				run(blocked, "destroy", "-auto-approve")
				return
			case "timeouts":
				apply(withTimeout)
				apply(instance)
				protected(true)
				run("", "plan", "-detailed-exitcode")
			case "disableThenDestroy":
				apply(disabled)
				protected(false)
				run("", "destroy", "-auto-approve")
				require.Equal(t, int32(1), deletes.Load())
			}
			require.Zero(t, patches.Load())
		})
	}
}
