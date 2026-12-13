# opshub-logging package fixture

This directory is the source fixture for the first managed capability-v2
product package. It deliberately contains no credentials and no vendored,
mutable dependency downloads.

Two wrapper versions (`0.1.0` and `0.2.0`) pin the same reviewed upstream Loki
and Alloy releases. Their wrapper manifests differ so lifecycle tests can prove
upgrade and rollback against immutable inputs. Before either version can enter a
managed allowlist, the promotion job must:

1. fetch each dependency by the URL in `upstream.lock.json`;
2. verify its SHA-256 and the Loki provenance file;
3. scan chart archives and referenced images with the repository tool lock;
4. vendor the verified dependencies into the wrapper archive;
5. push the resulting archive to the internal OCI registry by digest; and
6. sign that internal digest.

The upstream Loki `.prov` file and Grafana Community public key are both
checksum-pinned. CI verifies them with the checksum-pinned Helm binary before
building either wrapper. The public key fingerprint is an explicit allowlist;
merely importing an arbitrary key into a keyring is not sufficient.

`kind.values.yaml` is the only filesystem-storage profile. Production input is
represented as a capability values document so the object-store credential
remains a canonical SecretRef outside Helm values. `production.render-values.yaml`
is a redacted post-materialization fixture: it contains only the deterministic
Kubernetes Secret name, never Secret material.

Run the offline asset checks with:

```text
go test ./testdata/packages/opshub-logging -count=1
```

When the two archives named in `upstream.lock.json` are already present in a
trusted cache, the same test package can verify their digests and render the
complete dependency tree:

```text
OPSHUB_LOGGING_UPSTREAM_CACHE=/path/to/cache \
  go test ./testdata/packages/opshub-logging \
  -run TestPackageVersionsRenderWithVerifiedUpstreamDependencies -count=1
```

The checks parse both charts, validate the dependency and source locks, validate
the restricted UI schema, validate kind/production profile policy, render the
wrapper-owned resources, and prove unsafe production profiles fail closed. They
do not contact a cluster.

The `supplychainci` build-tag test additionally runs the locked Helm, Syft,
Trivy and Cosign boundaries, publishes both wrapper versions into a temporary
OCI image layout, and emits redacted evidence. That evidence is intentionally
marked `local-ci-only` and `productionEligible: false`; the checked-in
`artifact.lock.json` files lock the deterministic vendored promotion input but
remain `not-promoted`. A production promotion still
requires a shared authenticated OCI registry, an enterprise signing trust root,
shared S3/MinIO artifact retention and their recovery drills.
