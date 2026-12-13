package availabilityprobe

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
)

//go:embed huawei_firewall.py
var huaweiFirewallReader string

type HuaweiFirewallInventory struct {
	Model    string   `json:"model"`
	Version  string   `json:"version"`
	Gateways []string `json:"gateways"`
	Mappings string   `json:"mappings"`
}

func ReadHuaweiFirewallInventory(ctx context.Context, config HuaweiVPNConfig) (*HuaweiFirewallInventory, error) {
	output, err := runHuaweiRead(ctx, config, huaweiFirewallReader)
	if err != nil || ctx.Err() != nil {
		return nil, errors.New("无法读取防火墙，检查设备 SSH 和证书")
	}
	var inventory *HuaweiFirewallInventory
	if json.Unmarshal(output, &inventory) != nil || inventory == nil ||
		inventory.Model == "" || inventory.Version == "" || inventory.Mappings == "" {
		return nil, errors.New("设备未返回完整的防火墙配置")
	}
	return inventory, nil
}
