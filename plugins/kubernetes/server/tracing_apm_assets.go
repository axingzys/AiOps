package server

import (
	"context"
	"errors"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	systembiz "github.com/ydcloud-dy/opshub/internal/biz/system"
	dbdata "github.com/ydcloud-dy/opshub/internal/data/database"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	systemdata "github.com/ydcloud-dy/opshub/internal/data/system"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type apmLinkedHost struct {
	ID             uint    `json:"id"`
	Name           string  `json:"name"`
	IP             string  `json:"ip"`
	Online         bool    `json:"online"`
	OSType         string  `json:"osType,omitempty"`
	ManagementMode string  `json:"managementMode,omitempty"`
	CPUUsage       float64 `json:"cpuUsage"`
	MemoryUsage    float64 `json:"memoryUsage"`
	DiskUsage      float64 `json:"diskUsage"`
	CanView        bool    `json:"canView"`
	CanTerminal    bool    `json:"canTerminal"`
}

type apmLinkedDatabase struct {
	ID              uint   `json:"id"`
	Name            string `json:"name"`
	DBType          string `json:"dbType"`
	Host            string `json:"host"`
	Port            int    `json:"port"`
	DefaultDatabase string `json:"defaultDatabase,omitempty"`
	Version         string `json:"version,omitempty"`
	Status          string `json:"status"`
	Environment     string `json:"environment,omitempty"`
	CanView         bool   `json:"canView"`
}

type apmLinkedMonitor struct {
	ID           uint    `json:"id"`
	Name         string  `json:"name"`
	Type         string  `json:"type"`
	Status       string  `json:"status"`
	ResponseTime float64 `json:"responseTime,omitempty"`
}

func currentAPMUserID(c *gin.Context) uint {
	if c == nil {
		return 0
	}
	raw, exists := c.Get("user_id")
	if !exists || raw == nil {
		return 0
	}
	switch v := raw.(type) {
	case uint:
		return v
	case int:
		if v > 0 {
			return uint(v)
		}
	case int64:
		if v > 0 {
			return uint(v)
		}
	case uint64:
		return uint(v)
	case float64:
		if v > 0 {
			return uint(v)
		}
	case string:
		if parsed, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64); err == nil {
			return uint(parsed)
		}
	}
	return 0
}

func trimNamespaceServiceHost(rawHost, namespace string) string {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(rawHost)), ".")
	if h == "" || net.ParseIP(h) != nil {
		return ""
	}
	if !strings.Contains(h, ".") {
		return h
	}
	for _, suffix := range []string{
		"." + namespace + ".svc.cluster.local",
		"." + namespace + ".svc",
	} {
		if strings.HasSuffix(h, suffix) {
			name := strings.TrimSuffix(h, suffix)
			if name != "" && !strings.Contains(name, ".") {
				return name
			}
		}
	}
	return ""
}

type resolvedK8sExternalService struct {
	ServiceName string
	TargetHost  string
}

// resolveExternalServiceEndpoints inspects selector-less Kubernetes Services +
// Endpoints or ExternalName Services in the current namespace when an external
// virtual node references an in-namespace proxy Service name (e.g. geoserver-external).
func (h *AddonHandler) resolveExternalServiceEndpoints(ctx context.Context, clusterID, userID uint, namespace string, nodes []apmTopologyNode) {
	if h == nil || h.clusterService == nil || clusterID == 0 || userID == 0 || namespace == "" {
		return
	}
	serviceNames := make(map[string]bool)
	for i := range nodes {
		if !nodes[i].External {
			continue
		}
		peer, ok := service.ParseExternalTopologyPeer(nodes[i].Name)
		if !ok {
			continue
		}
		if svcName := trimNamespaceServiceHost(peer.Host, namespace); svcName != "" {
			serviceNames[svcName] = true
		}
	}
	if len(serviceNames) == 0 {
		return
	}

	subCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	clientset, err := h.clusterService.GetClientsetForUser(subCtx, clusterID, userID)
	if err != nil || clientset == nil {
		return
	}

	resolved := make(map[string]resolvedK8sExternalService, len(serviceNames))
	for svcName := range serviceNames {
		svcObj, err := clientset.CoreV1().Services(namespace).Get(subCtx, svcName, metav1.GetOptions{})
		if err != nil || svcObj == nil {
			continue
		}
		if svcObj.Spec.Type == corev1.ServiceTypeExternalName && strings.TrimSpace(svcObj.Spec.ExternalName) != "" {
			resolved[svcName] = resolvedK8sExternalService{
				ServiceName: svcName,
				TargetHost:  strings.TrimSpace(svcObj.Spec.ExternalName),
			}
			continue
		}
		if len(svcObj.Spec.Selector) > 0 {
			continue
		}
		epObj, err := clientset.CoreV1().Endpoints(namespace).Get(subCtx, svcName, metav1.GetOptions{})
		if err != nil || epObj == nil {
			continue
		}
		for _, subset := range epObj.Subsets {
			for _, addr := range subset.Addresses {
				ip := strings.TrimSpace(addr.IP)
				if ip != "" && !strings.HasPrefix(ip, "172.20.") && !strings.HasPrefix(ip, "127.") {
					resolved[svcName] = resolvedK8sExternalService{
						ServiceName: svcName,
						TargetHost:  ip,
					}
					break
				}
			}
			if _, ok := resolved[svcName]; ok {
				break
			}
		}
	}
	if len(resolved) == 0 {
		return
	}
	for i := range nodes {
		if !nodes[i].External {
			continue
		}
		peer, ok := service.ParseExternalTopologyPeer(nodes[i].Name)
		if !ok {
			continue
		}
		svcName := trimNamespaceServiceHost(peer.Host, namespace)
		if hit, ok := resolved[svcName]; ok {
			nodes[i].KubernetesService = hit.ServiceName
			nodes[i].ResolvedIP = hit.TargetHost
		}
	}
}

func apmActivePrincipal(ctx context.Context, db *gorm.DB, actor uint) (bool, bool) {
	if db == nil || actor == 0 {
		return false, false
	}
	var count int64
	if err := db.WithContext(ctx).Table("sys_user").Where("id = ? AND status = 1 AND deleted_at IS NULL", actor).Count(&count).Error; err != nil || count != 1 {
		return false, false
	}
	var adminCount int64
	if err := db.WithContext(ctx).Table("sys_role AS roles").
		Joins("JOIN sys_user_role AS membership ON membership.role_id = roles.id").
		Where("membership.user_id = ? AND roles.code = 'admin' AND roles.status = 1 AND roles.deleted_at IS NULL", actor).
		Count(&adminCount).Error; err != nil {
		return true, false
	}
	return true, adminCount > 0
}

func apmMenuAllowed(ctx context.Context, db *gorm.DB, actor uint, admin bool, code string) bool {
	if admin {
		return true
	}
	now := time.Now()
	var count int64
	err := db.WithContext(ctx).Table("sys_menu AS menus").
		Where(`menus.code = ? AND menus.status = 1 AND menus.deleted_at IS NULL AND (
			EXISTS (
				SELECT 1 FROM sys_role_menu AS grants
				JOIN sys_user_role AS membership ON membership.role_id = grants.role_id
				JOIN sys_role AS roles ON roles.id = membership.role_id AND roles.status = 1 AND roles.deleted_at IS NULL
				WHERE grants.menu_id = menus.id AND membership.user_id = ?
			) OR EXISTS (
				SELECT 1 FROM sys_user_menu AS ugrants
				WHERE ugrants.menu_id = menus.id AND ugrants.user_id = ?
				  AND (ugrants.expires_at IS NULL OR ugrants.expires_at > ?)
			)
		)`, code, actor, actor, now).Count(&count).Error
	return err == nil && count > 0
}

func apmDatabasePermissionState(ctx context.Context, db *gorm.DB) (string, bool, error) {
	mode := dbbiz.DatabasePermissionModeAutoCompat
	config, err := systemdata.NewConfigRepo(db).GetByKey(ctx, systembiz.ConfigKeyDatabaseInstancePermissionMode)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, err
	}
	if err == nil && config != nil {
		if parsed, ok := dbbiz.ParseDatabasePermissionMode(config.Value); ok {
			mode = parsed
		}
	}
	hasRules, err := dbdata.NewDatabasePermissionRepo(db).HasAnyRules(ctx)
	if err != nil {
		return "", false, err
	}
	return mode, dbbiz.DatabasePermissionsEnforced(mode, hasRules), nil
}

func roundAPMAssetPercent(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return math.Round(v*10) / 10
}

// enrichAPMExternalAssets correlates external middleware topology nodes against
// RBAC-authorized Asset Hosts, Database Instances, and Availability Monitors.
func (h *AddonHandler) enrichAPMExternalAssets(ctx context.Context, actor uint, nodes []apmTopologyNode) {
	if h == nil || h.db == nil || actor == 0 || len(nodes) == 0 {
		return
	}
	hostSet := make(map[string]bool)
	for i := range nodes {
		if !nodes[i].External {
			continue
		}
		if peer, ok := service.ParseExternalTopologyPeer(nodes[i].Name); ok {
			if peer.Host != "" {
				hostSet[peer.Host] = true
			}
		}
		if nodes[i].ResolvedIP != "" {
			hostSet[nodes[i].ResolvedIP] = true
		}
	}
	if len(hostSet) == 0 {
		return
	}

	subCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	active, isAdmin := apmActivePrincipal(subCtx, h.db, actor)
	if !active {
		return
	}

	candidateHosts := make([]string, 0, len(hostSet))
	for host := range hostSet {
		candidateHosts = append(candidateHosts, host)
	}

	// 1. Batch match Asset Hosts with RBAC checks
	type hostRecord struct {
		ID               uint
		Name             string
		IP               string
		PrimaryPrivateIP string
		PrimaryPublicIP  string
		Status           int
		OSType           string
		ManagementMode   string
		CPUUsage         float64
		MemoryUsage      float64
		DiskUsage        float64
	}
	var hostRows []hostRecord
	_ = h.db.WithContext(subCtx).Table("hosts").
		Select("id, name, ip, primary_private_ip, primary_public_ip, status, os_type, management_mode, cpu_usage, memory_usage, disk_usage").
		Where("deleted_at IS NULL AND (ip IN ? OR primary_private_ip IN ? OR primary_public_ip IN ?)", candidateHosts, candidateHosts, candidateHosts).
		Order("id ASC").
		Find(&hostRows).Error

	assetPermRepo := rbacdata.NewAssetPermissionRepo(h.db)
	linkedHostByIP := make(map[string]*apmLinkedHost)
	for _, hr := range hostRows {
		canView := isAdmin
		canTerminal := isAdmin
		if !isAdmin {
			allowedView, err := assetPermRepo.CheckHostOperationPermission(subCtx, actor, hr.ID, rbacbiz.PermissionView)
			if err != nil || !allowedView {
				continue
			}
			canView = true
			allowedTerm, _ := assetPermRepo.CheckHostOperationPermission(subCtx, actor, hr.ID, rbacbiz.PermissionTerminal)
			canTerminal = allowedTerm
		}
		lh := &apmLinkedHost{
			ID:             hr.ID,
			Name:           hr.Name,
			IP:             hr.IP,
			Online:         hr.Status == 1,
			OSType:         hr.OSType,
			ManagementMode: hr.ManagementMode,
			CPUUsage:       roundAPMAssetPercent(hr.CPUUsage),
			MemoryUsage:    roundAPMAssetPercent(hr.MemoryUsage),
			DiskUsage:      roundAPMAssetPercent(hr.DiskUsage),
			CanView:        canView,
			CanTerminal:    canTerminal,
		}
		for _, ipVal := range []string{hr.IP, hr.PrimaryPrivateIP, hr.PrimaryPublicIP} {
			ipVal = strings.TrimSpace(ipVal)
			if ipVal != "" && linkedHostByIP[ipVal] == nil {
				linkedHostByIP[ipVal] = lh
			}
		}
	}

	// 2. Batch match Database Instances with RBAC checks
	type dbRecord struct {
		ID              uint
		Name            string
		DBType          string
		Host            string
		Port            int
		DefaultDatabase string
		Version         string
		Status          string
		Environment     string
	}
	var authorizedDBs []apmLinkedDatabase
	if apmMenuAllowed(subCtx, h.db, actor, isAdmin, "database:instance:view") {
		var dbRows []dbRecord
		if err := h.db.WithContext(subCtx).Table("database_instances").
			Select("id, name, db_type, host, port, default_database, version, status, environment").
			Where("deleted_at IS NULL AND host IN ?", candidateHosts).
			Order("id ASC").
			Find(&dbRows).Error; err == nil && len(dbRows) > 0 {
			mode, enforced, permErr := apmDatabasePermissionState(subCtx, h.db)
			if isAdmin || permErr == nil {
				dbPermRepo := dbdata.NewDatabasePermissionRepo(h.db)
				for _, dr := range dbRows {
					canView := isAdmin
					if !isAdmin {
						explicit, err := dbPermRepo.GetUserInstancePermissions(subCtx, actor, dr.ID)
						if err != nil {
							continue
						}
						effective := explicit
						if mode == dbbiz.DatabasePermissionModeOpenCompat || (mode == dbbiz.DatabasePermissionModeAutoCompat && !enforced) {
							effective = (explicit & dbbiz.DatabasePermissionElevated) | dbbiz.DatabasePermissionCompatibility
						}
						if effective&dbbiz.DatabasePermissionView == 0 {
							continue
						}
						canView = true
					}
					authorizedDBs = append(authorizedDBs, apmLinkedDatabase{
						ID:              dr.ID,
						Name:            dr.Name,
						DBType:          strings.ToLower(strings.TrimSpace(dr.DBType)),
						Host:            strings.TrimSpace(dr.Host),
						Port:            dr.Port,
						DefaultDatabase: dr.DefaultDatabase,
						Version:         dr.Version,
						Status:          dr.Status,
						Environment:     dr.Environment,
						CanView:         canView,
					})
				}
			}
		}
	}

	// 3. Batch match Availability Monitors (sanitized — never returns target URL or secrets)
	type monitorRecord struct {
		ID           uint
		OwnerID      uint
		Name         string
		Type         string
		Target       string
		Status       string
		ResponseTime float64
	}
	type parsedMonitor struct {
		item apmLinkedMonitor
		host string
		port int
	}
	var parsedMonitors []parsedMonitor
	canViewMonitors := isAdmin || apmMenuAllowed(subCtx, h.db, actor, false, "monitor:availability")
	if canViewMonitors {
		var monRows []monitorRecord
		if err := h.db.WithContext(subCtx).Table("availability_monitors").
			Select("id, owner_id, name, type, target, status, response_time").
			Where("deleted_at IS NULL AND enabled = 1").
			Order("id ASC").
			Find(&monRows).Error; err == nil {
			for _, mr := range monRows {
				if !isAdmin && mr.OwnerID != 0 && mr.OwnerID != actor {
					continue
				}
				mHost, mPort := extractMonitorTargetHostPort(mr.Target)
				if mHost == "" || !hostSet[mHost] {
					continue
				}
				parsedMonitors = append(parsedMonitors, parsedMonitor{
					item: apmLinkedMonitor{
						ID:           mr.ID,
						Name:         mr.Name,
						Type:         mr.Type,
						Status:       mr.Status,
						ResponseTime: roundAPMAssetPercent(mr.ResponseTime),
					},
					host: mHost,
					port: mPort,
				})
			}
		}
	}

	// 4. Attach matched assets to each external middleware node
	for i := range nodes {
		if !nodes[i].External {
			continue
		}
		peer, ok := service.ParseExternalTopologyPeer(nodes[i].Name)
		if !ok {
			continue
		}
		lookupHosts := []string{peer.Host}
		if nodes[i].ResolvedIP != "" && nodes[i].ResolvedIP != peer.Host {
			lookupHosts = []string{nodes[i].ResolvedIP, peer.Host}
		}
		for _, hKey := range lookupHosts {
			if lh := linkedHostByIP[hKey]; lh != nil {
				nodes[i].LinkedHost = lh
				break
			}
		}
		for _, dbInst := range authorizedDBs {
			hostMatched := false
			for _, hKey := range lookupHosts {
				if strings.EqualFold(dbInst.Host, hKey) {
					hostMatched = true
					break
				}
			}
			if !hostMatched {
				continue
			}
			if matchDatabaseInstanceToPeer(dbInst, peer) {
				nodes[i].LinkedDatabases = append(nodes[i].LinkedDatabases, dbInst)
			}
		}
		for _, pm := range parsedMonitors {
			hostMatched := false
			for _, hKey := range lookupHosts {
				if strings.EqualFold(pm.host, hKey) {
					hostMatched = true
					break
				}
			}
			if !hostMatched {
				continue
			}
			if (peer.MiddlewareType == "rabbitmq" && strings.HasPrefix(pm.item.Type, "rabbitmq")) ||
				(peer.Port > 0 && pm.port == peer.Port) {
				nodes[i].LinkedMonitors = append(nodes[i].LinkedMonitors, pm.item)
			}
		}
	}
}

func matchDatabaseInstanceToPeer(inst apmLinkedDatabase, peer service.ExternalTopologyPeer) bool {
	if peer.MiddlewareType == "redis" {
		return inst.DBType == "redis"
	}
	if peer.Port > 0 && inst.Port == peer.Port {
		return true
	}
	if peer.Port == 0 && inst.DBType == peer.MiddlewareType {
		return true
	}
	return false
}

func extractMonitorTargetHostPort(rawTarget string) (string, int) {
	t := strings.TrimSpace(rawTarget)
	if t == "" {
		return "", 0
	}
	if strings.Contains(t, "://") {
		parsed, err := url.Parse(t)
		if err != nil || parsed.Host == "" {
			return "", 0
		}
		h := strings.Trim(parsed.Hostname(), "[]")
		p, _ := strconv.Atoi(parsed.Port())
		if p == 0 {
			switch strings.ToLower(parsed.Scheme) {
			case "https":
				p = 443
			case "http":
				p = 80
			}
		}
		return h, p
	}
	if h, pStr, err := net.SplitHostPort(t); err == nil {
		p, _ := strconv.Atoi(pStr)
		return strings.Trim(h, "[]"), p
	}
	return strings.Trim(t, "[]"), 0
}
