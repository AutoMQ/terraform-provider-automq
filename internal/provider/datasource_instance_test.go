package provider

import (
	"context"
	"fmt"
	"terraform-provider-automq/client"
	"terraform-provider-automq/internal/models"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/stretchr/testify/assert"
)

func TestKafkaInstanceDataSourceSchema(t *testing.T) {
	ds := NewKafkaInstanceDataSource()

	req := datasource.SchemaRequest{}
	resp := &datasource.SchemaResponse{}

	ds.Schema(context.Background(), req, resp)

	assert.False(t, resp.Diagnostics.HasError(), "Schema should not have errors")

	// Verify that file_system_param is present in compute_specs
	computeSpecs, exists := resp.Schema.Attributes["compute_specs"]
	assert.True(t, exists, "compute_specs should exist in schema")

	computeSpecsNested, ok := computeSpecs.(schema.SingleNestedAttribute)
	if !ok {
		t.Fatalf("compute_specs has unexpected type %T", computeSpecs)
	}
	dnsZoneType, exists := computeSpecsNested.Attributes["dns_zone_type"]
	assert.True(t, exists, "dns_zone_type should exist in compute_specs")
	dnsZoneTypeAttr, ok := dnsZoneType.(schema.StringAttribute)
	if !ok {
		t.Fatalf("dns_zone_type has unexpected type %T", dnsZoneType)
	}
	assert.True(t, dnsZoneTypeAttr.IsComputed(), "dns_zone_type should be computed")
	fileSystemParam, exists := computeSpecsNested.Attributes["file_system_param"]
	assert.True(t, exists, "file_system_param should exist in compute_specs")

	// Verify file_system_param attributes
	fileSystemParamNested, ok := fileSystemParam.(schema.SingleNestedAttribute)
	if !ok {
		t.Fatalf("file_system_param has unexpected type %T", fileSystemParam)
	}

	_, exists = fileSystemParamNested.Attributes["throughput_mibps_per_file_system"]
	assert.True(t, exists, "throughput_mibps_per_file_system should exist")

	_, exists = fileSystemParamNested.Attributes["file_system_count"]
	assert.True(t, exists, "file_system_count should exist")

	_, exists = fileSystemParamNested.Attributes["security_groups"]
	assert.True(t, exists, "security_groups should exist")

	subnetIDs, exists := fileSystemParamNested.Attributes["subnet_ids"]
	assert.True(t, exists, "subnet_ids should exist")
	subnetIDsAttr, ok := subnetIDs.(schema.ListAttribute)
	if !ok {
		t.Fatalf("subnet_ids has unexpected type %T", subnetIDs)
	}
	assert.True(t, subnetIDsAttr.IsComputed(), "subnet_ids should be computed")

	// Verify WAL mode description includes FSWAL
	features, exists := resp.Schema.Attributes["features"]
	assert.True(t, exists, "features should exist in schema")

	featuresNested, ok := features.(schema.SingleNestedAttribute)
	if !ok {
		t.Fatalf("features has unexpected type %T", features)
	}
	walMode, exists := featuresNested.Attributes["wal_mode"]
	assert.True(t, exists, "wal_mode should exist in features")

	walModeAttr, ok := walMode.(schema.StringAttribute)
	if !ok {
		t.Fatalf("wal_mode has unexpected type %T", walMode)
	}
	assert.Contains(t, walModeAttr.MarkdownDescription, "FSWAL", "wal_mode description should mention FSWAL")
}

func TestAccKafkaInstanceDataSource(t *testing.T) {
	env := loadAccConfig(t)
	env.requireVM(t)
	ensureAccTimeout(t)
	suffix := generateRandomSuffix()
	net, ok := env.firstVMNetwork()
	if !ok {
		t.Skip("Skipping data source test: acc.config.networks missing zone/subnet for VM")
	}
	if len(net.Subnets) == 0 {
		t.Skip("Skipping data source test: acc.config.networks requires at least one subnet for VM")
	}
	subnet := net.Subnets[0]

	// First create an instance that we can reference
	instanceConfig := map[string]interface{}{
		"environment_id": env.EnvironmentID,
		"name":           fmt.Sprintf("test-instance-%s", suffix),
		"description":    "Test instance for data source testing",
		"version":        "1.3.10",
		"reserved_aku":   6,
		"zone":           net.Zone,
		"subnet":         subnet,
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		PreCheck:                 func() { testAccPreCheck(t) },
		Steps: []resource.TestStep{
			// Create the instance
			{
				Config: testAccKafkaInstanceResourceConfig(instanceConfig, env),
			},
			// Test reading by ID
			{
				Config: testAccKafkaInstanceDataSourceConfigById(instanceConfig, env),
				Check: resource.ComposeAggregateTestCheckFunc(
					// Verify basic attributes
					resource.TestCheckResourceAttr("data.automq_kafka_instance.test", "name", instanceConfig["name"].(string)),               //nolint:forcetypeassert
					resource.TestCheckResourceAttr("data.automq_kafka_instance.test", "description", instanceConfig["description"].(string)), //nolint:forcetypeassert
					resource.TestCheckResourceAttr("data.automq_kafka_instance.test", "version", instanceConfig["version"].(string)),         //nolint:forcetypeassert

					// Verify compute specs
					resource.TestCheckResourceAttr("data.automq_kafka_instance.test", "compute_specs.reserved_aku", fmt.Sprintf("%d", instanceConfig["reserved_aku"])),
					resource.TestCheckResourceAttr("data.automq_kafka_instance.test", "compute_specs.networks.0.zone", instanceConfig["zone"].(string)),        //nolint:forcetypeassert
					resource.TestCheckResourceAttr("data.automq_kafka_instance.test", "compute_specs.networks.0.subnets.0", instanceConfig["subnet"].(string)), //nolint:forcetypeassert

					// Verify computed fields are set
					resource.TestCheckResourceAttrSet("data.automq_kafka_instance.test", "status"),
					resource.TestCheckResourceAttrSet("data.automq_kafka_instance.test", "created_at"),
					resource.TestCheckResourceAttrSet("data.automq_kafka_instance.test", "last_updated"),

					// Verify features
					resource.TestCheckResourceAttrSet("data.automq_kafka_instance.test", "features.wal_mode"),
					resource.TestCheckResourceAttrSet("data.automq_kafka_instance.test", "features.security.authentication_methods.#"),
					resource.TestCheckResourceAttrSet("data.automq_kafka_instance.test", "features.security.transit_encryption_modes.#"),
					resource.TestCheckResourceAttrSet("data.automq_kafka_instance.test", "features.security.data_encryption_mode"),

					// Verify endpoints
					resource.TestCheckResourceAttrSet("data.automq_kafka_instance.test", "endpoints.#"),
					resource.TestCheckResourceAttrSet("data.automq_kafka_instance.test", "endpoints.0.display_name"),
					resource.TestCheckResourceAttrSet("data.automq_kafka_instance.test", "endpoints.0.network_type"),
					resource.TestCheckResourceAttrSet("data.automq_kafka_instance.test", "endpoints.0.protocol"),
					resource.TestCheckResourceAttrSet("data.automq_kafka_instance.test", "endpoints.0.bootstrap_servers"),
				),
			},
			// Test reading by name
			{
				Config: testAccKafkaInstanceDataSourceConfigByName(instanceConfig, env),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.automq_kafka_instance.test", "name", instanceConfig["name"].(string)), //nolint:forcetypeassert
					resource.TestCheckResourceAttrSet("data.automq_kafka_instance.test", "id"),
				),
			},
		},
	})
}

func testAccKafkaInstanceResourceConfig(config map[string]interface{}, env accConfig) string {
	environmentID, _ := config["environment_id"].(string)
	name, _ := config["name"].(string)
	description, _ := config["description"].(string)
	version, _ := config["version"].(string)
	reservedAku, _ := config["reserved_aku"].(int)
	zone, _ := config["zone"].(string)
	subnet, _ := config["subnet"].(string)

	return fmt.Sprintf(`
provider "automq" {
  automq_byoc_endpoint      = %q
  automq_byoc_access_key_id = %q
  automq_byoc_secret_key    = %q
}

resource "automq_kafka_instance" "test" {
  environment_id = %q
  name           = %q
  description    = %q
  version        = %q

  compute_specs = {
    reserved_aku = %d
    networks = [
      {
        zone    = %q
        subnets = [%q]
      }
    ]
  }

  features = {
    wal_mode = "EBSWAL"
    security = {
      authentication_methods   = ["anonymous", "sasl"]
      transit_encryption_modes = ["plaintext"]
    }
  }
}
`,
		env.Endpoint,
		env.AccessKeyID,
		env.SecretKey,
		environmentID,
		name,
		description,
		version,
		reservedAku,
		zone,
		subnet,
	)
}

func testAccKafkaInstanceDataSourceConfigById(config map[string]interface{}, env accConfig) string {
	environmentID, _ := config["environment_id"].(string)
	return fmt.Sprintf(`
%s

data "automq_kafka_instance" "test" {
  environment_id = %q
  id             = automq_kafka_instance.test.id
}
`,
		testAccKafkaInstanceResourceConfig(config, env),
		environmentID,
	)
}

func testAccKafkaInstanceDataSourceConfigByName(config map[string]interface{}, env accConfig) string {
	environmentID, _ := config["environment_id"].(string)
	name, _ := config["name"].(string)
	return fmt.Sprintf(`
%s

data "automq_kafka_instance" "test" {
  environment_id = %q
  name           = %q
}
`,
		testAccKafkaInstanceResourceConfig(config, env),
		environmentID,
		name,
	)
}

func TestKafkaInstanceDataSourceSchema_PricingFields(t *testing.T) {
	ds := NewKafkaInstanceDataSource()

	req := datasource.SchemaRequest{}
	resp := &datasource.SchemaResponse{}

	ds.Schema(context.Background(), req, resp)

	assert.False(t, resp.Diagnostics.HasError(), "Schema should not have errors")

	computeSpecs, exists := resp.Schema.Attributes["compute_specs"]
	assert.True(t, exists, "compute_specs should exist in schema")

	computeSpecsNested, ok := computeSpecs.(schema.SingleNestedAttribute)
	if !ok {
		t.Fatalf("compute_specs has unexpected type %T", computeSpecs)
	}

	// Verify pricing_mode exists and is computed
	pricingMode, exists := computeSpecsNested.Attributes["pricing_mode"]
	assert.True(t, exists, "pricing_mode should exist in compute_specs")
	pricingModeAttr, ok := pricingMode.(schema.StringAttribute)
	if !ok {
		t.Fatalf("pricing_mode has unexpected type %T", pricingMode)
	}
	assert.True(t, pricingModeAttr.IsComputed(), "pricing_mode should be computed")

	// Verify reserved_node_count exists and is computed
	reservedNodeCount, exists := computeSpecsNested.Attributes["reserved_node_count"]
	assert.True(t, exists, "reserved_node_count should exist in compute_specs")
	reservedNodeCountAttr, ok := reservedNodeCount.(schema.Int64Attribute)
	if !ok {
		t.Fatalf("reserved_node_count has unexpected type %T", reservedNodeCount)
	}
	assert.True(t, reservedNodeCountAttr.IsComputed(), "reserved_node_count should be computed")

	// Verify instance_types exists and is computed
	instanceTypes, exists := computeSpecsNested.Attributes["instance_types"]
	assert.True(t, exists, "instance_types should exist in compute_specs")
	instanceTypesAttr, ok := instanceTypes.(schema.ListAttribute)
	if !ok {
		t.Fatalf("instance_types has unexpected type %T", instanceTypes)
	}
	assert.True(t, instanceTypesAttr.IsComputed(), "instance_types should be computed")

	// Verify schedule_spec exists so the shared compute model matches the data source schema.
	scheduleSpec, exists := computeSpecsNested.Attributes["schedule_spec"]
	assert.True(t, exists, "schedule_spec should exist in compute_specs")
	scheduleSpecAttr, ok := scheduleSpec.(schema.StringAttribute)
	if !ok {
		t.Fatalf("schedule_spec has unexpected type %T", scheduleSpec)
	}
	assert.True(t, scheduleSpecAttr.IsComputed(), "schedule_spec should be computed")

	loadBalancerSubnets, exists := computeSpecsNested.Attributes["kubernetes_load_balancer_subnets"]
	assert.True(t, exists, "kubernetes_load_balancer_subnets should exist in compute_specs")
	loadBalancerSubnetsAttr, ok := loadBalancerSubnets.(schema.ListAttribute)
	if !ok {
		t.Fatalf("kubernetes_load_balancer_subnets has unexpected type %T", loadBalancerSubnets)
	}
	assert.True(t, loadBalancerSubnetsAttr.IsComputed(), "kubernetes_load_balancer_subnets should be computed")

	keyPair, exists := computeSpecsNested.Attributes["key_pair"]
	assert.True(t, exists, "key_pair should exist in compute_specs")
	keyPairAttr, ok := keyPair.(schema.StringAttribute)
	if !ok {
		t.Fatalf("key_pair has unexpected type %T", keyPair)
	}
	assert.True(t, keyPairAttr.IsComputed(), "key_pair should be computed")
}

func TestApplyInstanceConfigsToDataSourceModelInitializesMissingFeatures(t *testing.T) {
	model := &models.KafkaInstanceModel{}
	configKey := "auto.create.topics.enable"
	configValue := "false"

	applyInstanceConfigsToDataSourceModel(model, []client.ConfigItemParam{
		{Key: &configKey, Value: &configValue},
	})

	if assert.NotNil(t, model.Features) {
		assert.Equal(t, types.StringValue(configValue), model.Features.InstanceConfigs.Elements()[configKey])
	}
}
