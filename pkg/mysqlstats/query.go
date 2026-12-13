// Package mysqlstats scopes fresh MySQL statistics to a dedicated connection.
package mysqlstats

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"strconv"
	"time"
)

func WithFresh(ctx context.Context, db *sql.DB, read func(*sql.Conn) error) (bool, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	var expiry uint64
	err = conn.QueryRowContext(ctx, "SELECT @@SESSION.information_schema_stats_expiry").Scan(&expiry)
	var serverErr *mysqlDriver.MySQLError
	if err != nil {
		if errors.As(err, &serverErr) && serverErr.Number == 1193 {
			return false, read(conn)
		}
		return false, fmt.Errorf("读取容量统计会话设置失败: %w", err)
	}
	if _, err = conn.ExecContext(ctx, "SET SESSION information_schema_stats_expiry=0"); err != nil {
		return false, err
	}
	defer func() {
		restore, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(restore, "SET SESSION information_schema_stats_expiry="+strconv.FormatUint(expiry, 10)); err != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()
	return true, read(conn)
}
