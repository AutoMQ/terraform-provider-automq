package provider

import (
	"context"
	"terraform-provider-automq/internal/models"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"
)

func TestTopicPartitionPlan(t *testing.T) {
	ctx := context.Background()
	topic := &KafkaTopicResource{}
	var schema resource.SchemaResponse
	topic.Schema(ctx, resource.SchemaRequest{}, &schema)
	current := models.KafkaTopicResourceModel{EnvironmentID: types.StringValue("env"), KafkaInstance: types.StringValue("instance"), Name: types.StringValue("orders"), Partition: types.Int64Value(24), Configs: types.MapNull(types.StringType)}
	for _, tc := range []struct {
		name  string
		count types.Int64
		warn  bool
	}{
		{"shrink", types.Int64Value(16), true}, {"same", current.Partition, false}, {"grow", types.Int64Value(32), false}, {"unknown", types.Int64Unknown(), false}, {"rename", types.Int64Value(16), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := resource.ModifyPlanRequest{State: tfsdk.State{Schema: schema.Schema}, Plan: tfsdk.Plan{Schema: schema.Schema}}
			planned := current
			planned.Partition = tc.count
			if tc.name == "rename" {
				planned.Name = types.StringValue("other")
			}
			require.Empty(t, req.State.Set(ctx, &current))
			require.Empty(t, req.Plan.Set(ctx, &planned))
			var resp resource.ModifyPlanResponse
			topic.ModifyPlan(ctx, req, &resp)
			require.False(t, resp.Diagnostics.HasError())
			require.Equal(t, tc.warn, resp.Diagnostics.WarningsCount() == 1)
		})
	}
}
