package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"terraform-provider-automq/client"
	"terraform-provider-automq/internal/framework"
	"terraform-provider-automq/internal/models"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ resource.Resource = &KafkaInstanceResource{}
var _ resource.ResourceWithConfigure = &KafkaInstanceResource{}
var _ resource.ResourceWithImportState = &KafkaInstanceResource{}
var _ resource.ResourceWithModifyPlan = &KafkaInstanceResource{}
var _ resource.ResourceWithValidateConfig = &KafkaInstanceResource{}

func NewKafkaInstanceResource() resource.Resource {
	r := &KafkaInstanceResource{}
	r.WithTimeouts.SetDefaultCreateTimeout(60 * time.Minute)
	r.WithTimeouts.SetDefaultUpdateTimeout(90 * time.Minute)
	r.WithTimeouts.SetDefaultDeleteTimeout(15 * time.Minute)
	return r
}

// KafkaInstanceResource defines the resource implementation.
type KafkaInstanceResource struct {
	client *client.Client
	api    kafkaInstanceAPI
	framework.WithTimeouts
}

type kafkaInstanceAPI interface {
	CreateKafkaInstance(ctx context.Context, param client.InstanceCreateParam) (*client.InstanceSummaryVO, error)
	GetKafkaInstance(ctx context.Context, instanceId string) (*client.InstanceVO, error)
	GetKafkaInstanceByName(ctx context.Context, name string) (*client.InstanceVO, error)
	DeleteKafkaInstance(ctx context.Context, instanceId string) error
	UpdateKafkaInstance(ctx context.Context, instanceId string, param client.InstanceUpdateParam) error
	GetInstanceEndpoints(ctx context.Context, instanceId string) ([]client.InstanceAccessInfoVO, error)
}

type defaultKafkaInstanceAPI struct {
	client *client.Client
}

var allowedPrometheusAuthTypes = []string{"noauth", "basic", "bearer", "sigv4"}

func (a defaultKafkaInstanceAPI) CreateKafkaInstance(ctx context.Context, param client.InstanceCreateParam) (*client.InstanceSummaryVO, error) {
	return a.client.CreateKafkaInstance(ctx, param)
}

func (a defaultKafkaInstanceAPI) GetKafkaInstance(ctx context.Context, instanceId string) (*client.InstanceVO, error) {
	return a.client.GetKafkaInstance(ctx, instanceId)
}

func (a defaultKafkaInstanceAPI) GetKafkaInstanceByName(ctx context.Context, name string) (*client.InstanceVO, error) {
	return a.client.GetKafkaInstanceByName(ctx, name)
}

func (a defaultKafkaInstanceAPI) DeleteKafkaInstance(ctx context.Context, instanceId string) error {
	return a.client.DeleteKafkaInstance(ctx, instanceId)
}

func (a defaultKafkaInstanceAPI) UpdateKafkaInstance(ctx context.Context, instanceId string, param client.InstanceUpdateParam) error {
	return a.client.UpdateKafkaInstance(ctx, instanceId, param)
}

func (a defaultKafkaInstanceAPI) GetInstanceEndpoints(ctx context.Context, instanceId string) ([]client.InstanceAccessInfoVO, error) {
	return a.client.GetInstanceEndpoints(ctx, instanceId)
}

func (r *KafkaInstanceResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_kafka_instance"
}

func (r *KafkaInstanceResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// This description is used by the documentation generator and the language server.
		MarkdownDescription: "![Preview](https://img.shields.io/badge/Lifecycle_Stage-Preview-blue?style=flat&logoColor=8A3BE2&labelColor=rgba)\n\n" +
			"Using the `automq_kafka_instance` resource type, you can create and manage Kafka instances, where each instance represents a physical cluster.",

		Attributes: map[string]schema.Attribute{
			"deletion_protection": schema.BoolAttribute{
				MarkdownDescription: "Protects the instance from provider deletion once applied. Defaults to `false` for compatibility with existing configurations, imports and automated teardown. Apply `deletion_protection = true` before risky changes. Terraform can still plan replacements. At apply, prior state blocks deletion even after removing the resource from configuration. To destroy or replace it, restore the original configuration if needed, set `deletion_protection = false` and apply separately. Disabling protection, including by omitting this argument, must be the only change to this instance in that apply. Protection exists only in Terraform state. After state loss or import, apply the configuration again to enable protection. With create_before_destroy, Terraform may create a replacement before deletion of the protected instance is blocked. Console and API deletions are unaffected.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"environment_id": schema.StringAttribute{
				MarkdownDescription: "Target AutoMQ BYOC environment identifier (for example, `env-xxxxx`). The environment determines the cloud provider and region. Find the ID on the AutoMQ console System Settings page.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the Kafka instance.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the Kafka instance. It can contain letters (a-z or A-Z), numbers (0-9), underscores (_), and hyphens (-), with a length limit of 3 to 64 characters.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(3, 64),
				},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "The instance description is used to differentiate the purpose of the instance. It supports letters (a-z or A-Z), numbers (0-9), underscores (_), spaces( ) and hyphens (-), with a length limit of 3 to 256 characters.",
				Optional:            true,
			},
			"version": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The software version of AutoMQ instance. If you need to specify a version, refer to the [documentation](https://docs.automq.com/automq-cloud/release-notes) to choose the appropriate version number.",
			},
			"tags": schema.MapAttribute{
				ElementType:         types.StringType,
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "A map of tags to assign to the Kafka instance. Tags are key-value pairs that help you identify and organize your resources. Once set, tags cannot be modified.",
				PlanModifiers:       []planmodifier.Map{preserveEmptyInstanceMap{}, mapplanmodifier.RequiresReplace()},
			},
			"compute_specs": schema.SingleNestedAttribute{
				Required:            true,
				MarkdownDescription: "Compute settings for the instance. At creation, omit any of dns_zone, instance_role, key_pair and data_buckets or set them to null for automatic management. Removing a configured value from an existing instance does not transfer ownership to the Control Plane.",
				Attributes: map[string]schema.Attribute{
					"reserved_aku": schema.Int64Attribute{
						Optional:            true,
						MarkdownDescription: "AKU (AutoMQ Kafka Unit) defines the cluster scale. Each AKU provides up to 30 MiB/s write or 60 MiB/s read throughput. Minimum value is 3; maximum depends on your license quota. Required when `pricing_mode` is `SubscriptionBased`. For sizing guidance, refer to the [billing documentation](https://docs.automq.com/automq-cloud/subscriptions-and-billings/byoc-env-billings/billing-instructions-for-byoc#indicator-constraints).",
						Validators: []validator.Int64{
							int64validator.Between(3, 500),
						},
					},
					"pricing_mode": schema.StringAttribute{
						Optional:            true,
						Computed:            true,
						MarkdownDescription: "Pricing mode for the instance. Supported values: `UsageBased` (pay-as-you-go based on actual usage, requires `reserved_node_count`), `SubscriptionBased` (subscription-based pricing, requires `reserved_aku`). Defaults to `SubscriptionBased`. Changes to pricing mode require instance replacement.",
						Default:             stringdefault.StaticString("SubscriptionBased"),
						Validators: []validator.String{
							stringvalidator.OneOf("UsageBased", "SubscriptionBased"),
						},
						PlanModifiers: []planmodifier.String{
							stringplanmodifier.RequiresReplace(),
						},
					},
					"reserved_node_count": schema.Int64Attribute{
						Optional:            true,
						MarkdownDescription: "Number of reserved nodes for the instance. Valid range is 3 to 100. Required when `pricing_mode` is `UsageBased`.",
						Validators: []validator.Int64{
							int64validator.Between(3, 100),
						},
					},
					"instance_types": schema.ListAttribute{
						ElementType:         types.StringType,
						Optional:            true,
						MarkdownDescription: "Instance type list for the nodes. Maximum 1 entry. Required when `deploy_type` is `K8S`, or when `pricing_mode` is `UsageBased` and `deploy_type` is `IAAS`. Can be updated in place for `IAAS` deployments; changing it for `K8S` deployments requires instance replacement.",
						Validators: []validator.List{
							listvalidator.SizeAtMost(1),
							listvalidator.SizeAtLeast(1),
						},
						PlanModifiers: []planmodifier.List{
							listplanmodifier.RequiresReplaceIf(
								requireReplaceInstanceTypesForK8S,
								"Changing instance_types for a K8S deployment requires instance replacement.",
								"Changing `instance_types` for a `K8S` deployment requires instance replacement.",
							),
						},
					},
					"deploy_type": schema.StringAttribute{
						Optional:            true,
						Computed:            true,
						MarkdownDescription: "Deployment platform for the instance. Supported values are `IAAS` and `K8S`; availability depends on the target environment. AWS supports `IAAS` on EC2 and `K8S` on EKS. GCP supports `K8S` on GKE Standard with Control Plane 8.3.8 or later; GCP `IAAS` and GKE Autopilot are not supported. Changing deployment type requires instance replacement.",
						Default:             stringdefault.StaticString("IAAS"),
						Validators: []validator.String{
							stringvalidator.OneOf("IAAS", "K8S"),
						},
						PlanModifiers: []planmodifier.String{
							stringplanmodifier.RequiresReplace(),
						},
					},
					"vpc_id": schema.StringAttribute{
						Optional:            true,
						Computed:            true,
						MarkdownDescription: "VPC identifier for a new IAAS instance. Selecting a VPC different from the Control Plane VPC requires CMP 8.4.17 or later. Omit it to use the Control Plane VPC. For K8S, the VPC is derived from the selected Kubernetes cluster. The VPC of an existing instance cannot be changed.",
						Validators: []validator.String{
							stringvalidator.RegexMatches(regexp.MustCompile(`^\S+$`), "must be a non-empty identifier without whitespace"),
						},
						PlanModifiers: []planmodifier.String{instanceVPCPlanModifier{}},
					},
					"dns_zone": schema.StringAttribute{
						Optional:            true,
						Computed:            true,
						MarkdownDescription: "DNS zone used when creating custom records. For a managed zone, omit this field or set it to null. Blank values are invalid. Changing a configured DNS zone requires instance replacement.",
						PlanModifiers: []planmodifier.String{
							stringplanmodifier.RequiresReplaceIfConfigured(),
							stringplanmodifier.UseStateForUnknown(),
						},
					},
					"dns_zone_type": schema.StringAttribute{
						Optional:            true,
						Computed:            true,
						MarkdownDescription: "DNS zone type for the instance. Supported values are `PRIVATE` and `PUBLIC`. Defaults to `PRIVATE`. `PUBLIC` is available in AWS environments with the Control Plane `PUBLIC_DNS_ZONE` Feature enabled. Omit `dns_zone` when using `PUBLIC` so the Control Plane and Home can manage the shared public zone. The `PUBLIC` zone type does not by itself make Kafka endpoints internet reachable. Changing the DNS zone type requires instance replacement.",
						Default:             stringdefault.StaticString("PRIVATE"),
						Validators: []validator.String{
							stringvalidator.OneOf("PRIVATE", "PUBLIC"),
						},
						PlanModifiers: []planmodifier.String{
							stringplanmodifier.RequiresReplace(),
						},
					},
					"networks": schema.ListNestedAttribute{
						Required:            true,
						MarkdownDescription: "Cloud placement information for the instance. Specify either one or three availability zones and any applicable subnet identifiers. Identifier formats depend on the target environment.",
						Validators: []validator.List{
							listvalidator.UniqueValues(),
							listvalidator.SizeAtMost(3),
							listvalidator.SizeAtLeast(1),
						},
						NestedObject: schema.NestedAttributeObject{
							Attributes: map[string]schema.Attribute{
								"zone": schema.StringAttribute{
									Required:            true,
									MarkdownDescription: "Cloud provider availability zone ID (for example, `us-east-1a` on AWS or `us-central1-a` on GCP). Must match the zone of the specified subnet.",
									PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
								},
								"subnets": schema.ListAttribute{
									Optional:            true,
									MarkdownDescription: "Subnet identifiers associated with the availability zone. At most one subnet can be set for each zone. Use the identifier format required by the target environment.",
									ElementType:         types.StringType,
									Validators: []validator.List{
										listvalidator.UniqueValues(),
										listvalidator.SizeAtMost(1),
									},
									PlanModifiers: []planmodifier.List{listplanmodifier.RequiresReplace()},
								},
							},
						},
					},
					"kubernetes_node_groups": schema.ListNestedAttribute{
						Optional:            true,
						DeprecationMessage:  "compute_specs.kubernetes_node_groups is deprecated and will be removed in a future release. Removing it from an existing configuration requires instance replacement; use compute_specs.instance_types and compute_specs.schedule_spec for new K8S instances.",
						MarkdownDescription: "Deprecated Kubernetes node group configuration. Removing this attribute from an existing configuration requires instance replacement; use `instance_types` and `schedule_spec` for new K8S instances.",
						NestedObject: schema.NestedAttributeObject{
							Attributes: map[string]schema.Attribute{
								"id": schema.StringAttribute{
									Required:            true,
									MarkdownDescription: "Node group identifier",
								},
							},
						},
						PlanModifiers: []planmodifier.List{listplanmodifier.RequiresReplace()},
					},
					"data_buckets": schema.ListNestedAttribute{
						Optional:            true,
						Computed:            true,
						MarkdownDescription: "Inline bucket configuration replacing legacy bucket profiles. Omit this field or set it to null for a managed bucket. Empty lists are invalid. Changing configured data bucket settings requires instance replacement.",
						CustomType:          types.ListType{ElemType: models.DataBucketObjectType},
						NestedObject: schema.NestedAttributeObject{
							Attributes: map[string]schema.Attribute{
								"bucket_name": schema.StringAttribute{
									Optional:            true,
									Computed:            true,
									MarkdownDescription: "Object storage bucket name used for data.",
									PlanModifiers: []planmodifier.String{
										stringplanmodifier.UseStateForUnknown(),
									},
								},
							},
						},
						Validators: []validator.List{
							listvalidator.SizeAtMost(1),
						},
						PlanModifiers: []planmodifier.List{
							listplanmodifier.RequiresReplaceIfConfigured(),
							listplanmodifier.UseStateForUnknown(),
						},
					},
					"kubernetes_cluster_id": schema.StringAttribute{
						Optional:            true,
						MarkdownDescription: "Identifier for the target Kubernetes cluster when `deploy_type` is `K8S`. For GCP, use the full GKE resource name `projects/<project>/locations/<location>/clusters/<name>`. Changing the Kubernetes cluster requires instance replacement.",
						PlanModifiers: []planmodifier.String{
							stringplanmodifier.RequiresReplace(),
						},
					},
					"kubernetes_namespace": schema.StringAttribute{
						Computed:            true,
						Optional:            true,
						MarkdownDescription: "Kubernetes namespace for the instance deployment. If not specified, the backend will auto-assign one. Changing a configured namespace requires instance replacement.",
						PlanModifiers: []planmodifier.String{
							stringplanmodifier.RequiresReplaceIfConfigured(),
							stringplanmodifier.UseStateForUnknown(),
						},
					},
					"kubernetes_service_account": schema.StringAttribute{
						Computed:            true,
						Optional:            true,
						MarkdownDescription: "Kubernetes service account for the instance pods. If not specified, the backend will auto-assign one. Changing a configured service account requires instance replacement.",
						PlanModifiers: []planmodifier.String{
							stringplanmodifier.RequiresReplaceIfConfigured(),
							stringplanmodifier.UseStateForUnknown(),
						},
					},
					"kubernetes_load_balancer_subnets": schema.ListAttribute{
						ElementType:         types.StringType,
						Optional:            true,
						MarkdownDescription: "Subnet identifiers used by the Kubernetes load balancer. Required when `deploy_type` is `K8S`. For GCP, use full subnetwork resource names such as `projects/<project>/regions/<region>/subnetworks/<name>`. Changing them requires instance replacement.",
						Validators: []validator.List{
							listvalidator.UniqueValues(),
							listvalidator.SizeAtLeast(1),
						},
						PlanModifiers: []planmodifier.List{listplanmodifier.RequiresReplace()},
					},
					"schedule_spec": schema.StringAttribute{
						Optional:            true,
						MarkdownDescription: "Kubernetes affinity and tolerations YAML. Required when `deploy_type` is `K8S` and `kubernetes_node_groups` is omitted. The constraints must match the target cluster's node labels and taints. Requires Control Plane 8.3.6 or later. Updates are not currently supported and will be rejected.",
					},
					"instance_role": schema.StringAttribute{
						Computed:            true,
						Optional:            true,
						MarkdownDescription: "Data Plane cloud identity used by the Kafka instance. Omit this field or set it to null for a managed identity. Blank values are invalid. For AWS, use an IAM Role ARN such as `arn:aws:iam::<account-id>:role/<role-name>`. For GCP, use a GSA full resource name such as `projects/<project>/serviceAccounts/<email>`. Changing a configured identity requires instance replacement.",
						PlanModifiers: []planmodifier.String{
							stringplanmodifier.RequiresReplaceIfConfigured(),
							stringplanmodifier.UseStateForUnknown(),
						},
					},
					"key_pair": schema.StringAttribute{
						Computed:            true,
						Optional:            true,
						MarkdownDescription: "Cloud key pair used by the instance. Omit this field or set it to null for a managed key pair. Blank values are invalid. If specified, the existing key pair is used. The effective key pair is returned after creation. Changing a configured key pair requires instance replacement.",
						PlanModifiers: []planmodifier.String{
							stringplanmodifier.RequiresReplaceIfConfigured(),
							stringplanmodifier.UseStateForUnknown(),
						},
					},
					"security_groups": schema.ListAttribute{
						ElementType:         types.StringType,
						Optional:            true,
						Computed:            true,
						MarkdownDescription: "AWS security groups for the instance. Do not configure this field for GCP environments. On AWS, omit it to let the Control Plane manage security groups; if specified, it must contain at least one security group. Changing configured security groups requires instance replacement.",
						PlanModifiers: []planmodifier.List{
							listplanmodifier.RequiresReplaceIfConfigured(),
							listplanmodifier.UseStateForUnknown(),
						},
						Validators: []validator.List{
							listvalidator.SizeAtLeast(1),
						},
					},
					"file_system_param": schema.SingleNestedAttribute{
						Optional:            true,
						MarkdownDescription: "AWS file system configuration for `FSWAL` mode. `IAAS` supports EFS and FSx for ONTAP. `K8S` supports EFS only and requires `subnet_ids`. This field is not supported for GCP deployments.",
						Attributes: map[string]schema.Attribute{
							"file_system_type": schema.StringAttribute{
								Required:            true,
								MarkdownDescription: "File system type. Supported values:\n\n* `EFS_PROVISIONED` - Amazon Elastic File System (EFS), require control panel version ≥ 8.2.0\n* `ONTAP_V2` - Amazon FSx for NetApp ONTAP\n\nChanging this field requires resource replacement.",
								Validators: []validator.String{
									stringvalidator.OneOf("EFS_PROVISIONED", "ONTAP_V2"),
								},
								PlanModifiers: []planmodifier.String{
									stringplanmodifier.RequiresReplace(),
								},
							},
							"throughput_mibps_per_file_system": schema.Int64Attribute{
								Required:            true,
								MarkdownDescription: "Throughput in MiBps per file system. EFS requires a value between 10 and 1024.",
								Validators: []validator.Int64{
									int64validator.AtLeast(1),
								},
							},
							"file_system_count": schema.Int64Attribute{
								Required:            true,
								MarkdownDescription: "Number of file systems. EFS requires exactly one file system.",
								Validators: []validator.Int64{
									int64validator.AtLeast(1),
								},
							},
							"security_groups": schema.ListAttribute{
								ElementType:         types.StringType,
								Optional:            true,
								Computed:            true,
								MarkdownDescription: "AWS security groups for the file systems. Omit this field to let the Control Plane manage them. If specified, it must contain at least one security group. Changing configured security groups requires instance replacement.",
								PlanModifiers: []planmodifier.List{
									listplanmodifier.RequiresReplaceIfConfigured(),
									listplanmodifier.UseStateForUnknown(),
								},
								Validators: []validator.List{
									listvalidator.SizeAtLeast(1),
								},
							},
							"subnet_ids": schema.ListAttribute{
								ElementType:         types.StringType,
								Optional:            true,
								Computed:            true,
								MarkdownDescription: "AWS subnet IDs used for EFS mount targets. Required for `K8S` `FSWAL` deployments and must contain at least three unique, non-blank IDs covering all selected availability zones. This field is optional for `IAAS` deployments. Changing configured subnet IDs requires instance replacement.",
								PlanModifiers: []planmodifier.List{
									listplanmodifier.RequiresReplaceIfConfigured(),
									listplanmodifier.UseStateForUnknown(),
								},
								Validators: []validator.List{
									listvalidator.UniqueValues(),
									listvalidator.SizeAtLeast(3),
									listvalidator.ValueStringsAre(
										stringvalidator.RegexMatches(regexp.MustCompile(`\S`), "must contain a non-whitespace character"),
									),
								},
							},
						},
					},
				},
			},
			"features": schema.SingleNestedAttribute{
				Required:            true,
				MarkdownDescription: "Feature configuration for the Kafka instance including WAL mode, security, metrics, and table topics.",
				Attributes: map[string]schema.Attribute{
					"wal_mode": schema.StringAttribute{
						Required:            true,
						MarkdownDescription: "Write-Ahead Log storage mode. `EBSWAL` uses block storage and `S3WAL` uses object storage; the underlying service depends on the target environment. `FSWAL` requires `file_system_param`; AWS `K8S` deployments support `FSWAL` only with EFS and file-system subnet IDs. See the [WAL mode documentation](https://docs.automq.com/automq-cloud/manage-instances/create-instance/choose-wal-mode) for details.",
						Validators: []validator.String{
							stringvalidator.OneOf("EBSWAL", "S3WAL", "FSWAL"),
						},
						// Default:       stringdefault.StaticString("EBSWAL"),
						PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
					},
					"instance_configs": schema.MapAttribute{
						ElementType:         types.StringType,
						MarkdownDescription: "Additional configuration for the Kafka Instance. The currently supported parameters can be set by referring to the [documentation](https://docs.automq.com/automq-cloud/using-automq-for-kafka/restrictions#instance-level-configuration).",
						Optional:            true,
						Computed:            true,
						PlanModifiers:       []planmodifier.Map{preserveEmptyInstanceMap{}},
					},
					"security": schema.SingleNestedAttribute{
						Required: true,
						Attributes: map[string]schema.Attribute{
							"authentication_methods": schema.SetAttribute{
								Required:    true,
								ElementType: types.StringType,
								MarkdownDescription: "Configure client authentication methods. Supported values:\n\n" +
									"* `anonymous` - No authentication required. Only available in VPC networks\n" +
									"* `sasl` - SASL protocol authentication. Supports PLAIN and SCRAM mechanisms\n" +
									"* `mtls` - Mutual TLS authentication. Each client uses unique TLS certificates mapped to ACL identities. Automatically supported when TLS encryption is enabled\n\n" +
									"Changes to authentication methods require instance replacement.",
								Validators: []validator.Set{
									setvalidator.ValueStringsAre(
										stringvalidator.OneOf("anonymous", "sasl", "mtls"),
									),
								},
								PlanModifiers: []planmodifier.Set{setplanmodifier.RequiresReplace()},
							},
							"transit_encryption_modes": schema.SetAttribute{
								Required:    true,
								ElementType: types.StringType,
								MarkdownDescription: "Configure data transmission encryption. Supported values:\n\n	" +
									"* `plaintext` - No encryption. Only supported in VPC networks. Compatible with PLAINTEXT and SASL authentication protocols\n	" +
									"* `tls` - TLS encrypted transmission. PRIVATE DNS zones require trusted CA certificates and user-provided server certificates. PUBLIC managed DNS zones use server certificates managed by Home\n\n" +
									"Changes to encryption modes require instance replacement.",
								Validators: []validator.Set{
									setvalidator.ValueStringsAre(
										stringvalidator.OneOf("plaintext", "tls"),
									),
								},
								PlanModifiers: []planmodifier.Set{setplanmodifier.RequiresReplace()},
							},
							"data_encryption_mode": schema.StringAttribute{
								Optional: true,
								Computed: true,
								MarkdownDescription: "The encryption mode used to protect data stored in AutoMQ using cloud provider's storage encryption capabilities. Supported values:\n\n	" +
									"* `NONE` - No encryption (default)\n	" +
									"* `CPMK` - Cloud Provider Managed Key encryption using cloud provider's KMS service\n\n" +
									"Changes to encryption mode require instance replacement.",
								Default: stringdefault.StaticString("NONE"),
								Validators: []validator.String{
									stringvalidator.OneOf("NONE", "CPMK"),
								},
								PlanModifiers: []planmodifier.String{
									stringplanmodifier.UseStateForUnknown(),
									stringplanmodifier.RequiresReplace(),
								},
							},
							"tls_hostname_validation_enabled": schema.BoolAttribute{
								Optional:            true,
								Computed:            true,
								MarkdownDescription: "Enable TLS hostname validation when AutoMQ brokers terminate TLS. Defaults to true. Changing this setting requires recreating the instance.",
								Default:             booldefault.StaticBool(true),
								PlanModifiers: []planmodifier.Bool{
									boolplanmodifier.UseStateForUnknown(),
									boolplanmodifier.RequiresReplace(),
								},
							},
							"certificate_authority": schema.StringAttribute{
								Optional:            true,
								MarkdownDescription: "The trusted CA certificate chain in PEM format used by AutoMQ to verify server and client certificates. Required when `mtls` authentication is enabled. For PUBLIC managed DNS zones, provide the CA used to validate client certificates; Home separately manages the server certificate and its CA.",
							},
							"certificate_chain": schema.StringAttribute{
								Optional:            true,
								MarkdownDescription: "The user-provided server certificate chain in PEM format issued by the CA. Required for TLS on PRIVATE DNS zones. For PUBLIC managed DNS zones, Home provides the server certificate and this field is not required.",
							},
							"private_key": schema.StringAttribute{
								Optional:            true,
								MarkdownDescription: "The user-provided private key in PEM format corresponding to the server certificate. Required for TLS on PRIVATE DNS zones. For PUBLIC managed DNS zones, Home provides the server private key and this field is not required.",
							},
						},
					},
					"metrics_exporter": schema.SingleNestedAttribute{
						Optional:            true,
						MarkdownDescription: "Configure Prometheus Remote Write metrics exporter.",
						Attributes: map[string]schema.Attribute{
							"prometheus": schema.SingleNestedAttribute{
								Optional:            true,
								MarkdownDescription: "Prometheus Remote Write configuration for exporting metrics.",
								Attributes: map[string]schema.Attribute{
									"auth_type": schema.StringAttribute{
										Required:            true,
										MarkdownDescription: "Authentication type for Prometheus Remote Write. Supported values: `noauth` (no authentication), `basic` (HTTP Basic authentication), `bearer` (Bearer token authentication), `sigv4` (AWS Signature Version 4 for AWS Managed Service for Prometheus).",
										Validators: []validator.String{
											stringvalidator.OneOf(allowedPrometheusAuthTypes...),
										},
									},
									"endpoint": schema.StringAttribute{
										Required:            true,
										MarkdownDescription: "Prometheus Remote Write endpoint URL. Must be a valid HTTP/HTTPS URL.",
									},
									"prometheus_arn": schema.StringAttribute{
										Optional:            true,
										MarkdownDescription: "AWS Managed Service for Prometheus workspace ARN. Required when `auth_type` is `sigv4`. Format: `arn:aws:aps:<region>:<account-id>:workspace/<workspace-id>`. Ensure the workspace region matches the instance deployment region.",
									},
									"username": schema.StringAttribute{
										Optional:            true,
										MarkdownDescription: "Username for HTTP Basic authentication. Required when `auth_type` is `basic`.",
									},
									"password": schema.StringAttribute{
										Optional:            true,
										Sensitive:           true,
										MarkdownDescription: "Password for HTTP Basic authentication. Required when `auth_type` is `basic`.",
									},
									"token": schema.StringAttribute{
										Optional:            true,
										Sensitive:           true,
										MarkdownDescription: "Bearer token for authentication. Required when `auth_type` is `bearer`.",
									},
									"labels": schema.MapAttribute{
										Optional:            true,
										MarkdownDescription: "Custom labels to attach to exported metrics as key-value pairs.",
										ElementType:         types.StringType,
									},
								},
							},
						},
					},
					"table_topic": schema.SingleNestedAttribute{
						Optional:            true,
						MarkdownDescription: "Inline table topic (Iceberg/Hive) configuration. Presence of this block enables Table Topic in place. Removing or changing it after enablement is not supported.",
						Attributes: map[string]schema.Attribute{
							"warehouse": schema.StringAttribute{
								Required:            true,
								MarkdownDescription: "Warehouse location for table data. For S3 Table catalog, provide the S3 Table Bucket ARN.",
							},
							"catalog_type": schema.StringAttribute{
								Required:            true,
								MarkdownDescription: "Catalog type for managing Iceberg tables. Supported values: `s3Table` (S3 Table Catalog), `glue` (Glue Catalog), `hive` (Hive Catalog).",
								Validators: []validator.String{
									stringvalidator.OneOf("s3Table", "glue", "hive"),
								},
							},
							"metastore_uri": schema.StringAttribute{
								Optional:            true,
								MarkdownDescription: "Hive Metastore endpoint. Required when `catalog_type` is `hive`. Format: `thrift://<host>:<port>`.",
							},
							"hive_auth_mode": schema.StringAttribute{
								Optional:            true,
								MarkdownDescription: "Authentication mode for Hive Metastore. Supported values: `NONE` (no authentication), `KERBEROS` (Kerberos authentication).",
								Validators: []validator.String{
									stringvalidator.OneOf("NONE", "KERBEROS"),
								},
							},
							"kerberos_principal": schema.StringAttribute{
								Optional:            true,
								MarkdownDescription: "Kerberos principal configured on the Hive Metastore server. Required when `hive_auth_mode` is `KERBEROS`.",
							},
							"user_principal": schema.StringAttribute{
								Optional:            true,
								MarkdownDescription: "Kerberos user principal for authentication, e.g. `username@REALM`. Required when `hive_auth_mode` is `KERBEROS`.",
							},
							"keytab_file": schema.StringAttribute{
								Optional:            true,
								Sensitive:           true,
								MarkdownDescription: "Base64-encoded Kerberos keytab file content. Required when `hive_auth_mode` is `KERBEROS`.",
							},
							"krb5conf_file": schema.StringAttribute{
								Optional:            true,
								MarkdownDescription: "Base64-encoded Kerberos krb5.conf file content. Required when `hive_auth_mode` is `KERBEROS`.",
							},
						},
					},
					"schema_registry_enabled": schema.BoolAttribute{
						Optional:            true,
						Computed:            true,
						MarkdownDescription: "Whether Schema Registry is enabled for this Kafka instance. Set this to `true` when configuring `features.table_topic`.",
						PlanModifiers: []planmodifier.Bool{
							boolplanmodifier.UseStateForUnknown(),
						},
					},
				},
			},
			"created_at": schema.StringAttribute{
				CustomType:          timetypes.RFC3339Type{},
				Computed:            true,
				MarkdownDescription: "Timestamp when the instance was created (RFC3339 format).",
			},
			"last_updated": schema.StringAttribute{
				CustomType:          timetypes.RFC3339Type{},
				Computed:            true,
				MarkdownDescription: "Timestamp when the instance was last updated (RFC3339 format).",
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The status of instance. Currently supports statuses: `Creating`, `Running`, `Deleting`, `Changing` and `Abnormal`. For definitions and limitations of each status, please refer to the [documentation](https://docs.automq.com/automq-cloud/using-automq-for-kafka/manage-instances#lifecycle).",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"endpoints": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The bootstrap endpoints of instance. AutoMQ supports multiple access protocols; therefore, the Endpoint is a list.",
				PlanModifiers: []planmodifier.List{
					listplanmodifier.UseStateForUnknown(),
				},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"display_name": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "The name of endpoint",
						},
						"network_type": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "The network type of endpoint. Currently support `VPC` and `INTERNET`. `VPC` type is generally used for internal network access, while `INTERNET` type is used for accessing the AutoMQ cluster from the internet.",
						},
						"protocol": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "Kafka security protocol used by the endpoint. Possible values are `PLAINTEXT`, `SSL`, `SASL_PLAINTEXT`, and `SASL_SSL`.",
						},
						"mechanisms": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "The supported mechanisms of endpoint. Currently support `PLAIN`, `SCRAM-SHA-256`, `SCRAM-SHA-512`.",
						},
						"bootstrap_servers": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "The bootstrap servers of endpoint.",
						},
					},
				},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{
				Create: true,
				Delete: true,
			}),
		},
	}
}

func (r *KafkaInstanceResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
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
	r.api = defaultKafkaInstanceAPI{client: client}
}

func isStringValueSet(attr types.String) bool {
	return !attr.IsNull() && !attr.IsUnknown() && strings.TrimSpace(attr.ValueString()) != ""
}

func knownStringValue(attr types.String) (string, bool) {
	if attr.IsNull() || attr.IsUnknown() {
		return "", false
	}
	value := strings.TrimSpace(attr.ValueString())
	if value == "" {
		return "", false
	}
	return value, true
}

func knownInt64Value(attr types.Int64) (int64, bool) {
	if attr.IsNull() || attr.IsUnknown() {
		return 0, false
	}
	return attr.ValueInt64(), true
}

func requireReplaceInstanceTypesForK8S(ctx context.Context, req planmodifier.ListRequest, resp *listplanmodifier.RequiresReplaceIfFuncResponse) {
	var deployType types.String
	diags := req.Plan.GetAttribute(ctx, req.Path.ParentPath().AtName("deploy_type"), &deployType)
	resp.Diagnostics.Append(diags...)
	if diags.HasError() || deployType.IsNull() || deployType.IsUnknown() {
		return
	}
	resp.RequiresReplace = instanceTypesChangeRequiresReplace(deployType)
}

func instanceTypesChangeRequiresReplace(deployType types.String) bool {
	return !deployType.IsNull() && !deployType.IsUnknown() && strings.EqualFold(deployType.ValueString(), "K8S")
}

type instanceVPCPlanModifier struct{}

func (instanceVPCPlanModifier) Description(context.Context) string {
	return "Rejects changes to the VPC of an existing Kafka instance."
}

func (m instanceVPCPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (instanceVPCPlanModifier) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.ConfigValue.IsNull() || req.Plan.Raw.IsNull() {
		return
	}

	var deployType types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, req.Path.ParentPath().AtName("deploy_type"), &deployType)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if strings.EqualFold(deployType.ValueString(), "K8S") {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Kafka Instance VPC",
			"Omit compute_specs.vpc_id for K8S deployments. The VPC is derived from the Kubernetes cluster.")
		return
	}

	if req.State.Raw.IsNull() {
		return
	}
	if req.ConfigValue.IsUnknown() || req.StateValue.IsNull() || req.StateValue.IsUnknown() {
		resp.Diagnostics.AddAttributeError(req.Path, "Cannot Verify Kafka Instance VPC",
			"The configured and current VPC IDs must be known at plan time for an existing instance. Omit compute_specs.vpc_id to retain the current VPC.")
		return
	}
	if req.ConfigValue.Equal(req.StateValue) {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Kafka Instance VPC Cannot Be Changed",
		fmt.Sprintf("The existing instance uses VPC %q. Keep this value or omit compute_specs.vpc_id.", req.StateValue.ValueString()))
}

func validateInstanceContract(ctx context.Context, plan *models.KafkaInstanceResourceModel) diag.Diagnostics {
	diagnostics := validateInstancePlanContract(ctx, plan)
	diagnostics.Append(validateInstanceInputs(plan)...)
	return diagnostics
}

func validateInstancePlanContract(ctx context.Context, plan *models.KafkaInstanceResourceModel) diag.Diagnostics {
	var diagnostics diag.Diagnostics
	if plan == nil {
		return diagnostics
	}

	diagnostics.Append(validateDeployTypeContract(ctx, plan)...)
	diagnostics.Append(validatePricingModeContract(plan)...)
	diagnostics.Append(validateWalModeContract(ctx, plan)...)
	diagnostics.Append(validateManagedResourceContract(ctx, plan)...)
	diagnostics.Append(validateFeatureContract(ctx, plan)...)

	return diagnostics
}

func validateInstanceInputs(input *models.KafkaInstanceResourceModel) diag.Diagnostics {
	var diagnostics diag.Diagnostics
	if input == nil || input.ComputeSpecs == nil {
		return diagnostics
	}

	spec := input.ComputeSpecs
	// CMP treats blank identifiers and empty bucket lists as managed. Terraform
	// treats them as explicit values that cannot be replaced on readback.
	rejectBlank := func(name string, value types.String) {
		if !value.IsNull() && !value.IsUnknown() && strings.TrimSpace(value.ValueString()) == "" {
			diagnostics.AddAttributeError(path.Root("compute_specs").AtName(name), "Invalid managed resource configuration",
				fmt.Sprintf("compute_specs.%s cannot be blank. Omit the field or set it to null for automatic management.", name))
		}
	}
	rejectBlank("dns_zone", spec.DnsZone)
	rejectBlank("instance_role", spec.InstanceRole)
	rejectBlank("key_pair", spec.KeyPair)
	if !spec.DataBuckets.IsNull() && !spec.DataBuckets.IsUnknown() && len(spec.DataBuckets.Elements()) == 0 {
		diagnostics.AddAttributeError(path.Root("compute_specs").AtName("data_buckets"), "Invalid managed resource configuration",
			"compute_specs.data_buckets cannot be empty. Omit the field or set it to null for automatic management.")
	}

	dnsZoneType, known := knownStringValue(spec.DnsZoneType)
	if !known || !strings.EqualFold(dnsZoneType, "PUBLIC") {
		return diagnostics
	}
	if spec.DnsZone.IsUnknown() || !isStringValueSet(spec.DnsZone) {
		return diagnostics
	}

	diagnostics.AddError(
		"Invalid Configuration",
		"compute_specs.dns_zone must be omitted when compute_specs.dns_zone_type is PUBLIC. PUBLIC instances use the Home-managed shared public DNS zone.",
	)
	return diagnostics
}

func validateDeployTypeContract(ctx context.Context, plan *models.KafkaInstanceResourceModel) diag.Diagnostics {
	var diagnostics diag.Diagnostics
	if plan == nil || plan.ComputeSpecs == nil {
		return diagnostics
	}
	if deployType, ok := knownStringValue(plan.ComputeSpecs.DeployType); ok && strings.EqualFold(deployType, "K8S") {
		if plan.ComputeSpecs.InstanceTypes.IsNull() {
			diagnostics.AddError(
				"Invalid Configuration",
				"When compute_specs.deploy_type is K8S, compute_specs.instance_types must be provided.",
			)
		}
		if plan.ComputeSpecs.KubernetesLBSubnets.IsNull() {
			diagnostics.AddError(
				"Invalid Configuration",
				"When compute_specs.deploy_type is K8S, compute_specs.kubernetes_load_balancer_subnets must be provided.",
			)
		}
		hasNodeGroups := false
		if !plan.ComputeSpecs.KubernetesNodeGroups.IsNull() && !plan.ComputeSpecs.KubernetesNodeGroups.IsUnknown() {
			nodeGroups, nodeGroupDiags := models.NodeGroupListToModels(ctx, plan.ComputeSpecs.KubernetesNodeGroups)
			diagnostics.Append(nodeGroupDiags...)
			hasNodeGroups = len(nodeGroups) > 0
			for i, ng := range nodeGroups {
				if !ng.ID.IsUnknown() && !isStringValueSet(ng.ID) {
					diagnostics.AddError(
						"Invalid Configuration",
						fmt.Sprintf("compute_specs.kubernetes_node_groups[%d].id must be provided when deploy_type is K8S.", i),
					)
				}
			}
		}
		if !hasNodeGroups && !plan.ComputeSpecs.KubernetesNodeGroups.IsUnknown() {
			if _, ok := knownStringValue(plan.ComputeSpecs.ScheduleSpec); !ok && !plan.ComputeSpecs.ScheduleSpec.IsUnknown() {
				diagnostics.AddError(
					"Invalid Configuration",
					"When compute_specs.deploy_type is K8S and compute_specs.kubernetes_node_groups is omitted, compute_specs.schedule_spec must be provided.",
				)
			}
		}

		if _, ok := knownStringValue(plan.ComputeSpecs.KubernetesClusterID); !ok && !plan.ComputeSpecs.KubernetesClusterID.IsUnknown() {
			diagnostics.AddError(
				"Invalid Configuration",
				"When compute_specs.deploy_type is K8S, compute_specs.kubernetes_cluster_id must be provided.",
			)
		}
	}
	return diagnostics
}

func validatePricingModeContract(plan *models.KafkaInstanceResourceModel) diag.Diagnostics {
	var diagnostics diag.Diagnostics
	if plan == nil || plan.ComputeSpecs == nil {
		return diagnostics
	}
	if pricingMode, ok := knownStringValue(plan.ComputeSpecs.PricingMode); ok {
		if strings.EqualFold(pricingMode, "UsageBased") {
			if plan.ComputeSpecs.ReservedNodeCount.IsNull() {
				diagnostics.AddError(
					"Invalid Configuration",
					"compute_specs.reserved_node_count is required when compute_specs.pricing_mode is UsageBased.",
				)
			}
			if deployType, deployTypeSet := knownStringValue(plan.ComputeSpecs.DeployType); deployTypeSet && strings.EqualFold(deployType, "IAAS") {
				if plan.ComputeSpecs.InstanceTypes.IsNull() {
					diagnostics.AddError(
						"Invalid Configuration",
						"compute_specs.instance_types is required when compute_specs.pricing_mode is UsageBased and compute_specs.deploy_type is IAAS.",
					)
				}
			}
		} else if strings.EqualFold(pricingMode, "SubscriptionBased") {
			if plan.ComputeSpecs.ReservedAku.IsNull() {
				diagnostics.AddError(
					"Invalid Configuration",
					"compute_specs.reserved_aku is required when compute_specs.pricing_mode is SubscriptionBased.",
				)
			}
		}
	}
	return diagnostics
}

func validateWalModeContract(ctx context.Context, plan *models.KafkaInstanceResourceModel) diag.Diagnostics {
	var diagnostics diag.Diagnostics
	if plan == nil || plan.ComputeSpecs == nil {
		return diagnostics
	}
	if plan.ComputeSpecs.FileSystemParam.IsUnknown() {
		return diagnostics
	}
	hasFileSystemParam := !plan.ComputeSpecs.FileSystemParam.IsNull()
	if plan.Features != nil {
		walMode, walModeSet := knownStringValue(plan.Features.WalMode)
		if !walModeSet {
			return diagnostics
		}
		if strings.EqualFold(walMode, "FSWAL") {
			var fileSystemParam *models.FileSystemParamModel
			if !hasFileSystemParam {
				diagnostics.AddError(
					"Invalid Configuration",
					"file_system_param configuration is required when wal_mode is FSWAL",
				)
			} else {
				var fileSystemDiags diag.Diagnostics
				fileSystemParam, fileSystemDiags = models.FileSystemParamObjectToModel(ctx, plan.ComputeSpecs.FileSystemParam)
				diagnostics.Append(fileSystemDiags...)
				if fileSystemDiags.HasError() {
					return diagnostics
				}
				if fileSystemParam == nil || fileSystemParam.FileSystemType.IsNull() {
					diagnostics.AddError(
						"Invalid Configuration",
						"file_system_type is required when wal_mode is FSWAL",
					)
				}
				if fileSystemParam == nil || fileSystemParam.ThroughputMibpsPerFileSystem.IsNull() {
					diagnostics.AddError(
						"Invalid Configuration",
						"throughput_mibps_per_file_system is required when wal_mode is FSWAL",
					)
				}
				if fileSystemParam == nil || fileSystemParam.FileSystemCount.IsNull() {
					diagnostics.AddError(
						"Invalid Configuration",
						"file_system_count is required when wal_mode is FSWAL",
					)
				}
				if fileSystemType, known := knownStringValue(fileSystemParam.FileSystemType); known &&
					strings.EqualFold(fileSystemType, "EFS_PROVISIONED") {
					if throughput, known := knownInt64Value(fileSystemParam.ThroughputMibpsPerFileSystem); known &&
						(throughput < 10 || throughput > 1024) {
						diagnostics.AddError(
							"Invalid Configuration",
							"When compute_specs.file_system_param.file_system_type is EFS_PROVISIONED, compute_specs.file_system_param.throughput_mibps_per_file_system must be between 10 and 1024.",
						)
					}
					if fileSystemCount, known := knownInt64Value(fileSystemParam.FileSystemCount); known &&
						fileSystemCount != 1 {
						diagnostics.AddError(
							"Invalid Configuration",
							"When compute_specs.file_system_param.file_system_type is EFS_PROVISIONED, compute_specs.file_system_param.file_system_count must be 1.",
						)
					}
				}
			}

			if deployType, ok := knownStringValue(plan.ComputeSpecs.DeployType); ok &&
				strings.EqualFold(deployType, "K8S") && fileSystemParam != nil {
				if fileSystemType, known := knownStringValue(fileSystemParam.FileSystemType); known &&
					!strings.EqualFold(fileSystemType, "EFS_PROVISIONED") {
					diagnostics.AddError(
						"Invalid Configuration",
						"When compute_specs.deploy_type is K8S and features.wal_mode is FSWAL, compute_specs.file_system_param.file_system_type must be EFS_PROVISIONED.",
					)
				}
				if fileSystemParam.SubnetIDs.IsNull() {
					diagnostics.AddError(
						"Invalid Configuration",
						"When compute_specs.deploy_type is K8S and features.wal_mode is FSWAL, compute_specs.file_system_param.subnet_ids must be provided.",
					)
				}
			}
		} else if hasFileSystemParam {
			diagnostics.AddError(
				"Invalid Configuration",
				"file_system_param configuration is only valid when wal_mode is FSWAL",
			)
		}
	} else if hasFileSystemParam {
		diagnostics.AddError(
			"Invalid Configuration",
			"file_system_param configuration is only valid when wal_mode is FSWAL",
		)
	}
	return diagnostics
}

func validateManagedResourceContract(ctx context.Context, plan *models.KafkaInstanceResourceModel) diag.Diagnostics {
	var diagnostics diag.Diagnostics
	if plan == nil || plan.ComputeSpecs == nil {
		return diagnostics
	}
	if !plan.ComputeSpecs.DataBuckets.IsNull() && !plan.ComputeSpecs.DataBuckets.IsUnknown() {
		planBuckets, bucketDiags := models.DataBucketListToModels(ctx, plan.ComputeSpecs.DataBuckets)
		if bucketDiags.HasError() {
			diagnostics.Append(bucketDiags...)
		}
		for i, bucket := range planBuckets {
			if !isStringValueSet(bucket.BucketName) && !bucket.BucketName.IsUnknown() {
				diagnostics.AddError(
					"Invalid Configuration",
					fmt.Sprintf("compute_specs.data_buckets[%d].bucket_name must be provided when data_buckets is configured.", i),
				)
			}
		}
	}

	return diagnostics
}

func validateFeatureContract(ctx context.Context, plan *models.KafkaInstanceResourceModel) diag.Diagnostics {
	var diagnostics diag.Diagnostics
	if plan == nil || plan.Features == nil {
		return diagnostics
	}
	if !plan.Features.MetricsExporter.IsNull() && !plan.Features.MetricsExporter.IsUnknown() {
		metrics, metricsDiags := models.MetricsExporterObjectToModel(ctx, plan.Features.MetricsExporter)
		diagnostics.Append(metricsDiags...)
		if metricsDiags.HasError() {
			return diagnostics
		}
		diagnostics.Append(validateMetricsExporterContract(metrics)...)
	}
	if !plan.Features.TableTopic.IsNull() && !plan.Features.TableTopic.IsUnknown() &&
		!plan.Features.SchemaRegistryEnabled.IsUnknown() &&
		(plan.Features.SchemaRegistryEnabled.IsNull() ||
			!plan.Features.SchemaRegistryEnabled.ValueBool()) {
		diagnostics.AddError(
			"Invalid Configuration",
			"features.table_topic requires features.schema_registry_enabled to be explicitly set to true.",
		)
	}
	return diagnostics
}

func validateMetricsExporterContract(metrics *models.MetricsExporterModel) diag.Diagnostics {
	var diagnostics diag.Diagnostics
	if metrics == nil {
		return diagnostics
	}
	if metrics.Prometheus == nil || !models.PrometheusExporterHasConfig(metrics.Prometheus) {
		diagnostics.AddError(
			"Invalid Configuration",
			"features.metrics_exporter must include a prometheus block with required attributes. Remove the metrics_exporter block entirely to disable metrics export.",
		)
		return diagnostics
	}
	return diagnostics
}

func (r *KafkaInstanceResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	// Timeouts are configuration-only. Older Terraform versions can carry the
	// previous block into the proposed state after it has been removed.
	timeoutPath := path.Root("timeouts")
	var configured timeouts.Value
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, timeoutPath, &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, timeoutPath, configured)...)
	protection := path.Root("deletion_protection")
	var prior, next types.Bool
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, protection, &prior)...)
	resp.Diagnostics.Append(resp.Plan.GetAttribute(ctx, protection, &next)...)
	if resp.Diagnostics.HasError() || !prior.ValueBool() || next.IsUnknown() || next.ValueBool() {
		return
	}
	// A failed apply may still persist the state returned by Update. Never
	// commit an unlock alongside a change that depends on CMP readback.
	diffs, err := resp.Plan.Raw.Diff(req.State.Raw)
	if err != nil {
		resp.Diagnostics.AddError("Cannot compare instance changes", err.Error())
		return
	}
	flag := tftypes.NewAttributePath().WithAttributeName("deletion_protection")
	for _, diff := range diffs {
		// Computed values become unknown during planning. Terraform runs
		// ModifyPlan again with resolved configuration at apply time.
		if diff.Path.Equal(flag) || (diff.Value1 != nil && !diff.Value1.IsKnown()) {
			continue
		}
		resp.Diagnostics.AddAttributeError(protection, "Disable deletion protection separately", "Set deletion_protection to false and apply that change alone before making other changes to this instance.")
		return
	}
}

func (r *KafkaInstanceResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config models.KafkaInstanceResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(validateInstanceContract(ctx, &config)...)
}

func (r *KafkaInstanceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan models.KafkaInstanceResourceModel
	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(validateInstanceContract(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx = context.WithValue(ctx, client.EnvIdKey, plan.EnvironmentID.ValueString())

	// Generate API request body from plan
	in := client.InstanceCreateParam{}
	if err := models.ExpandKafkaInstanceResource(ctx, plan, &in); err != nil {
		resp.Diagnostics.AddError("Model Expansion Error", fmt.Sprintf("Failed to expand Kafka instance resource: %s", err))
		return
	}
	logFields := map[string]any{
		"environment_id": plan.EnvironmentID.ValueString(),
		"name":           plan.Name.ValueString(),
	}
	if plan.ComputeSpecs != nil {
		if !plan.ComputeSpecs.ReservedAku.IsNull() {
			logFields["reserved_aku"] = plan.ComputeSpecs.ReservedAku.ValueInt64()
		}
	}
	tflog.Debug(ctx, "Creating new Kafka Cluster", logFields)

	out, err := r.api.CreateKafkaInstance(ctx, in)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create Kafka instance, got error: %s", err))
		return
	}
	// Start refresh from the original plan so backend-omitted fields still have
	// a state baseline during the post-create readback merge.
	state := plan
	// Flatten API response into Terraform state
	resp.Diagnostics.Append(models.FlattenKafkaInstanceBasicModel(out, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Persist the initial state so Terraform is aware of the in-flight resource
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	instanceId := state.InstanceID.ValueString()

	createTimeout := r.WithTimeouts.CreateTimeout(ctx, state.Timeouts)
	if err := waitForKafkaClusterToProvisionFunc(ctx, r.client, instanceId, models.StateCreating, createTimeout); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Error waiting for Kafka Cluster %q to provision: %s", instanceId, err))
		return
	}

	found, diags := refreshKafkaInstanceState(ctx, r, instanceId, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !found {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Kafka instance %q not found after creation", instanceId))
		return
	}

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *KafkaInstanceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state models.KafkaInstanceResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Older state has no deletion_protection attribute.
	if state.DeletionProtection.IsNull() {
		state.DeletionProtection = types.BoolValue(false)
	}
	ctx = context.WithValue(ctx, client.EnvIdKey, state.EnvironmentID.ValueString())
	instanceId := state.InstanceID.ValueString()
	found, diags := refreshKafkaInstanceState(ctx, r, instanceId, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !found {
		// Treat HTTP 404 Not Found status as a signal to recreate resource and return early
		resp.State.RemoveResource(ctx)
		return
	}
	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *KafkaInstanceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state models.KafkaInstanceResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// UseStateForUnknown can carry a managed zone ID into the plan. Only
	// configuration tells us whether the user supplied a zone.
	var config models.KafkaInstanceResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(validateInstanceInputs(&config)...)
	resp.Diagnostics.Append(validateInstancePlanContract(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx = context.WithValue(ctx, client.EnvIdKey, plan.EnvironmentID.ValueString())

	instanceId := plan.InstanceID.ValueString()
	updateTimeout := r.WithTimeouts.UpdateTimeout(ctx, state.Timeouts)

	// Validate update-only contracts that require comparing the new plan with
	// prior state, such as unsupported removal of instance config keys.
	resp.Diagnostics.Append(validateInstanceUpdateContract(ctx, instanceId, plan, state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Build the backend PATCH payload from supported online-update fields only.
	// Unsupported in-place diffs are rejected before backend I/O.
	updateParam, updatePlan, buildDiags := buildInstanceUpdateParam(ctx, plan, state)
	resp.Diagnostics.Append(buildDiags...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Commit local settings together after any required PATCH and refresh succeed.
	saveState := func() {
		state.DeletionProtection = plan.DeletionProtection
		state.Timeouts = plan.Timeouts
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	}
	if !updatePlan.hasUpdate {
		if !state.DeletionProtection.Equal(plan.DeletionProtection) || !state.Timeouts.Equal(plan.Timeouts) {
			saveState()
			return
		}
		resp.Diagnostics.AddError(
			"Unsupported Kafka Instance Update",
			fmt.Sprintf("Terraform planned an in-place update for Kafka instance %q, but none of the changed attributes are supported by the backend PATCH API. "+
				"This usually means a create-only or backend-managed attribute is missing a replacement plan modifier.", instanceId),
		)
		return
	}

	// Preserve Terraform-only or sensitive plan values that the read API may omit,
	// so the refresh after PATCH does not erase valid configuration.
	resp.Diagnostics.Append(applyUpdateStatePreservation(ctx, &state, plan, updatePlan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Check backend runtime state only after a real PATCH is required. Local
	// contract failures and unsupported diffs return before this API call.
	instance, err := r.api.GetKafkaInstance(ctx, instanceId)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to get Kafka instance %q, got error: %s", instanceId, err))
		return
	}
	if instance == nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Kafka instance %q not found", instanceId))
		return
	}
	if instance.State == nil || *instance.State != models.StateRunning {
		current := models.StateUnknown
		if instance.State != nil {
			current = *instance.State
		}
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Kafka instance %q is Currently in %q state, only instances in 'Running' state can be updated", instanceId, current))
		return
	}

	// Execute the PATCH, wait for asynchronous changes when needed, then refresh
	// from backend so Terraform state reflects server-side readback.
	if err := r.api.UpdateKafkaInstance(ctx, instanceId, updateParam); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update Kafka instance %q, got error: %s", instanceId, err))
		return
	}
	if updatePlan.shouldWait {
		if err := waitForKafkaClusterToProvisionFunc(ctx, r.client, instanceId, models.StateChanging, updateTimeout); err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Error waiting for Kafka Cluster %q to provision: %s", instanceId, err))
			return
		}
	}
	found, diags := refreshKafkaInstanceState(ctx, r, instanceId, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !found {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Kafka instance %q not found after update", instanceId))
		return
	}
	saveState()
}

func (r *KafkaInstanceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state models.KafkaInstanceResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if state.DeletionProtection.ValueBool() {
		resp.Diagnostics.AddError("Kafka instance deletion blocked", fmt.Sprintf("Kafka instance %q is protected in Terraform state. Restore the original resource configuration if necessary, set deletion_protection = false and run terraform apply separately before destroying or replacing the instance.", state.InstanceID.ValueString()))
		return
	}
	ctx = context.WithValue(ctx, client.EnvIdKey, state.EnvironmentID.ValueString())

	instanceId := state.InstanceID.ValueString()
	instance, err := r.api.GetKafkaInstance(ctx, instanceId)
	if err != nil {
		if framework.IsNotFoundError(err) {
			return
		}
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to get Kafka instance %q, got error: %s", instanceId, err))
		return
	}
	if instance == nil {
		return
	}

	if *instance.State != models.StateDeleting {
		err = r.api.DeleteKafkaInstance(ctx, instanceId)
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete Kafka instance %q, got error: %s", instanceId, err))
			return
		}
	}

	deleteTimeout := r.WithTimeouts.DeleteTimeout(ctx, state.Timeouts)
	tflog.Info(ctx, "waiting for Kafka instance to be deleted", map[string]any{"instance_id": instanceId, "timeout": deleteTimeout.String()})
	// Wait until control plane reports NotFound so acceptance tests don't leave dangling clusters.
	if err := framework.WaitForKafkaClusterToDeleted(ctx, r.client, instanceId, deleteTimeout); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Error waiting for Kafka Cluster %q to provision: %s", instanceId, err))
		return
	}
	tflog.Info(ctx, "Kafka instance deletion completed", map[string]any{"instance_id": instanceId})
	resp.State.RemoveResource(ctx)
}

func (r *KafkaInstanceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	idParts := strings.Split(req.ID, "@")

	if len(idParts) != 2 || idParts[0] == "" || idParts[1] == "" {
		resp.Diagnostics.AddError(
			"Unexpected Import Identifier",
			fmt.Sprintf("Expected import identifier with format: <environment_id>@<instance_id>, got: %q", req.ID),
		)
		return
	}
	environmentId := idParts[0]
	instanceId := idParts[1]

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("deletion_protection"), false)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment_id"), environmentId)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), instanceId)...)
	// Import has no configuration context, and the instance read API does not
	// return these user-owned maps. Seed their schema types so refresh can safely
	// preserve them without producing DynamicPseudoType state values.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("tags"), map[string]string{})...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("features").AtName("instance_configs"), map[string]string{})...)
}

func shouldRefreshInstanceEndpoints(instance *client.InstanceVO) bool {
	return instance != nil && instance.State != nil && *instance.State == models.StateRunning
}

func refreshKafkaInstanceState(ctx context.Context, r *KafkaInstanceResource, instanceId string, state *models.KafkaInstanceResourceModel) (bool, diag.Diagnostics) {
	instance, err := r.api.GetKafkaInstance(ctx, instanceId)
	if err != nil {
		if framework.IsNotFoundError(err) {
			return false, nil
		}
		return false, diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", fmt.Sprintf("Unable to get Kafka instance %q, got error: %s", instanceId, err))}
	}
	if instance == nil {
		return false, diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", fmt.Sprintf("Kafka instance %q not found", instanceId))}
	}

	diags := diag.Diagnostics{}
	diags.Append(models.FlattenKafkaInstanceModel(ctx, instance, state)...)
	if diags.HasError() {
		return true, diags
	}
	if shouldRefreshInstanceEndpoints(instance) {
		endpoints, err := r.api.GetInstanceEndpoints(ctx, instanceId)
		if err != nil {
			return true, diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", fmt.Sprintf("Unable to get endpoints for Kafka instance %q, got error: %s", instanceId, err))}
		}
		diags.Append(models.FlattenKafkaInstanceModelWithEndpoints(endpoints, state)...)
	}
	return true, diags
}

type instanceUpdatePlan struct {
	hasUpdate              bool
	shouldWait             bool
	instanceConfigsChanged bool
	certificateChanged     bool
	tableTopicChanged      bool
	instanceTypesChanged   bool
}

func validateInstanceUpdateContract(ctx context.Context, instanceId string, plan, state models.KafkaInstanceResourceModel) diag.Diagnostics {
	diags := diag.Diagnostics{}
	if plan.ComputeSpecs != nil && state.ComputeSpecs != nil && !stringAttrEqual(plan.ComputeSpecs.ScheduleSpec, state.ComputeSpecs.ScheduleSpec) {
		diags.AddError(
			"Schedule Spec Update Error",
			fmt.Sprintf("Error occurred while updating Kafka Instance %q. compute_specs.schedule_spec cannot currently be updated. Keep its existing value until schedule spec updates are supported.", instanceId),
		)
		return diags
	}
	if plan.Features != nil && state.Features != nil {
		stateTableTopic, stateTopicDiags := models.TableTopicObjectToModel(ctx, state.Features.TableTopic)
		diags.Append(stateTopicDiags...)
		planTableTopic, planTopicDiags := models.TableTopicObjectToModel(ctx, plan.Features.TableTopic)
		diags.Append(planTopicDiags...)
		if diags.HasError() {
			return diags
		}
		if stateTableTopic != nil {
			if planTableTopic == nil {
				diags.AddError("Table Topic Update Error", fmt.Sprintf("Error occurred while updating Kafka Instance %q. Table Topic is open-only and cannot be disabled by removing or setting features.table_topic to null.", instanceId))
				return diags
			}
			if !tableTopicEqual(planTableTopic, stateTableTopic) {
				diags.AddError("Table Topic Update Error", fmt.Sprintf("Error occurred while updating Kafka Instance %q. Table Topic configuration cannot be changed after it has been enabled.", instanceId))
				return diags
			}
		}
	}

	if plan.Features == nil || state.Features == nil || plan.Features.InstanceConfigs.IsUnknown() || state.Features.InstanceConfigs.IsUnknown() {
		return diags
	}

	planConfig := plan.Features.InstanceConfigs
	stateConfig := state.Features.InstanceConfigs
	if models.MapsEqual(planConfig, stateConfig) || stateConfig.IsNull() {
		return diags
	}

	for name := range stateConfig.Elements() {
		if _, ok := planConfig.Elements()[name]; !ok {
			diags.AddError("Config Update Error", fmt.Sprintf("Error occurred while updating Kafka Instance %q. "+
				" At present, we don't support the removal of instance settings from the 'configs' block, "+
				"meaning you can't reset to the instance's default settings. "+
				"As a workaround, you can find the default value and manually set the current value to match the default.", instanceId))
			return diags
		}
	}

	return diags
}

func applyUpdateStatePreservation(ctx context.Context, state *models.KafkaInstanceResourceModel, plan models.KafkaInstanceResourceModel, updatePlan instanceUpdatePlan) diag.Diagnostics {
	diags := diag.Diagnostics{}
	if state == nil {
		return diags
	}
	if updatePlan.instanceConfigsChanged && plan.Features != nil {
		if state.Features == nil {
			state.Features = &models.FeaturesModel{}
		}
		state.Features.InstanceConfigs = plan.Features.InstanceConfigs
	}

	if updatePlan.certificateChanged && plan.Features != nil && !plan.Features.Security.IsNull() && !plan.Features.Security.IsUnknown() {
		if state.Features == nil {
			state.Features = &models.FeaturesModel{}
		}
		planSecurity, planSecurityDiags := models.SecurityObjectToModel(ctx, plan.Features.Security)
		diags.Append(planSecurityDiags...)
		stateSecurity, stateSecurityDiags := models.SecurityObjectToModel(ctx, state.Features.Security)
		diags.Append(stateSecurityDiags...)
		if diags.HasError() {
			return diags
		}
		if planSecurity != nil {
			if stateSecurity == nil {
				stateSecurity = &models.SecurityModel{}
			}
			stateSecurity.CertificateAuthority = planSecurity.CertificateAuthority
			stateSecurity.CertificateChain = planSecurity.CertificateChain
			stateSecurity.PrivateKey = planSecurity.PrivateKey
			securityObject, objectDiags := models.SecurityModelToObject(ctx, stateSecurity)
			diags.Append(objectDiags...)
			if !objectDiags.HasError() {
				state.Features.Security = securityObject
			}
		}
	}

	if updatePlan.tableTopicChanged && plan.Features != nil {
		if state.Features == nil {
			state.Features = &models.FeaturesModel{}
		}
		state.Features.TableTopic = plan.Features.TableTopic
	}

	if updatePlan.instanceTypesChanged && plan.ComputeSpecs != nil {
		if state.ComputeSpecs == nil {
			state.ComputeSpecs = &models.ComputeSpecsModel{}
		}
		state.ComputeSpecs.InstanceTypes = plan.ComputeSpecs.InstanceTypes
	}

	return diags
}

func buildInstanceUpdateParam(ctx context.Context, plan, state models.KafkaInstanceResourceModel) (client.InstanceUpdateParam, instanceUpdatePlan, diag.Diagnostics) {
	updateParam := client.InstanceUpdateParam{}
	updatePlan := instanceUpdatePlan{}
	diags := diag.Diagnostics{}

	ensureSpec := func() *client.SpecificationUpdateParam {
		if updateParam.Spec == nil {
			updateParam.Spec = &client.SpecificationUpdateParam{}
		}
		return updateParam.Spec
	}

	ensureFeatures := func() *client.InstanceFeatureParam {
		if updateParam.Features == nil {
			updateParam.Features = &client.InstanceFeatureParam{}
		}
		return updateParam.Features
	}

	if planName := plan.Name.ValueString(); planName != state.Name.ValueString() {
		name := planName
		updateParam.Name = &name
		updatePlan.hasUpdate = true
	}

	if planDesc := plan.Description.ValueString(); planDesc != state.Description.ValueString() {
		desc := planDesc
		updateParam.Description = &desc
		updatePlan.hasUpdate = true
	}

	if plan.Features != nil && state.Features != nil && !plan.Features.InstanceConfigs.IsUnknown() && !state.Features.InstanceConfigs.IsUnknown() {
		planConfig := plan.Features.InstanceConfigs
		stateConfig := state.Features.InstanceConfigs
		if !models.MapsEqual(planConfig, stateConfig) {
			features := ensureFeatures()
			features.InstanceConfigs = models.ExpandStringValueMap(planConfig)
			updatePlan.hasUpdate = true
			updatePlan.shouldWait = true
			updatePlan.instanceConfigsChanged = true
		}
	}

	if plan.Features != nil && state.Features != nil {
		planSecurity, planSecurityDiags := models.SecurityObjectToModel(ctx, plan.Features.Security)
		diags.Append(planSecurityDiags...)
		stateSecurity, stateSecurityDiags := models.SecurityObjectToModel(ctx, state.Features.Security)
		diags.Append(stateSecurityDiags...)
		if diags.HasError() {
			return updateParam, updatePlan, diags
		}
		if planSecurity != nil && stateSecurity != nil &&
			(!planSecurity.CertificateAuthority.Equal(stateSecurity.CertificateAuthority) ||
				!planSecurity.CertificateChain.Equal(stateSecurity.CertificateChain) ||
				!planSecurity.PrivateKey.Equal(stateSecurity.PrivateKey)) {
			features := ensureFeatures()
			security := &client.InstanceSecurityParam{}
			ca := planSecurity.CertificateAuthority.ValueString()
			security.CertificateAuthority = &ca
			chain := planSecurity.CertificateChain.ValueString()
			security.CertificateChain = &chain
			privateKey := planSecurity.PrivateKey.ValueString()
			security.PrivateKey = &privateKey
			features.Security = security
			updatePlan.hasUpdate = true
			updatePlan.shouldWait = true
			updatePlan.certificateChanged = true
		}
	}

	planVersion := plan.Version.ValueString()
	if planVersion != "" && planVersion != state.Version.ValueString() {
		version := planVersion
		updateParam.Version = &version
		updatePlan.hasUpdate = true
		updatePlan.shouldWait = true
	}

	if plan.Features != nil {
		var stateMetrics *models.MetricsExporterModel
		if state.Features != nil {
			var stateMetricDiags diag.Diagnostics
			stateMetrics, stateMetricDiags = models.MetricsExporterObjectToModel(ctx, state.Features.MetricsExporter)
			diags.Append(stateMetricDiags...)
		}
		planMetrics, planMetricDiags := models.MetricsExporterObjectToModel(ctx, plan.Features.MetricsExporter)
		diags.Append(planMetricDiags...)
		if diags.HasError() {
			return updateParam, updatePlan, diags
		}
		if metricsExporterChanged(planMetrics, stateMetrics) {
			exporter, hasExporter := models.BuildMetricsExporterParam(planMetrics)
			features := ensureFeatures()
			if hasExporter {
				features.MetricsExporter = exporter
				updatePlan.hasUpdate = true
				updatePlan.shouldWait = true
			} else if stateMetrics != nil {
				enabled := false
				prom := &client.InstancePrometheusExporterParam{Enabled: &enabled}
				features.MetricsExporter = &client.InstanceMetricsExporterParam{Prometheus: prom}
				updatePlan.hasUpdate = true
				updatePlan.shouldWait = true
			}
		}
	}

	if plan.Features != nil {
		var stateTableTopic *models.TableTopicModel
		if state.Features != nil {
			var stateTopicDiags diag.Diagnostics
			stateTableTopic, stateTopicDiags = models.TableTopicObjectToModel(ctx, state.Features.TableTopic)
			diags.Append(stateTopicDiags...)
		}
		planTableTopic, planTopicDiags := models.TableTopicObjectToModel(ctx, plan.Features.TableTopic)
		diags.Append(planTopicDiags...)
		if diags.HasError() {
			return updateParam, updatePlan, diags
		}
		if stateTableTopic == nil && planTableTopic != nil {
			tableTopic := models.BuildTableTopicParam(planTableTopic)
			features := ensureFeatures()
			features.TableTopic = tableTopic
			updatePlan.hasUpdate = true
			updatePlan.shouldWait = true
			updatePlan.tableTopicChanged = true
		}

		var stateSchemaRegistryEnabled types.Bool
		if state.Features != nil {
			stateSchemaRegistryEnabled = state.Features.SchemaRegistryEnabled
		}
		if boolAttrChanged(plan.Features.SchemaRegistryEnabled, stateSchemaRegistryEnabled) {
			enabled := plan.Features.SchemaRegistryEnabled.ValueBool()
			features := ensureFeatures()
			features.SchemaRegistryEnabled = &enabled
			updatePlan.hasUpdate = true
			updatePlan.shouldWait = true
		}
	}

	if plan.ComputeSpecs != nil {
		if planAKUValue, ok := knownInt64Value(plan.ComputeSpecs.ReservedAku); ok {
			planAKU := int32(planAKUValue)
			stateAKU := int32(0)
			if state.ComputeSpecs != nil {
				if stateAKUValue, ok := knownInt64Value(state.ComputeSpecs.ReservedAku); ok {
					stateAKU = int32(stateAKUValue)
				}
			}
			if planAKU != stateAKU {
				spec := ensureSpec()
				spec.ReservedAku = &planAKU
				updatePlan.hasUpdate = true
				updatePlan.shouldWait = true
			}
		}
	}

	if plan.ComputeSpecs != nil {
		if planNodeCountValue, ok := knownInt64Value(plan.ComputeSpecs.ReservedNodeCount); ok {
			planNodeCount := int32(planNodeCountValue)
			stateNodeCount := int32(0)
			if state.ComputeSpecs != nil {
				if stateNodeCountValue, ok := knownInt64Value(state.ComputeSpecs.ReservedNodeCount); ok {
					stateNodeCount = int32(stateNodeCountValue)
				}
			}
			if planNodeCount != stateNodeCount {
				spec := ensureSpec()
				spec.ReservedNodeCount = &planNodeCount
				updatePlan.hasUpdate = true
				updatePlan.shouldWait = true
			}
		}
	}

	if plan.ComputeSpecs != nil {
		if shouldUpdateInstanceTypes(plan.ComputeSpecs, state.ComputeSpecs) {
			var instanceTypes []string
			planDiags := plan.ComputeSpecs.InstanceTypes.ElementsAs(ctx, &instanceTypes, false)
			diags.Append(planDiags...)
			if diags.HasError() {
				return updateParam, updatePlan, diags
			}
			spec := ensureSpec()
			spec.NodeConfig = &client.NodeConfigParam{InstanceTypes: instanceTypes}
			updatePlan.hasUpdate = true
			updatePlan.shouldWait = true
			updatePlan.instanceTypesChanged = true
		}
	}

	if plan.ComputeSpecs != nil {
		var stateFileSystemParam *models.FileSystemParamModel
		if state.ComputeSpecs != nil {
			var stateFileSystemDiags diag.Diagnostics
			stateFileSystemParam, stateFileSystemDiags = models.FileSystemParamObjectToModel(ctx, state.ComputeSpecs.FileSystemParam)
			diags.Append(stateFileSystemDiags...)
		}

		planFileSystemParam, planFileSystemDiags := models.FileSystemParamObjectToModel(ctx, plan.ComputeSpecs.FileSystemParam)
		diags.Append(planFileSystemDiags...)
		if diags.HasError() {
			return updateParam, updatePlan, diags
		}
		if fileSystemUpdateParamChanged(planFileSystemParam, stateFileSystemParam) {
			if planFileSystemParam != nil {
				fileSystemParam := &client.FileSystemUpdateParam{
					ThroughputMiBpsPerFileSystem: int32(planFileSystemParam.ThroughputMibpsPerFileSystem.ValueInt64()),
					FileSystemCount:              int32(planFileSystemParam.FileSystemCount.ValueInt64()),
				}

				spec := ensureSpec()
				spec.FileSystem = fileSystemParam
				updatePlan.hasUpdate = true
				updatePlan.shouldWait = true
			}
		}
	}

	return updateParam, updatePlan, diags
}

func shouldUpdateInstanceTypes(plan, state *models.ComputeSpecsModel) bool {
	if plan == nil || state == nil {
		return false
	}
	if pricingMode, ok := knownStringValue(plan.PricingMode); !ok || !strings.EqualFold(pricingMode, "UsageBased") {
		return false
	}
	if deployType, ok := knownStringValue(plan.DeployType); !ok || !strings.EqualFold(deployType, "IAAS") {
		return false
	}
	if plan.InstanceTypes.IsNull() || plan.InstanceTypes.IsUnknown() {
		return false
	}
	return !listAttrEqual(plan.InstanceTypes, state.InstanceTypes)
}

func metricsExporterChanged(plan, state *models.MetricsExporterModel) bool {
	if plan == nil {
		return state != nil
	}
	if state == nil {
		return models.MetricsExporterHasConfig(plan)
	}
	if !prometheusExporterEqual(plan.Prometheus, state.Prometheus) {
		return true
	}
	return false
}

func prometheusExporterEqual(plan, state *models.PrometheusExporterModel) bool {
	if plan == nil || state == nil {
		return plan == nil && state == nil
	}
	if !stringAttrEqual(plan.AuthType, state.AuthType) {
		return false
	}
	if !stringAttrEqual(plan.EndPoint, state.EndPoint) {
		return false
	}
	if !stringAttrEqual(plan.PrometheusArn, state.PrometheusArn) {
		return false
	}
	if !stringAttrEqual(plan.Username, state.Username) {
		return false
	}
	if !stringAttrEqual(plan.Password, state.Password) {
		return false
	}
	if !stringAttrEqual(plan.Token, state.Token) {
		return false
	}
	if !mapAttrEqual(plan.Labels, state.Labels) {
		return false
	}
	return true
}

func stringAttrEqual(plan, state types.String) bool {
	if plan.IsUnknown() {
		return true
	}
	if plan.IsNull() {
		return state.IsNull() || state.IsUnknown()
	}
	if state.IsNull() || state.IsUnknown() {
		return false
	}
	return plan.ValueString() == state.ValueString()
}

func mapAttrEqual(plan, state types.Map) bool {
	if plan.IsUnknown() {
		return true
	}
	if plan.IsNull() {
		return state.IsNull() || state.IsUnknown()
	}
	if state.IsNull() || state.IsUnknown() {
		return false
	}
	return plan.Equal(state)
}

func listAttrEqual(plan, state types.List) bool {
	if plan.IsUnknown() {
		return true
	}
	if plan.IsNull() {
		return state.IsNull() || state.IsUnknown()
	}
	if state.IsNull() || state.IsUnknown() {
		return false
	}
	return plan.Equal(state)
}

func boolAttrChanged(plan, state types.Bool) bool {
	if plan.IsUnknown() || plan.IsNull() {
		return false
	}
	if state.IsUnknown() || state.IsNull() {
		return true
	}
	return plan.ValueBool() != state.ValueBool()
}

func tableTopicEqual(plan, state *models.TableTopicModel) bool {
	if plan == nil || state == nil {
		return plan == nil && state == nil
	}
	return stringAttrEqual(plan.Warehouse, state.Warehouse) &&
		stringAttrEqual(plan.CatalogType, state.CatalogType) &&
		stringAttrEqual(plan.MetastoreURI, state.MetastoreURI) &&
		stringAttrEqual(plan.HiveAuthMode, state.HiveAuthMode) &&
		stringAttrEqual(plan.KerberosPrincipal, state.KerberosPrincipal) &&
		stringAttrEqual(plan.UserPrincipal, state.UserPrincipal) &&
		stringAttrEqual(plan.KeytabFile, state.KeytabFile) &&
		stringAttrEqual(plan.Krb5ConfFile, state.Krb5ConfFile)
}

func fileSystemUpdateParamChanged(plan, state *models.FileSystemParamModel) bool {
	if plan == nil {
		return state != nil
	}
	if state == nil {
		return plan != nil
	}

	if !int64AttrEqual(plan.ThroughputMibpsPerFileSystem, state.ThroughputMibpsPerFileSystem) {
		return true
	}

	if !int64AttrEqual(plan.FileSystemCount, state.FileSystemCount) {
		return true
	}

	return false
}

func int64AttrEqual(plan, state types.Int64) bool {
	if plan.IsUnknown() {
		return true
	}
	if plan.IsNull() {
		return state.IsNull() || state.IsUnknown()
	}
	if state.IsNull() || state.IsUnknown() {
		return false
	}
	return plan.ValueInt64() == state.ValueInt64()
}

var waitForKafkaClusterToProvisionFunc = framework.WaitForKafkaClusterToProvision

// Import seeds typed empty maps. Keep them when configuration omits the
// attribute so RequiresReplace only sees actual tag changes.
type preserveEmptyInstanceMap struct{}

func (preserveEmptyInstanceMap) Description(context.Context) string {
	return "Keep an empty instance map when omitted from configuration."
}
func (m preserveEmptyInstanceMap) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}
func (preserveEmptyInstanceMap) PlanModifyMap(_ context.Context, req planmodifier.MapRequest, resp *planmodifier.MapResponse) {
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	// Preserve removal semantics for previously configured non-empty maps.
	resp.PlanValue = req.ConfigValue
	if !req.StateValue.IsUnknown() && len(req.StateValue.Elements()) == 0 {
		resp.PlanValue = req.StateValue
	}
}
