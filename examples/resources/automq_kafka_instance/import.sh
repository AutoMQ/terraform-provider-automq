# Import format: <environment_id>@<instance_id>
# environment_id - AutoMQ BYOC environment identifier (for example, env-abc123)
# instance_id    - Kafka instance ID returned by AutoMQ (for example, kf-xyz789)
# Match non-default immutable settings, such as dns_zone_type = "PUBLIC".
# Keep networks and security_groups in the order shown by terraform state show.
# Differences can cause Terraform to replace the instance.
terraform import automq_kafka_instance.example env-abc123@kf-xyz789
