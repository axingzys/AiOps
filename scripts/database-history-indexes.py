#!/usr/bin/env python3
"""Read-only plan by default; --apply adds bounded online history schema only.

No deletes, table rebuilds, backups, or global MySQL settings.
"""
import argparse
import json
import subprocess
import time


def sql(container, query):
    result = subprocess.run([
        "docker", "exec", "-i", container, "sh", "-ceu",
        'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql -uroot -N --batch "$MYSQL_DATABASE"'
    ], input=query, text=True, capture_output=True, timeout=180)
    if result.returncode:
        raise RuntimeError(result.stderr[-1000:])
    return result.stdout


def plan(container):
    columns = dict(line.split('\t', 1) for line in sql(container,
        "SELECT column_name,column_type FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='database_replication_checks';").splitlines())
    if not columns:
        raise RuntimeError("Replication history table is absent")
    operations = []
    additions = {
        "first_checked_at": ("datetime(3)", "datetime(3) NULL COMMENT '连续相同自动状态的首次检查时间'"),
        "repeat_count": ("bigint unsigned", "bigint unsigned NULL DEFAULT 1 COMMENT '连续相同自动状态的检查次数'"),
        "first_raw_status_json": ("text", "text NULL COMMENT '连续状态首次证据，最新证据仍在raw_status_json'")
    }
    for name, (kind, definition) in additions.items():
        if name in columns and columns[name] != kind:
            raise RuntimeError("Unexpected column definition: " + name)
        if name not in columns:
            operations.append(("database_replication_checks", "ADD COLUMN `" + name + "` " + definition, "INSTANT"))
    indexes = dict(line.split('\t', 1) for line in sql(container,
        "SELECT index_name,GROUP_CONCAT(column_name ORDER BY seq_in_index) FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name='database_capacity_snapshots' GROUP BY index_name;").splitlines())
    name = "idx_database_capacity_retention_time"
    if name in indexes and indexes[name] != "object_type,collected_at":
        raise RuntimeError("Unexpected capacity index definition")
    if not any(cols == "object_type,collected_at" or cols.startswith("object_type,collected_at,") for cols in indexes.values()):
        operations.append(("database_capacity_snapshots", "ADD INDEX " + name + " (object_type,collected_at)", "INPLACE"))
    return operations


def migrate(container, apply=False):
    results = []
    for table, clause, algorithm in plan(container):
        started = time.monotonic()
        if apply:
            lock = ", LOCK=NONE" if algorithm == "INPLACE" else ""
            sql(container, "SET SESSION lock_wait_timeout=3; SET SESSION innodb_lock_wait_timeout=3; ALTER TABLE `" + table + "` " + clause + ", ALGORITHM=" + algorithm + lock + ";")
        results.append({"table": table, "change": clause, "algorithm": algorithm, "applied": apply, "seconds": round(time.monotonic()-started, 3)})
    return {"operations": results, "upToDate": not results}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--container", default="opshub-mysql")
    parser.add_argument("--apply", action="store_true")
    args = parser.parse_args()
    print(json.dumps(migrate(args.container, args.apply), ensure_ascii=False))
