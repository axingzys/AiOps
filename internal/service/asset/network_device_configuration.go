package asset

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

type firewallConfigurationView struct {
	Name                string                      `json:"name"`
	Address             string                      `json:"address"`
	Model               string                      `json:"model,omitempty"`
	Version             string                      `json:"version,omitempty"`
	LastReadAt          *time.Time                  `json:"lastReadAt,omitempty"`
	VPNGateways         []string                    `json:"vpnGateways"`
	Mappings            []asset.FirewallPortMapping `json:"mappings"`
	ReadError           string                      `json:"readError,omitempty"`
	managementListeners []asset.FirewallPortMapping
}

func (s *NetworkDeviceMonitorService) FirewallConfiguration(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	view, err := s.firewallConfiguration(c.Request.Context(), id)
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	response.Success(c, view)
}

func (s *NetworkDeviceMonitorService) PreviewFirewallPortMapping(c *gin.Context) {
	id, ok := networkDeviceID(c)
	if !ok {
		return
	}
	var intent asset.FirewallPortMappingIntent
	if c.ShouldBindJSON(&intent) != nil {
		response.ErrorCode(c, http.StatusBadRequest, "端口映射参数无效")
		return
	}
	if err := intent.Validate(); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	view, err := s.firewallConfiguration(c.Request.Context(), id)
	if err != nil {
		writeNetworkMonitorError(c, err)
		return
	}
	if view.LastReadAt == nil {
		response.ErrorCode(c, http.StatusServiceUnavailable, view.ReadError)
		return
	}
	conflict := ""
	if err := asset.CheckFirewallPortMapping(intent, view.Mappings, view.managementListeners); err != nil {
		conflict = err.Error()
	}
	response.Success(c, gin.H{
		"conflict": conflict, "checkedAt": view.LastReadAt, "mapping": intent,
	})
}

func (s *NetworkDeviceMonitorService) firewallConfiguration(ctx context.Context, id uint) (*firewallConfigurationView, error) {
	device, monitor, err := s.repo.VPN(ctx, id)
	if err != nil {
		return nil, err
	}
	if device.DeviceType != "firewall" {
		return nil, asset.ErrNetworkVPNDevice
	}
	view := &firewallConfigurationView{
		Name: device.Name, Address: device.Address,
		VPNGateways: []string{}, Mappings: []asset.FirewallPortMapping{},
	}
	host := asset.NetworkDeviceHost(device.Address)
	if host == "" || monitor == nil || monitor.CredentialID == 0 || len(monitor.Fingerprint) != 64 {
		view.ReadError = "请先绑定设备的只读 SSH 凭据和证书指纹"
		return view, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	credential, err := s.credentials.GetByIDDecrypted(ctx, monitor.CredentialID)
	if err != nil || asset.ValidateCredentialForBinding(credential, asset.CredentialOptionQuery{Purpose: asset.NetworkDeviceVPNPurpose}) != nil ||
		credential.Username == "" || credential.Password == "" {
		view.ReadError = "设备的只读 SSH 凭据不可用"
		return view, nil
	}
	read, err := availabilityprobe.ReadHuaweiFirewallInventory(ctx, availabilityprobe.HuaweiVPNConfig{
		Host: host, Port: monitor.Port, Username: credential.Username, Password: credential.Password, Fingerprint: monitor.Fingerprint,
	})
	if err != nil {
		view.ReadError = err.Error()
		return view, nil
	}
	view.Model, view.Version, view.VPNGateways = read.Model, read.Version, read.Gateways
	view.Mappings, err = asset.ParseHuaweiFirewallMappings(read.Mappings)
	if err != nil {
		view.ReadError = err.Error()
		return view, nil
	}
	view.managementListeners = managementFirewallPorts(view.Address)
	sshAddress := ""
	if ip := net.ParseIP(host); ip.To4() != nil {
		sshAddress = ip.String()
	}
	view.managementListeners = append(view.managementListeners, asset.FirewallPortMapping{
		Name: "SSH 管理", Protocol: "tcp", Address: sshAddress, Port: monitor.Port,
	})
	now := time.Now()
	view.LastReadAt = &now
	return view, nil
}

func managementFirewallPorts(address string) []asset.FirewallPortMapping {
	parsed, err := url.Parse(address)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil
	}
	port := parsed.Port()
	if port == "" {
		port = "80"
		if parsed.Scheme == "https" {
			port = "443"
		}
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil
	}
	ip := net.ParseIP(parsed.Hostname())
	selector := ""
	if ip.To4() != nil {
		selector = ip.String()
	}
	return []asset.FirewallPortMapping{{Name: "Web 管理", Protocol: "tcp", Address: selector, Port: uint16(number)}}
}
