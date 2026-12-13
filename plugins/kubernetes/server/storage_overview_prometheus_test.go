package server

import (
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func TestStoragePVCMetricCollectionStatus(t *testing.T) {
	capacity := int64(100)
	tests := []struct {
		name        string
		targetCount int
		usage       map[string]service.StorageRuntimeUsage
		want        string
	}{
		{
			name:        "all targets complete",
			targetCount: 2,
			usage: map[string]service.StorageRuntimeUsage{
				"prod/a": {Status: "collected"},
				"prod/b": {Status: "collected"},
			},
			want: "collected",
		},
		{
			name:        "all targets have capacity only",
			targetCount: 2,
			usage: map[string]service.StorageRuntimeUsage{
				"prod/a": {Status: "partial", CapacityBytes: &capacity},
				"prod/b": {Status: "partial", CapacityBytes: &capacity},
			},
			want: "partial",
		},
		{
			name:        "one target missing",
			targetCount: 2,
			usage: map[string]service.StorageRuntimeUsage{
				"prod/a": {Status: "collected"},
			},
			want: "partial",
		},
		{
			name:        "all targets missing",
			targetCount: 2,
			usage:       map[string]service.StorageRuntimeUsage{},
			want:        "not_collected",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := storagePVCMetricCollectionStatus(tt.targetCount, tt.usage); got != tt.want {
				t.Fatalf("storagePVCMetricCollectionStatus() = %q, want %q", got, tt.want)
			}
		})
	}
}
