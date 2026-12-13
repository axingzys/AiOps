package server

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
)

type TerminalSessionValidator func(context.Context, *rbacservice.JwtClaims) error

// Snapshot the authorized human identity while the HTTP request is still
// handled. The WebSocket watchdog never reads Gin context from a goroutine.
func (h *ResourceHandler) terminalSessionCheck(c *gin.Context, actor uint) (func(context.Context) error, bool) {
	validate := h.validateTerminalSession
	if validate == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "终端会话校验暂不可用"})
		return nil, false
	}
	claims := rbacservice.GetSessionClaims(c)
	if claims == nil || actor == 0 || claims.UserID != actor {
		c.JSON(http.StatusUnauthorized, gin.H{"code": 401, "message": "登录会话无效"})
		return nil, false
	}
	session := *claims
	return func(ctx context.Context) error { return validate(ctx, &session) }, true
}

func monitorTerminalAccess(ctx context.Context, check func(context.Context) error, closeSession func()) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	watchTerminalAccess(ctx, ticker.C, check, closeSession)
}

// The injected tick and callbacks keep revocation behavior deterministic.
func watchTerminalAccess(ctx context.Context, ticks <-chan time.Time, check func(context.Context) error, closeSession func()) {
	for {
		select {
		case <-ctx.Done():
			return
		case _, open := <-ticks:
			if !open || ctx.Err() != nil {
				return
			}
			reviewCtx, cancelReview := context.WithTimeout(ctx, 5*time.Second)
			// Close the session even if the authorization backend stops responding.
			result := make(chan error, 1)
			go func() { result <- check(reviewCtx) }()
			var err error
			select {
			case err = <-result:
			case <-reviewCtx.Done():
				err = reviewCtx.Err()
			}
			cancelReview()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				closeSession()
				return
			}
		}
	}
}
