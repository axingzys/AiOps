FROM registry-1.docker.io/otel/opentelemetry-collector-contrib:0.146.0@sha256:9742116fb9441d82900be0f35be168e14714fa64ff1f0f7aa182cfcf676832b1 AS collector
COPY collector.yaml /etc/pilot/collector.yaml
CMD ["--config=/etc/pilot/collector.yaml"]

FROM registry-1.docker.io/grafana/tempo:2.8.2@sha256:0ef775495967cd5d7a6b2e146b6ea695d624803c8db8349fb8ce4164f719f9b7 AS tempo
COPY tempo.yaml /etc/pilot/tempo.yaml
CMD ["-config.file=/etc/pilot/tempo.yaml", "-config.expand-env=true"]
