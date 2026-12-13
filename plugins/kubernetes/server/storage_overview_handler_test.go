package server

import (
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func TestStorageOverviewSummaryPayloadOmitsHeavyFields(t *testing.T) {
	payload := storageOverviewSummaryPayload(&service.StorageOverviewResponse{
		Summary: service.StorageSummary{PVCCount: 3},
		Groups:  []service.StorageClassGroup{{StorageClassName: "fast"}},
		Preview: service.StorageOverviewPreview{
			PersistentVolumeClaims: service.StoragePVCListPage{
				Items: []service.StorageVolumeCardItem{{Namespace: "default", PVCName: "data"}},
			},
		},
		TopRiskItems: []service.StorageVolumeCardItem{{Namespace: "default", PVCName: "data"}},
	})

	for _, key := range []string{"preview", "groups", "storageClassGroups", "topRiskItems", "page", "pageSize", "total"} {
		if _, ok := payload[key]; ok {
			t.Fatalf("summary payload should omit %s", key)
		}
	}
	if _, ok := payload["summary"]; !ok {
		t.Fatal("summary payload should include summary")
	}
}
