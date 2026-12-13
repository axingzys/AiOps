// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package model

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ClusterAddon saves the current add-on configuration and last known status for a Kubernetes cluster.
type ClusterAddon struct {
	ID                    uint64     `gorm:"primaryKey" json:"id"`
	ClusterID             uint64     `gorm:"not null;uniqueIndex:uk_k8s_cluster_addon;index;comment:集群ID" json:"clusterId"`
	AddonKey              string     `gorm:"type:varchar(80);not null;uniqueIndex:uk_k8s_cluster_addon;comment:套件Key" json:"addonKey"`
	DisplayName           string     `gorm:"type:varchar(100);not null;comment:套件名称" json:"displayName"`
	Mode                  string     `gorm:"type:varchar(40);not null;default:'';comment:接入模式 realtime/external/managed" json:"mode"`
	Status                string     `gorm:"type:varchar(40);not null;default:Unknown;index;comment:套件状态" json:"status"`
	Namespace             *string    `gorm:"type:varchar(100);comment:安装命名空间" json:"namespace,omitempty"`
	Version               *string    `gorm:"type:varchar(80);comment:套件版本" json:"version,omitempty"`
	AddonVersion          *string    `gorm:"type:varchar(80);comment:套件模板版本" json:"addonVersion,omitempty"`
	ManifestRevision      *string    `gorm:"type:varchar(120);comment:清单版本或生成版本" json:"manifestRevision,omitempty"`
	ComponentVersionsJSON string     `gorm:"column:component_versions_json;type:json;comment:组件版本" json:"-"`
	ConfigJSON            string     `gorm:"column:config_json;type:json;comment:非敏感套件配置" json:"-"`
	SecretRef             *string    `gorm:"type:varchar(160);index;comment:敏感凭据引用" json:"secretRef,omitempty"`
	SummaryJSON           string     `gorm:"column:summary_json;type:json;comment:最近探测摘要" json:"-"`
	AppliedResourcesJSON  string     `gorm:"column:applied_resources_json;type:json;comment:OpsHub已应用资源摘要" json:"-"`
	LastAppliedHash       *string    `gorm:"type:varchar(128);comment:最近一次应用清单hash" json:"lastAppliedHash,omitempty"`
	FieldManager          string     `gorm:"type:varchar(80);default:opshub-addon-controller;comment:Server-Side Apply field manager" json:"fieldManager"`
	LastDetectedAt        *time.Time `gorm:"comment:最近探测时间" json:"lastDetectedAt,omitempty"`
	InstalledBy           uint64     `gorm:"not null;default:0;comment:安装人" json:"installedBy"`
	CreatedAt             time.Time  `gorm:"type:datetime(3);not null" json:"createdAt"`
	UpdatedAt             time.Time  `gorm:"type:datetime(3);not null" json:"updatedAt"`
	DeletedAt             *time.Time `gorm:"type:datetime(3);index" json:"deletedAt,omitempty"`
}

func (ClusterAddon) TableName() string {
	return "k8s_cluster_addons"
}

func (a *ClusterAddon) BeforeSave(tx *gorm.DB) error {
	if err := normalizeJSONColumn(&a.ComponentVersionsJSON, "component_versions_json", "{}"); err != nil {
		return err
	}
	if err := normalizeJSONColumn(&a.ConfigJSON, "config_json", "{}"); err != nil {
		return err
	}
	if err := normalizeJSONColumn(&a.SummaryJSON, "summary_json", "{}"); err != nil {
		return err
	}
	if err := normalizeJSONColumn(&a.AppliedResourcesJSON, "applied_resources_json", "[]"); err != nil {
		return err
	}
	return nil
}

// ClusterAddonTask records async add-on operations and idempotency keys.
type ClusterAddonTask struct {
	ID              uint64     `gorm:"primaryKey" json:"id"`
	TaskID          string     `gorm:"type:varchar(120);not null;uniqueIndex:uk_k8s_cluster_addon_tasks_task_id;comment:任务ID" json:"taskId"`
	ClusterID       uint64     `gorm:"not null;index:idx_k8s_cluster_addon_tasks_cluster;index:uk_k8s_addon_tasks_idempotency,unique;comment:集群ID" json:"clusterId"`
	AddonKey        string     `gorm:"type:varchar(80);not null;index:idx_k8s_cluster_addon_tasks_addon;index:uk_k8s_addon_tasks_idempotency,unique;comment:套件Key" json:"addonKey"`
	Action          string     `gorm:"type:varchar(40);not null;comment:任务动作" json:"action"`
	RequestID       *string    `gorm:"type:varchar(120);index;comment:请求ID" json:"requestId,omitempty"`
	IdempotencyKey  *string    `gorm:"type:varchar(120);index;index:uk_k8s_addon_tasks_idempotency,unique;comment:幂等键" json:"idempotencyKey,omitempty"`
	Status          string     `gorm:"type:varchar(40);not null;default:Pending;index;comment:任务状态" json:"status"`
	Percent         int        `gorm:"type:int;not null;default:0;comment:进度" json:"percent"`
	CurrentStep     *string    `gorm:"type:varchar(80);comment:当前步骤" json:"currentStep,omitempty"`
	StepsJSON       string     `gorm:"column:steps_json;type:json;comment:步骤详情" json:"-"`
	LogsSummaryJSON string     `gorm:"column:logs_summary_json;type:json;comment:最近日志摘要" json:"-"`
	FullLogRef      *string    `gorm:"type:varchar(200);comment:完整日志引用" json:"fullLogRef,omitempty"`
	ErrorMessage    *string    `gorm:"type:text;comment:错误信息" json:"errorMessage,omitempty"`
	OperatorID      uint64     `gorm:"not null;default:0;comment:操作人ID" json:"operatorId"`
	OperatorName    *string    `gorm:"type:varchar(100);comment:操作人" json:"operatorName,omitempty"`
	StartedAt       *time.Time `gorm:"type:datetime(3);comment:开始时间" json:"startedAt,omitempty"`
	FinishedAt      *time.Time `gorm:"type:datetime(3);comment:结束时间" json:"finishedAt,omitempty"`
	CreatedAt       time.Time  `gorm:"type:datetime(3);not null" json:"createdAt"`
	UpdatedAt       time.Time  `gorm:"type:datetime(3);not null" json:"updatedAt"`
	DeletedAt       *time.Time `gorm:"type:datetime(3);index" json:"deletedAt,omitempty"`
}

func (ClusterAddonTask) TableName() string {
	return "k8s_cluster_addon_tasks"
}

func (t *ClusterAddonTask) BeforeSave(tx *gorm.DB) error {
	if err := normalizeJSONColumn(&t.StepsJSON, "steps_json", "[]"); err != nil {
		return err
	}
	if err := normalizeJSONColumn(&t.LogsSummaryJSON, "logs_summary_json", "[]"); err != nil {
		return err
	}
	return nil
}

func normalizeJSONColumn(value *string, column string, fallback string) error {
	if strings.TrimSpace(*value) == "" {
		*value = fallback
		return nil
	}
	if !json.Valid([]byte(*value)) {
		return fmt.Errorf("%s contains invalid JSON", column)
	}
	return nil
}
