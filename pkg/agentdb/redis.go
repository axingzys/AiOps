package agentdb

import (
	"crypto/tls"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisTarget is built on the Agent from assignments and local credentials.
type RedisTarget struct {
	Address          string
	Username         string
	Password         string
	SentinelUsername string
	SentinelPassword string
	TLS              bool
	Options          Options
}

func (t RedisTarget) Open(address string, db int) *redis.Client {
	const timeout = 2 * time.Second
	var tlsConfig *tls.Config
	if t.TLS {
		tlsConfig = &tls.Config{InsecureSkipVerify: t.Options.InsecureSkipVerify}
	}
	if address == "" && t.Options.SentinelMaster != "" {
		return redis.NewFailoverClient(&redis.FailoverOptions{
			MasterName: t.Options.SentinelMaster, SentinelAddrs: append([]string{t.Address}, t.Options.SentinelAddresses...),
			Username: t.Username, Password: t.Password, DB: db, TLSConfig: tlsConfig,
			SentinelUsername: t.SentinelUsername, SentinelPassword: t.SentinelPassword,
			DialTimeout: timeout, ReadTimeout: timeout, WriteTimeout: timeout,
			ContextTimeoutEnabled: true, MaxRetries: -1, PoolSize: 1,
		})
	}
	if address == "" {
		address = t.Address
	}
	return redis.NewClient(&redis.Options{
		Addr: address, Username: t.Username, Password: t.Password, DB: db, TLSConfig: tlsConfig,
		DialTimeout: timeout, ReadTimeout: timeout, WriteTimeout: timeout,
		ContextTimeoutEnabled: true, MaxRetries: -1, PoolSize: 1,
	})
}
