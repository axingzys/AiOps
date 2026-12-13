"""Render the ids-monitoring gateway's pilot route for Collector Contrib 0.67.

Read the current config.yaml on stdin and write its updated YAML on stdout.
Install the CA and inject OPSHUB_APM_EXPORT_TOKEN on the gateway before rollout.
Modes are dual (both destinations), cut (OpsCenter only on the pilot branch),
and remove (remove our branch and restore the pilot's original destinations).
"""
import argparse
import sys

import yaml


NAMESPACE = "ids-service-dev"
SERVICE = "ids-event-bridge-client"
PILOT = "traces/opshub-apm-pilot"
IN_NAMESPACE = "filter/opshub-apm-namespace"
ONLY_SERVICE = "filter/opshub-apm-service"
SKIP_SERVICE = "filter/opshub-apm-skip-service"
EXPORTER = "otlphttp/opshub-apm-pilot"
ENDPOINT = f"https://opscenter-apm-pilot-otlp.{NAMESPACE}.svc.cluster.local:4318"


def render(config, mode):
    processors = config["processors"]
    exporters = config["exporters"]
    pipes = config["service"]["pipelines"]
    old = pipes["traces/skywalking"]
    ns_filter = {"spans": {"include": {"match_type": "strict", "resources": [
        {"key": "k8s.namespace.name", "value": NAMESPACE}
    ]}}}
    if (processors.get("filter/skywalking-dev") != ns_filter
            or "filter/skywalking-dev" not in old["processors"]
            or old["exporters"] != ["otlp/skywalking"]):
        raise ValueError("Existing SkyWalking routing changed; inspect its namespace scope.")
    old["processors"] = [name for name in old["processors"] if name != SKIP_SERVICE]
    if mode == "remove":
        pipes.pop(PILOT, None)
        for name in [IN_NAMESPACE, ONLY_SERVICE, SKIP_SERVICE]:
            processors.pop(name, None)
        exporters.pop(EXPORTER, None)
        return config
    # Sequential includes require both resource identity and service name.
    processors[IN_NAMESPACE] = ns_filter
    processors[ONLY_SERVICE] = {"spans": {"include": {
        "match_type": "strict", "services": [SERVICE]}}}
    exporters[EXPORTER] = {
        "endpoint": ENDPOINT,
        "tls": {"ca_file": "/etc/opshub-apm/ca.crt"},
        "headers": {"Authorization": "Bearer ${env:OPSHUB_APM_EXPORT_TOKEN}"},
        "timeout": "5s",
        "sending_queue": {"enabled": True, "num_consumers": 2, "queue_size": 64},
        "retry_on_failure": {"enabled": True, "max_elapsed_time": "30s"},
    }
    pipes[PILOT] = {
        "receivers": ["otlp"],
        "processors": ["memory_limiter", "k8sattributes", IN_NAMESPACE, ONLY_SERVICE, "batch"],
        "exporters": [EXPORTER],
    }
    if mode == "cut":
        processors[SKIP_SERVICE] = {"spans": {"exclude": {
            "match_type": "strict", "services": [SERVICE]}}}
        old["processors"].insert(old["processors"].index("filter/skywalking-dev") + 1, SKIP_SERVICE)
    else:
        processors.pop(SKIP_SERVICE, None)
    return config


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=["dual", "cut", "remove"])
    mode = parser.parse_args().mode
    yaml.safe_dump(render(yaml.safe_load(sys.stdin), mode), sys.stdout,
                   allow_unicode=True, sort_keys=False)
