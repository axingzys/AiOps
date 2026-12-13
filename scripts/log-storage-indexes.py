#!/usr/bin/env python3
"""Inspect or apply the bounded online log-index migration. No row deletion.

Run on the database Docker host. Default is a read-only plan; --apply performs
only the named secondary-index operations. No backups, OPTIMIZE or Binlog SQL.
"""
import argparse
import json
import subprocess
import time

REDUNDANT = {"idx_nginx_fact_access_logs_" + c: c for c in
             ("is_bot", "include_in_pv", "include_in_session", "include_in_security_stats", "include_in_error_stats")}
# Fact replay uses source/raw_hash or source/inode/offset. The saved line_hash
# is read as evidence, never searched independently; keep the column itself.
REDUNDANT["idx_nginx_fact_access_logs_line_hash"] = "line_hash"
# Replay and security-event hydration now both use (source_id,raw_hash).
# Deploy that source-scoped reader before applying this index retirement.
REDUNDANT["idx_nginx_fact_access_logs_raw_hash"] = "raw_hash"

def run_sql(container, statement):
    command = ["docker", "exec", "-i", container, "sh", "-ceu",
               'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql -uroot -N --batch "$MYSQL_DATABASE"']
    result = subprocess.run(command, input=statement.encode(), capture_output=True, timeout=180)
    if result.returncode:
        # SQL errors contain no connection credentials (they remain container-local).
        raise RuntimeError(result.stderr.decode(errors="replace")[-1200:])
    return result.stdout.decode()

def migrate(container, apply=False):
    rows = run_sql(container, "SELECT table_name,index_name,non_unique,GROUP_CONCAT(column_name ORDER BY seq_in_index SEPARATOR ',') FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name IN ('nginx_fact_access_logs','nginx_access_logs','sys_operation_log') GROUP BY table_name,index_name,non_unique;")
    indexes = {(table, name): (int(nonunique), columns) for table, name, nonunique, columns in
               (line.split('\t') for line in rows.splitlines())}
    operations = []
    covering = indexes.get(("nginx_fact_access_logs", "idx_nginx_fact_source_rawhash"))
    if covering is not None and covering != (1, "source_id,raw_hash"):
        raise RuntimeError("Source/fingerprint index definition differs; review required")
    if covering is None:
        operations.append(("nginx_fact_access_logs", "ADD INDEX idx_nginx_fact_source_rawhash (source_id,raw_hash)", "idx_nginx_fact_source_rawhash"))

    legacy = indexes.get(("nginx_access_logs", "idx_nginx_legacy_source_rawhash"))
    if legacy is not None and legacy != (1, "source_id,raw_hash,timestamp"):
        raise RuntimeError("Legacy source/fingerprint index differs; review required")
    if legacy is None and run_sql(container, "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='nginx_access_logs' AND table_type='BASE TABLE';").strip() == "1":
        operations.append(("nginx_access_logs", "ADD INDEX idx_nginx_legacy_source_rawhash (source_id,raw_hash,timestamp)", "idx_nginx_legacy_source_rawhash"))

    for name, column in REDUNDANT.items():
        existing = indexes.get(("nginx_fact_access_logs", name))
        if existing is None:
            continue
        if existing != (1, column):
            raise RuntimeError("Index definition changed; refusing to drop " + name)
        operations.append(("nginx_fact_access_logs", "DROP INDEX `" + name + "`", name))
    audit = indexes.get(("sys_operation_log", "idx_audit_created_id"))
    if audit is not None and audit != (1, "created_at,id"):
        raise RuntimeError("Audit index definition differs; manual review required")
    if audit is None:
        operations.append(("sys_operation_log", "ADD INDEX idx_audit_created_id (created_at,id)", "idx_audit_created_id"))
    results = []
    for table, clause, name in operations:
        start = time.monotonic()
        if apply:
            run_sql(container, "SET SESSION lock_wait_timeout=3; SET SESSION innodb_lock_wait_timeout=3; ALTER TABLE `" + table + "` " + clause + ", ALGORITHM=INPLACE, LOCK=NONE;")
        results.append({"table": table, "index": name, "action": clause.split()[0].lower(),
                        "status": "applied" if apply else "planned", "seconds": round(time.monotonic()-start, 3)})
    return {"apply": apply, "operations": results, "upToDate": not operations}

if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--container", default="opshub-mysql")
    parser.add_argument("--apply", action="store_true")
    arguments = parser.parse_args()
    print(json.dumps(migrate(arguments.container, arguments.apply), ensure_ascii=False))
