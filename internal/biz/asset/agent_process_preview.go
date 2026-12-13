package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
)

var (
	ErrAgentProcessPreviewUnsupported = errors.New("Agent 不支持即时进程检查")
	ErrAgentProcessPreviewIncomplete  = errors.New("Agent 进程采集不完整")
)

// PreviewAgentProcesses reuses the authenticated Agent transport. It does not
// modify runtime watches, reports, or process restart detection state.
func (uc *HostUseCase) PreviewAgentProcesses(ctx context.Context, host *Host, request agentprocess.Request) (agentprocess.Result, error) {
	if _, _, err := request.Compile(); err != nil {
		return agentprocess.Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	candidates, token, agentModel, err := uc.resolveAgentEndpoints(ctx, host)
	if err != nil {
		return agentprocess.Result{}, err
	}
	body, err := json.Marshal(request)
	if err != nil {
		return agentprocess.Result{}, err
	}
	client := newAgentSnapshotHTTPClient(6*time.Second, time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer client.CloseIdleConnections()
	for _, candidate := range candidates {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(candidate.Endpoint, "/")+agentprocess.PreviewPath, bytes.NewReader(body))
		if err != nil {
			return agentprocess.Result{}, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			continue
		}
		result, resultErr := decodeAgentProcessPreview(resp, request)
		if resultErr == nil {
			uc.rememberAgentEndpoint(ctx, agentModel, candidate.Endpoint)
			return result, nil
		}
		// A responding Agent explicitly declaring an unsupported API or an
		// incomplete scan must not be retried against a different identity.
		return agentprocess.Result{}, resultErr
	}
	return agentprocess.Result{}, fmt.Errorf("无法连接 Agent 即时进程检查接口")
}

func decodeAgentProcessPreview(resp *http.Response, request agentprocess.Request) (agentprocess.Result, error) {
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return agentprocess.Result{}, ErrAgentProcessPreviewUnsupported
	}
	if resp.StatusCode == http.StatusUnprocessableEntity {
		return agentprocess.Result{}, ErrAgentProcessPreviewIncomplete
	}
	if resp.StatusCode != http.StatusOK {
		return agentprocess.Result{}, fmt.Errorf("Agent 即时进程检查返回 %d", resp.StatusCode)
	}
	var result agentprocess.Result
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&result); err != nil {
		return agentprocess.Result{}, ErrAgentProcessPreviewIncomplete
	}
	if !result.ValidFor(request, time.Now(), 30*time.Second) {
		return agentprocess.Result{}, ErrAgentProcessPreviewIncomplete
	}
	return result, nil
}
