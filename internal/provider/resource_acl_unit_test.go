package provider

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"terraform-provider-automq/client"
	"terraform-provider-automq/internal/models"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKafkaAclImportStateInitializesLogicalIdentity(t *testing.T) {
	aclResource := &KafkaAclResource{}
	var schemaResp resource.SchemaResponse
	aclResource.Schema(context.Background(), resource.SchemaRequest{}, &schemaResp)
	require.False(t, schemaResp.Diagnostics.HasError(), "unexpected schema diagnostics: %v", schemaResp.Diagnostics)

	importResp := resource.ImportStateResponse{State: tfsdk.State{
		Schema: schemaResp.Schema,
		Raw:    tftypes.NewValue(schemaResp.Schema.Type().TerraformType(context.Background()), nil),
	}}
	aclResource.ImportState(context.Background(), resource.ImportStateRequest{
		ID: "env-test@kf-test@orders-writer|TOPIC|ALLOW|orders|LITERAL|PRODUCE",
	}, &importResp)
	require.False(t, importResp.Diagnostics.HasError(), "unexpected import diagnostics: %v", importResp.Diagnostics)

	var state models.KafkaAclResourceModel
	stateDiags := importResp.State.Get(context.Background(), &state)
	require.False(t, stateDiags.HasError(), "failed to decode prepared import state: %v", stateDiags)
	assert.Equal(t, types.StringValue("env-test"), state.EnvironmentID)
	assert.Equal(t, types.StringValue("kf-test"), state.KafkaInstance)
	assert.Equal(t, types.StringValue("orders-writer|TOPIC|ALLOW|orders"), state.ID)
	assert.Equal(t, types.StringValue("User:orders-writer"), state.Principal)
	assert.Equal(t, types.StringValue("TOPIC"), state.ResourceType)
	assert.Equal(t, types.StringValue("orders"), state.ResourceName)
	assert.Equal(t, types.StringValue("LITERAL"), state.PatternType)
	assert.Equal(t, types.StringValue("PRODUCE"), state.OperationGroup)
	assert.Equal(t, types.StringValue("ALLOW"), state.Permission)
}

func TestKafkaAclImportStateRejectsInvalidIDs(t *testing.T) {
	aclResource := &KafkaAclResource{}
	var schemaResp resource.SchemaResponse
	aclResource.Schema(context.Background(), resource.SchemaRequest{}, &schemaResp)
	require.False(t, schemaResp.Diagnostics.HasError(), "unexpected schema diagnostics: %v", schemaResp.Diagnostics)

	tests := map[string]string{
		"missing resource context": "orders-writer|TOPIC|ALLOW|orders|LITERAL|PRODUCE",
		"missing identity field":   "env-test@kf-test@orders-writer|TOPIC|ALLOW|orders|LITERAL",
		"invalid identity escape":  "env-test@kf-test@orders%ZZwriter|TOPIC|ALLOW|orders|LITERAL|PRODUCE",
		"unsupported operation":    "env-test@kf-test@orders-writer|GROUP|ALLOW|orders|LITERAL|CONSUME",
	}

	for name, importID := range tests {
		t.Run(name, func(t *testing.T) {
			importResp := resource.ImportStateResponse{State: tfsdk.State{
				Schema: schemaResp.Schema,
				Raw:    tftypes.NewValue(schemaResp.Schema.Type().TerraformType(context.Background()), nil),
			}}
			aclResource.ImportState(context.Background(), resource.ImportStateRequest{ID: importID}, &importResp)
			require.True(t, importResp.Diagnostics.HasError(), "expected import ID %q to be rejected", importID)
		})
	}
}

func TestKafkaAclValidateConfigRejectsDescribeTransactionalID(t *testing.T) {
	aclResource := &KafkaAclResource{}
	var schemaResp resource.SchemaResponse
	aclResource.Schema(context.Background(), resource.SchemaRequest{}, &schemaResp)
	require.False(t, schemaResp.Diagnostics.HasError())

	config := tfsdk.Config{
		Schema: schemaResp.Schema,
		Raw: tftypes.NewValue(schemaResp.Schema.Type().TerraformType(context.Background()), map[string]tftypes.Value{
			"environment_id":    tftypes.NewValue(tftypes.String, "env-test"),
			"kafka_instance_id": tftypes.NewValue(tftypes.String, "kf-test"),
			"id":                tftypes.NewValue(tftypes.String, nil),
			"resource_type":     tftypes.NewValue(tftypes.String, "TRANSACTIONAL_ID"),
			"resource_name":     tftypes.NewValue(tftypes.String, "resource"),
			"pattern_type":      tftypes.NewValue(tftypes.String, "LITERAL"),
			"principal":         tftypes.NewValue(tftypes.String, "User:monitor"),
			"operation_group":   tftypes.NewValue(tftypes.String, "DESCRIBE"),
			"permission":        tftypes.NewValue(tftypes.String, "ALLOW"),
		}),
	}
	resp := resource.ValidateConfigResponse{}
	aclResource.ValidateConfig(context.Background(), resource.ValidateConfigRequest{Config: config}, &resp)
	require.True(t, resp.Diagnostics.HasError())
}

func TestKafkaAclReadUsesCompleteLogicalIdentity(t *testing.T) {
	wildcardHost := "*"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		response := client.PageNumResultKafkaAclBindingVO{
			List: []client.KafkaAclBindingVO{
				newProviderTestKafkaAcl("orders-writer", wildcardHost, "TOPIC", "orders", "LITERAL", "CONSUME", "ALLOW"),
				newProviderTestKafkaAcl("orders-writer", wildcardHost, "TOPIC", "orders", "LITERAL", "PRODUCE", "ALLOW"),
			},
		}
		require.NoError(t, json.NewEncoder(w).Encode(response))
	}))
	defer server.Close()

	api, err := client.NewClient(context.Background(), server.URL, client.AuthCredentials{AccessKeyID: "key", SecretAccessKey: "secret"})
	require.NoError(t, err)
	api.MaxRetries = 0
	aclResource := &KafkaAclResource{client: api}
	var schemaResp resource.SchemaResponse
	aclResource.Schema(context.Background(), resource.SchemaRequest{}, &schemaResp)
	require.False(t, schemaResp.Diagnostics.HasError())

	state := tfsdk.State{
		Schema: schemaResp.Schema,
		Raw:    tftypes.NewValue(schemaResp.Schema.Type().TerraformType(context.Background()), nil),
	}
	stateDiags := state.Set(context.Background(), &models.KafkaAclResourceModel{
		EnvironmentID:  types.StringValue("env-test"),
		KafkaInstance:  types.StringValue("kf-test"),
		ID:             types.StringValue("orders-writer|TOPIC|ALLOW|orders"),
		ResourceType:   types.StringValue("TOPIC"),
		ResourceName:   types.StringValue("orders"),
		PatternType:    types.StringValue("LITERAL"),
		Principal:      types.StringValue("User:orders-writer"),
		OperationGroup: types.StringValue("PRODUCE"),
		Permission:     types.StringValue("ALLOW"),
	})
	require.False(t, stateDiags.HasError())

	readResp := resource.ReadResponse{State: tfsdk.State{
		Schema: schemaResp.Schema,
		Raw:    tftypes.NewValue(schemaResp.Schema.Type().TerraformType(context.Background()), nil),
	}}
	aclResource.Read(context.Background(), resource.ReadRequest{State: state}, &readResp)
	require.False(t, readResp.Diagnostics.HasError(), "unexpected read diagnostics: %v", readResp.Diagnostics)

	var actual models.KafkaAclResourceModel
	readDiags := readResp.State.Get(context.Background(), &actual)
	require.False(t, readDiags.HasError())
	assert.Equal(t, types.StringValue("PRODUCE"), actual.OperationGroup)
}

func newProviderTestKafkaAcl(user, host, resourceType, resourceName, patternType, operationGroup, permission string) client.KafkaAclBindingVO {
	return client.KafkaAclBindingVO{
		AccessControl: &client.KafkaAccessControlVO{
			User:           user,
			Host:           &host,
			OperationGroup: client.OperationGroup{Name: operationGroup},
			PermissionType: permission,
		},
		ResourcePattern: &client.KafkaResourcePatternVO{
			ResourceType: resourceType,
			Name:         resourceName,
			PatternType:  patternType,
		},
	}
}

func TestKafkaAclResourceName(t *testing.T) {
	ctx := context.Background()
	r := &KafkaAclResource{}
	var schema resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schema)
	for _, tc := range []struct {
		kind, name any
		invalid    bool
	}{
		{"CLUSTER", "*", true},
		{"CLUSTER", "custom", true},
		{"CLUSTER", "kafka-cluster", false},
		{"CLUSTER", tftypes.UnknownValue, false}, {tftypes.UnknownValue, "*", false},
		{"GROUP", "*", false},
		{"TOPIC", "*", false},
		{"TRANSACTIONAL_ID", "*", false},
	} {
		values := map[string]tftypes.Value{}
		for key := range schema.Schema.Attributes {
			values[key] = tftypes.NewValue(tftypes.String, nil)
		}
		values["resource_type"] = tftypes.NewValue(tftypes.String, tc.kind)
		values["resource_name"] = tftypes.NewValue(tftypes.String, tc.name)
		raw := tftypes.NewValue(schema.Schema.Type().TerraformType(ctx), values)
		var resp resource.ValidateConfigResponse
		r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: schema.Schema, Raw: raw}}, &resp)
		assert.Equal(t, tc.invalid, resp.Diagnostics.HasError(), "%v", tc)

		priorValues := maps.Clone(values)
		priorValues["resource_type"] = tftypes.NewValue(tftypes.String, "TOPIC")
		for _, prior := range []tftypes.Value{tftypes.NewValue(raw.Type(), nil), tftypes.NewValue(raw.Type(), priorValues)} {
			var result resource.ModifyPlanResponse
			r.ModifyPlan(ctx, resource.ModifyPlanRequest{State: tfsdk.State{Schema: schema.Schema, Raw: prior}, Plan: tfsdk.Plan{Schema: schema.Schema, Raw: raw}}, &result)
			assert.Equal(t, tc.invalid, result.Diagnostics.HasError(), "%v", tc)
		}
	}
}
