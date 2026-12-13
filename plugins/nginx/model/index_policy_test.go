package model

import (
	"sync"
	"testing"

	"gorm.io/gorm/schema"
)

func TestFactFingerprintIndexIsSourceScoped(t *testing.T) {
	s, err := schema.Parse(&NginxFactAccessLog{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, index := range s.ParseIndexes() {
		if index.Name == "idx_nginx_fact_access_logs_raw_hash" {
			t.Fatal("AutoMigrate would recreate the retired global fingerprint index")
		}
		if index.Name == "idx_nginx_fact_source_rawhash" {
			found = true
			if len(index.Fields) != 2 || index.Fields[0].DBName != "source_id" || index.Fields[1].DBName != "raw_hash" {
				t.Fatalf("fingerprint lookup lost its source boundary: %+v", index.Fields)
			}
		}
	}
	if !found {
		t.Fatal("fresh installations must get the same source/fingerprint index")
	}
}
