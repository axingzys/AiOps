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
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ResourceYAMLHistory records YAML changes for allowlisted Kubernetes resources.
type ResourceYAMLHistory struct {
	ID                    uint64    `gorm:"primaryKey" json:"id"`
	TargetHash            string    `gorm:"size:64;not null;default:'';index:idx_k8s_resource_yaml_target_hash,priority:1" json:"targetHash"`
	ClusterID             uint64    `gorm:"not null;index:idx_k8s_resource_yaml_uid,priority:1" json:"clusterId"`
	APIGroup              string    `gorm:"size:255;not null;default:''" json:"apiGroup"`
	APIVersion            string    `gorm:"size:255;not null" json:"apiVersion"`
	Version               string    `gorm:"size:64;not null" json:"version"`
	Resource              string    `gorm:"size:255;not null" json:"resource"`
	Kind                  string    `gorm:"size:255;not null" json:"kind"`
	Namespace             string    `gorm:"size:255;not null;default:''" json:"namespace"`
	ResourceName          string    `gorm:"size:255;not null" json:"resourceName"`
	UID                   string    `gorm:"size:100;not null;default:'';index:idx_k8s_resource_yaml_uid,priority:2" json:"uid"`
	Operation             string    `gorm:"size:32;not null;index" json:"operation"`
	OperatorID            uint64    `gorm:"index" json:"operatorId"`
	OperatorName          string    `gorm:"size:100" json:"operatorName"`
	BeforeYAML            string    `gorm:"type:longtext" json:"beforeYaml,omitempty"`
	AfterYAML             string    `gorm:"type:longtext" json:"afterYaml,omitempty"`
	YAMLHashBefore        string    `gorm:"size:64" json:"yamlHashBefore"`
	YAMLHashAfter         string    `gorm:"size:64" json:"yamlHashAfter"`
	DiffSummary           string    `gorm:"type:text" json:"diffSummary"`
	ResourceVersionBefore string    `gorm:"size:100" json:"resourceVersionBefore"`
	ResourceVersionAfter  string    `gorm:"size:100" json:"resourceVersionAfter"`
	Redacted              bool      `gorm:"not null;default:0" json:"redacted"`
	Success               bool      `gorm:"not null;default:1;index" json:"success"`
	ErrorMessage          string    `gorm:"type:text" json:"errorMessage"`
	RequestID             string    `gorm:"size:100" json:"requestId"`
	ClientIP              string    `gorm:"size:64" json:"clientIp"`
	UserAgent             string    `gorm:"size:500" json:"userAgent"`
	CreatedAt             time.Time `gorm:"type:datetime;index:idx_k8s_resource_yaml_target_hash,priority:2;index:idx_k8s_resource_yaml_uid,priority:3" json:"createdAt"`
	UpdatedAt             time.Time `gorm:"type:datetime" json:"updatedAt"`
}

// TableName specifies the table name.
func (ResourceYAMLHistory) TableName() string {
	return "k8s_resource_yaml_histories"
}

// BeforeCreate keeps the short lookup key populated even if a caller forgets to set it.
func (h *ResourceYAMLHistory) BeforeCreate(_ *gorm.DB) error {
	if h.TargetHash == "" {
		h.TargetHash = ResourceYAMLTargetHash(h.ClusterID, h.APIGroup, h.APIVersion, h.Resource, h.Namespace, h.ResourceName)
	}
	return nil
}

// ResourceYAMLTargetHash returns a stable short lookup key for one Kubernetes resource identity.
func ResourceYAMLTargetHash(clusterID uint64, apiGroup, apiVersion, resource, namespace, resourceName string) string {
	parts := []string{
		strconv.FormatUint(clusterID, 10),
		strings.TrimSpace(apiGroup),
		strings.TrimSpace(apiVersion),
		strings.ToLower(strings.TrimSpace(resource)),
		strings.TrimSpace(namespace),
		strings.TrimSpace(resourceName),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])
}
