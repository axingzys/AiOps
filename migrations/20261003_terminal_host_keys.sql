-- Also created by server AutoMigrate on startup. No existing host is trusted
-- implicitly: its first terminal connection asks for fingerprint confirmation.
CREATE TABLE IF NOT EXISTS ssh_terminal_host_keys (
  host_id BIGINT UNSIGNED NOT NULL PRIMARY KEY,
  address VARCHAR(255) NOT NULL,
  public_key TEXT NOT NULL,
  fingerprint VARCHAR(100) NOT NULL,
  trusted_by BIGINT UNSIGNED NOT NULL,
  created_at DATETIME(3) NULL,
  updated_at DATETIME(3) NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
