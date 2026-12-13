package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	databasebiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

var (
	ErrAvailabilityCredentialScope = errors.New("缺少凭据绑定权限，或凭据未授权用于该目标")
	errAvailabilityDestination     = errors.New("探测目标不可解析、受保护或与关联主机不匹配")
)

var blockedAvailabilityNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("168.63.129.16/32"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("fd00:ec2::254/128"),
}

var publicAvailabilityIPv6 = netip.MustParsePrefix("2000::/3")

type availabilityEndpoint struct {
	scheme string
	host   string
	port   string
}

func availabilityEndpointOf(raw, kind string) (availabilityEndpoint, error) {
	endpoint := availabilityEndpoint{scheme: kind}
	switch kind {
	case "url":
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || u.Fragment != "" || u.Opaque != "" || strings.HasSuffix(u.Host, ":") {
			return endpoint, errAvailabilityDestination
		}
		endpoint.scheme, endpoint.host, endpoint.port = u.Scheme, u.Hostname(), u.Port()
		switch u.Scheme {
		case "http", "ws":
			if endpoint.port == "" {
				endpoint.port = "80"
			}
		case "https", "wss":
			if endpoint.port == "" {
				endpoint.port = "443"
			}
		case "socks5", "socks5h":
			if endpoint.port == "" {
				endpoint.port = "1080"
			}
		default:
			return endpoint, errAvailabilityDestination
		}
	case "ping":
		endpoint.host = raw
	default:
		var err error
		endpoint.host, endpoint.port, err = net.SplitHostPort(raw)
		if err != nil {
			return endpoint, errAvailabilityDestination
		}
	}
	if endpoint.port != "" {
		port, err := strconv.ParseUint(endpoint.port, 10, 16)
		if err != nil || port == 0 {
			return endpoint, errAvailabilityDestination
		}
		endpoint.port = strconv.FormatUint(port, 10)
	}
	endpoint.host = canonicalAvailabilityHost(endpoint.host)
	if !availabilityprobe.Hostname(endpoint.host) {
		return endpoint, errAvailabilityDestination
	}
	return endpoint, nil
}

func canonicalAvailabilityHost(host string) string {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Unmap().String()
	}
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

func allowedAvailabilityIP(ip, assetIP netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.Zone() != "" {
		return false
	}
	for _, blocked := range blockedAvailabilityNetworks {
		if blocked.Contains(ip) {
			return false
		}
	}
	if ip.IsPrivate() {
		return ip == assetIP
	}
	return !ip.Is6() || publicAvailabilityIPv6.Contains(ip)
}

func resolveAvailabilityHost(ctx context.Context, host string, assetIP netip.Addr, lookup func(context.Context, string, string) ([]netip.Addr, error)) ([]netip.Addr, error) {
	ip, err := netip.ParseAddr(host)
	if err == nil {
		if !allowedAvailabilityIP(ip, assetIP) {
			return nil, errAvailabilityDestination
		}
		return []netip.Addr{ip.Unmap()}, nil
	}
	ips, err := lookup(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, errAvailabilityDestination
	}
	private := ips[0].Unmap().IsPrivate()
	for i, ip := range ips {
		ip = ip.Unmap()
		if !allowedAvailabilityIP(ip, assetIP) || ip.IsPrivate() != private {
			return nil, errAvailabilityDestination
		}
		ips[i] = ip
	}
	return ips, nil
}

func availabilityTargetKind(t string) string {
	if availabilityprobe.IsHTTP(t) || t == "websocket" || t == "browser" {
		return "url"
	}
	return t
}

func validateAvailabilityServerConnector(c availabilityprobe.Config) error {
	if c.Type == "browser" {
		return errors.New("浏览器探测须选择专用探测节点")
	}
	if c.Options.ProxyURL != "" {
		return errors.New("代理拨测须选择专用探测节点")
	}
	return nil
}

func (s *AvailabilityService) validateAvailabilityCredentialScope(ctx context.Context, c availabilityprobe.Config, hostID, credentialID, probeNodeID uint) error {
	if credentialID == 0 && c.Options.ProxyCredentialID == 0 {
		return nil
	}
	if c.Options.OAuthURL != "" && credentialID == 0 {
		return ErrAvailabilityCredentialScope
	}
	if credentialID != 0 && c.Options.ProxyURL != "" {
		return ErrAvailabilityCredentialScope
	}
	kind := availabilityTargetKind(c.Type)
	source, err := availabilityEndpointOf(c.Target, kind)
	if err != nil {
		return errAvailabilityDestination
	}
	approved := make(map[string][]string)
	raw := strings.TrimSpace(os.Getenv("OPSHUB_AVAILABILITY_CREDENTIAL_ENDPOINTS"))
	if raw != "" && json.Unmarshal([]byte(raw), &approved) != nil {
		return ErrAvailabilityCredentialScope
	}
	explicit := func(id uint, endpoint availabilityEndpoint, syntax string) bool {
		if probeNodeID != 0 {
			// The server cannot attest how the remote node would resolve a name.
			if _, err := netip.ParseAddr(endpoint.host); err != nil {
				return false
			}
		}
		for _, configured := range approved[strconv.FormatUint(uint64(id), 10)] {
			// Host/port approvals include the protocol to avoid reuse by another connector.
			if syntax != "url" {
				var ok bool
				configured, ok = strings.CutPrefix(configured, syntax+"://")
				if !ok {
					continue
				}
			}
			if allowed, err := availabilityEndpointOf(configured, syntax); err == nil && allowed == endpoint {
				return true
			}
		}
		return false
	}
	if credentialID != 0 && !explicit(credentialID, source, kind) && !s.availabilityAssetCredential(ctx, credentialID, hostID, source, probeNodeID != 0) {
		return ErrAvailabilityCredentialScope
	}
	for _, raw := range append(append([]string{}, c.Options.RabbitNodes...), c.Options.OAuthURL) {
		if raw == "" {
			continue
		}
		endpoint, err := availabilityEndpointOf(raw, "url")
		if err != nil || credentialID != 0 && !explicit(credentialID, endpoint, "url") {
			return ErrAvailabilityCredentialScope
		}
	}
	if c.Options.ProxyCredentialID != 0 {
		endpoint, err := availabilityEndpointOf(c.Options.ProxyURL, "url")
		if err != nil || !explicit(c.Options.ProxyCredentialID, endpoint, "url") {
			return ErrAvailabilityCredentialScope
		}
	}
	return nil
}

func (s *AvailabilityService) availabilityAssetCredential(ctx context.Context, id, hostID uint, endpoint availabilityEndpoint, agent bool) bool {
	if agent {
		if _, err := netip.ParseAddr(endpoint.host); err != nil {
			return false
		}
	}
	if endpoint.scheme == "sftp" && hostID != 0 {
		var host assetbiz.Host
		if s.db.WithContext(ctx).Select("ip", "port", "credential_id", "management_credential_id", "management_mode").
			First(&host, hostID).Error == nil {
			return host.SSHCredentialID() == id && canonicalAvailabilityHost(host.IP) == endpoint.host && strconv.Itoa(host.Port) == endpoint.port
		}
	}
	dbType := endpoint.scheme
	switch dbType {
	case "postgres":
		dbType = "postgresql"
	case "mysql", "redis", "sqlserver", "mongodb", "oracle":
	default:
		return false
	}
	var matches int64
	err := s.db.WithContext(ctx).Model(&databasebiz.DatabaseInstance{}).
		Where("credential_id = ? AND db_type = ? AND LOWER(host) = ? AND port = ? AND status = ?", id, dbType, endpoint.host, endpoint.port, "enabled").
		Count(&matches).Error
	return err == nil && matches > 0
}

func (s *AvailabilityService) availabilityPrivateAsset(ctx context.Context, hostID, userID uint) netip.Addr {
	if hostID == 0 {
		return netip.Addr{}
	}
	var asset assetbiz.Host
	if err := s.db.WithContext(ctx).Select("id", "ip").First(&asset, hostID).Error; err != nil {
		return netip.Addr{}
	}
	address, _ := netip.ParseAddr(canonicalAvailabilityHost(asset.IP))
	if !address.IsPrivate() {
		return netip.Addr{}
	}
	if userID != 0 {
		allowed, err := rbacdata.NewAssetPermissionRepo(s.db).CheckHostOperationPermission(ctx, userID, hostID, rbacbiz.PermissionCollect)
		if err != nil || !allowed {
			return netip.Addr{}
		}
	}
	return address
}

func (s *AvailabilityService) validateAvailabilityServerTarget(ctx context.Context, c availabilityprobe.Config, hostID, userID uint) error {
	if err := validateAvailabilityServerConnector(c); err != nil {
		return err
	}
	if userID == 0 || availabilityprobe.Passive(c.Type) || c.Type == "dns" && c.Options.DNSResolver == "" {
		return nil
	}
	kind, target := availabilityTargetKind(c.Type), c.Target
	if c.Type == "dns" {
		target = c.Options.DNSResolver
	}
	endpoint, err := availabilityEndpointOf(target, kind)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(endpoint.host)
	if err != nil {
		// Resolve names immediately before connecting, including scheduled checks.
		return nil
	}
	var assetIP netip.Addr
	if ip.IsPrivate() {
		assetIP = s.availabilityPrivateAsset(ctx, hostID, userID)
	}
	if !allowedAvailabilityIP(ip, assetIP) {
		return errAvailabilityDestination
	}
	return nil
}

// approvedAvailabilityPrivateTarget preserves an explicitly approved existing
// monitor without extending private egress to user-supplied targets.
func approvedAvailabilityPrivateTarget(m *model.AvailabilityMonitor) netip.Addr {
	if m.ID == 0 || m.HostID != 0 || m.ProbeNodeID != 0 || !m.Enabled {
		return netip.Addr{}
	}
	switch m.Type {
	case "ping", "rabbitmq", "rabbitmq_queue":
	default:
		return netip.Addr{}
	}
	if len(m.Options.RabbitNodes) != 0 || m.Options.OAuthURL != "" || m.Options.ProxyURL != "" || m.Options.ProxyCredentialID != 0 {
		return netip.Addr{}
	}
	raw := strings.TrimSpace(os.Getenv("OPSHUB_AVAILABILITY_PRIVATE_MONITORS"))
	if raw == "" {
		return netip.Addr{}
	}
	var approvals map[string]struct {
		Type   string `json:"type"`
		Target string `json:"target"`
	}
	if json.Unmarshal([]byte(raw), &approvals) != nil {
		return netip.Addr{}
	}
	approval := approvals[strconv.FormatUint(uint64(m.ID), 10)]
	if approval.Type != m.Type || approval.Target != m.Target {
		return netip.Addr{}
	}
	endpoint, err := availabilityEndpointOf(m.Target, availabilityTargetKind(m.Type))
	if err != nil {
		return netip.Addr{}
	}
	ip, err := netip.ParseAddr(endpoint.host)
	if err != nil || !ip.IsPrivate() || !allowedAvailabilityIP(ip, ip) {
		return netip.Addr{}
	}
	return ip
}

func (s *AvailabilityService) approvedAvailabilityPrivateAsset(ctx context.Context, m *model.AvailabilityMonitor) netip.Addr {
	approved := approvedAvailabilityPrivateTarget(m)
	if !approved.IsValid() {
		return netip.Addr{}
	}
	active, err := rbacdata.IsActiveUser(ctx, s.db, m.OwnerID)
	if err != nil || !active {
		return netip.Addr{}
	}
	roles, err := rbacdata.NewRoleRepo(s.db).GetByUserID(ctx, m.OwnerID)
	if err != nil {
		return netip.Addr{}
	}
	if rbacbiz.HasPlatformAction(roles, rbacbiz.ActionPlatformAdminister) {
		return approved
	}
	return netip.Addr{}
}

func (s *AvailabilityService) prepareAvailabilityServerProbe(ctx context.Context, c *availabilityprobe.Config, m *model.AvailabilityMonitor, hasCredentials bool) error {
	if err := validateAvailabilityServerConnector(*c); err != nil {
		return err
	}
	if c.Type == "dns" && c.Options.DNSResolver == "" {
		// System DNS is operator configured; the target is a query name.
		return nil
	}
	kind, target := availabilityTargetKind(c.Type), c.Target
	if c.Type == "dns" {
		target = c.Options.DNSResolver
	}
	primary, err := availabilityEndpointOf(target, kind)
	if err != nil {
		return err
	}
	assetIP := s.availabilityPrivateAsset(ctx, m.HostID, m.OwnerID)
	if approved := s.approvedAvailabilityPrivateAsset(ctx, m); approved.IsValid() {
		assetIP = approved
		zero := 0
		c.Options.MaxRedirects = &zero
	}
	// A public target may be monitored with an unrelated asset association.
	// Any private DNS results must all be exactly the selected asset's IP.
	lookup := net.DefaultResolver.LookupNetIP
	resolve := func(ctx context.Context, host string) ([]netip.Addr, error) {
		return resolveAvailabilityHost(ctx, host, assetIP, lookup)
	}
	ips, err := resolve(ctx, primary.host)
	if err != nil {
		return err
	}
	private := ips[0].IsPrivate()
	c.RestrictRedirects = hasCredentials || private
	// Only connectors with explicit dial hooks keep a hostname. The others
	// receive a vetted literal; MySQL retains the original TLS hostname.
	c.ServerName = primary.host
	switch c.Type {
	case "ping":
		c.Target = ips[0].String()
	case "dns":
		c.Options.DNSResolver = net.JoinHostPort(ips[0].String(), primary.port)
	case "snmp", "mysql":
		c.Target = net.JoinHostPort(ips[0].String(), primary.port)
	}
	pinned := make(map[string][]netip.Addr)
	add := func(endpoint availabilityEndpoint, ips []netip.Addr) {
		pinned[net.JoinHostPort(endpoint.host, endpoint.port)] = ips
		for _, ip := range ips {
			pinned[net.JoinHostPort(ip.String(), endpoint.port)] = []netip.Addr{ip}
		}
	}
	add(primary, ips)
	for _, raw := range append(append([]string{}, c.Options.RabbitNodes...), c.Options.OAuthURL) {
		if raw == "" {
			continue
		}
		endpoint, err := availabilityEndpointOf(raw, "url")
		if err != nil {
			return err
		}
		ips, err := resolve(ctx, endpoint.host)
		if err != nil {
			return err
		}
		add(endpoint, ips)
	}
	allowPublicRedirect := availabilityprobe.IsHTTP(c.Type) && !c.RestrictRedirects
	c.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		endpoint, err := availabilityEndpointOf(address, "tcp")
		if err != nil {
			return nil, err
		}
		address = net.JoinHostPort(endpoint.host, endpoint.port)
		addresses := pinned[address]
		if len(addresses) == 0 && allowPublicRedirect {
			addresses, _ = resolveAvailabilityHost(ctx, endpoint.host, netip.Addr{}, lookup)
		}
		if len(addresses) == 0 {
			return nil, errAvailabilityDestination
		}
		dialer := &net.Dialer{}
		for _, ip := range addresses {
			conn, e := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), endpoint.port))
			if e == nil {
				return conn, nil
			}
			err = e
		}
		return nil, err
	}
	return nil
}
