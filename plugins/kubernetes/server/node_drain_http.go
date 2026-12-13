package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func (h *ResourceHandler) handleNodeDrains(c *gin.Context, clusterID int, nodeNames []string, options NodeDrainOptions, batch bool) {
	if clusterID <= 0 || len(nodeNames) == 0 || len(nodeNames) > 20 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请指定有效集群和 1 至 20 个节点"})
		return
	}
	seen := make(map[string]bool, len(nodeNames))
	for _, name := range nodeNames {
		if strings.TrimSpace(name) == "" || name != strings.TrimSpace(name) || seen[name] {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "节点名称不能为空、包含首尾空格或重复"})
			return
		}
		seen[name] = true
	}
	settings, err := options.settings()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	client, err := h.clusterService.GetClientsetForUser(c.Request.Context(), uint(clusterID), userID)
	if err != nil {
		if !h.handleGetClientsetError(c, err) {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群客户端失败: " + err.Error()})
		}
		return
	}
	// One bounded request budget for the entire batch, not N independent waits.
	ctx, cancel := context.WithTimeout(c.Request.Context(), settings.timeout)
	defer cancel()
	writeNodeDrainResponse(c, drainNodes(ctx, client, nodeNames, settings), batch)
}

func writeNodeDrainResponse(c *gin.Context, results []NodeDrainResult, batch bool) {
	if !batch {
		result := results[0]
		status, code := http.StatusOK, 0
		if !result.Success {
			status = http.StatusConflict
			if result.TimedOut {
				status = http.StatusGatewayTimeout
			}
			code = status
		}
		c.JSON(status, gin.H{"code": code, "message": result.Message, "data": result})
		return
	}
	failed := 0
	for _, result := range results {
		if !result.Success {
			failed++
		}
	}
	status, code, message := http.StatusOK, 0, "批量节点排空完成；节点保持不可调度，未校验替代副本就绪状态"
	if failed > 0 {
		status, code, message = http.StatusMultiStatus, http.StatusMultiStatus, "批量排空未全部完成，请查看逐节点及逐 Pod 结果"
	}
	c.JSON(status, gin.H{"code": code, "message": message, "data": gin.H{"success": failed == 0, "failedNodes": failed, "results": results}})
}
