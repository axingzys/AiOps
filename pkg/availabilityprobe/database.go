package availabilityprobe

import (
	"context"
	"crypto/tls"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	mssql "github.com/microsoft/go-mssqldb"
	"github.com/redis/go-redis/v9"
	"github.com/segmentio/kafka-go"
	"github.com/segmentio/kafka-go/sasl/plain"
	go_ora "github.com/sijms/go-ora/v2"
)

func databaseProbe(ctx context.Context, c Config) Result {
	fail := Result{Status: "abnormal", Message: "服务连接、认证或只读检查失败"}
	switch c.Type {
	case "mongodb":
		return mongodbProbe(ctx, c)
	case "mysql", "postgres", "sqlserver", "oracle":
		driver, dsn := "mysql", ""
		var db *sql.DB
		if c.Type == "mysql" {
			cfg := mysql.NewConfig()
			cfg.Net = "tcp"
			cfg.Addr = c.Target
			cfg.User = c.Username
			cfg.Passwd = c.Password
			cfg.DBName = c.Options.Database
			cfg.Timeout = time.Duration(c.Timeout) * time.Second
			cfg.ReadTimeout = cfg.Timeout
			cfg.WriteTimeout = cfg.Timeout
			cfg.AllowNativePasswords = true
			if c.Options.TLSEnabled {
				cfg.TLSConfig = "true"
				if !c.VerifyTLS {
					cfg.TLSConfig = "skip-verify"
				}
			}
			if c.DialContext == nil {
				dsn = cfg.FormatDSN()
			} else {
				if c.Options.TLSEnabled {
					cfg.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: c.ServerName, InsecureSkipVerify: !c.VerifyTLS}
				}
				// The scope already pinned cfg.Addr to a verified literal IP.
				connector, err := mysql.NewConnector(cfg)
				if err != nil {
					return fail
				}
				db = sql.OpenDB(connector)
			}
		} else if c.Type == "postgres" {
			driver = "pgx"
			u := &url.URL{Scheme: "postgres", Host: c.Target, Path: "/" + c.Options.Database}
			if c.Username != "" {
				u.User = url.UserPassword(c.Username, c.Password)
			}
			q := url.Values{}
			q.Set("connect_timeout", strconv.Itoa(c.Timeout))
			mode := "disable"
			if c.Options.TLSEnabled {
				mode = "verify-full"
				if !c.VerifyTLS {
					mode = "require"
				}
			}
			q.Set("sslmode", mode)
			u.RawQuery = q.Encode()
			dsn = u.String()
		} else if c.Type == "sqlserver" {
			driver = "sqlserver"
			u := &url.URL{Scheme: "sqlserver", Host: c.Target, User: url.UserPassword(c.Username, c.Password)}
			q := url.Values{"database": {c.Options.Database}, "connection timeout": {strconv.Itoa(c.Timeout)}, "encrypt": {"disable"}}
			if c.Options.TLSEnabled {
				q.Set("encrypt", "true")
				q.Set("TrustServerCertificate", strconv.FormatBool(!c.VerifyTLS))
			}
			u.RawQuery = q.Encode()
			dsn = u.String()
		} else {
			driver = "oracle"
			host, port, _ := net.SplitHostPort(c.Target)
			p, _ := strconv.Atoi(port)
			opts := map[string]string{"CONNECTION TIMEOUT": strconv.Itoa(c.Timeout)}
			if c.Options.TLSEnabled {
				opts["SSL"] = "enable"
				if !c.VerifyTLS {
					opts["SSL VERIFY"] = "false"
				}
			}
			dsn = go_ora.BuildUrl(host, p, c.Options.Database, c.Username, c.Password, opts)
		}
		if db == nil {
			var err error
			db, err = openAvailabilityDatabase(driver, dsn, c)
			if err != nil {
				return fail
			}
		}
		defer db.Close()
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(0)
		query := c.Options.SQLQuery
		if query == "" {
			query = "SELECT 1"
			if c.Type == "oracle" {
				query += " FROM DUAL"
			}
		}
		var one any
		if db.QueryRowContext(ctx, query).Scan(&one) != nil {
			return fail
		}
		return scalarResult(one, c, "数据库只读检查正常")
	case "redis":
		o := &redis.Options{Addr: c.Target, Username: c.Username, Password: c.Password, MaxRetries: -1, DialTimeout: time.Duration(c.Timeout) * time.Second, ReadTimeout: time.Duration(c.Timeout) * time.Second, WriteTimeout: time.Duration(c.Timeout) * time.Second, ContextTimeoutEnabled: true}
		if c.Options.Database != "" {
			db, e := strconv.Atoi(c.Options.Database)
			if e != nil || db < 0 {
				return Result{Status: "unknown", Message: "Redis 数据库编号无效"}
			}
			o.DB = db
		}
		if c.Options.TLSEnabled {
			o.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: !c.VerifyTLS}
		}
		if c.DialContext != nil {
			o.Dialer = func(ctx context.Context, network, address string) (net.Conn, error) {
				if o.TLSConfig != nil {
					tc := o.TLSConfig.Clone()
					tc.ServerName = c.ServerName
					return c.dialTLS(ctx, network, address, tc)
				}
				return c.DialContext(ctx, network, address)
			}
		}
		client := redis.NewClient(o)
		defer client.Close()
		if client.Ping(ctx).Err() != nil {
			return fail
		}
		return Result{Status: "normal", Message: "Redis PING 正常", Observed: "PONG"}
	case "kafka", "kafka_lag", "kafka_producer":
		transport := &kafka.Transport{DialTimeout: time.Duration(c.Timeout) * time.Second}
		if c.DialContext != nil {
			transport.Dial = c.DialContext
		}
		defer transport.CloseIdleConnections()
		if c.Options.TLSEnabled {
			transport.TLS = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: !c.VerifyTLS}
		}
		if c.Username != "" {
			transport.SASL = plain.Mechanism{Username: c.Username, Password: c.Password}
		}
		if c.Type == "kafka_producer" {
			body := c.Request.Body
			if body == "" {
				body = "opshub-availability-check"
			}
			writer := &kafka.Writer{Addr: kafka.TCP(c.Target), Topic: c.Options.Topic, RequiredAcks: kafka.RequireAll, MaxAttempts: 1, ReadTimeout: time.Duration(c.Timeout) * time.Second, WriteTimeout: time.Duration(c.Timeout) * time.Second, Transport: transport, AllowAutoTopicCreation: false}
			defer writer.Close()
			if writer.WriteMessages(ctx, kafka.Message{Value: []byte(body), Time: time.Now()}) != nil {
				return fail
			}
			return Result{Status: "normal", Message: "Kafka 检测消息已确认写入", Observed: "消息发送成功"}
		}
		client := &kafka.Client{Addr: kafka.TCP(c.Target), Timeout: time.Duration(c.Timeout) * time.Second, Transport: transport}
		topics := []string(nil)
		if c.Options.Topic != "" {
			topics = []string{c.Options.Topic}
		}
		md, e := client.Metadata(ctx, &kafka.MetadataRequest{Topics: topics})
		if e != nil || len(md.Brokers) == 0 {
			return fail
		}
		if c.Type == "kafka" {
			for _, t := range md.Topics {
				if t.Error != nil {
					return fail
				}
			}
			return Result{Status: "normal", Message: "Kafka 元数据检查正常", Observed: "元数据可用"}
		}
		ids := []int{}
		reqs := []kafka.OffsetRequest{}
		for _, t := range md.Topics {
			if t.Name != c.Options.Topic {
				continue
			}
			if t.Error != nil {
				return fail
			}
			for _, p := range t.Partitions {
				if p.Error != nil {
					return fail
				}
				ids = append(ids, p.ID)
				reqs = append(reqs, kafka.LastOffsetOf(p.ID))
			}
		}
		if len(ids) == 0 {
			return fail
		}
		committed, e := client.OffsetFetch(ctx, &kafka.OffsetFetchRequest{GroupID: c.Options.ConsumerGroup, Topics: map[string][]int{c.Options.Topic: ids}})
		if e != nil || committed.Error != nil {
			return fail
		}
		ends, e := client.ListOffsets(ctx, &kafka.ListOffsetsRequest{Topics: map[string][]kafka.OffsetRequest{c.Options.Topic: reqs}})
		if e != nil {
			return fail
		}
		offsets := map[int]int64{}
		for _, p := range committed.Topics[c.Options.Topic] {
			if p.Error != nil || p.CommittedOffset < 0 {
				return Result{Status: "abnormal", Message: "消费组未提交有效位点"}
			}
			offsets[p.Partition] = p.CommittedOffset
		}
		lag := int64(0)
		seen := map[int]bool{}
		for _, p := range ends.Topics[c.Options.Topic] {
			v, ok := offsets[p.Partition]
			if p.Error != nil || !ok || p.LastOffset < 0 {
				return fail
			}
			lag += max(0, p.LastOffset-v)
			seen[p.Partition] = true
		}
		if len(seen) != len(ids) {
			return fail
		}
		value := float64(lag)
		status := "normal"
		if lag > c.Options.MaxLag {
			status = "abnormal"
		}
		return Result{Status: status, Value: &value, Message: fmt.Sprintf("消费积压 %d 条，阈值 %d 条", lag, c.Options.MaxLag)}
	}
	return Result{Status: "unknown", Message: "检测器不支持此类型"}
}

func openAvailabilityDatabase(driver, dsn string, c Config) (*sql.DB, error) {
	if c.DialContext == nil {
		return sql.Open(driver, dsn)
	}
	switch driver {
	case "pgx":
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			return nil, err
		}
		cfg.DialFunc = c.DialContext.DialContext
		cfg.LookupFunc = func(_ context.Context, host string) ([]string, error) {
			// Deliver the original hostname to the probe's guarded dialer.
			return []string{host}, nil
		}
		return stdlib.OpenDB(*cfg), nil
	case "sqlserver":
		connector, err := mssql.NewConnector(dsn)
		if err != nil {
			return nil, err
		}
		connector.Dialer = c.DialContext
		return sql.OpenDB(connector), nil
	case "oracle":
		connector := go_ora.NewConnector(dsn).(*go_ora.OracleConnector)
		connector.Dialer(c.DialContext)
		return sql.OpenDB(connector), nil
	default:
		return nil, fmt.Errorf("unsupported scoped database driver: %s", driver)
	}
}
