// storage-maintenance is an operator-only, preview-first history cleanup tool.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/logpolicy"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func run() error {
	preview := flag.String("preview", "", "write a read-only plan to this new file")
	latestChecks := flag.Bool("application-checks-latest-only", false, "preview only application checks, retaining one latest snapshot per rule")
	genericSecurity := flag.Bool("security-generic", false, "preview only obsolete broad Nginx security classifications")
	replicaIntervals := flag.Bool("replica-intervals", false, "preview only repeated automatic replication fault intervals")
	nginxHistory := flag.String("nginx-history", "", "preview one Nginx history category: nginx_config_false_positive, nginx_config_correction, nginx_machine_success")
	planFile := flag.String("plan", "", "read the previously reviewed plan")
	kind := flag.String("apply-kind", "", "explicitly execute just this previewed category")
	digest := flag.String("approve-sha256", "", "exact SHA256 printed with the reviewed plan")
	batch := flag.Int("batch-size", 2000, "rows per transaction, 100–5000")
	batches := flag.Int("max-batches", 500, "maximum transactions, 1–10000")
	pause := flag.Duration("pause", 100*time.Millisecond, "pause between transactions")
	timeout := flag.Duration("timeout", 30*time.Minute, "total execution deadline")
	flag.Parse()
	if (*preview == "") == (*planFile == "") || (*preview != "" && (*kind != "" || *digest != "")) || (*planFile != "" && (*kind == "" || *digest == "")) {
		return fmt.Errorf("use --preview FILE, or --plan FILE --apply-kind KIND --approve-sha256 SHA")
	}
	if *latestChecks && *preview == "" {
		return fmt.Errorf("--application-checks-latest-only is a preview option; execution reads the frozen plan")
	}
	if *genericSecurity && (*preview == "" || *latestChecks) {
		return fmt.Errorf("--security-generic requires its own preview")
	}
	if *replicaIntervals && (*preview == "" || *latestChecks || *genericSecurity) {
		return fmt.Errorf("--replica-intervals requires its own preview")
	}
	if *nginxHistory != "" && (*preview == "" || *latestChecks || *genericSecurity || *replicaIntervals) {
		return fmt.Errorf("--nginx-history requires its own preview")
	}
	dsn := os.Getenv("OPSHUB_MAINTENANCE_DSN")
	if dsn == "" {
		return fmt.Errorf("OPSHUB_MAINTENANCE_DSN required (never pass credentials as arguments)")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return fmt.Errorf("maintenance database connection failed")
	}
	sqldb, err := db.DB()
	if err != nil {
		return err
	}
	defer sqldb.Close()
	// One dedicated work connection and one reserved for cancellation receipts.
	sqldb.SetMaxOpenConns(2)
	sqldb.SetMaxIdleConns(2)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx, deadline := context.WithTimeout(ctx, *timeout)
	defer deadline()
	return db.WithContext(ctx).Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{NewDB: true})
		for _, sql := range []string{"SET SESSION lock_wait_timeout=3", "SET SESSION innodb_lock_wait_timeout=3", "SET SESSION MAX_EXECUTION_TIME=60000"} {
			if err := conn.Exec(sql).Error; err != nil {
				return err
			}
		}
		// Serialize operator tools without taking a table lock or changing gates.
		var locked int
		if err := conn.Raw("SELECT GET_LOCK('opshub_storage_maintenance',0)").Scan(&locked).Error; err != nil {
			return err
		}
		if locked != 1 {
			return fmt.Errorf("another maintenance process is active")
		}
		defer conn.Exec("SELECT RELEASE_LOCK('opshub_storage_maintenance')")
		if *preview != "" {
			var p *logpolicy.MaintenancePlan
			var err error
			if *latestChecks {
				p, err = logpolicy.PreviewLatestApplicationCheckMaintenance(conn, time.Now())
			} else if *genericSecurity {
				p, err = logpolicy.PreviewGenericSecurityMaintenance(conn, time.Now())
			} else if *replicaIntervals {
				p, err = logpolicy.PreviewReplicationIntervalMaintenance(conn, time.Now())
			} else if *nginxHistory != "" {
				p, err = logpolicy.PreviewNginxHistoryMaintenance(conn, time.Now(), *nginxHistory)
			} else {
				p, err = logpolicy.PreviewMaintenance(conn, time.Now())
			}
			if err != nil {
				return err
			}
			b, err := json.MarshalIndent(p, "", "  ")
			if err != nil {
				return err
			}
			f, err := os.OpenFile(*preview, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			_, err = f.Write(append(b, '\n'))
			closeErr := f.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
			return json.NewEncoder(os.Stdout).Encode(map[string]any{"dryRun": true, "plan": p, "sha256": p.Digest()})
		}
		b, err := os.ReadFile(*planFile)
		if err != nil {
			return err
		}
		var p logpolicy.MaintenancePlan
		if err = json.Unmarshal(b, &p); err != nil {
			return err
		}
		r, err := logpolicy.RunMaintenance(conn, db, p, *kind, *digest, *batch, *batches, *pause)
		if e := json.NewEncoder(os.Stdout).Encode(r); e != nil && err == nil {
			err = e
		}
		return err
	})
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
