package asset

import (
	"context"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
)

type hostMachineIdentityRepo struct {
	db *gorm.DB
}

func NewHostMachineIdentityRepo(db *gorm.DB) assetbiz.HostMachineIdentityRepo {
	return &hostMachineIdentityRepo{db: db}
}

func (r *hostMachineIdentityRepo) CreateEvent(ctx context.Context, event *assetbiz.HostMachineIdentityEvent) error {
	if event == nil {
		return nil
	}
	// Agent heartbeats and scheduled platform syncs can report identical facts
	// every minute. Fold an unchanged system observation into the latest row for
	// six hours, while always retaining user-triggered decisions separately.
	if event.OperatorID == 0 {
		var latest assetbiz.HostMachineIdentityEvent
		err := r.db.WithContext(ctx).
			Where("host_id = ? AND source = ?", event.HostID, event.Source).
			Order("observed_at DESC, id DESC").
			First(&latest).Error
		elapsed := event.ObservedAt.Sub(latest.ObservedAt)
		if err == nil && latest.MachineType == event.MachineType &&
			latest.Confidence == event.Confidence &&
			latest.VirtualizationVendor == event.VirtualizationVendor &&
			latest.EvidenceJSON == event.EvidenceJSON &&
			latest.Applied == event.Applied && latest.Conflict == event.Conflict &&
			latest.DecisionReason == event.DecisionReason && elapsed >= 0 && elapsed < 6*time.Hour {
			return r.db.WithContext(ctx).Model(&latest).Updates(map[string]any{
				"observed_at": event.ObservedAt,
				"updated_at":  time.Now(),
			}).Error
		}
		if err != nil && err != gorm.ErrRecordNotFound {
			return err
		}
	}
	return r.db.WithContext(ctx).Create(event).Error
}

func (r *hostMachineIdentityRepo) ListEvents(ctx context.Context, hostID uint, limit int) ([]*assetbiz.HostMachineIdentityEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	items := make([]*assetbiz.HostMachineIdentityEvent, 0, limit)
	if err := r.db.WithContext(ctx).
		Where("host_id = ?", hostID).
		Order("observed_at DESC, id DESC").
		Limit(limit).
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}
