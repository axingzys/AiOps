#!/usr/bin/env python3
"""Verify a fresh OpsHub installation without reading or printing secrets."""

import argparse
import json
import re
import subprocess
import sys


# These rows are created by the application in an otherwise empty installation.
# All other tables, including audit logs and asset credentials, must be empty.
SYSTEM_SEED_TABLES = (
    "sys_department", "sys_role", "sys_menu", "sys_role_menu", "sys_position",
    "sys_user", "sys_user_role", "sys_user_position", "sys_config", "plugin_states",
    "k8s_addon_schema_migrations", "k8s_addon_legacy_telemetry_recorder_state",
    "k8s_storage_policy_revision",
)
# The backend registers its process and acquires scheduler leases on startup.
# These process-specific rows are recreated on the target, never exported as seed.
RUNTIME_METADATA_TABLES = {"k8s_storage_policy_instances", "database_metadata_leases"}
PLUGINS = {"kubernetes", "task", "monitor", "nginx", "ssl-cert"}
REQUIRED_TABLES = set(SYSTEM_SEED_TABLES) | {
    "hosts", "asset_agents", "asset_agent_jobs", "asset_agent_upgrade_batches",
    "asset_agent_upgrade_items", "asset_agent_operation_locks", "host_machine_identity_events",
    "credentials", "credential_secret_versions", "credential_bindings",
    "credential_audit_events", "cloud_accounts", "cloud_bill_records",
    "database_instances", "database_catalogs", "database_backup_tasks",
    "database_backup_records", "database_restore_jobs", "database_runner_hosts",
    "ssh_terminal_sessions", "ssh_terminal_command_events", "ssh_terminal_host_keys",
    "mq_instances", "mq_instance_permissions", "mq_operation_audits",
    # Identity / SSO initialization and routes are currently disabled in HTTPServer.
    "k8s_clusters",
    "k8s_resource_operations", "k8s_storage_plans", "k8s_addon_operations",
    "k8s_addon_repositories", "k8s_addon_repository_snapshot_versions",
    "job_tasks", "job_templates", "domain_monitors", "file_backup_policies",
    "nginx_sources", "nginx_access_logs", "ssl_certificates",
}
REQUIRED_MENU_PATHS = {
    "/dashboard", "/asset/hosts", "/asset/credentials", "/asset/databases",
    "/asset/cloud-billing", "/asset/message-queues", "/system-config", "/kubernetes", "/monitor",
    "/task", "/nginx", "/ssl-cert",
}
REQUIRED_PERMISSION_CODES = {
    "credential:view", "credential:create", "credential:bind",
    "database:instance:view", "database:instance:create", "database:backup:view",
    "messagequeue:instance:view", "messagequeue:instance:create",
    "messagequeue:metadata:sync", "messagequeue:permission:manage",
}


def mysql_query(container, database, sql):
    # Password expansion happens inside the container, never in process arguments.
    command = [
        "docker", "exec", "-i", container, "sh", "-c",
        'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; '
        'exec mysql --protocol=TCP -h127.0.0.1 -uroot '
        '--batch --raw --skip-column-names --default-character-set=utf8mb4 "$@"',
        "opshub-verify", database,
    ]
    result = subprocess.run(command, input=sql, text=True, capture_output=True, timeout=120)
    if result.returncode:
        # Do not forward arbitrary container output or arguments containing secrets.
        raise RuntimeError("MySQL verification query failed")
    return [line.split("\t") for line in result.stdout.splitlines() if line]


def verify(container, database, expect_empty=True):
    query = lambda sql: mysql_query(container, database, sql)
    tables = {row[0] for row in query(
        "SELECT TABLE_NAME FROM information_schema.TABLES "
        "WHERE TABLE_SCHEMA=DATABASE() AND TABLE_TYPE='BASE TABLE' ORDER BY TABLE_NAME;")}
    errors = []
    missing = sorted(REQUIRED_TABLES - tables)
    if missing:
        errors.append("Missing required tables: " + ", ".join(missing))
    # Identifiers come from MySQL metadata, but still validate before interpolation.
    if any(not re.fullmatch(r"[A-Za-z0-9_]+", table) for table in tables):
        raise RuntimeError("Unsupported table identifier in metadata")
    counts = {}
    if tables:
        sql = " UNION ALL ".join(
            f"SELECT '{table}', COUNT(*) FROM `{table}`" for table in sorted(tables)) + ";"
        counts = {table: int(count) for table, count in query(sql)}
    business_counts = {table: count for table, count in counts.items()
                       if table not in SYSTEM_SEED_TABLES and table not in RUNTIME_METADATA_TABLES}
    if expect_empty:
        nonempty = {table: count for table, count in business_counts.items() if count}
        if nonempty:
            errors.append("Business tables are not empty: " + json.dumps(nonempty, sort_keys=True))
        if counts.get("sys_user") != 1:
            errors.append("A fresh installation must have exactly one system user")

    plugins = {}
    if "plugin_states" in tables:
        plugins = {name: bool(int(enabled)) for name, enabled in query(
            "SELECT name, enabled FROM plugin_states ORDER BY name;")}
    if {name for name, enabled in plugins.items() if enabled} != PLUGINS:
        errors.append("All five built-in plugins must be enabled")

    admin_ids = []
    granted_paths, granted_codes = set(), set()
    if {"sys_user", "sys_user_role", "sys_role", "sys_menu", "sys_role_menu"} <= tables:
        admin_ids = [int(row[0]) for row in query(
            "SELECT DISTINCT u.id FROM sys_user u JOIN sys_user_role ur ON ur.user_id=u.id "
            "JOIN sys_role r ON r.id=ur.role_id WHERE u.username='admin' AND u.status=1 "
            "AND u.deleted_at IS NULL AND r.code='admin' AND r.status=1 AND r.deleted_at IS NULL;")]
        if len(admin_ids) != 1:
            errors.append("An active admin user with the admin role is required")
        for path, code in query(
            "SELECT DISTINCT COALESCE(m.path,''), m.code FROM sys_menu m "
            "JOIN sys_role_menu rm ON rm.menu_id=m.id JOIN sys_role r ON r.id=rm.role_id "
            "WHERE r.code='admin' AND r.deleted_at IS NULL AND m.deleted_at IS NULL AND m.status=1;"):
            granted_paths.add(path)
            granted_codes.add(code)
        missing_paths = sorted(REQUIRED_MENU_PATHS - granted_paths)
        missing_codes = sorted(REQUIRED_PERMISSION_CODES - granted_codes)
        if missing_paths:
            errors.append("Admin menu grants are missing: " + ", ".join(missing_paths))
        if missing_codes:
            errors.append("Admin permission grants are missing: " + ", ".join(missing_codes))

    indexes = int(query(
        "SELECT COUNT(*) FROM (SELECT TABLE_NAME, INDEX_NAME FROM information_schema.STATISTICS "
        "WHERE TABLE_SCHEMA=DATABASE() GROUP BY TABLE_NAME, INDEX_NAME) i;")[0][0])
    foreign_keys = int(query(
        "SELECT COUNT(*) FROM information_schema.TABLE_CONSTRAINTS "
        "WHERE CONSTRAINT_SCHEMA=DATABASE() AND CONSTRAINT_TYPE='FOREIGN KEY';")[0][0])
    if "sys_user" in tables and not query(
        "SELECT INDEX_NAME FROM information_schema.STATISTICS WHERE TABLE_SCHEMA=DATABASE() "
        "AND TABLE_NAME='sys_user' AND INDEX_NAME='idx_username_email_is_deleted' AND NON_UNIQUE=0;"):
        errors.append("The active-user unique index is missing")
    migration_count = counts.get("k8s_addon_schema_migrations", 0)
    if migration_count != 13:
        errors.append(f"Expected 13 Kubernetes capability migrations, found {migration_count}")
    if counts.get("k8s_addon_legacy_telemetry_recorder_state") != 1:
        errors.append("Kubernetes legacy telemetry singleton is missing")
    if counts.get("k8s_storage_policy_revision") != 1:
        errors.append("Kubernetes storage policy revision singleton is missing")
    if not counts.get("sys_config"):
        errors.append("System configuration defaults are missing")

    return {
        "ok": not errors, "database": database, "table_count": len(tables),
        "index_count": indexes, "foreign_key_count": foreign_keys,
        "plugins": plugins, "admin_count": len(admin_ids),
        "admin_menu_count": len(granted_codes), "migration_count": migration_count,
        "system_row_counts": {table: counts.get(table) for table in SYSTEM_SEED_TABLES},
        "runtime_metadata_row_counts": {table: counts.get(table) for table in sorted(RUNTIME_METADATA_TABLES)},
        "business_row_counts": business_counts, "business_row_total": sum(business_counts.values()),
        "errors": errors,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mysql-container", required=True)
    parser.add_argument("--database", default="opshub")
    parser.add_argument("--allow-business-data", action="store_true",
                        help="Check structure and defaults without requiring business tables to be empty")
    parser.add_argument("--output", help="Also write the JSON verification report to this file")
    parser.add_argument("--summary", action="store_true",
                        help="Print a compact summary while keeping the complete --output report")
    args = parser.parse_args()
    if not re.fullmatch(r"[A-Za-z0-9_]+", args.database):
        parser.error("database must use letters, numbers and underscores")
    try:
        report = verify(args.mysql_container, args.database, not args.allow_business_data)
    except (RuntimeError, subprocess.SubprocessError, OSError, ValueError) as exc:
        report = {"ok": False, "errors": [str(exc)]}
    payload = json.dumps(report, ensure_ascii=False, indent=2, sort_keys=True) + "\n"
    if args.output:
        with open(args.output, "w", encoding="utf-8") as handle:
            handle.write(payload)
    if args.summary:
        summary = {key: report[key] for key in (
            "ok", "table_count", "index_count", "foreign_key_count", "plugins",
            "admin_count", "admin_menu_count", "migration_count", "runtime_metadata_row_counts", "business_row_total",
        ) if key in report}
        if not report["ok"]:
            summary["errors"] = report["errors"]
        sys.stdout.write(json.dumps(summary, ensure_ascii=False, sort_keys=True) + "\n")
    else:
        sys.stdout.write(payload)
    return 0 if report["ok"] else 1


if __name__ == "__main__":
    sys.exit(main())
