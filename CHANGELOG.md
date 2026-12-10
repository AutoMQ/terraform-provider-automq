## 0.4.13 (Unreleased)

FEATURES:
* Add CPU autoscaling support for Connect clusters using Kubernetes HPA and Pod CPU utilization. A compatible Metrics Server is required in the target Kubernetes cluster.
* Allow selecting a VPC when creating IAAS Kafka instances with `compute_specs.vpc_id`. Selecting a VPC different from the Control Plane VPC requires CMP 8.4.17 or later; for K8S deployments, VPC is derived from the selected Kubernetes cluster.
* Add Home-managed Public DNS Zone support for Kafka instances with `compute_specs.dns_zone_type = "PUBLIC"` in AWS environments where the CMP `PUBLIC_DNS_ZONE` Feature is enabled. Omit `dns_zone`; Home manages the shared public zone and TLS server certificate.

ENHANCEMENTS:
* Defer conditional compute-spec validation while Terraform values are unknown, avoiding false configuration errors for values resolved during planning.
