"""Render one read-only APM batch for an existing Collector, Tempo and Prometheus."""

import argparse
from copy import deepcopy
import json
from pathlib import Path
import re
import sys

import yaml


COLLECTOR = (
    "docker.m.daocloud.io/otel/opentelemetry-collector-contrib"
    "@sha256:9742116fb9441d82900be0f35be168e14714fa64ff1f0f7aa182cfcf676832b1"
)
BASE = Path(__file__).with_name("collector.yaml")
ROLE_SERVICE_PROXY = "services/proxy"
GATEWAY_NAMESPACE = "ids-monitoring"
SKYWALKING_SCOPE = "filter/skywalking-dev"


def ports(batch):
    for index, name in enumerate(batch["services"], start=1):
        yield name, f"metrics-{index}", 9463 + index


def metrics_proxy(batch, port):
    return f"http:{batch['name']}-metrics:{port}"


def collector(batch):
    config = yaml.safe_load(BASE.read_text())
    accepted = " or ".join(
        f'resource.attributes["service.name"] == {json.dumps(name)}' for name in batch["services"]
    )
    config["processors"]["filter/identity"]["traces"]["span"] = [
        f"not ({accepted})",
        'resource.attributes["k8s.namespace.name"] != "${env:APM_NAMESPACE}"',
        'resource.attributes["k8s.deployment.name"] != resource.attributes["service.name"]',
        'resource.attributes["k8s.pod.name"] == nil or resource.attributes["k8s.pod.name"] == ""',
    ]
    config["processors"]["resource/bind"]["attributes"].append(
        {"key": "service.instance.id", "from_attribute": "k8s.pod.name", "action": "upsert"}
    )
    config["exporters"].pop("otlp/tempo")
    prometheus = config["exporters"].pop("prometheus")
    pipelines = config["service"]["pipelines"]
    pipelines["traces/ingest"]["exporters"] = ["forward/metrics"]
    metric_receivers = pipelines.pop("metrics")["receivers"]
    for name, port_name, port in ports(batch):
        selector = f"filter/{port_name}"
        exporter = f"prometheus/{port_name}"
        config["processors"][selector] = {
            "error_mode": "propagate",
            "metrics": {"datapoint": [f'attributes["service"] != {json.dumps(name)}']},
        }
        config["exporters"][exporter] = {**prometheus, "endpoint": f"0.0.0.0:{port}"}
        pipelines[f"metrics/{port_name}"] = {
            "receivers": metric_receivers,
            "processors": [selector],
            "exporters": [exporter],
        }
    return config


def gateway(batch, config, mode):
    name = batch["name"]
    namespace = batch["namespace"]
    processors = config["processors"]
    exporters = config["exporters"]
    pipelines = config["service"]["pipelines"]
    old = pipelines["traces/skywalking"]
    namespace_filter = {"spans": {"include": {"match_type": "strict", "resources": [
        {"key": "k8s.namespace.name", "value": namespace},
    ]}}}
    if (processors.get(SKYWALKING_SCOPE) != namespace_filter
            or SKYWALKING_SCOPE not in old["processors"]
            or old["exporters"] != ["otlp/skywalking"]):
        raise ValueError("The shared SkyWalking namespace route changed")

    # Identify the Pod by its connection to the gateway. Remove client-supplied
    # scope hints on this branch before asking Kubernetes to identify it.
    clean = f"resource/{name}-claims"
    associate = f"k8sattributes/{name}"
    in_namespace = f"filter/{name}-namespace"
    service_filter = f"filter/{name}-services"
    skip = f"filter/{name}-skip-skywalking"
    pipeline = f"traces/{name}"
    exporter = f"otlphttp/{name}"
    old["processors"] = [p for p in old["processors"] if p != skip]
    processors.pop(skip, None)
    if mode == "remove":
        for processor in (clean, associate, in_namespace, service_filter):
            processors.pop(processor, None)
        pipelines.pop(pipeline, None)
        exporters.pop(exporter, None)
        return config

    processors[clean] = {"attributes": [
        {"key": attribute, "action": "delete"} for attribute in (
            "k8s.namespace.name", "k8s.cluster.uid", "k8s.pod.ip",
            "k8s.pod.name", "k8s.pod.uid", "k8s.deployment.name", "service.instance.id",
        )
    ]}
    processors[associate] = deepcopy(processors["k8sattributes"])
    processors[associate]["pod_association"] = [{"sources": [{"from": "connection"}]}]
    processors[associate]["filter"] = {"namespace": namespace}
    processors[in_namespace] = namespace_filter
    match = {"match_type": "strict", "services": batch["services"]}
    processors[service_filter] = {"spans": {"include": match}}
    exporter_token = gateway_token_var(batch)
    exporters[exporter] = {
        "endpoint": f"https://{name}-otlp.{namespace}.svc.cluster.local:4318",
        "tls": {"ca_file": f"/etc/apm/{name}/ca.crt"},
        "headers": {"Authorization": f"Bearer ${{env:{exporter_token}}}"},
        "timeout": "5s",
        "sending_queue": {"enabled": True, "num_consumers": 2, "queue_size": 64},
        "retry_on_failure": {"enabled": True, "max_elapsed_time": "30s"},
    }
    pipelines[pipeline] = {
        "receivers": ["otlp"],
        "processors": ["memory_limiter", clean, associate, in_namespace, service_filter, "batch"],
        "exporters": [exporter],
    }
    if mode == "cut":
        processors[skip] = {"spans": {"exclude": match}}
        old["processors"].insert(old["processors"].index(SKYWALKING_SCOPE) + 1, skip)
    return config


def gateway_token_var(batch):
    return batch["name"].upper().replace("-", "_") + "_TOKEN"


def resources(batch):
    name = batch["name"]
    ns = batch["namespace"]
    labels = {"app.kubernetes.io/name": "opscenter-apm-metrics", "app.kubernetes.io/instance": name}

    def resource(api_version, kind, suffix="", **data):
        return {
            "apiVersion": api_version,
            "kind": kind,
            "metadata": {"name": name + suffix, "namespace": ns, "labels": labels},
            **data,
        }

    volume_mounts = [
        {"name": "config", "mountPath": "/etc/apm", "readOnly": True},
        {"name": "ingest", "mountPath": "/run/apm", "readOnly": True},
    ]
    shipper = {
        "name": "collector", "image": COLLECTOR, "args": ["--config=/etc/apm/collector.yaml"],
        "env": [
            {"name": "APM_CLUSTER_UID", "value": batch["cluster_uid"]},
            {"name": "APM_NAMESPACE", "valueFrom": {"fieldRef": {"fieldPath": "metadata.namespace"}}},
            {"name": "GOMEMLIMIT", "value": "256MiB"},
        ],
        "ports": [{"name": "otlp-https", "containerPort": 4318}, {"name": "health", "containerPort": 13133}]
        + [{"name": port, "containerPort": number} for _, port, number in ports(batch)],
        "readinessProbe": {"httpGet": {"path": "/", "port": "health"}, "periodSeconds": 5},
        "resources": {"requests": {"cpu": "50m", "memory": "128Mi"}, "limits": {"cpu": "1", "memory": "384Mi"}},
        "securityContext": {"allowPrivilegeEscalation": False, "readOnlyRootFilesystem": True,
                            "capabilities": {"drop": ["ALL"]}},
        "volumeMounts": volume_mounts,
    }
    yield resource("apps/v1", "Deployment", spec={
        "replicas": 1,
        "strategy": {"type": "Recreate"},
        "selector": {"matchLabels": labels},
        "template": {"metadata": {"labels": labels}, "spec": {
            "automountServiceAccountToken": False,
            "securityContext": {"runAsNonRoot": True, "runAsUser": 10001,
                                "runAsGroup": 10001, "fsGroup": 10001},
            "containers": [shipper],
            "volumes": [
                {"name": "config", "configMap": {"name": name}},
                {"name": "ingest", "secret": {"secretName": f"{name}-ingest", "defaultMode": 0o440}},
            ],
        }},
    })
    yield resource("v1", "Service", "-otlp", spec={
        "selector": labels, "ports": [{"name": "otlp-https", "port": 4318, "targetPort": "otlp-https"}],
    })
    yield resource("v1", "Service", "-metrics", spec={
        "selector": labels,
        "ports": [{"name": port, "port": number, "targetPort": port} for _, port, number in ports(batch)],
    })
    yield resource("networking.k8s.io/v1", "NetworkPolicy", spec={
        "podSelector": {"matchLabels": labels},
        "policyTypes": ["Ingress"],
        "ingress": [
            {"from": [{"namespaceSelector": {"matchLabels": {"kubernetes.io/metadata.name": GATEWAY_NAMESPACE}},
                       "podSelector": {"matchLabels": {"app": "otel-gateway"}}}],
             "ports": [{"protocol": "TCP", "port": 4318}]},
            {"from": [{"ipBlock": {"cidr": cidr}} for cidr in batch["api_proxy_sources"]],
             "ports": [{"protocol": "TCP", "port": number} for _, _, number in ports(batch)]},
        ],
    })
    yield resource("v1", "ServiceAccount", "-scrape", automountServiceAccountToken=False)
    yield resource("rbac.authorization.k8s.io/v1", "Role", "-scrape", rules=[
        {"apiGroups": [""], "resources": [ROLE_SERVICE_PROXY], "verbs": ["get"],
         "resourceNames": [metrics_proxy(batch, port) for _, port, _ in ports(batch)]},
    ])
    yield resource("rbac.authorization.k8s.io/v1", "RoleBinding", "-scrape",
                   subjects=[{"kind": "ServiceAccount", "name": f"{name}-scrape", "namespace": ns}],
                   roleRef={"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": f"{name}-scrape"})


def prometheus(batch):
    name = batch["name"]
    ns = batch["namespace"]
    identity_dir = f"/etc/prometheus/file_sd/{name}-identity"
    return {"scrape_configs": [
        {
            "job_name": f"{name}-{port}",
            "scheme": "https", "scrape_interval": "15s", "scrape_timeout": "5s", "sample_limit": 10000,
            "metrics_path": f"/api/v1/namespaces/{ns}/services/{metrics_proxy(batch, port)}/proxy/metrics",
            "authorization": {"credentials_file": identity_dir + "/metrics.token"},
            "tls_config": {"ca_file": identity_dir + "/cluster-ca.crt"},
            "static_configs": [{"targets": [batch["kubernetes_api"]], "labels": {
                "apm_cluster_uid": batch["cluster_uid"], "apm_namespace": ns, "apm_service": service,
            }}],
            "relabel_configs": [{"target_label": "job", "replacement": "opshub_apm_spans"}],
            "metric_relabel_configs": [{"source_labels": ["service"], "regex": service, "action": "keep"}],
        }
        for service, port, _ in ports(batch)
    ]}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("batch", type=Path)
    parser.add_argument("output", choices=["collector", "kubernetes", "prometheus", "dual", "cut", "remove"])
    args = parser.parse_args()
    batch = yaml.safe_load(args.batch.read_text())
    names = batch["services"]
    if (not names or len(names) != len(set(names))
            or not all(re.fullmatch(r"[a-z0-9]+(?:-[a-z0-9]+)*", name) for name in names)):
        parser.error("services must be distinct Kubernetes Deployment names")
    if args.output == "kubernetes":
        yaml.safe_dump_all(resources(batch), sys.stdout, sort_keys=False)
    else:
        if args.output == "collector":
            config = collector(batch)
        elif args.output == "prometheus":
            config = prometheus(batch)
        else:
            config = gateway(batch, yaml.safe_load(sys.stdin), args.output)
        yaml.safe_dump(config, sys.stdout, sort_keys=False)


if __name__ == "__main__":
    main()
