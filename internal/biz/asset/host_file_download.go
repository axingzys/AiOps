package asset

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type HostFileDownloadStream struct {
	Body          io.ReadCloser
	StatusCode    int
	ContentLength int64
	ContentRange  string
	ETag          string
	LastModified  string
	AcceptRanges  string
}

// OpenFileDownload preserves the Agent's declared size, so an interrupted
// desktop download is observable as an incomplete HTTP response to the browser.
// Desktop downloads currently cover individual files; host directory archives
// continue to use DownloadFile.
func (uc *HostUseCase) OpenFileDownload(ctx context.Context, hostID uint, remotePath string) (io.ReadCloser, int64, error) {
	stream, err := uc.OpenFileDownloadWithRange(ctx, hostID, remotePath, "", "")
	if err != nil {
		return nil, 0, err
	}
	return stream.Body, stream.ContentLength, nil
}

func (uc *HostUseCase) OpenFileDownloadWithRange(ctx context.Context, hostID uint, remotePath, rangeHeader, ifRangeHeader string) (*HostFileDownloadStream, error) {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, err
	}
	if !uc.shouldUseAgentFileProxy(host) {
		return nil, fmt.Errorf("%w: 需要 Windows Agent", ErrHostFileInvalidRequest)
	}
	endpoint, capabilities, err := uc.resolveAgentFileCapabilities(ctx, host)
	if err != nil {
		return nil, err
	}
	if capabilities.ProtocolVersion < 2 {
		return nil, ErrHostFileAgentUpgradeRequired
	}
	if !capabilities.Download {
		return nil, fmt.Errorf("%w: 该主机当前仅支持上传", ErrHostFileInvalidRequest)
	}
	return openAgentFileDownloadStream(ctx, endpoint, remotePath, rangeHeader, ifRangeHeader)
}

func openAgentFileDownload(ctx context.Context, endpoint agentFileEndpoint, remotePath string) (io.ReadCloser, int64, error) {
	stream, err := openAgentFileDownloadStream(ctx, endpoint, remotePath, "", "")
	if err != nil {
		return nil, 0, err
	}
	return stream.Body, stream.ContentLength, nil
}

func openAgentFileDownloadStream(ctx context.Context, endpoint agentFileEndpoint, remotePath, rangeHeader, ifRangeHeader string) (*HostFileDownloadStream, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(endpoint.address, "/")+"/files/download?"+url.Values{"path": []string{remotePath}}.Encode(), nil)
	if err != nil {
		return nil, err
	}
	if trimmedRange := strings.TrimSpace(rangeHeader); trimmedRange != "" {
		req.Header.Set("Range", trimmedRange)
		if trimmedIfRange := strings.TrimSpace(ifRangeHeader); trimmedIfRange != "" {
			req.Header.Set("If-Range", trimmedIfRange)
		}
	}
	resp, err := endpoint.do(req, 30*time.Minute)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		defer resp.Body.Close()
		return nil, fmt.Errorf("%w: 请求的断点下载范围超出文件大小", ErrHostFileInvalidRequest)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		defer resp.Body.Close()
		return nil, agentFileResponseError(resp)
	}
	if resp.ContentLength < 0 {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w: Agent 未提供下载文件大小", ErrHostFileInvalidRequest)
	}
	return &HostFileDownloadStream{
		Body:          resp.Body,
		StatusCode:    resp.StatusCode,
		ContentLength: resp.ContentLength,
		ContentRange:  resp.Header.Get("Content-Range"),
		ETag:          resp.Header.Get("ETag"),
		LastModified:  resp.Header.Get("Last-Modified"),
		AcceptRanges:  resp.Header.Get("Accept-Ranges"),
	}, nil
}
