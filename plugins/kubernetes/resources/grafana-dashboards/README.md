# OpsHub Kubernetes Grafana Dashboards

These dashboard templates are optional assets for the Grafana add-on entry.
OpsHub does not import them automatically in phase 7. Users can import them
manually into an existing Grafana instance, then configure the matching UID and
slug in the Grafana add-on page.

Default mappings:

| Resource | UID | File |
|:---|:---|:---|
| Cluster | `opshub-k8s-cluster-overview` | `opshub-k8s-cluster-overview.json` |
| Node | `opshub-k8s-node-detail` | `opshub-k8s-node-detail.json` |
| Pod | `opshub-k8s-pod-detail` | `opshub-k8s-pod-detail.json` |
| Workload | `opshub-k8s-workload-detail` | `opshub-k8s-workload-detail.json` |
