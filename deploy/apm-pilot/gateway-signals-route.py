#!/usr/bin/env python3
"""Manage the dev signals branch of the existing Collector 0.67 gateway."""
import argparse
import sys

import yaml


PIPE = "traces/opshub-apm-signals-dev"
GRAPH_PIPE = "traces/opshub-apm-signals-dev-graph"
SCOPE = "filter/opshub-apm-signals-dev-namespace"
ONLY_BROWSER = "filter/opshub-apm-signals-dev-browser"
CLAIMS = "resource/opshub-apm-signals-dev-claims"
ASSOCIATE = "k8sattributes/opshub-apm-signals-dev"
BROWSER_MARKER = "resource/opshub-apm-signals-dev-browser"
GRAPH_MARKER = "resource/opshub-apm-signals-dev-graph"
BATCH = "batch/opshub-apm-signals-dev"
EXPORTER = "otlphttp/opshub-apm-signals-dev"
NAMESPACE = "ids-service-dev"
INGEST = f"https://opscenter-apm-signals-dev-otlp.{NAMESPACE}.svc.cluster.local:4318"


def render(config, remove=False):
    processors = config["processors"]
    exporters = config["exporters"]
    pipelines = config["service"]["pipelines"]
    if remove:
        for pipeline in (PIPE, GRAPH_PIPE):
            pipelines.pop(pipeline, None)
        for component in (SCOPE, ONLY_BROWSER, CLAIMS, ASSOCIATE, BROWSER_MARKER, GRAPH_MARKER, BATCH):
            processors.pop(component, None)
        exporters.pop(EXPORTER, None)
        return config
    normalization = "transform/ids-seat-browser"
    if "otlp" not in config["receivers"] or any(name not in processors for name in (
        "memory_limiter", normalization, "k8sattributes",
    )):
        raise ValueError("The known gateway receiver or browser normalization is missing")
    processors[SCOPE] = {"spans": {"include": {"match_type": "strict", "resources": [
        {"key": "k8s.namespace.name", "value": NAMESPACE},
    ]}}}
    processors[ONLY_BROWSER] = {"spans": {"include": {"match_type": "strict", "services": ["ids-seat-web"], "resources": [
        {"key": "ids.telemetry.role", "value": "browser"},
    ]}}}
    # Graph identity comes from the gateway's Pod connection, not resource
    # fields supplied by the sender. The browser can report outside K8s.
    processors[CLAIMS] = {"attributes": [{"key": key, "action": "delete"} for key in (
        "k8s.namespace.name", "k8s.cluster.uid", "k8s.pod.ip", "k8s.pod.name", "k8s.pod.uid",
        "k8s.deployment.name", "k8s.node.name", "service.instance.id",
    )]}
    processors[ASSOCIATE] = {
        "auth_type": "serviceAccount", "passthrough": False,
        "filter": {"namespace": NAMESPACE},
        "extract": {"metadata": ["k8s.namespace.name", "k8s.pod.name", "k8s.pod.uid"]},
        "pod_association": [{"sources": [{"from": "connection"}]}],
    }
    for marker, signal in [(BROWSER_MARKER, "browser"), (GRAPH_MARKER, "graph")]:
        processors[marker] = {"attributes": [{"key": "opshub.apm.signal", "value": signal, "action": "upsert"}]}
    processors[BATCH] = {"timeout": "2s", "send_batch_size": 512, "send_batch_max_size": 512}
    exporters[EXPORTER] = {
        "endpoint": INGEST,
        "tls": {"ca_file": "/etc/opshub-apm-signals-dev/ca.crt"},
        "headers": {"Authorization": "Bearer ${env:OPSHUB_APM_SIGNALS_DEV_TOKEN}"},
        "timeout": "2s",
        "sending_queue": {"enabled": True, "num_consumers": 4, "queue_size": 128},
        "retry_on_failure": {"enabled": False},
    }
    pipelines[PIPE] = {
        "receivers": ["otlp"],
        "processors": ["memory_limiter", normalization, "k8sattributes", SCOPE, ONLY_BROWSER, BROWSER_MARKER, BATCH],
        "exporters": [EXPORTER],
    }
    pipelines[GRAPH_PIPE] = {
        "receivers": ["otlp"],
        "processors": ["memory_limiter", CLAIMS, ASSOCIATE, SCOPE, GRAPH_MARKER, BATCH],
        "exporters": [EXPORTER],
    }
    return config


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=["add", "remove"])
    args = parser.parse_args()
    yaml.safe_dump(render(yaml.safe_load(sys.stdin), args.mode == "remove"),
                   sys.stdout, allow_unicode=True, sort_keys=False)
