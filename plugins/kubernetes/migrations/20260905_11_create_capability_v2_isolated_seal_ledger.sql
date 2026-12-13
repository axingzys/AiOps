CREATE TABLE IF NOT EXISTS k8s_addon_isolated_kind_seal_claims (
    seal_id CHAR(64) NOT NULL,
    seal_digest CHAR(64) NOT NULL,
    worker_id VARCHAR(256) NOT NULL,
    cluster_id BIGINT UNSIGNED NOT NULL,
    cluster_uid VARCHAR(256) NOT NULL,
    credential_identity VARCHAR(256) NOT NULL,
    credential_version VARCHAR(256) NOT NULL,
    credential_sha256 CHAR(64) NOT NULL,
    kubeconfig_sha256 CHAR(64) NOT NULL,
    claimed_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    expires_at DATETIME(3) NOT NULL,
    PRIMARY KEY (seal_id),
    KEY idx_isolated_kind_seal_expiry (expires_at),
    KEY idx_isolated_kind_seal_worker (worker_id, claimed_at),
    CONSTRAINT fk_isolated_kind_seal_cluster
        FOREIGN KEY (cluster_id) REFERENCES k8s_clusters (id) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
