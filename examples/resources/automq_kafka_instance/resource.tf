# AWS IAAS example
resource "automq_kafka_instance" "example" {
  environment_id = var.automq_environment_id
  name           = "automq-example"
  description    = "example deployment using inline compute specs"
  version        = "5.3.5"

  tags = {
    environment = "production"
    team        = "platform"
  }

  compute_specs = {
    reserved_aku = 6
    pricing_mode = "SubscriptionBased"
    deploy_type  = "IAAS"

    # For AWS environments with the Control Plane PUBLIC_DNS_ZONE Feature enabled,
    # set dns_zone_type = "PUBLIC" and omit dns_zone to use the shared managed public zone.
    # dns_zone_type = "PUBLIC"

    networks = [
      {
        zone    = "us-east-1a"
        subnets = ["subnet-aaaaaa"]
      }
    ]

    # broker_zones = ["us-east-1a"] # Optional on Data Plane 5.6.0+. Values must come from networks[*].zone; create-time only.

    data_buckets = [
      {
        bucket_name = "automq-data-bucket"
      }
    ]

    # security_groups = ["sg-example123"] # Optional. Omit this field entirely to let backend auto-generate. If specified, must contain at least one security group.
  }

  features = {
    wal_mode = "EBSWAL"
    security = {
      authentication_methods   = ["anonymous"]
      transit_encryption_modes = ["plaintext"]
    }
    schema_registry_enabled = true

    # Optional. Adding this block enables Table Topic in place on eligible instances.
    # Keep schema_registry_enabled explicitly true because Table Topic depends on Schema Registry.
    table_topic = {
      catalog_type = "glue"
      warehouse    = "s3://automq-table-topic-warehouse"
    }
  }
}

variable "automq_environment_id" {
  type = string
}
