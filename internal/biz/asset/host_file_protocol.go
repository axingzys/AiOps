package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/pkg/agentfiles"
)

var (
	ErrHostFileAgentUpgradeRequired = errors.New("请升级 Windows Agent 以启用可靠文件上传")
	ErrHostFileAgentUnavailable     = errors.New("Windows 文件服务不可达，请检查 Agent 和网络连接")
	ErrHostFileTransferNotFound     = errors.New("传输记录不存在或已过期")
	ErrHostFileOutcomeUnknown       = errors.New("上传结果尚未确认，请查询传输状态")
)

// HostFileUploadOptions supplies the metadata necessary for reliable streamed
// uploads. Size is the exact payload length, or -1 for legacy callers that do
// not know it. RequireReliable disables the legacy direct-write fallback.
type HostFileUploadOptions struct {
	TransferID      string
	Size            int64
	RequireReliable bool
}

func (uc *HostUseCase) UploadFileWithOptions(ctx context.Context, hostID uint, reader io.Reader, remotePath, filename, conflictPolicy string, options HostFileUploadOptions) (*HostFileUploadResult, error) {
	policy, err := ParseHostFileConflictPolicy(conflictPolicy)
	if err != nil {
		return nil, err
	}
	if reader == nil {
		return nil, fmt.Errorf("%w: 上传内容不能为空", ErrHostFileInvalidRequest)
	}
	if _, err := SanitizeHostUploadFilename(filename); err != nil {
		return nil, err
	}
	if err := validateHostFileUploadOptions(options); err != nil {
		return nil, err
	}
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, fmt.Errorf("获取主机信息失败: %w", err)
	}
	if uc.shouldUseAgentFileProxy(host) {
		return uc.uploadFileViaAgentOptions(ctx, host, reader, remotePath, filename, policy, options)
	}
	if options.RequireReliable {
		return nil, fmt.Errorf("%w: 桌面文件传输需要绑定 Windows Agent", ErrHostFileInvalidRequest)
	}
	return uc.uploadFileViaSSH(ctx, host, reader, remotePath, filename, policy)
}

func validateHostFileUploadOptions(options HostFileUploadOptions) error {
	if options.Size < -1 {
		return fmt.Errorf("%w: 文件大小无效", ErrHostFileInvalidRequest)
	}
	if options.Size > HostFileMaxUploadBytes {
		return ErrHostFileUploadTooLarge
	}
	if options.TransferID != "" && !validHostFileTransferID(options.TransferID) {
		return fmt.Errorf("%w: transferId 无效", ErrHostFileInvalidRequest)
	}
	return nil
}

func validHostFileTransferID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, ch := range id {
		if ch != '-' && ch != '_' && !(ch >= '0' && ch <= '9') && !(ch >= 'a' && ch <= 'z') && !(ch >= 'A' && ch <= 'Z') {
			return false
		}
	}
	return true
}

// FileCapabilities probes the bound Agent's HTTP endpoint. Heartbeat state
// alone does not demonstrate that the server can reach its file service.
func (uc *HostUseCase) FileCapabilities(ctx context.Context, hostID uint) (*agentfiles.Capabilities, error) {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, fmt.Errorf("获取主机信息失败: %w", err)
	}
	if !uc.shouldUseAgentFileProxy(host) {
		return nil, fmt.Errorf("%w: 桌面文件传输仅支持 Windows Agent", ErrHostFileInvalidRequest)
	}
	_, capabilities, err := uc.resolveAgentFileCapabilities(ctx, host)
	return capabilities, err
}

// agentFileEndpoint keeps the file protocol independent of the connection route.
type agentFileEndpoint struct {
	address string
	token   string
	open    func(context.Context) (net.Conn, error)
}

func (endpoint agentFileEndpoint) do(req *http.Request, timeout time.Duration) (*http.Response, error) {
	if endpoint.token != "" {
		req.Header.Set("Authorization", "Bearer "+endpoint.token)
	}
	client := newAgentFileHTTPClient(timeout)
	if endpoint.open != nil {
		transport := client.Transport.(*http.Transport)
		// HTTP Transport may retain a pending dial after the initiating
		// request is cancelled. A one-shot site stream has one owner.
		transport.DialContext = func(_ context.Context, _, _ string) (net.Conn, error) {
			return endpoint.open(req.Context())
		}
	}
	return client.Do(req)
}

func (uc *HostUseCase) resolveAgentFileCapabilities(ctx context.Context, host *Host) (agentFileEndpoint, *agentfiles.Capabilities, error) {
	endpoint, capabilities, err := uc.resolveAgentFileEndpoint(ctx, host)
	if err != nil || capabilities != nil {
		return endpoint, capabilities, err
	}
	capabilities, err = endpoint.capabilities(ctx)
	if err != nil {
		return agentFileEndpoint{}, nil, fmt.Errorf("%w: %v", ErrHostFileAgentUnavailable, err)
	}
	if !reliableAgentFileCapabilities(capabilities) {
		return agentFileEndpoint{}, nil, ErrHostFileAgentUpgradeRequired
	}
	return endpoint, capabilities, nil
}

// Direct Agents need a probe to choose among address candidates. A site stream
// has an already-bound target and can query an existing receipt in one request.
func (uc *HostUseCase) resolveAgentFileEndpoint(ctx context.Context, host *Host) (agentFileEndpoint, *agentfiles.Capabilities, error) {
	if uc.siteGateway != nil && host.OSType == OSTypeWindows {
		gatewayID, err := uc.siteGateway.SiteRDPGatewayID(ctx, host)
		if err != nil {
			return agentFileEndpoint{}, nil, fmt.Errorf("%w: %v", ErrHostFileAgentUnavailable, err)
		}
		if gatewayID != 0 {
			endpoint, err := uc.siteFileEndpoint(ctx, host, gatewayID)
			return endpoint, nil, err
		}
	}
	return uc.resolveDirectAgentFileCapabilities(ctx, host)
}

func (uc *HostUseCase) siteFileEndpoint(ctx context.Context, host *Host, gatewayID uint) (agentFileEndpoint, error) {
	var token string
	var port int
	if host.AgentSiteGatewayID != 0 {
		var err error
		_, token, port, err = uc.resolveBoundAgent(ctx, host)
		if err != nil {
			return agentFileEndpoint{}, fmt.Errorf("%w: 站点内网主机需要已登记的 Windows Agent: %v", ErrHostFileAgentUnavailable, err)
		}
	}
	return agentFileEndpoint{
		// A logical HTTP authority only. DialContext always opens the bound
		// gateway stream and ignores the HTTP authority.
		address: "http://site-files",
		token:   token,
		open: func(ctx context.Context) (net.Conn, error) {
			return uc.siteGateway.OpenSiteFiles(ctx, host, gatewayID, port)
		},
	}, nil
}

func (uc *HostUseCase) resolveDirectAgentFileCapabilities(ctx context.Context, host *Host) (agentFileEndpoint, *agentfiles.Capabilities, error) {
	candidates, token, _, err := uc.resolveAgentEndpoints(ctx, host)
	if err != nil {
		return agentFileEndpoint{}, nil, fmt.Errorf("%w: %v", ErrHostFileAgentUnavailable, err)
	}
	var lastErr error
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for _, candidate := range candidates {
		endpoint := agentFileEndpoint{address: candidate.Endpoint, token: token}
		capabilities, err := endpoint.capabilities(probeCtx)
		if err == nil {
			return endpoint, capabilities, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return agentFileEndpoint{}, nil, ctx.Err()
		}
		if probeCtx.Err() != nil {
			break
		}
	}
	if lastErr == nil {
		lastErr = errors.New("当前主机缺少可访问的 Agent 地址")
	}
	return agentFileEndpoint{}, nil, fmt.Errorf("%w: %v", ErrHostFileAgentUnavailable, lastErr)
}

func (endpoint agentFileEndpoint) capabilities(ctx context.Context) (*agentfiles.Capabilities, error) {
	timeout := 8 * time.Second
	if endpoint.open != nil {
		timeout = siteTerminalOpenTimeout + 2*time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(endpoint.address, "/")+"/files/capabilities", nil)
	if err != nil {
		return nil, err
	}
	resp, err := endpoint.do(req, timeout)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return &agentfiles.Capabilities{ProtocolVersion: 1, Browse: true, Upload: true, Download: true, MaxUploadBytes: HostFileMaxUploadBytes}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, agentFileResponseError(resp)
	}
	var capabilities agentfiles.Capabilities
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16*1024)).Decode(&capabilities); err != nil {
		return nil, fmt.Errorf("解析 Agent 文件能力失败: %w", err)
	}
	if capabilities.ProtocolVersion < 1 || capabilities.MaxUploadBytes < 1 {
		return nil, errors.New("Agent 文件能力响应无效")
	}
	if capabilities.MaxUploadBytes > HostFileMaxUploadBytes {
		capabilities.MaxUploadBytes = HostFileMaxUploadBytes
	}
	if capabilities.MaxResumableBytes > agentfiles.MaxResumableUploadBytes {
		capabilities.MaxResumableBytes = agentfiles.MaxResumableUploadBytes
	}
	return &capabilities, nil
}

func reliableAgentFileCapabilities(capabilities *agentfiles.Capabilities) bool {
	return capabilities != nil && capabilities.ProtocolVersion >= agentfiles.MinReliableProtocolVersion && capabilities.Upload && capabilities.ReliableCommit && capabilities.Status && capabilities.Cancel
}

func (uc *HostUseCase) uploadFileViaAgentOptions(ctx context.Context, host *Host, reader io.Reader, remotePath, filename string, policy HostFileConflictPolicy, options HostFileUploadOptions) (*HostFileUploadResult, error) {
	endpoint, capabilities, err := uc.resolveAgentFileCapabilities(ctx, host)
	if err != nil {
		return nil, err
	}
	if !reliableAgentFileCapabilities(capabilities) {
		if options.RequireReliable || capabilities.ProtocolVersion >= agentfiles.MinReliableProtocolVersion {
			return nil, ErrHostFileAgentUpgradeRequired
		}
		return uc.uploadFileViaAgentWithAuth(ctx, endpoint, host, reader, remotePath, filename, policy)
	}
	if options.Size > capabilities.MaxUploadBytes {
		return nil, ErrHostFileUploadTooLarge
	}
	return uploadFileViaAgentV2(ctx, endpoint, reader, remotePath, filename, policy, options, capabilities.MaxUploadBytes)
}

func uploadFileViaAgentV2(ctx context.Context, endpoint agentFileEndpoint, reader io.Reader, remotePath, filename string, policy HostFileConflictPolicy, options HostFileUploadOptions, maxBytes int64) (*HostFileUploadResult, error) {
	if err := validateHostFileUploadOptions(options); err != nil {
		return nil, err
	}
	safeName, err := SanitizeHostUploadFilename(filename)
	if err != nil {
		return nil, err
	}
	if options.TransferID == "" {
		options.TransferID = uuid.NewString()
	}
	pr, pw := io.Pipe()
	defer pr.Close()
	writer := multipart.NewWriter(pw)
	type streamResult struct {
		size int64
		err  error
	}
	streamDone := make(chan streamResult, 1)
	go func() {
		var copied int64
		err := func() error {
			fields := [][2]string{{"path", strings.TrimSpace(remotePath)}, {"conflictPolicy", string(policy)}, {"transferId", options.TransferID}}
			if options.Size >= 0 {
				fields = append(fields, [2]string{"size", strconv.FormatInt(options.Size, 10)})
			}
			for _, field := range fields {
				if err := writer.WriteField(field[0], field[1]); err != nil {
					return err
				}
			}
			part, err := writer.CreateFormFile("file", safeName)
			if err != nil {
				return err
			}
			copied, err = io.Copy(part, newHostUploadLimitReader(&contextReader{ctx: ctx, reader: reader}, maxBytes))
			if err != nil {
				return err
			}
			if options.Size >= 0 && copied != options.Size {
				return fmt.Errorf("%w: 文件大小与声明不一致", ErrHostFileInvalidRequest)
			}
			return writer.Close()
		}()
		_ = pw.CloseWithError(err)
		streamDone <- streamResult{size: copied, err: err}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint.address, "/")+"/files/upload", pr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-OpsHub-Conflict-Policy", string(policy))
	resp, err := endpoint.do(req, 30*time.Minute)
	if err != nil {
		select {
		case streamed := <-streamDone:
			if streamed.err != nil && !errors.Is(streamed.err, io.ErrClosedPipe) {
				return nil, fmt.Errorf("上传文件到 Agent 失败: %w", streamed.err)
			}
		default:
		}
		return nil, fmt.Errorf("%w: %w", ErrHostFileOutcomeUnknown, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Prefer a precise local validation error if a truncated request caused
		// the Agent to reject the same stream at the same time.
		select {
		case streamed := <-streamDone:
			if errors.Is(streamed.err, ErrHostFileInvalidRequest) || errors.Is(streamed.err, ErrHostFileUploadTooLarge) {
				return nil, streamed.err
			}
		default:
		}
		return nil, agentFileResponseError(resp)
	}
	var result agentfiles.UploadResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16*1024)).Decode(&result); err != nil {
		return nil, fmt.Errorf("%w: Agent 返回了无效的上传结果", ErrHostFileOutcomeUnknown)
	}
	if result.TransferID != options.TransferID || (result.Status != "uploaded" && result.Status != "skipped") || result.Filename == "" || result.RemotePath == "" || result.Size < 0 {
		return nil, fmt.Errorf("%w: Agent 上传回执不完整或不匹配", ErrHostFileOutcomeUnknown)
	}
	if result.Status == "uploaded" {
		select {
		case streamed := <-streamDone:
			if streamed.err != nil {
				return nil, streamed.err
			}
			if result.Size != streamed.size {
				return nil, fmt.Errorf("%w: Agent 回执文件大小不匹配", ErrHostFileOutcomeUnknown)
			}
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: %w", ErrHostFileOutcomeUnknown, ctx.Err())
		case <-time.After(2 * time.Second):
			return nil, fmt.Errorf("%w: Agent 提前返回了上传结果", ErrHostFileOutcomeUnknown)
		}
	}
	transport := "agent"
	if endpoint.open != nil {
		transport = "site-gateway"
	}
	return &HostFileUploadResult{Status: result.Status, TransferID: result.TransferID, Filename: result.Filename, RemotePath: result.RemotePath, Size: result.Size, ConflictPolicy: HostFileConflictPolicy(result.ConflictPolicy), Transport: transport, Atomic: result.Atomic}, nil
}

func (uc *HostUseCase) GetFileTransfer(ctx context.Context, hostID uint, transferID string) (*agentfiles.Transfer, error) {
	return uc.agentFileTransfer(ctx, hostID, transferID, http.MethodGet)
}

func (uc *HostUseCase) CancelFileTransfer(ctx context.Context, hostID uint, transferID string) (*agentfiles.Transfer, error) {
	return uc.agentFileTransfer(ctx, hostID, transferID, http.MethodDelete)
}

func (uc *HostUseCase) agentFileTransfer(ctx context.Context, hostID uint, transferID, method string) (*agentfiles.Transfer, error) {
	if !validHostFileTransferID(transferID) {
		return nil, fmt.Errorf("%w: transferId 无效", ErrHostFileInvalidRequest)
	}
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, fmt.Errorf("获取主机信息失败: %w", err)
	}
	if !uc.shouldUseAgentFileProxy(host) {
		return nil, fmt.Errorf("%w: 传输状态仅支持 Windows Agent", ErrHostFileInvalidRequest)
	}
	endpoint, capabilities, err := uc.resolveAgentFileEndpoint(ctx, host)
	if err != nil {
		return nil, err
	}
	if capabilities != nil && (!capabilities.Status || (method == http.MethodDelete && !capabilities.Cancel)) {
		return nil, ErrHostFileAgentUpgradeRequired
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(endpoint.address, "/")+"/files/transfers/"+transferID, nil)
	if err != nil {
		return nil, err
	}
	resp, err := endpoint.do(req, siteTerminalOpenTimeout+2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("查询 Agent 传输状态失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrHostFileTransferNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, agentFileResponseError(resp)
	}
	var transfer agentfiles.Transfer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16*1024)).Decode(&transfer); err != nil {
		return nil, fmt.Errorf("解析 Agent 传输状态失败: %w", err)
	}
	if transfer.TransferID != transferID || transfer.Status == "" {
		return nil, errors.New("Agent 传输状态回执不匹配")
	}
	if endpoint.open != nil {
		transfer.Transport = "site-gateway"
	}
	return &transfer, nil
}

// HostFileOffsetMismatchError carries the Agent's authoritative transfer offset on HTTP 409.
type HostFileOffsetMismatchError struct {
	Transfer *agentfiles.Transfer
}

func (e *HostFileOffsetMismatchError) Error() string {
	if e != nil && e.Transfer != nil {
		return fmt.Sprintf("分片偏移量不匹配，服务端当前偏移为 %d", e.Transfer.Offset)
	}
	return "分片偏移量不匹配"
}

func (uc *HostUseCase) InitResumableFileUpload(ctx context.Context, hostID uint, initReq agentfiles.ResumableInitRequest) (*agentfiles.Transfer, error) {
	if !validHostFileTransferID(initReq.TransferID) {
		return nil, fmt.Errorf("%w: transferId 无效", ErrHostFileInvalidRequest)
	}
	if _, err := SanitizeHostUploadFilename(initReq.Filename); err != nil {
		return nil, err
	}
	policy, err := ParseHostFileConflictPolicy(initReq.ConflictPolicy)
	if err != nil {
		return nil, err
	}
	initReq.ConflictPolicy = string(policy)
	if initReq.Size < 0 {
		return nil, fmt.Errorf("%w: 文件大小无效", ErrHostFileInvalidRequest)
	}
	if initReq.Size > agentfiles.MaxResumableUploadBytes {
		return nil, ErrHostFileUploadTooLarge
	}

	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, fmt.Errorf("获取主机信息失败: %w", err)
	}
	if !uc.shouldUseAgentFileProxy(host) {
		return nil, fmt.Errorf("%w: 断点续传需要绑定 Windows Agent", ErrHostFileInvalidRequest)
	}
	endpoint, capabilities, err := uc.resolveAgentFileEndpoint(ctx, host)
	if err != nil {
		return nil, err
	}
	if capabilities != nil && (!capabilities.ResumableUpload || capabilities.ProtocolVersion < 3) {
		return nil, ErrHostFileAgentUpgradeRequired
	}

	payload, err := json.Marshal(initReq)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimRight(endpoint.address, "/")+"/files/transfers/"+initReq.TransferID, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := endpoint.do(req, siteTerminalOpenTimeout+10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrHostFileAgentUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return nil, ErrHostFileAgentUpgradeRequired
	}
	if resp.StatusCode != http.StatusOK {
		return nil, agentFileResponseError(resp)
	}
	var transfer agentfiles.Transfer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16*1024)).Decode(&transfer); err != nil {
		return nil, fmt.Errorf("解析断点续传会话失败: %w", err)
	}
	if transfer.TransferID != initReq.TransferID || transfer.Status == "" {
		return nil, errors.New("Agent 断点续传回执不匹配")
	}
	if endpoint.open != nil {
		transfer.Transport = "site-gateway"
	}
	return &transfer, nil
}

func (uc *HostUseCase) AppendResumableFileChunk(ctx context.Context, hostID uint, transferID string, offset, contentLength int64, chunkSha256 string, body io.Reader) (*agentfiles.Transfer, int, error) {
	if !validHostFileTransferID(transferID) {
		return nil, 0, fmt.Errorf("%w: transferId 无效", ErrHostFileInvalidRequest)
	}
	if offset < 0 {
		return nil, 0, fmt.Errorf("%w: 分片偏移量无效", ErrHostFileInvalidRequest)
	}
	if contentLength < 0 || contentLength > agentfiles.MaxResumableChunkBytes {
		return nil, 0, ErrHostFileUploadTooLarge
	}

	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, 0, fmt.Errorf("获取主机信息失败: %w", err)
	}
	if !uc.shouldUseAgentFileProxy(host) {
		return nil, 0, fmt.Errorf("%w: 断点续传需要绑定 Windows Agent", ErrHostFileInvalidRequest)
	}
	endpoint, capabilities, err := uc.resolveAgentFileEndpoint(ctx, host)
	if err != nil {
		return nil, 0, err
	}
	if capabilities != nil && (!capabilities.ResumableUpload || capabilities.ProtocolVersion < 3) {
		return nil, 0, ErrHostFileAgentUpgradeRequired
	}

	streamReader := io.LimitReader(&contextReader{ctx: ctx, reader: body}, agentfiles.MaxResumableChunkBytes+1)
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, strings.TrimRight(endpoint.address, "/")+"/files/transfers/"+transferID, streamReader)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Upload-Offset", strconv.FormatInt(offset, 10))
	if chunkSha256 != "" {
		req.Header.Set("X-Chunk-Sha256", chunkSha256)
	}
	if contentLength >= 0 {
		req.ContentLength = contentLength
	}

	resp, err := endpoint.do(req, 10*time.Minute)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrHostFileOutcomeUnknown, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusConflict {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
		var mismatchTransfer agentfiles.Transfer
		if json.Unmarshal(raw, &mismatchTransfer) == nil && mismatchTransfer.TransferID == transferID {
			if endpoint.open != nil {
				mismatchTransfer.Transport = "site-gateway"
			}
			return nil, http.StatusConflict, &HostFileOffsetMismatchError{Transfer: &mismatchTransfer}
		}
		return nil, http.StatusConflict, fmt.Errorf("%w: %s", ErrHostFileConflict, strings.TrimSpace(string(raw)))
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return nil, resp.StatusCode, agentFileResponseError(resp)
	}

	var transfer agentfiles.Transfer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16*1024)).Decode(&transfer); err != nil {
		return nil, 0, fmt.Errorf("%w: Agent 返回了无效的分片回执", ErrHostFileOutcomeUnknown)
	}
	if transfer.TransferID != transferID || transfer.Status == "" {
		return nil, 0, fmt.Errorf("%w: Agent 分片回执不匹配", ErrHostFileOutcomeUnknown)
	}
	if endpoint.open != nil {
		transfer.Transport = "site-gateway"
	}
	return &transfer, resp.StatusCode, nil
}

func agentFileResponseError(resp *http.Response) error {
	message := readAgentFileError(resp.Body)
	switch resp.StatusCode {
	case http.StatusBadRequest:
		return fmt.Errorf("%w: %s", ErrHostFileInvalidRequest, message)
	case http.StatusConflict:
		return fmt.Errorf("%w: %s", ErrHostFileConflict, message)
	case http.StatusRequestEntityTooLarge:
		return fmt.Errorf("%w: %s", ErrHostFileUploadTooLarge, message)
	default:
		return fmt.Errorf("Agent 文件服务返回 %d: %s", resp.StatusCode, message)
	}
}
