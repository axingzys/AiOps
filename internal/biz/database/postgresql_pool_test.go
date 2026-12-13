package database

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"
)

func TestPostgreSQLPoolIsolationAndLimits(t *testing.T) {
	raw := os.Getenv("OPSHUB_PG_TEST_POSTGRES_URL")
	if raw == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(parsed.Port())
	password, _ := parsed.User.Password()
	instance := &DatabaseInstance{Host: parsed.Hostname(), Port: port, DBType: DBTypePostgreSQL, DefaultDatabase: "postgres"}
	instance.ID = 1
	cred := &ConnectionCredential{Username: parsed.User.Username(), Password: password}
	p := newPostgreSQLPool(1, time.Minute)
	ctx := context.Background()
	db, release, err := p.acquire(ctx, instance, cred)
	if err != nil {
		t.Fatal(err)
	}
	var firstPID int
	if err := db.QueryRow("SELECT pg_backend_pid()").Scan(&firstPID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("SET search_path TO pg_catalog; CREATE TEMP TABLE pool_secret(value text)"); err != nil {
		t.Fatal(err)
	}
	waiting, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	other := *instance
	other.ID = 2
	if _, _, err := p.acquire(waiting, &other, cred); err == nil {
		t.Fatal("pool exceeded connection bound")
	}
	release()
	release() // callers can safely clean up on two error paths.
	db, release, err = p.acquire(ctx, instance, cred)
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	var tempMissing bool
	var path string
	if err := db.QueryRow("SELECT pg_backend_pid(), to_regclass('pg_temp.pool_secret') IS NULL, current_setting('search_path')").Scan(&pid, &tempMissing, &path); err != nil {
		t.Fatal(err)
	}
	if pid != firstPID || !tempMissing || path == "pg_catalog" {
		t.Fatalf("connection not reused/reset: pid %d/%d temp %v path %q", pid, firstPID, tempMissing, path)
	}
	release()
	rotated := *cred
	rotated.Password = "incorrect-rotated-password"
	if _, _, err := p.acquire(ctx, instance, &rotated); err == nil {
		t.Fatal("rotated credential reused authenticated connection")
	}
	db, release, err = p.acquire(ctx, instance, cred)
	if err != nil {
		t.Fatal(err)
	}
	release()
	p.idle = time.Nanosecond
	p.expire()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.entries) != 0 {
		t.Fatal("idle entries retained")
	}
}
