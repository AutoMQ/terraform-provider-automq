package provider

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"terraform-provider-automq/internal/models"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestConnectorPluginTypesRequiresReplace(t *testing.T) {
	resIface := NewConnectorPluginResource()
	res, ok := resIface.(*ConnectorPluginResource)
	if !ok {
		t.Fatalf("NewConnectorPluginResource returned unexpected type %T", resIface)
	}
	resp := fwresource.SchemaResponse{}
	res.Schema(context.Background(), fwresource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("failed to get schema: %v", resp.Diagnostics)
	}

	typesAttr, ok := resp.Schema.Attributes["types"].(schema.ListAttribute)
	if !ok {
		t.Fatalf("types attribute has unexpected type %T", resp.Schema.Attributes["types"])
	}

	var replaceModifier planmodifier.List
	for _, m := range typesAttr.PlanModifiers {
		if strings.Contains(strings.ToLower(reflect.TypeOf(m).String()), "requiresreplace") {
			replaceModifier = m
			break
		}
	}
	if replaceModifier == nil {
		t.Fatalf("expected types to require replacement, modifiers: %v", typesAttr.PlanModifiers)
	}

	listValue := func(values ...string) types.List {
		elems := make([]attr.Value, len(values))
		for i, v := range values {
			elems[i] = types.StringValue(v)
		}
		return types.ListValueMust(types.StringType, elems)
	}

	tests := []struct {
		name        string
		state       types.List
		plan        types.List
		wantReplace bool
	}{
		{name: "adding SINK requires replace", state: listValue("SOURCE"), plan: listValue("SOURCE", "SINK"), wantReplace: true},
		{name: "removing SINK requires replace", state: listValue("SOURCE", "SINK"), plan: listValue("SOURCE"), wantReplace: true},
		{name: "unchanged types do not require replace", state: listValue("SOURCE"), plan: listValue("SOURCE"), wantReplace: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := planmodifier.ListRequest{
				ConfigValue: tc.plan,
				Plan:        tfsdk.Plan{Raw: tftypes.NewValue(tftypes.String, "plan")},
				PlanValue:   tc.plan,
				State:       tfsdk.State{Raw: tftypes.NewValue(tftypes.String, "state")},
				StateValue:  tc.state,
			}
			modResp := planmodifier.ListResponse{}
			replaceModifier.PlanModifyList(context.Background(), req, &modResp)
			if modResp.Diagnostics.HasError() {
				t.Fatalf("unexpected diagnostics: %v", modResp.Diagnostics)
			}
			if modResp.RequiresReplace != tc.wantReplace {
				t.Fatalf("RequiresReplace = %v, want %v", modResp.RequiresReplace, tc.wantReplace)
			}
		})
	}
}

func TestConnectorPluginUpdateTimeouts(t *testing.T) {
	ctx := context.Background()
	res := NewConnectorPluginResource().(*ConnectorPluginResource)

	var schemaResp fwresource.SchemaResponse
	res.Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
	if schemaResp.Diagnostics.HasError() {
		t.Fatalf("failed to get schema: %v", schemaResp.Diagnostics)
	}

	timeoutAttrTypes := map[string]attr.Type{
		"create": types.StringType,
		"delete": types.StringType,
	}
	makeTimeouts := func(createVal, deleteVal types.String) timeouts.Value {
		obj := types.ObjectValueMust(timeoutAttrTypes, map[string]attr.Value{
			"create": createVal,
			"delete": deleteVal,
		})
		return timeouts.Value{Object: obj}
	}

	createdAt, diags := timetypes.NewRFC3339Value("2026-01-01T00:00:00Z")
	if diags.HasError() {
		t.Fatalf("failed to build created_at: %v", diags)
	}
	updatedAt, diags := timetypes.NewRFC3339Value("2026-01-01T00:05:00Z")
	if diags.HasError() {
		t.Fatalf("failed to build updated_at: %v", diags)
	}

	pluginTypes := types.ListValueMust(types.StringType, []attr.Value{types.StringValue("SOURCE")})

	priorModel := models.ConnectorPluginResourceModel{
		EnvironmentID:     types.StringValue("env-123"),
		ID:                types.StringValue("conn-plugin-abc"),
		Name:              types.StringValue("my-plugin"),
		Version:           types.StringValue("1.0.0"),
		StorageUrl:        types.StringValue("s3://bucket/plugin.zip"),
		Types:             pluginTypes,
		ConnectorClass:    types.StringValue("io.confluent.connect.s3.S3SinkConnector"),
		Description:       types.StringNull(),
		DocumentationLink: types.StringNull(),
		PluginProvider:    types.StringValue("CUSTOM"),
		Status:            types.StringValue("ACTIVE"),
		CreatedAt:         createdAt,
		UpdatedAt:         updatedAt,
		Timeouts:          timeouts.Value{Object: types.ObjectNull(timeoutAttrTypes)},
	}

	planModel := priorModel
	planModel.ID = types.StringUnknown()
	planModel.CreatedAt = timetypes.NewRFC3339Unknown()
	planModel.Timeouts = makeTimeouts(types.StringValue("20m"), types.StringNull())

	priorState := tfsdk.State{Schema: schemaResp.Schema}
	if d := priorState.Set(ctx, &priorModel); d.HasError() {
		t.Fatalf("failed to set prior state: %v", d)
	}
	plan := tfsdk.Plan{Schema: schemaResp.Schema}
	if d := plan.Set(ctx, &planModel); d.HasError() {
		t.Fatalf("failed to set plan: %v", d)
	}

	updateResp := fwresource.UpdateResponse{
		State: tfsdk.State{Schema: schemaResp.Schema},
	}
	res.Update(ctx, fwresource.UpdateRequest{
		State: priorState,
		Plan:  plan,
	}, &updateResp)
	if updateResp.Diagnostics.HasError() {
		t.Fatalf("expected Update to succeed for timeouts change, got: %v", updateResp.Diagnostics)
	}

	var got models.ConnectorPluginResourceModel
	if d := updateResp.State.Get(ctx, &got); d.HasError() {
		t.Fatalf("failed to read updated state: %v", d)
	}
	if got.ID.ValueString() != "conn-plugin-abc" {
		t.Fatalf("id = %q, want %q", got.ID.ValueString(), "conn-plugin-abc")
	}
	if got.CreatedAt.ValueString() != "2026-01-01T00:00:00Z" {
		t.Fatalf("created_at = %q, want %q", got.CreatedAt.ValueString(), "2026-01-01T00:00:00Z")
	}
	if !got.Types.Equal(pluginTypes) {
		t.Fatalf("types = %v, want %v", got.Types, pluginTypes)
	}
	if !got.Timeouts.Equal(planModel.Timeouts) {
		t.Fatalf("timeouts = %v, want %v", got.Timeouts, planModel.Timeouts)
	}
}

func TestAccConnectorPluginResource_basic(t *testing.T) {
	env := loadAccConfig(t)
	if !env.hasConnectorPlugin() {
		t.Skip("Skipping connector plugin acceptance tests: acc.config.connector_plugin section not configured")
	}
	ensureAccTimeout(t)

	suffix := generateRandomSuffix()
	pluginName := fmt.Sprintf("acc-plugin-%s", suffix)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Create
			{
				Config: renderConnectorPluginConfig(env, pluginName),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("automq_connector_plugin.test", "name", pluginName),
					resource.TestCheckResourceAttr("automq_connector_plugin.test", "version", env.ConnectorPlugin.Version),
					resource.TestCheckResourceAttr("automq_connector_plugin.test", "connector_class", env.ConnectorPlugin.ConnectorClass),
					resource.TestCheckResourceAttrSet("automq_connector_plugin.test", "id"),
					resource.TestCheckResourceAttrSet("automq_connector_plugin.test", "status"),
					resource.TestCheckResourceAttr("automq_connector_plugin.test", "plugin_provider", "CUSTOM"),
				),
			},
			// ImportState
			{
				ResourceName:      "automq_connector_plugin.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"timeouts",
				},
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs, ok := s.RootModule().Resources["automq_connector_plugin.test"]
					if !ok {
						return "", fmt.Errorf("resource automq_connector_plugin.test not found")
					}
					return rs.Primary.Attributes["environment_id"] + "@" + rs.Primary.Attributes["id"], nil
				},
			},
		},
	})
}

func renderConnectorPluginConfig(env accConfig, name string) string {
	cp := env.ConnectorPlugin

	optionalFields := ""
	if cp.Description != "" {
		optionalFields += fmt.Sprintf("  description        = %q\n", cp.Description)
	}
	if cp.DocumentationLink != "" {
		optionalFields += fmt.Sprintf("  documentation_link = %q\n", cp.DocumentationLink)
	}

	return fmt.Sprintf(`
provider "automq" {
  automq_byoc_endpoint      = %q
  automq_byoc_access_key_id = %q
  automq_byoc_secret_key    = %q
}

resource "automq_connector_plugin" "test" {
  environment_id  = %q
  name            = %q
  version         = %q
  storage_url     = %q
  types           = %s
  connector_class = %q
%s
  timeouts = {
    create = "10m"
    delete = "10m"
  }
}
`, env.Endpoint, env.AccessKeyID, env.SecretKey,
		env.EnvironmentID, name, cp.Version, cp.StorageUrl,
		renderHCLStringList(cp.Types), cp.ConnectorClass,
		optionalFields)
}

func renderHCLStringList(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	result := "["
	for i, item := range items {
		if i > 0 {
			result += ", "
		}
		result += fmt.Sprintf("%q", item)
	}
	result += "]"
	return result
}
