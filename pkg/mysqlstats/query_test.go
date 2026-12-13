package mysqlstats

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"io"
	"strconv"
	"strings"
	"testing"
)

type statisticsDriver struct{}
type statisticsConn struct {
	mode   string
	expiry int64
}
type statisticRows struct {
	value int64
	done  bool
}

func init() { sql.Register("opshub-statistics-test", statisticsDriver{}) }
func (statisticsDriver) Open(mode string) (driver.Conn, error) {
	return &statisticsConn{mode: mode, expiry: 86400}, nil
}
func (c *statisticsConn) Prepare(string) (driver.Stmt, error) {
	return nil, fmt.Errorf("unexpected prepare")
}
func (c *statisticsConn) Close() error              { return nil }
func (c *statisticsConn) Begin() (driver.Tx, error) { return nil, fmt.Errorf("unexpected transaction") }
func (c *statisticsConn) QueryContext(ctx context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.mode == "unsupported" {
		return nil, &mysqlDriver.MySQLError{Number: 1193, Message: "Unknown system variable"}
	}
	if c.mode == "denied" {
		return nil, &mysqlDriver.MySQLError{Number: 1227, Message: "Access denied"}
	}
	return &statisticRows{value: c.expiry}, nil
}
func (c *statisticsConn) ExecContext(ctx context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	value, err := strconv.ParseInt(strings.TrimSpace(q[strings.LastIndex(q, "=")+1:]), 10, 64)
	if err != nil {
		return nil, err
	}
	if c.mode == "restore-fails" && value != 0 {
		return nil, fmt.Errorf("restore failed")
	}
	c.expiry = value
	return driver.RowsAffected(0), nil
}
func (r *statisticRows) Columns() []string { return []string{"expiry"} }
func (r *statisticRows) Close() error      { return nil }
func (r *statisticRows) Next(values []driver.Value) error {
	if r.done {
		return io.EOF
	}
	values[0] = r.value
	r.done = true
	return nil
}
func TestFreshStatisticsUsesDedicatedConnectionAndRestoresOnErrors(t *testing.T) {
	for _, mode := range []string{"normal", "read-fails", "canceled", "restore-fails"} {
		t.Run(mode, func(t *testing.T) {
			db, err := sql.Open("opshub-statistics-test", mode)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(2)
			other, err := db.Conn(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			expected := errors.New("read failed")
			fresh, err := WithFresh(ctx, db, func(conn *sql.Conn) error {
				var value int64
				if err := conn.QueryRowContext(ctx, "SELECT expiry").Scan(&value); err != nil || value != 0 {
					t.Fatalf("reader did not use fresh session: %d %v", value, err)
				}
				if err := other.QueryRowContext(ctx, "SELECT expiry").Scan(&value); err != nil || value != 86400 {
					t.Fatalf("other pooled session changed: %d %v", value, err)
				}
				if mode == "read-fails" {
					return expected
				}
				if mode == "canceled" {
					cancel()
					return ctx.Err()
				}
				return nil
			})
			if !fresh {
				t.Fatal("fresh setup not reported")
			}
			if mode == "read-fails" && !errors.Is(err, expected) {
				t.Fatal(err)
			}
			if mode == "canceled" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			var restored int64
			if err := db.QueryRow("SELECT expiry").Scan(&restored); err != nil || restored != 86400 {
				t.Fatalf("session leaked after %s: %d %v", mode, restored, err)
			}
		})
	}
}
func TestFreshStatisticsOnlyFallsBackForUnknownVariable(t *testing.T) {
	for _, mode := range []string{"unsupported", "denied"} {
		db, _ := sql.Open("opshub-statistics-test", mode)
		called := false
		fresh, err := WithFresh(context.Background(), db, func(*sql.Conn) error { called = true; return nil })
		db.Close()
		if fresh || called != (mode == "unsupported") || (err == nil) != (mode == "unsupported") {
			t.Fatalf("mode=%s fresh=%t called=%t err=%v", mode, fresh, called, err)
		}
	}
}
