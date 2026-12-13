package repository

import (
	"fmt"
	"strings"
	"sync"

	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

const FactHistoryTable = "nginx_fact_history_v1"
const AccessHistoryTable = "nginx_access_history_v1"

// LegacyHistoryReadable is only an upgrade path for environments that still
// have old-only rows. Once the view has switched to facts, callers must never
// touch the retired table, even during its subsequent DROP.
func LegacyHistoryReadable(db *gorm.DB) (bool, error) {
	db = db.Session(&gorm.Session{NewDB: true})
	if db.Dialector.Name() != "mysql" {
		return db.Migrator().HasTable("nginx_access_logs"), nil
	}
	var definitions []string
	if err := db.Raw("SELECT view_definition FROM information_schema.views WHERE table_schema=DATABASE() AND table_name=?", FactHistoryTable).Scan(&definitions).Error; err != nil {
		return false, err
	}
	if len(definitions) > 0 {
		return strings.Contains(strings.ToLower(definitions[0]), "nginx_access_logs"), nil
	}
	return db.Migrator().HasTable("nginx_access_logs"), nil
}

// EnsureHistoryViews keeps historical legacy-only rows readable without copying
// or deleting them. New facts win only when their nonempty request fingerprint
// identifies the same source/request. Unknown fingerprints remain visible.
func EnsureHistoryViews(db *gorm.DB) error {
	if db.Dialector.Name() != "mysql" {
		return nil
	}
	fact, e := schema.Parse(&model.NginxFactAccessLog{}, &sync.Map{}, schema.NamingStrategy{})
	if e != nil {
		return e
	}
	old, e := schema.Parse(&model.NginxAccessLog{}, &sync.Map{}, schema.NamingStrategy{})
	if e != nil {
		return e
	}
	legacyPage := "(a.status >= 200 AND a.status < 400 AND COALESCE(a.request_type,'') IN ('','page') AND COALESCE(a.is_bot,0)=0 AND COALESCE(a.is_static_asset,0)=0 AND COALESCE(a.is_api_request,0)=0 AND COALESCE(a.is_health_check,0)=0)"
	fallback := map[string]string{
		"ip_id":      "COALESCE((SELECT d.id FROM nginx_dim_ip d WHERE d.ip_address=a.remote_addr LIMIT 1),CAST(CONV(LEFT(SHA2(a.remote_addr,256),15),16,10) AS UNSIGNED))",
		"url_id":     "COALESCE((SELECT d.id FROM nginx_dim_url d WHERE d.url_hash=SHA2(CONCAT(a.uri,'|',a.host),256) LIMIT 1),CAST(CONV(LEFT(SHA2(CONCAT(a.uri,'|',a.host),256),15),16,10) AS UNSIGNED))",
		"referer_id": "COALESCE((SELECT d.id FROM nginx_dim_referer d WHERE d.referer_url=a.http_referer LIMIT 1),0)",
		"ua_id":      "COALESCE((SELECT d.id FROM nginx_dim_user_agent d WHERE d.ua_hash=SHA2(a.http_user_agent,256) LIMIT 1),0)",
		"is_pv":      legacyPage, "include_in_pv": legacyPage, "include_in_session": "0",
		"include_in_security_stats": "(a.status>=400)", "include_in_error_stats": "(a.status>=400)",
		"security_event_type": "CASE WHEN a.status>=500 THEN 'server_error' WHEN a.status=404 THEN 'not_found_probe' WHEN a.status=400 THEN 'bad_request' ELSE '' END",
		"session_id":          "''", "visitor_key_hash": "''", "visitor_key_type": "''", "session_seq": "0", "pod_name": "''",
	}
	first, second := []string{}, []string{}
	for _, name := range fact.DBNames {
		first = append(first, "f.`"+name+"`")
		expr, ok := fallback[name]
		if !ok {
			if old.FieldsByDBName[name] != nil {
				expr = "a.`" + name + "`"
			} else {
				expr = "0"
			}
		}
		second = append(second, expr+" AS `"+name+"`")
	}
	extra := map[string]string{"legacy_remote_addr": "remote_addr", "legacy_country": "country", "legacy_province": "province", "legacy_city": "city", "legacy_isp": "isp", "legacy_uri": "uri", "legacy_host": "host", "legacy_referer": "http_referer", "legacy_user_agent": "http_user_agent", "legacy_browser": "browser", "legacy_browser_version": "browser_version", "legacy_os": "os", "legacy_os_version": "os_version", "legacy_device_type": "device_type"}
	// Fixed ordering makes the view declaration deterministic.
	for _, name := range []string{"legacy_remote_addr", "legacy_country", "legacy_province", "legacy_city", "legacy_isp", "legacy_uri", "legacy_host", "legacy_referer", "legacy_user_agent", "legacy_browser", "legacy_browser_version", "legacy_os", "legacy_os_version", "legacy_device_type"} {
		first = append(first, "NULL AS "+name)
		second = append(second, "a.`"+extra[name]+"` AS "+name)
	}
	first = append(first, "0 AS legacy_origin")
	second = append(second, "1 AS legacy_origin")
	factSQL := "SELECT " + strings.Join(first, ",") + " FROM nginx_fact_access_logs f UNION ALL SELECT " + strings.Join(second, ",") + " FROM nginx_access_logs a WHERE NOT EXISTS (SELECT 1 FROM nginx_fact_access_logs n WHERE n.source_id=a.source_id AND a.raw_hash<>'' AND n.raw_hash=a.raw_hash)"
	// A fresh install and a fully drained legacy table use facts exclusively.
	// Non-empty old tables remain readable until their own migration is proved.
	var hasLegacyRows bool
	if db.Migrator().HasTable("nginx_access_logs") {
		if e = db.Raw("SELECT EXISTS(SELECT 1 FROM nginx_access_logs LIMIT 1)").Scan(&hasLegacyRows).Error; e != nil {
			return e
		}
	}
	if !hasLegacyRows {
		factSQL = "SELECT " + strings.Join(first, ",") + " FROM nginx_fact_access_logs f"
	}
	if e = createHistoryView(db, FactHistoryTable, factSQL); e != nil {
		return fmt.Errorf("create fact history: %w", e)
	}
	projection := []string{}
	dims := map[string]string{"remote_addr": "COALESCE(i.ip_address,f.legacy_remote_addr,'')", "country": "COALESCE(i.country,f.legacy_country,'')", "province": "COALESCE(i.province,f.legacy_province,'')", "city": "COALESCE(i.city,f.legacy_city,'')", "isp": "COALESCE(i.isp,f.legacy_isp,'')", "uri": "COALESCE(u.url_path,f.legacy_uri,'')", "host": "COALESCE(u.host,f.legacy_host,'')", "http_referer": "COALESCE(ref.referer_url,f.legacy_referer,'')", "http_user_agent": "COALESCE(ua.user_agent,f.legacy_user_agent,'')", "browser": "COALESCE(ua.browser,f.legacy_browser,'')", "browser_version": "COALESCE(ua.browser_version,f.legacy_browser_version,'')", "os": "COALESCE(ua.os,f.legacy_os,'')", "os_version": "COALESCE(ua.os_version,f.legacy_os_version,'')", "device_type": "COALESCE(ua.device_type,f.legacy_device_type,'')"}
	for _, name := range old.DBNames {
		expr, ok := dims[name]
		if !ok {
			if fact.FieldsByDBName[name] != nil {
				expr = "f.`" + name + "`"
			} else {
				expr = "''"
			}
		}
		projection = append(projection, expr+" AS `"+name+"`")
	}
	flatProjection := make([]string, 0, len(old.DBNames))
	for _, name := range old.DBNames {
		expr, ok := dims[name]
		if ok {
			for legacyName := range extra {
				expr = strings.ReplaceAll(expr, ",f."+legacyName+",", ",")
			}
		} else if fact.FieldsByDBName[name] != nil {
			expr = "f.`" + name + "`"
		} else {
			expr = "''"
		}
		flatProjection = append(flatProjection, expr+" AS `"+name+"`")
	}
	flatSQL := "SELECT " + strings.Join(flatProjection, ",") + " FROM nginx_fact_access_logs f LEFT JOIN nginx_dim_ip i ON i.id=f.ip_id LEFT JOIN nginx_dim_url u ON u.id=f.url_id LEFT JOIN nginx_dim_referer ref ON ref.id=f.referer_id LEFT JOIN nginx_dim_user_agent ua ON ua.id=f.ua_id"
	if e = createHistoryView(db, FlatAccessHistoryTable, flatSQL); e != nil {
		return fmt.Errorf("create bounded access history: %w", e)
	}

	accessSQL := "SELECT " + strings.Join(projection, ",") + " FROM " + FactHistoryTable + " f LEFT JOIN nginx_dim_ip i ON i.id=f.ip_id LEFT JOIN nginx_dim_url u ON u.id=f.url_id LEFT JOIN nginx_dim_referer ref ON ref.id=f.referer_id LEFT JOIN nginx_dim_user_agent ua ON ua.id=f.ua_id"
	if e = createHistoryView(db, AccessHistoryTable, accessSQL); e != nil {
		return fmt.Errorf("create access history: %w", e)
	}
	return nil
}

func createHistoryView(db *gorm.DB, name, query string) error {
	// GORM HasTable deliberately filters BASE TABLE and cannot detect a VIEW.
	var definitions []string
	if err := db.Raw("SELECT view_definition FROM information_schema.views WHERE table_schema=DATABASE() AND table_name=?", name).Scan(&definitions).Error; err != nil {
		return err
	}
	if len(definitions) > 0 && strings.Contains(strings.ToLower(definitions[0]), "nginx_access_logs") == strings.Contains(query, "nginx_access_logs") {
		return nil
	}

	return db.Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{NewDB: true})
		var old int
		if err := conn.Raw("SELECT @@SESSION.lock_wait_timeout").Scan(&old).Error; err != nil {
			return err
		}
		if err := conn.Exec("SET SESSION lock_wait_timeout=3").Error; err != nil {
			return err
		}
		defer conn.Exec(fmt.Sprintf("SET SESSION lock_wait_timeout=%d", old))
		return conn.Exec("CREATE OR REPLACE SQL SECURITY INVOKER VIEW " + name + " AS " + query).Error
	})
}
