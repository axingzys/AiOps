package asset

import (
	"context"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	monitorservice "github.com/ydcloud-dy/opshub/plugins/monitor/service"
)

func (d *hostInspectionScheduleAlertDispatcher) SnapshotChannels(channelIDs ...uint) ([]assetbiz.HostInspectionDeliveryChannel, error) {
	snapshots, err := monitorservice.NewAlertDispatcher(d.db).SnapshotWithEncryptedConfig(channelIDs...)
	if err != nil {
		return nil, err
	}
	rows := make([]assetbiz.HostInspectionDeliveryChannel, 0, len(snapshots))
	for _, snapshot := range snapshots {
		rows = append(rows, assetbiz.HostInspectionDeliveryChannel{ID: snapshot.ChannelID, Name: snapshot.ChannelName, Type: snapshot.ChannelType, Snapshot: snapshot.Payload})
	}
	return rows, nil
}
func (d *hostInspectionScheduleAlertDispatcher) DispatchSnapshot(message assetbiz.HostInspectionScheduleAlertMessage, snapshot, idempotencyKey string) (string, error) {
	summary, err := monitorservice.NewAlertDispatcher(d.db).DispatchSnapshot(convertHostInspectionScheduleAlertMessage(message), snapshot, idempotencyKey)
	status, errorMessage := "success", ""
	if err != nil {
		status = "failed"
		errorMessage = "通道发送失败，请检查通道连接和接收配置"
	}
	// Transport success is authoritative: log failure cannot trigger a resend.
	_ = d.writeAlertLog(context.Background(), message, summary, status, errorMessage)
	return summary, err
}
