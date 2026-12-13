package service

import (
	"context"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"k8s.io/client-go/kubernetes"
)

type StorageResourceEventPage struct {
	Items                      []StorageEvent `json:"items"`
	Truncated                  bool           `json:"truncated"`
	ObservedAt                 string         `json:"observedAt"`
	IdentityMode               string         `json:"identityMode"`
	RetentionIsCompleteHistory bool           `json:"retentionIsCompleteHistory"`
}

func ReadStorageResourceEventPage(ctx context.Context, k kubernetes.Interface, ref model.ResourceRef, from, to time.Time) (*StorageResourceEventPage, error) {
	if err := ValidateStorageResourceRef(ref); err != nil {
		return nil, err
	}
	if err := VerifyStorageResourceUID(ctx, k, ref); err != nil {
		return nil, err
	}
	events, cut, err := NewStorageOverviewService().storageEventsInventory(ctx, k, ref.Namespace, ref.Kind, ref.Name, ref.UID)
	if err != nil {
		return nil, err
	}
	filtered := []StorageEvent{}
	for _, event := range events {
		at, err := time.Parse(time.RFC3339, event.LastTimestamp)
		if !from.IsZero() && (err != nil || at.Before(from) || at.After(to)) {
			continue
		}
		filtered = append(filtered, event)
	}
	cut = cut || len(filtered) > 50
	filtered = limitStorageEvents(filtered, 50)
	if err := VerifyStorageResourceUID(ctx, k, ref); err != nil {
		return nil, err
	}
	return &StorageResourceEventPage{Items: filtered, Truncated: cut, ObservedAt: time.Now().UTC().Format(time.RFC3339), IdentityMode: "uid"}, nil
}
