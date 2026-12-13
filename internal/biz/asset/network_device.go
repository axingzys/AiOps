package asset

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	NetworkDeviceMenuCode          = "asset_network_devices"
	NetworkDeviceManagePermission  = "asset:network-device:manage"
	NetworkDeviceCredentialPurpose = "network_device.management"
)

var ErrNetworkDeviceCredential = errors.New("网络设备凭据不可用")

type NetworkDevice struct {
	ID                 uint      `gorm:"primaryKey" json:"id"`
	Name               string    `gorm:"size:100;not null" json:"name"`
	DeviceType         string    `gorm:"size:16;not null" json:"deviceType"`
	Address            string    `gorm:"size:255;not null" json:"address"`
	CredentialID       uint      `gorm:"not null;index" json:"credentialId"`
	Remark             string    `gorm:"size:500;not null" json:"remark"`
	CreatedAt          time.Time `json:"-"`
	UpdatedAt          time.Time `json:"-"`
	CredentialName     string    `gorm:"->;-:migration" json:"credentialName"`
	VPNPortalMonitorID uint      `gorm:"not null;default:0" json:"-"`
}

func (NetworkDevice) TableName() string { return "asset_network_devices" }

type NetworkDeviceInput struct {
	Name         string `json:"name" binding:"required,max=100"`
	DeviceType   string `json:"deviceType" binding:"required,oneof=firewall switch router"`
	Address      string `json:"address" binding:"required,max=255"`
	CredentialID uint   `json:"credentialId" binding:"required"`
	Remark       string `json:"remark" binding:"max=500"`
}

func (input NetworkDeviceInput) Device(id uint) (*NetworkDevice, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, errors.New("请输入设备名称")
	}
	address := strings.TrimSpace(input.Address)
	if !validNetworkDeviceAddress(address) {
		return nil, errors.New("请输入有效的 IP、域名或 HTTP(S) 管理地址")
	}
	return &NetworkDevice{
		ID: id, Name: name, DeviceType: input.DeviceType, Address: address,
		CredentialID: input.CredentialID, Remark: strings.TrimSpace(input.Remark),
	}, nil
}

var networkDeviceHostnameLabel = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func validNetworkDeviceAddress(address string) bool {
	if _, err := netip.ParseAddr(address); err == nil {
		return true
	}
	hasScheme := strings.Contains(address, "://")
	target := address
	if !hasScheme {
		target = "https://" + address
	}
	parsed, err := url.Parse(target)
	if err != nil || parsed.Host == "" || parsed.User != nil || strings.HasSuffix(parsed.Host, ":") {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	if !hasScheme && parsed.RequestURI() != "/" {
		return false
	}
	if parsed.Fragment != "" || parsed.ForceQuery || parsed.RawQuery != "" {
		return false
	}
	if port := parsed.Port(); port != "" {
		if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
			return false
		}
	}
	if _, err := netip.ParseAddr(parsed.Hostname()); err == nil {
		return true
	}
	for _, label := range strings.Split(strings.TrimSuffix(parsed.Hostname(), "."), ".") {
		if !networkDeviceHostnameLabel.MatchString(label) {
			return false
		}
	}
	return true
}

type NetworkDeviceQuery struct {
	Page       int    `form:"page" binding:"omitempty,min=1"`
	PageSize   int    `form:"pageSize" binding:"omitempty,min=1,max=100"`
	Keyword    string `form:"keyword" binding:"max=255"`
	DeviceType string `form:"deviceType" binding:"omitempty,oneof=firewall switch router"`
}

type NetworkDeviceRepo interface {
	List(ctx context.Context, query NetworkDeviceQuery) ([]NetworkDevice, int64, error)
	Get(ctx context.Context, id uint) (*NetworkDevice, error)
	Save(ctx context.Context, device *NetworkDevice) error
	Delete(ctx context.Context, id uint) error
}
