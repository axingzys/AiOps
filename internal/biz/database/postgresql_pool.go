package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// One borrower per entry permits a full session reset before reuse. Both the
// number of distinct targets and physical connections are bounded per process.
type postgreSQLPoolEntry struct {
	db   *sql.DB
	busy bool
	used time.Time
}
type postgreSQLPool struct {
	mu      sync.Mutex
	entries map[[32]byte]*postgreSQLPoolEntry
	changed chan struct{}
	limit   int
	idle    time.Duration
}

func newPostgreSQLPool(limit int, idle time.Duration) *postgreSQLPool {
	return &postgreSQLPool{entries: map[[32]byte]*postgreSQLPoolEntry{}, changed: make(chan struct{}), limit: limit, idle: idle}
}

var sharedPostgreSQLPool = newPostgreSQLPool(32, time.Minute)

func init() {
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			sharedPostgreSQLPool.expire()
		}
	}()
}
func (p *postgreSQLPool) signal() { close(p.changed); p.changed = make(chan struct{}) }
func (p *postgreSQLPool) expire() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, e := range p.entries {
		if !e.busy && time.Since(e.used) >= p.idle {
			e.db.Close()
			delete(p.entries, k)
			p.signal()
		}
	}
}
func acquirePostgreSQLDB(ctx context.Context, item *DatabaseInstance, credential *ConnectionCredential) (*sql.DB, func(), error) {
	if item != nil && normalizeDBType(item.DBType) != DBTypePostgreSQL {
		db, err := openPostgreSQLDB(item, credential)
		if err != nil {
			return nil, nil, err
		}
		return db, func() { _ = db.Close() }, nil
	}
	return sharedPostgreSQLPool.acquire(ctx, item, credential)
}
func (p *postgreSQLPool) acquire(ctx context.Context, item *DatabaseInstance, credential *ConnectionCredential) (*sql.DB, func(), error) {
	if item == nil || credential == nil {
		return nil, nil, fmt.Errorf("数据库或凭据不存在")
	}
	// Hash all connection-affecting fields; never retain/log a plaintext password as a key.
	raw, _ := json.Marshal([]any{item.ID, item.Host, item.Port, item.DBType, item.TLSEnabled, item.DefaultDatabase, item.ConnectionDatabase, credential.Username, credential.Password})
	key := sha256.Sum256(raw)
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		p.mu.Lock()
		e := p.entries[key]
		if e != nil && !e.busy && time.Since(e.used) >= p.idle {
			e.db.Close()
			delete(p.entries, key)
			e = nil
		}
		if e == nil && len(p.entries) >= p.limit {
			var oldestKey [32]byte
			var oldest *postgreSQLPoolEntry
			for k, v := range p.entries {
				if !v.busy && (oldest == nil || v.used.Before(oldest.used)) {
					oldestKey = k
					oldest = v
				}
			}
			if oldest != nil {
				oldest.db.Close()
				delete(p.entries, oldestKey)
			}
		}
		if e == nil && len(p.entries) < p.limit {
			db, err := openPostgreSQLDB(item, credential)
			if err != nil {
				p.mu.Unlock()
				return nil, nil, err
			}
			e = &postgreSQLPoolEntry{db: db}
			p.entries[key] = e
		}
		if e != nil && !e.busy {
			e.busy = true
			p.mu.Unlock()
			var once sync.Once
			release := func() {
				once.Do(func() {
					resetCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
					_, err := e.db.ExecContext(resetCtx, "DISCARD ALL")
					stop()
					p.mu.Lock()
					defer p.mu.Unlock()
					if err != nil {
						e.db.Close()
						delete(p.entries, key)
					} else {
						e.busy = false
						e.used = time.Now()
					}
					p.signal()
				})
			}
			var allowed bool
			err := e.db.QueryRowContext(waitCtx, "SELECT datallowconn AND has_database_privilege(current_user, oid, 'CONNECT') FROM pg_catalog.pg_database WHERE datname = current_database()").Scan(&allowed)
			if err != nil || !allowed {
				p.mu.Lock()
				e.db.Close()
				delete(p.entries, key)
				p.signal()
				p.mu.Unlock()
				if err != nil {
					return nil, nil, fmt.Errorf("连接数据库失败: %w", err)
				}
				return nil, nil, fmt.Errorf("目标数据库已禁止连接或 CONNECT 权限已撤销")
			}
			return e.db, release, nil
		}
		changed := p.changed
		p.mu.Unlock()
		select {
		case <-waitCtx.Done():
			return nil, nil, fmt.Errorf("等待数据库连接超时: %w", waitCtx.Err())
		case <-changed:
		}
	}
}
