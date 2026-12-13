package model

import (
	"testing"

	"gorm.io/gorm"
)

type gormBeforeSaveHook interface {
	BeforeSave(*gorm.DB) error
}

var (
	_ gormBeforeSaveHook = (*LoggingQueryRecord)(nil)
	_ gormBeforeSaveHook = (*LoggingTailSession)(nil)
)

func TestLoggingQueryRecordBeforeSaveAppliesStorageDefaults(t *testing.T) {
	record := &LoggingQueryRecord{}
	if err := record.BeforeSave(nil); err != nil {
		t.Fatal(err)
	}
	if record.AddonKey != "logging" || record.RequestJSON != "{}" || record.WarningsJSON != "[]" {
		t.Fatalf("unexpected defaults: %#v", record)
	}
}

func TestLoggingTailSessionBeforeSaveAppliesStorageDefaults(t *testing.T) {
	session := &LoggingTailSession{}
	if err := session.BeforeSave(nil); err != nil {
		t.Fatal(err)
	}
	if session.RequestJSON != "{}" || session.Status != "active" {
		t.Fatalf("unexpected defaults: %#v", session)
	}
}
