package service

import (
	"context"
	"encoding/json"
	"errors"

	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

// AlertDispatchSnapshot is a private transport snapshot. The encoded payload
// includes configuration/targets and must never be exposed by an API or logger.
type AlertDispatchSnapshot struct {
	ChannelID   uint
	ChannelName string
	ChannelType string
	Payload     string
}
type alertDispatchSnapshotPayload struct {
	Channel   model.AlertChannel        `json:"channel"`
	Receivers []model.AlertReceiver     `json:"receivers"`
	Relations []ReceiverChannelRelation `json:"relations"`
}

func (d *AlertDispatcher) Snapshot(channelIDs ...uint) ([]AlertDispatchSnapshot, error) {
	return d.snapshotChannels(false, channelIDs)
}

// SnapshotWithEncryptedConfig protects channel configuration when a consumer
// persists the snapshot itself as JSON, as host inspection does.
func (d *AlertDispatcher) SnapshotWithEncryptedConfig(channelIDs ...uint) ([]AlertDispatchSnapshot, error) {
	return d.snapshotChannels(true, channelIDs)
}

func (d *AlertDispatcher) snapshotChannels(encryptConfig bool, channelIDs []uint) ([]AlertDispatchSnapshot, error) {
	channels, err := d.loadEnabledChannels(channelIDs)
	if err != nil {
		return nil, err
	}
	receivers, relations, err := d.loadReceiversAndRelations(channels)
	if err != nil {
		return nil, err
	}
	result := make([]AlertDispatchSnapshot, 0, len(channels))
	for _, channel := range channels {
		config, err := d.readChannelConfig(channel)
		if err != nil {
			return nil, err
		}
		if encryptConfig {
			config, err = assetdata.EncryptCompatibleResourceSecret(context.Background(), d.db, assetdata.AlertChannelConfigScope, channel.ID, config)
			if err != nil {
				return nil, errors.New("通知通道快照配置加密失败")
			}
		}
		// Availability already seals its entire queued payload. Keeping its
		// internal format here lets the previous version read it on rollback.
		channel.Config = config
		selected := []ReceiverChannelRelation{}
		for _, relation := range relations {
			if relation.ChannelID == channel.ID {
				selected = append(selected, relation)
			}
		}
		// Only email dispatch uses the global receiver preferences; robot channels
		// retain their selected relation targets without unrelated receiver data.
		var emailReceivers []model.AlertReceiver
		if channel.ChannelType == "email" {
			for _, receiver := range receivers {
				if receiver.EnableEmail {
					emailReceivers = append(emailReceivers, receiver)
				}
			}
		}
		raw, err := json.Marshal(alertDispatchSnapshotPayload{Channel: channel, Receivers: emailReceivers, Relations: selected})
		if err != nil {
			return nil, err
		}
		result = append(result, AlertDispatchSnapshot{ChannelID: channel.ID, ChannelName: channel.Name, ChannelType: channel.ChannelType, Payload: string(raw)})
	}
	return result, nil
}
func (d *AlertDispatcher) DispatchSnapshot(message AlertMessage, raw, idempotencyKey string) (string, error) {
	var snapshot alertDispatchSnapshotPayload
	if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
		return "", errors.New("通知快照无法读取")
	}
	if snapshot.Channel.ID == 0 {
		return "", errors.New("通知通道快照无效")
	}
	message.IdempotencyKey = idempotencyKey
	return d.dispatchLoaded(message, []model.AlertChannel{snapshot.Channel}, snapshot.Receivers, snapshot.Relations)
}
