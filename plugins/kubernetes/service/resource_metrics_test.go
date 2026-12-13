package service

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"k8s.io/client-go/rest"
	metrics "k8s.io/metrics/pkg/client/clientset/versioned"
)

func TestUserMetricsNeverReusesObserverCredentialsAfterRevocation(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	s := NewClusterService(db)
	cached, _ := metrics.NewForConfig(&rest.Config{Host: "http://observer.invalid"})
	s.metricsCache[20] = cached
	mock.ExpectQuery("SELECT count.*FROM `sys_user`").WithArgs(uint(7)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	client, err := s.GetMetricsClientsetForUser(context.Background(), 20, 7)
	if client != nil || !errors.Is(err, ErrClusterAccessDenied) {
		t.Fatal("revoked user received metrics credentials")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
