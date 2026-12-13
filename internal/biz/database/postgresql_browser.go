package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

type PostgreSQLBrowseRequest struct {
	Kind       string `form:"kind"`
	SchemaName string `form:"schemaName"`
	Search     string `form:"search"`
	ShowSystem bool   `form:"showSystem"`
	Offset     int    `form:"offset"`
	Limit      int    `form:"limit"`
	OID        int64  `form:"oid"`
}
type PostgreSQLObject struct {
	OID         int64  `json:"oid"`
	Kind        string `json:"kind"`
	SchemaName  string `json:"schemaName"`
	Name        string `json:"name"`
	Signature   string `json:"signature"`
	Owner       string `json:"owner"`
	Description string `json:"description"`
}
type PostgreSQLBrowseResult struct {
	DatabaseName string              `json:"databaseName"`
	Items        []*PostgreSQLObject `json:"items"`
	HasMore      bool                `json:"hasMore"`
	Offset       int                 `json:"offset"`
}
type PostgreSQLObjectDetail struct {
	DatabaseName string              `json:"databaseName"`
	Object       *PostgreSQLObject   `json:"object"`
	Definition   string              `json:"definition"`
	Columns      []map[string]string `json:"columns"`
	Indexes      []map[string]string `json:"indexes"`
	Properties   []map[string]string `json:"properties"`
}

func (uc *UseCase) openBrowser(ctx context.Context, id uint) (context.Context, *DatabaseInstance, *sql.DB, func(), error) {
	item, err := uc.getQueryTargetInstance(ctx, id)
	if err != nil {
		return ctx, nil, nil, nil, err
	}
	if item.DBType != DBTypePostgreSQL {
		return ctx, nil, nil, nil, fmt.Errorf("实时对象浏览当前仅支持 PostgreSQL")
	}
	if item.Status != DatabaseInstanceStatusEnabled {
		return ctx, nil, nil, nil, fmt.Errorf("数据库实例已禁用")
	}
	if uc.credentialResolver == nil {
		return ctx, nil, nil, nil, fmt.Errorf("凭据解析器未配置")
	}
	credential, err := uc.credentialResolver(ctx, item.CredentialID)
	if err != nil {
		return ctx, nil, nil, nil, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	db, release, err := acquirePostgreSQLDB(queryCtx, item, credential)
	if err != nil {
		cancel()
		return ctx, nil, nil, nil, err
	}
	return queryCtx, item, db, func() { release(); cancel() }, nil
}
func (uc *UseCase) BrowsePostgreSQL(ctx context.Context, id uint, req PostgreSQLBrowseRequest) (*PostgreSQLBrowseResult, error) {
	ctx, item, db, release, err := uc.openBrowser(ctx, id)
	if err != nil {
		return nil, err
	}
	defer release()
	objects, more, err := browsePostgreSQLObjects(ctx, db, req)
	if err != nil {
		return nil, err
	}
	return &PostgreSQLBrowseResult{DatabaseName: item.ConnectionDatabase, Items: objects, HasMore: more, Offset: req.Offset}, nil
}
func browsePostgreSQLObjects(ctx context.Context, db *sql.DB, req PostgreSQLBrowseRequest) ([]*PostgreSQLObject, bool, error) {
	if req.Limit <= 0 {
		req.Limit = 100
	}
	if req.Limit > 200 {
		req.Limit = 200
	}
	if req.Offset < 0 || req.Offset > 100000 {
		return nil, false, fmt.Errorf("分页位置超出范围")
	}
	if len(req.Search) > 150 {
		return nil, false, fmt.Errorf("搜索名称过长")
	}
	// Each branch has identical columns. User input is always bound, including
	// exact, case-sensitive names and overload OIDs; LIKE wildcards are not SQL.
	common := ` AND ($1 OR n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname !~ '^pg_') AND ($2 = '' OR n.nspname = $2) AND has_schema_privilege(n.oid,'USAGE')`
	var query string
	switch req.Kind {
	case "schemas":
		query = `SELECT n.oid::bigint, 'schema', n.nspname, n.nspname, '', pg_get_userbyid(n.nspowner), COALESCE(obj_description(n.oid,'pg_namespace'),'') FROM pg_catalog.pg_namespace n WHERE true` + common + ` AND ($3 = '' OR strpos(lower(n.nspname),lower($3)) > 0) AND ($4::bigint = 0 OR n.oid::bigint = $4)`
	case "tables", "views", "sequences":
		kinds := `('r','p','f')`
		if req.Kind == "views" {
			kinds = `('v','m')`
		}
		if req.Kind == "sequences" {
			kinds = `('S')`
		}
		query = `SELECT c.oid::bigint, CASE c.relkind WHEN 'S' THEN 'sequence' WHEN 'v' THEN 'view' WHEN 'm' THEN 'materialized_view' ELSE 'table' END, n.nspname,c.relname,'',pg_get_userbyid(c.relowner),COALESCE(obj_description(c.oid,'pg_class'),'') FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind IN ` + kinds + common + ` AND ($3 = '' OR strpos(lower(c.relname),lower($3)) > 0) AND ($4::bigint=0 OR c.oid::bigint=$4)`
	case "functions":
		// PG 11+ introduced prokind; older PG catalogues use proisagg.
		var modern bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_catalog.pg_attribute WHERE attrelid='pg_catalog.pg_proc'::regclass AND attname='prokind' AND NOT attisdropped)`).Scan(&modern); err != nil {
			return nil, false, err
		}
		kind, filter := `'function'`, `NOT p.proisagg`
		if modern {
			kind = `CASE p.prokind WHEN 'p' THEN 'procedure' ELSE 'function' END`
			filter = `p.prokind IN ('f','p','w')`
		}
		query = `SELECT p.oid::bigint, ` + kind + `,n.nspname,p.proname,pg_get_function_identity_arguments(p.oid),pg_get_userbyid(p.proowner),COALESCE(obj_description(p.oid,'pg_proc'),'') FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid=p.pronamespace WHERE ` + filter + common + ` AND has_function_privilege(p.oid,'EXECUTE') AND ($3 = '' OR strpos(lower(p.proname),lower($3)) > 0) AND ($4::bigint=0 OR p.oid::bigint=$4)`
	case "extensions":
		query = `SELECT e.oid::bigint,'extension',n.nspname,e.extname,e.extversion,pg_get_userbyid(e.extowner),COALESCE(obj_description(e.oid,'pg_extension'),'') FROM pg_catalog.pg_extension e JOIN pg_catalog.pg_namespace n ON n.oid=e.extnamespace WHERE true` + common + ` AND ($3 = '' OR strpos(lower(e.extname),lower($3)) > 0) AND ($4::bigint=0 OR e.oid::bigint=$4)`
	default:
		return nil, false, fmt.Errorf("不支持的对象类型")
	}
	rows, err := db.QueryContext(ctx, query+` ORDER BY 3,4,1 LIMIT $5 OFFSET $6`, req.ShowSystem, req.SchemaName, req.Search, req.OID, req.Limit+1, req.Offset)
	if err != nil {
		return nil, false, fmt.Errorf("读取对象目录失败: %w", err)
	}
	defer rows.Close()
	items := make([]*PostgreSQLObject, 0)
	for rows.Next() {
		o := &PostgreSQLObject{}
		if err := rows.Scan(&o.OID, &o.Kind, &o.SchemaName, &o.Name, &o.Signature, &o.Owner, &o.Description); err != nil {
			return nil, false, err
		}
		items = append(items, o)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(items) > req.Limit
	if more {
		items = items[:req.Limit]
	}
	return items, more, nil
}
func (uc *UseCase) PostgreSQLObjectDetail(ctx context.Context, id uint, req PostgreSQLBrowseRequest) (*PostgreSQLObjectDetail, error) {
	if req.OID <= 0 {
		return nil, fmt.Errorf("对象 OID 不能为空")
	}
	ctx, item, db, release, err := uc.openBrowser(ctx, id)
	if err != nil {
		return nil, err
	}
	defer release()
	req.Offset = 0
	req.Limit = 1
	req.Search = ""
	objects, _, err := browsePostgreSQLObjects(ctx, db, req)
	if err != nil {
		return nil, err
	}
	if len(objects) != 1 {
		return nil, fmt.Errorf("对象不存在或无权访问，请刷新目录")
	}
	result := &PostgreSQLObjectDetail{DatabaseName: item.ConnectionDatabase, Object: objects[0], Columns: []map[string]string{}, Indexes: []map[string]string{}, Properties: []map[string]string{}}
	switch req.Kind {
	case "functions":
		err = db.QueryRowContext(ctx, `SELECT pg_catalog.pg_get_functiondef($1::oid)`, req.OID).Scan(&result.Definition)
	case "views", "tables":
		result.Columns, err = queryRowsMap(ctx, db, `SELECT a.attname AS name, pg_catalog.format_type(a.atttypid,a.atttypmod) AS type, NOT a.attnotnull AS nullable,COALESCE(pg_catalog.pg_get_expr(d.adbin,d.adrelid),'') AS default_value,COALESCE(pg_catalog.col_description(a.attrelid,a.attnum),'') AS comment FROM pg_catalog.pg_attribute a LEFT JOIN pg_catalog.pg_attrdef d ON d.adrelid=a.attrelid AND d.adnum=a.attnum WHERE a.attrelid=$1::oid AND a.attnum>0 AND NOT a.attisdropped ORDER BY a.attnum`, req.OID)
		if err == nil {
			result.Indexes, err = queryRowsMap(ctx, db, `SELECT c.relname AS name, i.indisprimary AS primary_key,i.indisunique AS unique_key,pg_catalog.pg_get_indexdef(i.indexrelid) AS definition FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid=i.indexrelid WHERE i.indrelid=$1::oid ORDER BY c.relname`, req.OID)
		}
		if err == nil && req.Kind == "views" {
			err = db.QueryRowContext(ctx, `SELECT pg_catalog.pg_get_viewdef($1::oid,true)`, req.OID).Scan(&result.Definition)
		}
	case "sequences":
		result.Properties, err = queryRowsMap(ctx, db, `SELECT data_type,start_value,minimum_value,maximum_value,increment,cycle_option FROM information_schema.sequences WHERE sequence_schema=$1 AND sequence_name=$2`, objects[0].SchemaName, objects[0].Name)
	case "extensions":
		result.Properties, err = queryRowsMap(ctx, db, `SELECT extversion AS version,extrelocatable AS relocatable FROM pg_catalog.pg_extension WHERE oid=$1::oid`, req.OID)
	}
	if err != nil {
		return nil, fmt.Errorf("读取对象详情失败: %w", err)
	}
	result.Definition = strings.TrimSpace(result.Definition)
	return result, nil
}
