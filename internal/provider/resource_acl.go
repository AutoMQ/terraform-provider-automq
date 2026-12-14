// automq_kafka_acl.go

package provider

import (
	"context"
	"fmt"
	"strings"
	"terraform-provider-automq/client"
	"terraform-provider-automq/internal/framework"
	"terraform-provider-automq/internal/models"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ resource.Resource = &KafkaAclResource{}
var _ resource.ResourceWithImportState = &KafkaAclResource{}
var _ resource.ResourceWithValidateConfig = &KafkaAclResource{}

func NewKafkaAclResource() resource.Resource {
	return &KafkaAclResource{}
}

func (r *KafkaAclResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config models.KafkaAclResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(validateKafkaAclName(config)...)
	resp.Diagnostics.Append(validateKafkaAclOperationGroup(config.ResourceType, config.OperationGroup)...)
}

func validateKafkaAclName(data models.KafkaAclResourceModel) diag.Diagnostics {
	name := data.ResourceName
	if data.ResourceType.ValueString() == "CLUSTER" && !name.IsNull() && !name.IsUnknown() && name.ValueString() != "kafka-cluster" {
		return diag.Diagnostics{diag.NewAttributeErrorDiagnostic(path.Root("resource_name"), "Invalid Kafka ACL resource name", "When resource_type is CLUSTER, resource_name must be kafka-cluster.")}
	}
	return nil
}

func (r *KafkaAclResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan models.KafkaAclResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(validateKafkaAclName(plan)...)
	}
}

func validateKafkaAclOperationGroup(resourceType, operationGroup types.String) diag.Diagnostics {
	if resourceType.IsNull() || resourceType.IsUnknown() || operationGroup.IsNull() || operationGroup.IsUnknown() {
		return nil
	}
	resourceName := resourceType.ValueString()
	groupName := operationGroup.ValueString()
	if groupName == "DESCRIBE" && resourceName == "TRANSACTIONAL_ID" {
		return diag.Diagnostics{diag.NewAttributeErrorDiagnostic(
			path.Root("operation_group"),
			"Unsupported ACL operation group",
			"operation_group = \"DESCRIBE\" is supported for TOPIC, GROUP, and CLUSTER resources, but not TRANSACTIONAL_ID.",
		)}
	}
	return nil
}

// KafkaAclResource defines the resource implementation.
type KafkaAclResource struct {
	client *client.Client
}

func (r *KafkaAclResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_kafka_acl"
}

func (r *KafkaAclResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "![Preview](https://img.shields.io/badge/Lifecycle_Stage-Preview-blue?style=flat&logoColor=8A3BE2&labelColor=rgba)\n" +
			"\n" +
			"Using the `automq_kafka_acl` resource type, you can create and manage Kafka ACL rules.\n" +
			"\n" +
			"> **Note**: This provider version is only compatible with AutoMQ control plane versions 8.0 and later.",

		Attributes: map[string]schema.Attribute{
			"environment_id": schema.StringAttribute{
				MarkdownDescription: "Target AutoMQ BYOC environment identifier (e.g. `env-xxxxx`). Find this on the AutoMQ console System Settings page.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"kafka_instance_id": schema.StringAttribute{
				MarkdownDescription: "Target Kafka instance ID (e.g. `kf-xxxxx`). Each instance represents a Kafka cluster. Find this on the AutoMQ console instance list or detail page.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Provider-generated Kafka ACL identity derived from the user, resource type, permission, and resource name.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"resource_type": schema.StringAttribute{
				MarkdownDescription: "The Kafka ACL authorized resource types, currently support `CLUSTER`, `TOPIC`, `GROUP` and `TRANSACTIONAL_ID`.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.OneOf("TOPIC", "GROUP", "CLUSTER", "TRANSACTIONAL_ID"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"resource_name": schema.StringAttribute{
				MarkdownDescription: "The target resource name for Kafka ACL authorization, can be a specific resource name or a resource name prefix (when using prefix matching, only the prefix needs to be provided without ending with `*`). For `CLUSTER`, use `kafka-cluster`. For other resource types, `*` represents all resources.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"pattern_type": schema.StringAttribute{
				MarkdownDescription: "Set the resource name matching pattern, supporting `LITERAL` and `PREFIXED`. `LITERAL` represents exact matching, while `PREFIXED` represents prefix matching.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.OneOf("LITERAL", "PREFIXED"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"principal": schema.StringAttribute{
				MarkdownDescription: "Set the authorized target principal, which currently supports Kafka User type principals, i.e., `User:xxxx`. Specify the Kafka user name. Principal must start with `User:` and correspond to an `automq_kafka_user` resource.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"operation_group": schema.StringAttribute{
				MarkdownDescription: "Set the authorized operation group. `TOPIC` supports `ALL`, `PRODUCE`, `CONSUME`, and `DESCRIBE`; `GROUP` and `CLUSTER` support `ALL` and `DESCRIBE`; `TRANSACTIONAL_ID` supports only `ALL`. `DESCRIBE` grants Kafka `DESCRIBE` and, for topics and clusters, `DESCRIBE_CONFIGS`. It does not grant message read or resource modification permissions.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.OneOf("ALL", "PRODUCE", "CONSUME", "DESCRIBE"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"permission": schema.StringAttribute{
				MarkdownDescription: "Set the permission type, which supports `ALLOW` and `DENY`. Default value is `ALLOW`. `ALLOW` grants permission to perform the operation, while `DENY` prohibits the operation. `DENY` takes precedence over `ALLOW`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("ALLOW"),
				Validators: []validator.String{
					stringvalidator.OneOf("ALLOW", "DENY"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
		},
	}
}

func (r *KafkaAclResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *http.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}
	r.client = client
}

func (r *KafkaAclResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan models.KafkaAclResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(validateKafkaAclName(plan)...)
	resp.Diagnostics.Append(validateKafkaAclOperationGroup(plan.ResourceType, plan.OperationGroup)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx = context.WithValue(ctx, client.EnvIdKey, plan.EnvironmentID.ValueString())

	instance := plan.KafkaInstance.ValueString()
	param := client.KafkaAclBindingParam{}
	// Expand the Kafka ACL resource
	models.ExpandKafkaACLResource(plan, &param)
	in := client.KafkaAclBindingParams{Params: []client.KafkaAclBindingParam{param}}
	out, err := r.client.CreateKafkaAcls(ctx, instance, in)
	if err != nil {
		resp.Diagnostics.AddError("Failed to Create Kafka ACL", err.Error())
		return
	}
	// flatten the response and set the ID to the state
	resp.Diagnostics.Append(models.FlattenKafkaACLResource(out, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Trace(ctx, "created a Kafka ACL resource")
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *KafkaAclResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state models.KafkaAclResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx = context.WithValue(ctx, client.EnvIdKey, state.EnvironmentID.ValueString())

	instance := state.KafkaInstance.ValueString()
	target := client.KafkaAclBindingParam{}
	resp.Diagnostics.Append(models.ExpandKafkaACLResource(state, &target)...)
	if resp.Diagnostics.HasError() {
		return
	}
	out, err := r.client.GetKafkaAcl(ctx, instance, target)
	if err != nil {
		if framework.IsNotFoundError(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Failed to read Kafka ACL", err.Error())
		return
	}
	// flatten the response and set the state
	resp.Diagnostics.Append(models.FlattenKafkaACLResource(out, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *KafkaAclResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
}

func (r *KafkaAclResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data models.KafkaAclResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}
	ctx = context.WithValue(ctx, client.EnvIdKey, data.EnvironmentID.ValueString())
	param := client.KafkaAclBindingParam{}
	models.ExpandKafkaACLResource(data, &param)
	in := client.KafkaAclBindingParams{Params: []client.KafkaAclBindingParam{param}}
	instance := data.KafkaInstance.ValueString()
	err := r.client.DeleteKafkaAcls(ctx, instance, in)
	if err != nil {
		resp.Diagnostics.AddError("Failed to delete Kafka ACL", err.Error())
		return
	}
}

func (r *KafkaAclResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	idParts := strings.SplitN(req.ID, "@", 3)
	if len(idParts) != 3 || idParts[0] == "" || idParts[1] == "" || idParts[2] == "" {
		resp.Diagnostics.AddError(
			"Invalid Import ID",
			fmt.Sprintf("The import ID must be in the format <environment_id>@<kafka_instance_id>@<acl_identity>. Got: %s", req.ID),
		)
		return
	}

	acl, err := client.ParseKafkaAclImportIdentity(idParts[2])
	if err != nil {
		resp.Diagnostics.AddError("Invalid ACL Import Identity", err.Error())
		return
	}
	aclID, err := client.GenerateAclID(acl)
	if err != nil {
		resp.Diagnostics.AddError("Failed to Generate ACL ID", err.Error())
		return
	}

	state := models.KafkaAclResourceModel{
		EnvironmentID:  types.StringValue(idParts[0]),
		KafkaInstance:  types.StringValue(idParts[1]),
		ID:             types.StringValue(aclID),
		ResourceType:   types.StringValue(acl.ResourcePatternParam.ResourceType),
		ResourceName:   types.StringValue(acl.ResourcePatternParam.Name),
		PatternType:    types.StringValue(acl.ResourcePatternParam.PatternType),
		Principal:      types.StringValue("User:" + acl.AccessControlParam.User),
		OperationGroup: types.StringValue(acl.AccessControlParam.OperationGroup),
		Permission:     types.StringValue(acl.AccessControlParam.PermissionType),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
