# Single-service OTLP pilot

## Dev workload cluster

The dev pilot accepts traces for `ids-service-dev/ids-event-bridge-client` in the cluster whose kube-system UID is `e2de6ed7-7a6c-4e6a-9ed3-2757e09331c3`. The shared application gateway can reach a ClusterIP in its own cluster. The OpsCenter host pulls metrics and queries traces through the TLS Kubernetes API. The application Pods keep their SDK, exporter settings and existing gateway address.

The dedicated Collector and Tempo share one Pod. The internal Tempo ingestion socket is loopback-only on port 4319. Tempo uses a separate 4 GiB PVC. The three ClusterIP Services expose distinct OTLP, metrics and read paths.

| Client | Address inside the cluster | Access |
| --- | --- | --- |
| Shared `ids-monitoring/otel-gateway` | `https://opscenter-apm-pilot-otlp.ids-service-dev.svc.cluster.local:4318` | Gateway Pod selector, TLS and bearer token |
| OpsCenter Prometheus | `opscenter-apm-pilot-metrics:http` on 9464 | Cluster API proxy with single-Service GET role |
| OpsCenter trace backend | `opscenter-apm-pilot-tempo:http` on 3200 | Separate Service-proxy identity and cluster binding |

Provision using the verified application cluster context. The receipt-side CA and bearer belong to the dedicated pilot. Provision `collector.yaml` and `tempo.yaml` from this directory in the ConfigMap, and supply the server key, certificate and bearer only to the receiver Secret. The dev manifest contains resource names, permissions, selectors and container digests. The Calico tunnel source IPs for the three control-plane nodes were verified with `ip route get <pilot-pod-ip>`; check them again if the cluster network changes.

```bash
dir=/var/lib/opshub/dev-apm-cluster
deploy/apm-pilot/prepare-state.sh "$dir" opscenter-apm-pilot-otlp.ids-service-dev.svc.cluster.local
kubectl -n ids-service-dev create configmap opscenter-apm-pilot \
  --from-file=deploy/apm-pilot/collector.yaml --from-file=deploy/apm-pilot/tempo.yaml \
  --dry-run=client -o yaml | kubectl apply --server-side --field-manager=opscenter-apm-dev -f -
kubectl -n ids-service-dev create secret generic opscenter-apm-pilot-ingest \
  --from-file="$dir/ingest/server.key" --from-file="$dir/ingest/server.crt" --from-file="$dir/ingest/ingest.token" \
  --dry-run=client -o yaml | kubectl apply --server-side --field-manager=opscenter-apm-dev -f -
kubectl apply --server-side --field-manager=opscenter-apm-dev -f deploy/apm-pilot/kubernetes-dev.yaml
kubectl -n ids-service-dev rollout status deployment/opscenter-apm-pilot
```

Install `prometheus-kubernetes-dev.yml` in the dev deployment’s `data/prometheus/file_sd/apm-jobs/cluster5.yml`. Put the cluster CA and the token for `ids-service-dev/opscenter-apm-pilot-scrape` in `data/prometheus/file_sd/apm-identity/{ca.crt,pilot.token}` where Prometheus uid 65534 can read them. Use mode 0400 for the token. Run `promtool check config` on the live configuration and send Prometheus SIGHUP. The authenticated scrape targets only this Service. Scope on the resulting Prometheus series distinguishes the service, endpoint and instance dimensions. Configure the cluster Tempo source using the Kubernetes Service query provider for the same cluster and namespace. The OpsCenter backend uses its own read identity.

Before cutover, pass the receiver CA and bearer to the trusted upstream gateway exporter. Verify a genuine trace ID in Tempo and increments in each metric scope. Then apply the target-only routing step and verify later trace IDs once the former path has drained. With an at-least-once exporter retrying a transient receiver outage, check the export retry queue and any refused spans across rollout.

## Optional standalone regression

This stack is a separate Compose project alongside the OpsCenter dev deployment. One project accepts one trusted cluster UID, Kubernetes namespace and service name. The Collector exposes authenticated OTLP/gRPC and OTLP/HTTP on the selected host interface. The metrics endpoint and Tempo queries are available on the OpsCenter Docker network. Tempo binds its unencrypted ingester to the address on a dedicated internal bridge. The application API authorizes queries by cluster UID and namespace.

## Configure and build

Create a new private state directory using the address that the upstream exporter will use. The script generates a CA, server certificate and bearer token, and prepares a persistent directory for Tempo. Record the certificate expiry when scheduling rotation.

```sh
deploy/apm-pilot/prepare-state.sh /var/lib/opshub/dev-apm-pilot 192.168.1.12
```

Write `stack.env` inside that state directory. Obtain the namespace and service from the trusted upstream configuration and the cluster UID from the `kube-system` namespace. Reserve an unused private bridge subnet and verify host routes first. The example uses placeholder values.

```dotenv
APM_STACK=opshub-apm
APM_CLUSTER_UID=<verified-kube-system-uid>
APM_NAMESPACE=<namespace>
APM_SERVICE=<service.name>
APM_BIND_IP=<private-ipv4>
APM_GRPC_PORT=14317
APM_HTTP_PORT=14318
APM_STATE=/var/lib/opshub/dev-apm-pilot
APM_COLLECTOR_IMAGE=opshub-apm-collector:<release>
APM_TEMPO_IMAGE=opshub-apm-tempo:<release>
APM_INTERNAL_SUBNET=<unused-bridge-cidr>
APM_OPSHUB_NETWORK=opshub-main_opshub-network
```

```bash
pilot=(docker compose --env-file /var/lib/opshub/dev-apm-pilot/stack.env -f deploy/apm-pilot/compose.yaml)
"${pilot[@]}" build
"${pilot[@]}" run --rm --no-deps -T collector validate --config=/etc/pilot/collector.yaml
"${pilot[@]}" up -d --no-build --pull never
```

Set the upstream exporter’s CA file from `ca.crt` and its Authorization bearer from `ingest/ingest.token`. Transfer them through the runtime secret store. Keep the CA private key and receiver server key on the receiver. With OTLP/HTTP, set the exporter base URL to `https://<private-ipv4>:14318`; a traces-specific URL ends in `/v1/traces`. The receiver accepts only the designated service and discards conflicting cluster or namespace claims. A correct credential is sufficient to supply that scope if the sender omits these attributes. Grant it only to the corresponding trusted emitter. This endpoint handles traces. Check each existing metrics/logs route separately before changing any shared OTLP configuration.

## Connect metrics and queries

Under the dev deployment’s `data/prometheus/file_sd/apm/`, add a JSON file with one scrape target as shown below. Replace the label values with the same identity used to configure the Collector. The new `opshub_apm_spans` job in the primary Prometheus configuration discovers files in this subdirectory.

```json
[{
  "targets": ["opshub-apm-metrics:9464"],
  "labels": {
    "apm_cluster_uid": "<verified-kube-system-uid>",
    "apm_namespace": "<namespace>",
    "apm_service": "<service.name>"
  }
}]
```

After adding this job to an existing installation, validate the mounted configuration with `docker exec opshub-prometheus /bin/promtool check config /etc/prometheus/prometheus.yml`. A SIGHUP reloads a validated config in place. Verify existing Agent and site gateway targets and the new job through `/api/v1/targets`. Each pilot instance has independent cumulative series. Query the `scope` label before aggregating service, endpoint or instance counters.

Register the corresponding Tempo query URL using the existing [external source and cluster binding](../../docs/kubernetes-tracing-phase2.md). With the example stack name the URL is `http://opshub-apm-tempo:3200`. The endpoint is reachable only on the internal network. Set the registry's shared scope to the verified `k8s.cluster.uid` value. Validate a new trace in the scope, the top endpoints and instances, and the originating service’s upstream export route.

## Runtime verification

The Collector exports `opshub_apm_calls_total` and `opshub_apm_duration_milliseconds_{bucket,sum,count}`. The labels include `cluster_uid`, `namespace`, `service`, `service_group`, `outcome` and `scope`. Endpoint series add `endpoint` and instance series add `service_instance`. Service latency buckets include exact 500 and 2000 ms boundaries. Tempo preserves original spans, including internal and outgoing spans that do not count toward ingress rates. The pilot defaults to 12 hours of Tempo retention, 128 KiB/s sustained ingress, a 4 MiB burst and a 1536 MiB Tempo memory limit. Go has a 1024 MiB soft memory limit. One writer flushes trace blocks every two minutes or 4 MiB. A 4 MiB parquet row group, four search jobs and bounded read buffers control peak memory during concurrent writes and queries. The ingest and metrics Services publish the Collector endpoint independently of the Tempo query readiness probe. Measure refused spans, writer errors and disk growth before widening traffic.

For an isolated regression, create a separate loopback-only stack with its own state, project, port, source identity and subnet. Configure the service as `opscenter-apm-smoke` and the namespace as `default`. Use a certificate for 127.0.0.1. The fixture sends data only to loopback:

```sh
python3 deploy/apm-pilot/smoke.py --state /var/lib/opshub/dev-apm-verify --port 14328
```

Each fixture returns a trace ID for six spans, including a nested server, a root receive/poll, HTTP success, HTTP 404, a consumer error and an outgoing call. Expect **three** counted requests, **two** errors, two endpoints and one instance. The conflicting namespace trace ID must be absent from Tempo. Repeating after two scrape intervals exercises the Prometheus counters. Synthetic results do not qualify a business cutover. For the real pilot, compare telemetry from genuine post-cutover traffic with the previous exporter’s per-service evidence, and open a new Trace ID in OpsCenter.

To withdraw this pilot, restore the upstream route before stopping the standalone stack, remove only the corresponding APM scrape target and binding, and retain the per-project state according to the environment's retention policy.

## Browser requests and topology in dev

The additional receiver runs once in `ids-service-dev` from `kubernetes-signals-dev.yaml` and `signals-collector.yaml`. Give it a dedicated TLS certificate and ingest token. The new secrets are `opscenter-apm-signals-dev-ingest` in `ids-service-dev` for the receiver and `opshub-apm-signals-dev-egress` in `ids-monitoring` for the gateway. Mount the gateway CA at `/etc/opshub-apm-signals-dev/ca.crt` and inject `OPSHUB_APM_SIGNALS_DEV_TOKEN` from the egress Secret. Apply `gateway-signals-route.py add` to the current Collector 0.67 configuration and roll the gateway. The renderer adds two branches to the existing OTLP receiver.

Install `prometheus-signals-dev.yml` under the dev Prometheus `file_sd/apm-jobs` directory and install the new metrics ServiceAccount token as `file_sd/apm-identity/signals-dev.token`. Both targets use the verified cluster API CA. Run `promtool check config` before reloading Prometheus. Use `deploy/compose/configure-tempo-readonly.py --apm-signals` to register the Tempo Service for browser and topology evidence on the dev cluster entry. Pass `--apm-signals-dedicated` when the registered Tempo is confirmed to receive traces from this cluster only and older spans omit the UID. Namespace and conflicting cluster claims are still checked on each trace. The default Tempo binding continues to serve the original views.

The browser view counts the marked Fetch/XHR client spans for `ids-seat-web` and uses its own scrape job. Topology pairs client and server spans from Pods that the gateway associated with `ids-service-dev`. Its selectors require the registered cluster UID and the selected namespace on both ends. The graph lists paired HTTP and RPC calls. Check both new scrape targets, inspect a current browser request and an edge, and follow each to a corresponding Span. To disable the additional forwarding, run `gateway-signals-route.py remove` and roll the gateway again.
