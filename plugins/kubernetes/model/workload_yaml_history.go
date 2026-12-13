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

import "time"

// WorkloadYAMLHistory records YAML changes for Kubernetes workloads.
type WorkloadYAMLHistory struct {
	ID                    uint64    `gorm:"primaryKey" json:"id"`
	ClusterID             uint64    `gorm:"not null;index:idx_k8s_workload_yaml_resource,priority:1" json:"clusterId"`
	Namespace             string    `gorm:"size:255;not null;index:idx_k8s_workload_yaml_resource,priority:2" json:"namespace"`
	ResourceType          string    `gorm:"size:64;not null;index:idx_k8s_workload_yaml_resource,priority:3" json:"resourceType"`
	ResourceName          string    `gorm:"size:255;not null;index:idx_k8s_workload_yaml_resource,priority:4" json:"resourceName"`
	Operation             string    `gorm:"size:32;not null;index" json:"operation"`
	OperatorID            uint64    `gorm:"index" json:"operatorId"`
	OperatorName          string    `gorm:"size:100" json:"operatorName"`
	BeforeYAML            string    `gorm:"type:longtext" json:"beforeYaml,omitempty"`
	AfterYAML             string    `gorm:"type:longtext" json:"afterYaml,omitempty"`
	DiffSummary           string    `gorm:"type:text" json:"diffSummary"`
	ResourceVersionBefore string    `gorm:"size:100" json:"resourceVersionBefore"`
	ResourceVersionAfter  string    `gorm:"size:100" json:"resourceVersionAfter"`
	Success               bool      `gorm:"not null;default:1;index" json:"success"`
	ErrorMessage          string    `gorm:"type:text" json:"errorMessage"`
	ClientIP              string    `gorm:"size:64" json:"clientIp"`
	UserAgent             string    `gorm:"size:500" json:"userAgent"`
	CreatedAt             time.Time `gorm:"type:datetime" json:"createdAt"`
	UpdatedAt             time.Time `gorm:"type:datetime" json:"updatedAt"`
}

// TableName 指定表名
func (WorkloadYAMLHistory) TableName() string {
	return "k8s_workload_yaml_histories"
}
