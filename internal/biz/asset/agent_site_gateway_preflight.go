package asset

import (
	"context"
	"strings"
	"time"
)

const (
	SitePreflightKindMaintenance = "maintenance"
	SitePreflightKindDesktop     = "desktop"

	SitePreflightStatusPassed = "passed"
	SitePreflightStatusFailed = "failed"

	sitePreflightMessageMaxRunes = 480
	sitePreflightSaveTimeout     = 3 * time.Second
)

// AgentSitePreflight stores the latest site-gateway preflight snapshot per
// (gateway, host, kind) so operators retain check outcomes and error details
// across page reloads and multi-user troubleshooting.
type AgentSitePreflight struct {
	ID        uint      `gorm:"primaryKey"`
	GatewayID uint      `gorm:"not null;uniqueIndex:idx_agent_site_preflight_key,priority:1;index"`
	HostID    uint      `gorm:"not null;uniqueIndex:idx_agent_site_preflight_key,priority:2;index"`
	Kind      string    `gorm:"size:16;not null;uniqueIndex:idx_agent_site_preflight_key,priority:3"`
	Status    string    `gorm:"size:16;not null"`
	Message   string    `gorm:"size:500"`
	CheckedAt time.Time `gorm:"not null"`
	UpdatedAt time.Time
}

func (AgentSitePreflight) TableName() string { return "asset_agent_site_preflights" }

type SiteGatewayPreflightResult struct {
	Status    string    `json:"status"`
	Message   string    `json:"message,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
}

type SiteGatewayPreflightRepo interface {
	UpsertSitePreflight(ctx context.Context, record *AgentSitePreflight) error
	ListSitePreflightsByGateway(ctx context.Context, gatewayID uint) ([]AgentSitePreflight, error)
	ListDesktopPreflights(ctx context.Context) ([]AgentSitePreflight, error)
	DeleteSitePreflightsByGateway(ctx context.Context, gatewayID uint) error
	DeleteSitePreflightsByHost(ctx context.Context, hostID uint) error
}

func (uc *AgentUseCase) SetSiteGatewayPreflightRepo(repo SiteGatewayPreflightRepo) {
	uc.siteGatewayPreflightRepo = repo
}

func truncateSitePreflightMessage(message string) string {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	if len(runes) <= sitePreflightMessageMaxRunes {
		return trimmed
	}
	return string(runes[:sitePreflightMessageMaxRunes]) + "…"
}

func saveSitePreflightRecord(ctx context.Context, repo SiteGatewayPreflightRepo, gatewayID, hostID uint, kind, status, message string) {
	if repo == nil || gatewayID == 0 || hostID == 0 {
		return
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sitePreflightSaveTimeout)
	defer cancel()
	now := time.Now().Truncate(time.Millisecond)
	_ = repo.UpsertSitePreflight(saveCtx, &AgentSitePreflight{
		GatewayID: gatewayID,
		HostID:    hostID,
		Kind:      kind,
		Status:    status,
		Message:   truncateSitePreflightMessage(message),
		CheckedAt: now,
		UpdatedAt: now,
	})
}

func (uc *AgentUseCase) clearGatewayPreflights(ctx context.Context, gatewayID uint) {
	if uc.siteGatewayPreflightRepo == nil || gatewayID == 0 {
		return
	}
	cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sitePreflightSaveTimeout)
	defer cancel()
	_ = uc.siteGatewayPreflightRepo.DeleteSitePreflightsByGateway(cleanCtx, gatewayID)
}

func (uc *AgentUseCase) clearHostPreflights(ctx context.Context, hostID uint) {
	if uc.siteGatewayPreflightRepo == nil || hostID == 0 {
		return
	}
	cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sitePreflightSaveTimeout)
	defer cancel()
	_ = uc.siteGatewayPreflightRepo.DeleteSitePreflightsByHost(cleanCtx, hostID)
}

func (uc *AgentUseCase) SiteGatewayHostPreflights(ctx context.Context, gatewayID uint) (map[uint]map[string]*SiteGatewayPreflightResult, error) {
	if uc.siteGatewayPreflightRepo == nil || gatewayID == 0 {
		return nil, nil
	}
	rows, err := uc.siteGatewayPreflightRepo.ListSitePreflightsByGateway(ctx, gatewayID)
	if err != nil {
		return nil, err
	}
	byHost := make(map[uint]map[string]*SiteGatewayPreflightResult)
	for _, row := range rows {
		if row.Status != SitePreflightStatusPassed && row.Status != SitePreflightStatusFailed {
			continue
		}
		if byHost[row.HostID] == nil {
			byHost[row.HostID] = make(map[string]*SiteGatewayPreflightResult, 2)
		}
		byHost[row.HostID][row.Kind] = &SiteGatewayPreflightResult{
			Status:    row.Status,
			Message:   row.Message,
			CheckedAt: row.CheckedAt,
		}
	}
	return byHost, nil
}
