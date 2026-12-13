package asset

import (
	"encoding/json"
	"errors"
)

type scopedResourceSecretTransform func(uint, string, string) (string, bool, error)

// The legacy inspection queue stores channel snapshots as JSON strings. Keep
// their structure and convert only the secret config, including on rollback.
func transformInspectionChannelConfigs(raw string, transform scopedResourceSecretTransform) (string, bool, error) {
	var snapshot map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
		return "", false, err
	}
	encoded, ok := snapshot["channels"]
	if !ok {
		return raw, false, nil
	}
	var channels []map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &channels); err != nil {
		return "", false, err
	}
	changed := false
	for _, channel := range channels {
		next, converted, err := transformInspectionChannel(channel, transform)
		if err != nil {
			return "", false, err
		}
		if converted {
			channel["snapshot"] = next
			changed = true
		}
	}
	if !changed {
		return raw, false, nil
	}
	encoded, err := json.Marshal(channels)
	if err != nil {
		return "", false, err
	}
	snapshot["channels"] = encoded
	result, err := json.Marshal(snapshot)
	return string(result), true, err
}

func transformInspectionChannel(binding map[string]json.RawMessage, transform scopedResourceSecretTransform) (json.RawMessage, bool, error) {
	var raw string
	if err := json.Unmarshal(binding["snapshot"], &raw); err != nil {
		return nil, false, err
	}
	var dispatch map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &dispatch); err != nil {
		return nil, false, err
	}
	var channel map[string]json.RawMessage
	if err := json.Unmarshal(dispatch["channel"], &channel); err != nil {
		return nil, false, err
	}
	var channelID, bindingID uint
	var config string
	if err := json.Unmarshal(channel["id"], &channelID); err != nil || channelID == 0 {
		return nil, false, errors.New("通知通道快照 ID 无效")
	}
	if err := json.Unmarshal(binding["id"], &bindingID); err != nil || channelID != bindingID {
		return nil, false, errors.New("通知通道快照 ID 不匹配")
	}
	if err := json.Unmarshal(channel["config"], &config); err != nil {
		return nil, false, err
	}
	next, changed, err := transform(channelID, AlertChannelConfigScope, config)
	if err != nil || !changed {
		return nil, false, err
	}
	channel["config"], err = json.Marshal(next)
	if err != nil {
		return nil, false, err
	}
	dispatch["channel"], err = json.Marshal(channel)
	if err != nil {
		return nil, false, err
	}
	encoded, err := json.Marshal(dispatch)
	if err != nil {
		return nil, false, err
	}
	result, err := json.Marshal(string(encoded))
	return result, true, err
}
