// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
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
	"time"

	"gorm.io/gorm"
)

const (
	// AliyunBillOSSFormatV2ConsumeDetail is the current Alibaba Cloud
	// consume-detail bill. Its structured column names use slash-separated
	// groups such as ResourceDetails/ResourceId.
	AliyunBillOSSFormatV2ConsumeDetail = "v2_consume_detail"
	// AliyunBillOSSFormatLegacyInstanceDetail is the legacy
	// InstanceDetailForBillingPeriod CSV layout.
	AliyunBillOSSFormatLegacyInstanceDetail = "legacy_instance_detail"

	AliyunBillOSSImportStatusRunning = "running"
	AliyunBillOSSImportStatusSuccess = "success"
	AliyunBillOSSImportStatusFailed  = "failed"
	AliyunBillOSSImportStatusSkipped = "skipped"
)

// AliyunBillOSSSource is a read-only source configuration for bill-detail
// files delivered by Alibaba Cloud to OSS. The source deliberately reuses an
// existing cloud account only to read its already-configured bucket; it never
// stores a second access key or secret.
//
// ReaderCloudAccountID may point to a central billing account, while
// TargetCloudAccountID is the account whose normalized resource snapshot may
// be enriched. ExpectedAccountUID is required so a line belonging to another
// account in a shared bill file cannot be associated accidentally.
type AliyunBillOSSSource struct {
	gorm.Model
	Name                 string `gorm:"column:name;type:varchar(100);not null" json:"name"`
	ReaderCloudAccountID uint   `gorm:"column:reader_cloud_account_id;not null;index:idx_aliyun_bill_oss_source_reader" json:"readerCloudAccountId"`
	TargetCloudAccountID uint   `gorm:"column:target_cloud_account_id;not null;index:idx_aliyun_bill_oss_source_target" json:"targetCloudAccountId"`
	ExpectedAccountUID   string `gorm:"column:expected_account_uid;type:varchar(64);not null" json:"expectedAccountUid"`
	Bucket               string `gorm:"column:bucket;type:varchar(255);not null" json:"bucket"`
	Endpoint             string `gorm:"column:endpoint;type:varchar(255);not null" json:"endpoint"`
	PathPrefix           string `gorm:"column:path_prefix;type:varchar(1024)" json:"pathPrefix"`
	FileFormat           string `gorm:"column:file_format;type:varchar(64);not null" json:"fileFormat"`
	Enabled              bool   `gorm:"column:enabled;not null;default:true;index" json:"enabled"`

	LastScannedAt  *time.Time `gorm:"column:last_scanned_at" json:"lastScannedAt,omitempty"`
	LastImportedAt *time.Time `gorm:"column:last_imported_at" json:"lastImportedAt,omitempty"`
	LastError      string     `gorm:"column:last_error;type:varchar(1000)" json:"lastError,omitempty"`

	// Filled only for read APIs; no account credentials are exposed.
	ReaderAccountName string `gorm:"-" json:"readerAccountName,omitempty"`
	TargetAccountName string `gorm:"-" json:"targetAccountName,omitempty"`
}

func (AliyunBillOSSSource) TableName() string {
	return "aliyun_bill_oss_sources"
}

// AliyunBillOSSImport is an audit row for one explicit file-import attempt.
// ContentKey identifies a specific object version/content; ImportKey identifies
// this attempt. Failed, skipped, or partially unmatched attempts may be rerun
// after a refreshed summary snapshot without overwriting their prior audit row.
// The contents remain in the isolated detail-stage table.
type AliyunBillOSSImport struct {
	gorm.Model
	SourceID            uint       `gorm:"column:source_id;not null;index:idx_aliyun_bill_oss_import_source_month" json:"sourceId"`
	CloudAccountID      uint       `gorm:"column:cloud_account_id;not null;index:idx_aliyun_bill_oss_import_account_month" json:"cloudAccountId"`
	BillingMonth        string     `gorm:"column:billing_month;type:char(7);not null;index:idx_aliyun_bill_oss_import_source_month;index:idx_aliyun_bill_oss_import_account_month" json:"billingMonth"`
	ContentKey          string     `gorm:"column:content_key;type:char(64);not null;index:idx_aliyun_bill_oss_import_content_key" json:"-"`
	ImportKey           string     `gorm:"column:import_key;type:char(64);not null;uniqueIndex:uk_aliyun_bill_oss_import_key" json:"-"`
	ObjectKey           string     `gorm:"column:object_key;type:varchar(1024);not null" json:"objectKey"`
	ObjectETag          string     `gorm:"column:object_etag;type:varchar(255)" json:"objectEtag,omitempty"`
	ObjectVersionID     string     `gorm:"column:object_version_id;type:varchar(255)" json:"objectVersionId,omitempty"`
	ContentSHA256       string     `gorm:"column:content_sha256;type:char(64)" json:"contentSha256,omitempty"`
	FileFormat          string     `gorm:"column:file_format;type:varchar(64);not null" json:"fileFormat"`
	Status              string     `gorm:"column:status;type:varchar(32);not null;index" json:"status"`
	StartedAt           time.Time  `gorm:"column:started_at;not null" json:"startedAt"`
	FinishedAt          *time.Time `gorm:"column:finished_at" json:"finishedAt,omitempty"`
	FileCount           int        `gorm:"column:file_count;not null;default:0" json:"fileCount"`
	LineCount           int        `gorm:"column:line_count;not null;default:0" json:"lineCount"`
	ParsedCount         int        `gorm:"column:parsed_count;not null;default:0" json:"parsedCount"`
	StagedCount         int        `gorm:"column:staged_count;not null;default:0" json:"stagedCount"`
	ValidatedCount      int        `gorm:"column:validated_count;not null;default:0" json:"validatedCount"`
	RejectedCount       int        `gorm:"column:rejected_count;not null;default:0" json:"rejectedCount"`
	MatchedCount        int        `gorm:"column:matched_count;not null;default:0" json:"matchedCount"`
	AppliedCount        int        `gorm:"column:applied_count;not null;default:0" json:"appliedCount"`
	AlreadyPresentCount int        `gorm:"column:already_present_count;not null;default:0" json:"alreadyPresentCount"`
	UnmatchedCount      int        `gorm:"column:unmatched_count;not null;default:0" json:"unmatchedCount"`
	AmbiguousCount      int        `gorm:"column:ambiguous_count;not null;default:0" json:"ambiguousCount"`
	ErrorMessage        string     `gorm:"column:error_message;type:varchar(1000)" json:"errorMessage,omitempty"`
}

func (AliyunBillOSSImport) TableName() string {
	return "aliyun_bill_oss_imports"
}

type AliyunBillOSSSourceRequest struct {
	Name                 string `json:"name"`
	ReaderCloudAccountID uint   `json:"readerCloudAccountId"`
	TargetCloudAccountID uint   `json:"targetCloudAccountId"`
	ExpectedAccountUID   string `json:"expectedAccountUid"`
	Bucket               string `json:"bucket"`
	Endpoint             string `json:"endpoint"`
	PathPrefix           string `json:"pathPrefix"`
	FileFormat           string `json:"fileFormat"`
	Enabled              *bool  `json:"enabled"`
}

type AliyunBillOSSImportRequest struct {
	SourceID     uint     `json:"sourceId"`
	BillingMonth string   `json:"billingMonth"`
	ObjectKeys   []string `json:"objectKeys"`
}

// AliyunBillOSSObject is a safe, non-secret candidate returned by a bounded
// prefix scan. It is intentionally not a general OSS browser.
type AliyunBillOSSObject struct {
	Key          string    `json:"key"`
	ETag         string    `json:"etag,omitempty"`
	VersionID    string    `json:"versionId,omitempty"`
	Size         int64     `json:"size"`
	LastModified time.Time `json:"lastModified"`
}

type AliyunBillOSSImportResult struct {
	Imports      []*AliyunBillOSSImport `json:"imports"`
	SuccessCount int                    `json:"successCount"`
	FailedCount  int                    `json:"failedCount"`
	SkippedCount int                    `json:"skippedCount"`
}

type AliyunBillOSSImportQuery struct {
	SourceID     uint
	BillingMonth string
	Page         int
	PageSize     int
}

// AliyunBillOSSReader stays behind a narrow interface so parsing and matching
// can be tested without any external OSS request. Implementations are read
// only and must restrict all calls to the configured bucket/prefix.
type AliyunBillOSSReader interface {
	List(ctx context.Context, account *CloudAccount, source *AliyunBillOSSSource, billingMonth string) ([]AliyunBillOSSObject, error)
	Read(ctx context.Context, account *CloudAccount, source *AliyunBillOSSSource, object AliyunBillOSSObject) ([]byte, error)
}
