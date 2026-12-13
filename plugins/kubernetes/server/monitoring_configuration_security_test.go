package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestMonitoringConfigurationSummaryDoesNotExposeManagementFields(t *testing.T) {
	db, mock, closeDB := capabilityAccessMockDatabase(t)
	defer closeDB()
	h := NewAddonHandler(nil, db)
	h.checkWorkbenchAccess = func(context.Context, uint, uint) error { return errors.New("namespace-only access") }
	mock.ExpectQuery("SELECT .* FROM `k8s_cluster_addons`").WillReturnRows(sqlmock.NewRows([]string{"id", "cluster_id", "addon_key", "config_json"}).AddRow(1, 20, "prometheus-datasource", `{"prometheus":{"bound":true,"scope":"shared","clusterLabel":"cluster","clusterValue":"private-cluster","accessMode":"direct_external","externalUrl":"https://private.example/prometheus","logicalUrl":"https://private.example/prometheus","hostHeader":"private.example"}}`))
	summary := h.monitoringConfigurationSummary(context.Background(), 20, 77, "pod")
	if summary["configured"] != true || summary["scopeStatus"] != "ready" || summary["grafanaSupported"] != false {
		t.Fatalf("unexpected resource-level summary: %#v", summary)
	}
	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"private", "Url", "URL", "hostHeader", "clusterLabel", "clusterValue", "accessMode", "binding"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("summary exposed management data %q: %s", forbidden, encoded)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
