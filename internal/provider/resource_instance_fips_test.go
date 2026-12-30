package provider

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"terraform-provider-automq/client"
	"terraform-provider-automq/internal/models"
)

func TestKafkaInstanceFipsEnabledSchemaAndMapping(t *testing.T) {
	r := &KafkaInstanceResource{}
	var resp resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &resp)
	require.False(t, resp.Diagnostics.HasError())

	featuresAttr, ok := resp.Schema.Attributes["features"].(schema.SingleNestedAttribute)
	require.True(t, ok, "features attribute must be SingleNestedAttribute")

	fipsAttr, ok := featuresAttr.Attributes["fips_enabled"].(schema.BoolAttribute)
	require.True(t, ok, "features.fips_enabled must be BoolAttribute")
	assert.True(t, fipsAttr.Optional)
	assert.True(t, fipsAttr.Computed)
	assert.GreaterOrEqual(t, len(fipsAttr.PlanModifiers), 2, "fips_enabled must use UseStateForUnknown and RequiresReplace")

	enabled := true
	param := client.InstanceFeatureParam{FipsEnabled: &enabled}
	encoded, err := json.Marshal(param)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"fipsEnabled":true`)

	var decoded client.InstanceFeatureVO
	require.NoError(t, json.Unmarshal([]byte(`{"fipsEnabled":true}`), &decoded))
	require.NotNil(t, decoded.FipsEnabled)
	assert.True(t, *decoded.FipsEnabled)

	src := models.KafkaInstanceResourceModel{
		Name:    types.StringValue("fips-vm"),
		Version: types.StringValue("5.6.0"),
		Features: &models.FeaturesModel{
			WalMode:     types.StringValue("EBSWAL"),
			FipsEnabled: types.BoolValue(true),
		},
	}
	var createReq client.InstanceCreateParam
	require.NoError(t, models.ExpandKafkaInstanceResource(context.Background(), src, &createReq))
	require.NotNil(t, createReq.Features)
	require.NotNil(t, createReq.Features.FipsEnabled)
	assert.True(t, *createReq.Features.FipsEnabled)
}
