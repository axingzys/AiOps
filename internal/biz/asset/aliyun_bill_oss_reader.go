// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

package asset

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
)

const (
	aliyunBillOSSHTTPTimeout      = 45 * time.Second
	aliyunBillOSSMaxObjectBytes   = 64 << 20
	aliyunBillOSSMaxScanObjects   = 2000
	aliyunBillOSSMaxListedObjects = 5000
)

type aliyunBillOSSReader struct {
	httpClient *http.Client
}

func NewAliyunBillOSSReader() AliyunBillOSSReader {
	return &aliyunBillOSSReader{httpClient: &http.Client{Timeout: aliyunBillOSSHTTPTimeout}}
}

func (r *aliyunBillOSSReader) List(ctx context.Context, account *CloudAccount, source *AliyunBillOSSSource, billingMonth string) ([]AliyunBillOSSObject, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	endpoint, err := normalizeAliyunBillOSSEndpoint(source)
	if err != nil {
		return nil, err
	}
	if account == nil || strings.TrimSpace(account.AccessKey) == "" || strings.TrimSpace(account.SecretKey) == "" {
		return nil, fmt.Errorf("阿里云 OSS 账单来源缺少读取账号凭据")
	}
	client, err := oss.New(endpoint, account.AccessKey, account.SecretKey, oss.HTTPClient(r.httpClient))
	if err != nil {
		return nil, fmt.Errorf("创建阿里云 OSS 读取客户端失败: %w", err)
	}
	bucket, err := client.Bucket(strings.TrimSpace(source.Bucket))
	if err != nil {
		return nil, fmt.Errorf("打开阿里云 OSS 账单 Bucket 失败: %w", err)
	}

	prefix, err := normalizeAliyunBillOSSPrefix(source.PathPrefix)
	if err != nil {
		return nil, err
	}
	monthToken := strings.ReplaceAll(strings.TrimSpace(billingMonth), "-", "")
	// Version-2 files use {prefix}/{YYYYMM}/{delivery-time}/ by default. Start
	// there so an old, broad prefix cannot accidentally enumerate a bucket.
	// Legacy files can remain directly under the configured prefix, so fall back
	// once only when the month directory has no suitable objects.
	monthPrefix := prefix + monthToken + "/"
	objects, err := r.listPrefix(ctx, bucket, monthPrefix, prefix, monthToken)
	if err != nil {
		return nil, err
	}
	if len(objects) == 0 && monthPrefix != prefix {
		objects, err = r.listPrefix(ctx, bucket, prefix, prefix, monthToken)
		if err != nil {
			return nil, err
		}
	}
	return objects, nil
}

func (r *aliyunBillOSSReader) listPrefix(ctx context.Context, bucket *oss.Bucket, listPrefix, allowedPrefix, monthToken string) ([]AliyunBillOSSObject, error) {
	if bucket == nil {
		return nil, fmt.Errorf("阿里云 OSS Bucket 不能为空")
	}
	objects := make([]AliyunBillOSSObject, 0)
	continuation := ""
	listed := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		result, err := bucket.ListObjectsV2(
			oss.Prefix(listPrefix),
			oss.ContinuationToken(continuation),
			oss.MaxKeys(1000),
		)
		if err != nil {
			return nil, fmt.Errorf("列举阿里云 OSS 账单文件失败: %w", err)
		}
		for _, item := range result.Objects {
			listed++
			if listed > aliyunBillOSSMaxListedObjects {
				return nil, fmt.Errorf("OSS 账单目录对象超过 %d 个；请缩小来源目录", aliyunBillOSSMaxListedObjects)
			}
			key := strings.TrimSpace(item.Key)
			if !aliyunBillOSSObjectAllowed(key, allowedPrefix, monthToken) {
				continue
			}
			objects = append(objects, AliyunBillOSSObject{
				Key:          key,
				ETag:         strings.Trim(strings.TrimSpace(item.ETag), "\""),
				Size:         item.Size,
				LastModified: item.LastModified.UTC(),
			})
			if len(objects) > aliyunBillOSSMaxScanObjects {
				return nil, fmt.Errorf("账期候选 OSS 账单文件超过 %d 个；请缩小来源目录", aliyunBillOSSMaxScanObjects)
			}
		}
		if !result.IsTruncated || strings.TrimSpace(result.NextContinuationToken) == "" {
			break
		}
		continuation = result.NextContinuationToken
	}
	return objects, nil
}

func (r *aliyunBillOSSReader) Read(ctx context.Context, account *CloudAccount, source *AliyunBillOSSSource, object AliyunBillOSSObject) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	endpoint, err := normalizeAliyunBillOSSEndpoint(source)
	if err != nil {
		return nil, err
	}
	prefix, err := normalizeAliyunBillOSSPrefix(source.PathPrefix)
	if err != nil {
		return nil, err
	}
	if !aliyunBillOSSObjectAllowed(strings.TrimSpace(object.Key), prefix, "") {
		return nil, fmt.Errorf("OSS 账单文件不在配置目录内")
	}
	if object.Size > aliyunBillOSSMaxObjectBytes {
		return nil, fmt.Errorf("OSS 账单文件超过 %d MiB 安全上限", aliyunBillOSSMaxObjectBytes>>20)
	}
	if account == nil || strings.TrimSpace(account.AccessKey) == "" || strings.TrimSpace(account.SecretKey) == "" {
		return nil, fmt.Errorf("阿里云 OSS 账单来源缺少读取账号凭据")
	}
	client, err := oss.New(endpoint, account.AccessKey, account.SecretKey, oss.HTTPClient(r.httpClient))
	if err != nil {
		return nil, fmt.Errorf("创建阿里云 OSS 读取客户端失败: %w", err)
	}
	bucket, err := client.Bucket(strings.TrimSpace(source.Bucket))
	if err != nil {
		return nil, fmt.Errorf("打开阿里云 OSS 账单 Bucket 失败: %w", err)
	}
	reader, err := bucket.GetObject(strings.TrimSpace(object.Key))
	if err != nil {
		return nil, fmt.Errorf("读取阿里云 OSS 账单文件失败: %w", err)
	}
	defer reader.Close()
	content, err := io.ReadAll(io.LimitReader(reader, aliyunBillOSSMaxObjectBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取阿里云 OSS 账单文件内容失败: %w", err)
	}
	if len(content) > aliyunBillOSSMaxObjectBytes {
		return nil, fmt.Errorf("OSS 账单文件超过 %d MiB 安全上限", aliyunBillOSSMaxObjectBytes>>20)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return content, nil
}

func normalizeAliyunBillOSSEndpoint(source *AliyunBillOSSSource) (string, error) {
	if source == nil {
		return "", fmt.Errorf("阿里云 OSS 账单来源不能为空")
	}
	endpoint := strings.TrimSpace(source.Endpoint)
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed == nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return "", fmt.Errorf("阿里云 OSS Endpoint 必须是 HTTPS 域名，例如 https://oss-cn-hangzhou.aliyuncs.com")
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return "", fmt.Errorf("阿里云 OSS Endpoint 仅允许默认 HTTPS 端口或 443")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" || !strings.HasSuffix(host, ".aliyuncs.com") {
		return "", fmt.Errorf("阿里云 OSS Endpoint 必须使用 aliyuncs.com 官方域名")
	}
	return "https://" + parsed.Host, nil
}

func normalizeAliyunBillOSSPrefix(value string) (string, error) {
	prefix := strings.Trim(strings.TrimSpace(value), "/")
	if strings.Contains(prefix, "\\") || strings.Contains(prefix, "..") {
		return "", fmt.Errorf("阿里云 OSS 账单目录不能包含 .. 或反斜杠")
	}
	if prefix == "" {
		return "", fmt.Errorf("阿里云 OSS 账单目录前缀不能为空")
	}
	cleaned := path.Clean(prefix)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("阿里云 OSS 账单目录无效")
	}
	return cleaned + "/", nil
}

func aliyunBillOSSObjectAllowed(key, prefix, monthToken string) bool {
	key = strings.Trim(strings.TrimSpace(key), "/")
	if key == "" || strings.Contains(key, "\\") || strings.Contains(key, "..") {
		return false
	}
	if prefix != "" && !strings.HasPrefix(key, prefix) {
		return false
	}
	lowerKey := strings.ToLower(key)
	if !strings.HasSuffix(lowerKey, ".csv") && !strings.HasSuffix(lowerKey, ".zip") {
		return false
	}
	return monthToken == "" || strings.Contains(key, monthToken)
}
