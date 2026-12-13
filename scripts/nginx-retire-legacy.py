#!/usr/bin/env python3
"""Preview or retire the three proved redundant Nginx stores. No backup/PURGE/rebuild.

Deploy the fact-only capable code first. --apply requires the exact current
preview digest; empty access storage, aggregate coverage, views and FK guards
are rechecked immediately before the atomic DROP. Credentials stay in Docker.
"""
import argparse
import hashlib
import json
import subprocess

TABLES = ("nginx_access_logs", "nginx_daily_stats", "nginx_hourly_stats")


def sql(container, query):
    r = subprocess.run(["docker", "exec", "-i", container, "sh", "-ceu",
                        'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql -uroot -N --batch "$MYSQL_DATABASE"'],
                       input="SET SESSION MAX_EXECUTION_TIME=25000;\n" + query,
                       text=True, capture_output=True, timeout=45)
    if r.returncode:
        raise RuntimeError(r.stderr[-1400:])
    return r.stdout.strip()


def preview(container):
    database, uuid = sql(container, "SELECT DATABASE(),@@server_uuid;").split("\t")
    result = {"database": database, "serverUuid": uuid, "tables": [], "ready": True}
    for table in TABLES:
        exists = sql(container, "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='" + table + "' AND table_type='BASE TABLE';") == "1"
        row = {"table": table, "exists": exists, "rows": 0, "maxId": 0, "uncoveredRows": 0}
        if exists:
            row["rows"], row["maxId"] = map(int, sql(container, "SELECT COUNT(*),COALESCE(MAX(id),0) FROM " + table + ";").split("\t"))
            if table == "nginx_access_logs":
                row["uncoveredRows"] = row["rows"]  # Must already be drained; this tool never deletes details.
            else:
                daily = table == "nginx_daily_stats"
                target, column = ("nginx_agg_daily", "date") if daily else ("nginx_agg_hourly", "hour")
                current = "a.date=DATE(NOW())" if daily else "a.hour=DATE_FORMAT(NOW(),'%Y-%m-%d %H:00:00')"
                metrics = ["total_requests", "total_bandwidth", "status_2xx", "status_3xx", "status_4xx", "status_5xx"]
                exact = " AND ".join("(a." + x + " <=> b." + x + ")" for x in metrics)
                exact += " AND (a.unique_visitors <=> b.unique_ips) AND (a.avg_response_time <=> b.avg_response_time)"
                if daily:
                    exact += " AND (COALESCE(a.top_uris,'')=COALESCE(b.top_urls,'')) AND (COALESCE(a.top_ips,'')=COALESCE(b.top_ips,'')) AND (COALESCE(a.top_referers,'')=COALESCE(b.top_referers,''))"
                advances = " AND ".join("b." + x + ">=a." + x for x in metrics)
                # The active bucket may advance after the old dual writer has
                # stopped. New canonical counts must cover its old snapshot.
                advances += " AND b.unique_ips>=a.unique_visitors AND b.updated_at>=COALESCE(a.created_at,'1970-01-01')"
                coverage = "(" + exact + ") OR (" + current + " AND " + advances + ")"
                extra = " OR COALESCE(a.top_user_agents,'')<>''" if daily else ""
                q = "SELECT COUNT(*) FROM " + table + " a LEFT JOIN " + target + " b ON b.source_id=a.source_id AND b." + column + "=a." + column + " WHERE b.id IS NULL OR COALESCE((" + coverage + "),0)=0" + extra + ";"
                row["uncoveredRows"] = int(sql(container, q))
            result["ready"] &= row["uncoveredRows"] == 0
        result["tables"].append(row)
    literals = ",".join("'" + t + "'" for t in TABLES)
    result["foreignKeys"] = int(sql(container, "SELECT COUNT(*) FROM information_schema.key_column_usage WHERE referenced_table_schema=DATABASE() AND referenced_table_name IN (" + literals + ");"))
    terms = " OR ".join("INSTR(LOWER(view_definition),'" + t + "')>0" for t in TABLES)
    result["dependentViews"] = int(sql(container, "SELECT COUNT(*) FROM information_schema.views WHERE table_schema=DATABASE() AND (" + terms + ");"))
    result["ready"] &= result["foreignKeys"] == 0 and result["dependentViews"] == 0
    digest = hashlib.sha256(json.dumps(result, sort_keys=True, separators=(",", ":")).encode()).hexdigest()
    return result, digest


def retire(container, apply=False, approve=""):
    plan, digest = preview(container)
    if not apply:
        return {"dryRun": True, "plan": plan, "sha256": digest}
    if not approve or approve != digest or not plan["ready"]:
        raise RuntimeError("Preview changed or coverage/view/FK guards failed; no table dropped")
    existing = [r["table"] for r in plan["tables"] if r["exists"]]
    if not existing:
        return {"dropped": [], "upToDate": True}
    # Recheck the live proof; no broad DROP, CASCADE or arbitrary names.
    current, current_digest = preview(container)
    if current_digest != digest or not current["ready"]:
        raise RuntimeError("Retirement proof changed; no table dropped")
    sql(container, "SET SESSION lock_wait_timeout=3; DROP TABLE " + ",".join("`" + t + "`" for t in existing) + ";")
    payload = json.dumps({"planDigest": digest, "dropped": existing, "redundantRows": sum(r["rows"] for r in plan["tables"])}, separators=(",", ":")).replace("'", "''")
    try:
        sql(container, "INSERT INTO sys_operation_log(created_at,updated_at,retention_class,module,action,method,path,params,status) VALUES(NOW(),NOW(),'critical','storage-maintenance','retire_nginx_legacy','MAINT','/internal/maintenance/nginx-legacy','" + payload + "',200);")
    except Exception as e:
        raise RuntimeError("Tables dropped but maintenance receipt failed: " + str(e)) from e
    return {"dropped": existing, "redundantRows": sum(r["rows"] for r in plan["tables"]), "sha256": digest}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--container", default="opshub-mysql")
    parser.add_argument("--apply", action="store_true")
    parser.add_argument("--approve-sha256", default="")
    args = parser.parse_args()
    print(json.dumps(retire(args.container, args.apply, args.approve_sha256), ensure_ascii=False))
