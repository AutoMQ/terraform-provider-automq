package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"terraform-provider-automq/client"
	"terraform-provider-automq/internal/models"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTopicUpdateKeepsUnappliedConfigsOutOfState(t *testing.T) {
	ctx := context.Background()
	configs := func(values map[string]string) types.Map {
		elements := map[string]attr.Value{}
		for key, value := range values {
			elements[key] = types.StringValue(value)
		}
		return types.MapValueMust(types.StringType, elements)
	}
	current := configs(map[string]string{"retention.ms": "3600000", "max.message.bytes": "2048"})
	changed := configs(map[string]string{"retention.ms": "7200000", "max.message.bytes": "2048"})
	removed := configs(map[string]string{"retention.ms": "3600000"})

	for _, tc := range []struct {
		name          string
		planned       types.Map
		rejectConfigs bool
		wantError     bool
		wantPartition int64
		wantConfigs   types.Map
	}{
		{"applied", changed, false, false, 32, changed},
		{"config update rejected", changed, true, true, 32, current},
		{"config removed", removed, false, true, 16, current},
	} {
		t.Run(tc.name, func(t *testing.T) {
			partition := int64(16)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				switch {
				case strings.HasSuffix(req.URL.Path, "/partition-counts"):
					var in client.TopicPartitionParam
					assert.NoError(t, json.NewDecoder(req.Body).Decode(&in))
					partition = in.Partition
				case strings.HasSuffix(req.URL.Path, "/configurations") && tc.rejectConfigs:
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				assert.NoError(t, json.NewEncoder(w).Encode(client.TopicVO{TopicId: "topic", Name: "orders", Partition: partition}))
			}))
			defer server.Close()
			api, err := client.NewClient(ctx, server.URL, client.AuthCredentials{AccessKeyID: "key", SecretAccessKey: "secret"})
			require.NoError(t, err)
			api.MaxRetries = 0
			topic := &KafkaTopicResource{client: api}
			var schema resource.SchemaResponse
			topic.Schema(ctx, resource.SchemaRequest{}, &schema)

			state := models.KafkaTopicResourceModel{
				EnvironmentID: types.StringValue("env"),
				KafkaInstance: types.StringValue("instance"),
				Name:          types.StringValue("orders"),
				Partition:     types.Int64Value(16),
				Configs:       current,
				TopicID:       types.StringValue("topic"),
			}
			plan := state
			plan.Partition = types.Int64Value(32)
			plan.Configs = tc.planned
			req := resource.UpdateRequest{State: tfsdk.State{Schema: schema.Schema}, Plan: tfsdk.Plan{Schema: schema.Schema}}
			require.Empty(t, req.State.Set(ctx, &state))
			require.Empty(t, req.Plan.Set(ctx, &plan))
			resp := resource.UpdateResponse{State: tfsdk.State{Schema: schema.Schema, Raw: req.State.Raw.Copy()}}
			topic.Update(ctx, req, &resp)
			require.Equal(t, tc.wantError, resp.Diagnostics.HasError(), "diagnostics: %v", resp.Diagnostics)

			var got models.KafkaTopicResourceModel
			require.Empty(t, resp.State.Get(ctx, &got))
			assert.Equal(t, tc.wantPartition, got.Partition.ValueInt64())
			assert.Equal(t, tc.wantPartition, partition)
			assert.True(t, tc.wantConfigs.Equal(got.Configs), "configs in state: %s", got.Configs)
		})
	}
}
