// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

package asset

import (
	"context"
	"strings"
	"testing"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestListRecordsHidesTencentZeroPayableRowsInCountAndPageByDefault(t *testing.T) {
	queries := captureCloudBillingQueries(t, func(repo *cloudBillingRepo) error {
		_, _, err := repo.ListRecords(context.Background(), assetbiz.CloudBillQuery{
			BillingMonth: "2026-07",
			Page:         2,
			PageSize:     10,
		})
		return err
	})

	assertTencentZeroPayableFilter(t, queries, true)
	assertCloudBillingSelectCountAtLeast(t, queries, 2)
}

func TestListRecordsIncludesTencentZeroPayableRowsWhenRequested(t *testing.T) {
	queries := captureCloudBillingQueries(t, func(repo *cloudBillingRepo) error {
		_, _, err := repo.ListRecords(context.Background(), assetbiz.CloudBillQuery{
			BillingMonth:       "2026-07",
			IncludeTencentZero: true,
			Page:               1,
			PageSize:           20,
		})
		return err
	})

	assertTencentZeroPayableFilter(t, queries, false)
	assertCloudBillingSelectCountAtLeast(t, queries, 2)
}

func TestOverviewKeepsTencentZeroPayableRows(t *testing.T) {
	queries := captureCloudBillingQueries(t, func(repo *cloudBillingRepo) error {
		return repo.filteredRecords(context.Background(), assetbiz.CloudBillQuery{
			BillingMonth: "2026-07",
		}).Find(&[]assetbiz.CloudBillRecord{}).Error
	})

	assertTencentZeroPayableFilter(t, queries, false)
}

func captureCloudBillingQueries(t *testing.T, run func(*cloudBillingRepo) error) []string {
	t.Helper()

	var queries []string
	db, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "gorm:gorm@tcp(localhost:9910)/gorm?charset=utf8&parseTime=True&loc=Local",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		DryRun:                 true,
		DisableAutomaticPing:   true,
		SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v", err)
	}
	if err := db.Callback().Query().After("gorm:query").Register("test:capture_cloud_billing_query", func(tx *gorm.DB) {
		queries = append(queries, tx.Statement.SQL.String())
	}); err != nil {
		t.Fatalf("register callback error = %v", err)
	}
	if err := run(&cloudBillingRepo{db: db}); err != nil {
		t.Fatalf("billing query error = %v", err)
	}
	if len(queries) == 0 {
		t.Fatal("expected billing query to be captured")
	}
	return queries
}

func assertTencentZeroPayableFilter(t *testing.T, queries []string, want bool) {
	t.Helper()

	const condition = "provider <> ? OR amount <> ?"
	selectCount := 0
	for _, query := range queries {
		if !strings.HasPrefix(strings.TrimSpace(query), "SELECT") {
			continue
		}
		selectCount++
		got := strings.Contains(query, condition)
		if got != want {
			t.Fatalf("query filter = %t, want %t; sql=%q", got, want, query)
		}
	}
	if selectCount == 0 {
		t.Fatalf("expected SELECT query, got %#v", queries)
	}
}

func assertCloudBillingSelectCountAtLeast(t *testing.T, queries []string, want int) {
	t.Helper()

	got := 0
	for _, query := range queries {
		if strings.HasPrefix(strings.TrimSpace(query), "SELECT") {
			got++
		}
	}
	if got < want {
		t.Fatalf("SELECT query count = %d, want at least %d; queries=%#v", got, want, queries)
	}
}
