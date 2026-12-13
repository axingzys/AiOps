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

package asset

import (
	"time"

	"gorm.io/gorm"
)

// AmapServiceUsageSnapshot is a point-in-time, non-financial view of a
// product's quota consumption. It intentionally does not reuse CloudBillRecord:
// a service call can consume quota before it appears in a settled bill, and a
// quota value must never be added to a CNY cost aggregate.
//
// ServiceKey is a one-way digest of the provider product/rule identity. This
// keeps daily collection idempotent without persisting any Key value or raw
// console response.
type AmapServiceUsageSnapshot struct {
	gorm.Model
	AmapBillingSourceID uint      `gorm:"column:amap_billing_source_id;not null;uniqueIndex:uk_amap_service_usage_source_key_day;index:idx_amap_service_usage_source_observed" json:"amapBillingSourceId"`
	ServiceKey          string    `gorm:"column:service_key;type:char(64);not null;uniqueIndex:uk_amap_service_usage_source_key_day" json:"-"`
	ObservedDate        string    `gorm:"column:observed_date;type:char(10);not null;uniqueIndex:uk_amap_service_usage_source_key_day" json:"observedDate"`
	ObservedAt          time.Time `gorm:"column:observed_at;not null;index:idx_amap_service_usage_source_observed" json:"observedAt"`

	ServiceName       string  `gorm:"column:service_name;type:varchar(255);not null;index" json:"serviceName"`
	ProductCode       string  `gorm:"column:product_code;type:varchar(255)" json:"productCode,omitempty"`
	UsedQuantity      float64 `gorm:"column:used_quantity;type:decimal(24,8);not null;default:0" json:"usedQuantity"`
	TotalQuantity     float64 `gorm:"column:total_quantity;type:decimal(24,8);not null;default:0" json:"totalQuantity"`
	RemainingQuantity float64 `gorm:"column:remaining_quantity;type:decimal(24,8);not null;default:0" json:"remainingQuantity"`
	UsagePercent      float64 `gorm:"column:usage_percent;type:decimal(10,4);not null;default:0" json:"usagePercent"`
	UsageUnit         string  `gorm:"column:usage_unit;type:varchar(64)" json:"usageUnit,omitempty"`

	PurchaseChannel string     `gorm:"column:purchase_channel;type:varchar(255)" json:"purchaseChannel,omitempty"`
	AvailableAPIs   string     `gorm:"column:available_apis;type:varchar(1000)" json:"availableApis,omitempty"`
	BillingPeriod   string     `gorm:"column:billing_period;type:varchar(255)" json:"billingPeriod,omitempty"`
	ExpiresAt       *time.Time `gorm:"column:expires_at" json:"expiresAt,omitempty"`

	DataQualityStatus  string `gorm:"column:data_quality_status;type:varchar(32);not null;default:'collected'" json:"dataQualityStatus"`
	DataQualityMessage string `gorm:"column:data_quality_message;type:varchar(500)" json:"dataQualityMessage,omitempty"`

	// SourceEndpoint is a fixed endpoint label, not a URL or response value.
	// It lets the UI explain where the normalized quota came from without
	// recording a private console request payload.
	SourceEndpoint string `gorm:"column:source_endpoint;type:varchar(100)" json:"sourceEndpoint,omitempty"`

	// Populated only for read APIs.
	SourceName string `gorm:"-" json:"sourceName,omitempty"`
}

func (AmapServiceUsageSnapshot) TableName() string {
	return "amap_service_usage_snapshots"
}

type AmapServiceUsageQuery struct {
	AmapBillingSourceID uint
}

type AmapServiceUsageSyncResult struct {
	SourceID      uint   `json:"sourceId"`
	SourceName    string `json:"sourceName"`
	SnapshotCount int    `json:"snapshotCount"`
	ObservedAt    string `json:"observedAt,omitempty"`
	Summary       string `json:"summary"`
}
