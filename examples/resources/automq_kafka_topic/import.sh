# Import format: <environment_id>@<kafka_instance_id>@<topic_id>
# kafka_instance_id - Parent Kafka instance ID (for example, kf-xyz789)
# topic_id          - Topic identifier visible in the AutoMQ console or Terraform state
# Set partition to the current count before importing. The default is 16.
# Kafka does not support reducing the partition count.
terraform import automq_kafka_topic.example env-abc123@kf-xyz789@topic-uuid
