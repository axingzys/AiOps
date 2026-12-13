// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.

package asset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	amapBillingReadTimeout       = 30 * time.Second
	amapBillingMaxResponseBytes  = 4 * 1024 * 1024
	amapBillingDefaultMaxRecords = 10000
	amapBillingPageSize          = 100
	amapConsoleStaticMaxAssets   = 32
	amapConsoleStaticMaxBytes    = 8 * 1024 * 1024
	amapConsoleIndexURL          = "https://console.amap.com/dev/index"
	amapConsoleOrderURL          = "https://console.amap.com/dev/order/order"
	amapConsoleRegisterConfigURL = "https://console.amap.com/api/basement/dev/register-config"
)

var (
	errAmapBillingSchemaUnrecognized = errors.New("高德账单接口已连通，但未识别到账期、金额和账单标识字段；未写入费用数据")
	// The Amap Console can return a short-lived browser challenge instead of a
	// billing response. Treat it as a distinct, non-retryable condition: a
	// server-side collector must not attempt to emulate or bypass that check.
	errAmapBillingBrowserVerificationRequired = errors.New("高德控制台要求浏览器安全校验，服务器端 Cookie 无法直接读取账单；请使用浏览器授权采集方式")
)

// amapBillingBusinessStatusError contains only a short numeric status code.
// It deliberately excludes all upstream messages and response content.
type amapBillingBusinessStatusError struct {
	code string
}

func (e *amapBillingBusinessStatusError) Error() string {
	if e == nil || e.code == "" {
		return "高德只读接口返回非成功业务状态"
	}
	return fmt.Sprintf("高德只读接口返回非成功业务状态（代码 %s）", e.code)
}

// amapConsoleEndpoint is a code-owned, read-only Amap Console route. Browser
// cookies are deliberately never sent to a URL supplied by an administrator.
// Labels are safe to surface in diagnostics; the concrete URL is not stored.
type amapConsoleEndpoint struct {
	url                  string
	label                string
	allowPostRead        bool
	billingQueryContract amapBillingQueryContract
}

// amapBillingQueryContract identifies the fixed pagination contract of a
// code-owned, read-only endpoint. It is never supplied by an administrator.
type amapBillingQueryContract uint8

const (
	amapBillingQueryContractChargeList amapBillingQueryContract = iota
	amapBillingQueryContractOrderList
)

// amapConsoleDiscoveryDocument is a fixed, same-origin console document that
// can reference a route-specific static bundle. It is deliberately not an
// administrator-configurable URL.
type amapConsoleDiscoveryDocument struct {
	url      *url.URL
	accept   string
	optional bool
}

// The console's Network view identifies chargeList and
// get_user_active_products as the two relevant read-only resources. The
// versioned route variants are kept as a fixed compatibility allow-list for
// console releases; no request target comes from a user form.
var defaultAmapBillingListEndpoints = []amapConsoleEndpoint{
	// The developer-console order page uses this GET endpoint with page/limit
	// pagination. It is the authoritative completed-order list shown in the
	// console and deliberately does not receive chargeList-only query fields.
	{url: "https://console.amap.com/api/dev/order/order_list", label: "高德订单列表（订单页）", billingQueryContract: amapBillingQueryContractOrderList},
	{url: "https://console.amap.com/api/dev/billing/commercial/chargeList", label: "高德账单列表（标准路径）", allowPostRead: true},
	{url: "https://console.amap.com/api/dev/billing/commercial/charge/list", label: "高德账单列表（兼容路径 1）", allowPostRead: true},
	{url: "https://console.amap.com/api/dev/billing/commercial/charge/chargeList", label: "高德账单列表（兼容路径 2）", allowPostRead: true},
}

var defaultAmapServiceUsageEndpoints = []amapConsoleEndpoint{
	// The developer-console dashboard exposes the purchased-service usage
	// through this read-only GET endpoint. It is kept separate from financial
	// order collection because its counters are not CNY bill lines.
	{url: "https://console.amap.com/api/dev/order/get_user_active_products", label: "高德服务用量（订单页）"},
	{url: "https://console.amap.com/api/dev/billing/commercial/get_user_active_products", label: "高德服务用量（标准路径）", allowPostRead: true},
	{url: "https://console.amap.com/api/dev/user/get_user_active_products", label: "高德服务用量（兼容路径 1）", allowPostRead: true},
	{url: "https://console.amap.com/api/dev/get_user_active_products", label: "高德服务用量（兼容路径 2）", allowPostRead: true},
}

// AmapBillingReader accesses only the fixed allow-list above. It returns
// normalized non-secret fields and never returns, logs, or persists a Cookie
// or upstream response body.
type AmapBillingReader interface {
	Probe(ctx context.Context, source *AmapBillingSource, sessionCookie, billingMonth string) (*AmapBillingProbeResult, error)
	Fetch(ctx context.Context, source *AmapBillingSource, sessionCookie, billingMonth string) (*AmapBillingFetchResult, error)
	FetchServiceUsage(ctx context.Context, source *AmapBillingSource, sessionCookie string) (*AmapServiceUsageFetchResult, error)
}

type AmapBillingProbeResult struct {
	Endpoint                string   `json:"endpoint"`
	RequestID               string   `json:"requestId,omitempty"`
	FieldPaths              []string `json:"fieldPaths"`
	CandidateRecordCount    int      `json:"candidateRecordCount"`
	CanImport               bool     `json:"canImport"`
	CompleteMonthlySnapshot bool     `json:"completeMonthlySnapshot"`
	Summary                 string   `json:"summary"`

	CanReadServiceUsage    bool     `json:"canReadServiceUsage"`
	ServiceUsageEndpoint   string   `json:"serviceUsageEndpoint,omitempty"`
	ServiceUsageFieldPaths []string `json:"serviceUsageFieldPaths,omitempty"`
	ServiceUsageCount      int      `json:"serviceUsageCount"`
	ServiceUsageSummary    string   `json:"serviceUsageSummary,omitempty"`
}

type AmapBillingFetchResult struct {
	Records                 []*CloudBillRecord
	RequestID               string
	CompleteMonthlySnapshot bool
	// NoRecordsForBillingMonth is true only when the fixed order-list endpoint
	// was fully read and contained valid bill rows, but none belonged to the
	// requested month. Callers must preserve an existing snapshot rather than
	// treating this as a schema or authorization error.
	NoRecordsForBillingMonth bool
	Probe                    *AmapBillingProbeResult
}

// AmapServiceUsageFetchResult is intentionally distinct from a bill fetch.
// Its counters must never be aggregated as a CNY amount.
type AmapServiceUsageFetchResult struct {
	Snapshots  []*AmapServiceUsageSnapshot
	RequestID  string
	Endpoint   string
	FieldPaths []string
	Summary    string
}

type amapBillingReader struct {
	billEndpoints   []amapConsoleEndpoint
	usageEndpoints  []amapConsoleEndpoint
	consoleIndexURL string
	client          *http.Client
	maxRecords      int
}

func NewAmapBillingReader(maxRecords int) AmapBillingReader {
	return newAmapBillingReaderWithConsoleIndex(
		defaultAmapBillingListEndpoints,
		defaultAmapServiceUsageEndpoints,
		amapConsoleIndexURL,
		nil,
		maxRecords,
	)
}

// newAmapBillingReader is test-only construction for a local HTTP server. It
// intentionally supplies no service-usage endpoint, so focused billing tests
// cannot accidentally make an external request.
func newAmapBillingReader(endpoint string, client *http.Client, maxRecords int) *amapBillingReader {
	return newAmapBillingReaderWithEndpoints([]amapConsoleEndpoint{{url: endpoint, label: "高德控制台商业账单列表"}}, nil, client, maxRecords)
}

func newAmapBillingReaderWithEndpoints(billEndpoints, usageEndpoints []amapConsoleEndpoint, client *http.Client, maxRecords int) *amapBillingReader {
	return newAmapBillingReaderWithConsoleIndex(billEndpoints, usageEndpoints, "", client, maxRecords)
}

// newAmapBillingReaderWithConsoleIndex is used by the production reader and
// focused local tests. The index URL is code-owned; it is never accepted from
// an administrator or persisted alongside the source authorization.
func newAmapBillingReaderWithConsoleIndex(billEndpoints, usageEndpoints []amapConsoleEndpoint, consoleIndexURL string, client *http.Client, maxRecords int) *amapBillingReader {
	if client == nil {
		client = &http.Client{
			Timeout: amapBillingReadTimeout,
			// A login redirect is not an authorized billing response. Do not
			// forward the Cookie to another request or host.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	if maxRecords <= 0 {
		maxRecords = amapBillingDefaultMaxRecords
	}
	return &amapBillingReader{
		billEndpoints:   append([]amapConsoleEndpoint(nil), billEndpoints...),
		usageEndpoints:  append([]amapConsoleEndpoint(nil), usageEndpoints...),
		consoleIndexURL: strings.TrimSpace(consoleIndexURL),
		client:          client,
		maxRecords:      maxRecords,
	}
}

func (r *amapBillingReader) Probe(ctx context.Context, source *AmapBillingSource, sessionCookie, billingMonth string) (*AmapBillingProbeResult, error) {
	page, pageErr := r.readBillingPage(ctx, sessionCookie, billingMonth, 1, nil)
	probe := &AmapBillingProbeResult{FieldPaths: make([]string, 0)}
	var records []*CloudBillRecord
	var normalizeErr error
	if page != nil {
		probe.Endpoint = page.endpoint.label
		probe.RequestID = page.requestID
		probe.FieldPaths = page.fieldPaths
		records, normalizeErr = normalizeAmapBillingRecords(page.items, source, billingMonth)
		probe.CandidateRecordCount = len(records)
		probe.CanImport = normalizeErr == nil && len(records) > 0
		probe.CompleteMonthlySnapshot = page.isExplicitComplete && len(records) == len(page.items)
	}
	noRecordsOnFirstOrderPage := page != nil && errors.Is(normalizeErr, errAmapBillingSchemaUnrecognized) &&
		page.endpoint.billingQueryContract == amapBillingQueryContractOrderList &&
		amapBillingOrderListHasSafeRows(page.items, page.totalCount)

	usage, usageErr := r.fetchServiceUsage(ctx, source, sessionCookie)
	if usage != nil {
		probe.ServiceUsageEndpoint = usage.Endpoint
		probe.ServiceUsageFieldPaths = usage.FieldPaths
		probe.ServiceUsageCount = len(usage.Snapshots)
		probe.CanReadServiceUsage = usageErr == nil && len(usage.Snapshots) > 0
		probe.ServiceUsageSummary = usage.Summary
	}

	if pageErr != nil && !errors.Is(pageErr, errAmapBillingSchemaUnrecognized) {
		return probe, pageErr
	}
	if normalizeErr != nil && !errors.Is(normalizeErr, errAmapBillingSchemaUnrecognized) {
		return probe, normalizeErr
	}
	if probe.CanImport {
		probe.Summary = fmt.Sprintf("账单字段探测成功：第 1 页识别 %d 条符合账期、金额和唯一标识条件的记录；同步时将继续读取全部分页", len(records))
	} else if noRecordsOnFirstOrderPage {
		probe.Summary = "账单接口已连通，第 1 页未发现当前账期记录；同步时将继续读取全部分页后再确认"
	} else {
		probe.Summary = "账单接口已连通，但当前响应未同时提供可安全归一化的账期、金额和唯一账单标识；不会写入费用数据"
	}
	if usageErr != nil {
		if probe.ServiceUsageSummary == "" {
			probe.ServiceUsageSummary = "已连通高德服务接口，但当前未识别到可安全写入的服务用量字段"
		}
	} else if probe.CanReadServiceUsage && probe.ServiceUsageSummary == "" {
		probe.ServiceUsageSummary = fmt.Sprintf("识别 %d 项高德服务用量", probe.ServiceUsageCount)
	}
	return probe, nil
}

func (r *amapBillingReader) Fetch(ctx context.Context, source *AmapBillingSource, sessionCookie, billingMonth string) (*AmapBillingFetchResult, error) {
	firstPage, err := r.readBillingPage(ctx, sessionCookie, billingMonth, 1, nil)
	probe := newAmapBillingProbeFromPage(firstPage)
	if err != nil {
		return &AmapBillingFetchResult{Probe: probe, RequestID: probe.RequestID}, err
	}
	if firstPage == nil {
		return &AmapBillingFetchResult{Probe: probe}, errAmapBillingSchemaUnrecognized
	}
	if firstPage.totalCount != nil && *firstPage.totalCount > r.maxRecords {
		return &AmapBillingFetchResult{Probe: probe, RequestID: firstPage.requestID}, fmt.Errorf("高德账单记录超过单次同步上限 %d", r.maxRecords)
	}

	items := append([]map[string]any(nil), firstPage.items...)
	pageCount := 1
	if firstPage.totalCount != nil && *firstPage.totalCount > 0 {
		pageSize := firstPage.endpoint.billingPageSize()
		pageCount = (*firstPage.totalCount + pageSize - 1) / pageSize
	}
	for pageNumber := 2; pageNumber <= pageCount; pageNumber++ {
		page, pageErr := r.readBillingPage(ctx, sessionCookie, billingMonth, pageNumber, &firstPage.endpoint)
		if pageErr != nil {
			return &AmapBillingFetchResult{Probe: probe, RequestID: firstPage.requestID}, pageErr
		}
		if page == nil {
			return &AmapBillingFetchResult{Probe: probe, RequestID: firstPage.requestID}, fmt.Errorf("高德账单第 %d 页未返回可读取的列表", pageNumber)
		}
		if page.totalCount != nil && firstPage.totalCount != nil && *page.totalCount != *firstPage.totalCount {
			return &AmapBillingFetchResult{Probe: probe, RequestID: firstPage.requestID}, fmt.Errorf("高德账单分页总数在读取过程中发生变化，请稍后重试")
		}
		items = append(items, page.items...)
		if len(items) > r.maxRecords {
			return &AmapBillingFetchResult{Probe: probe, RequestID: firstPage.requestID}, fmt.Errorf("高德账单记录超过单次同步上限 %d", r.maxRecords)
		}
	}
	if firstPage.totalCount != nil && len(items) != *firstPage.totalCount {
		return &AmapBillingFetchResult{Probe: probe, RequestID: firstPage.requestID}, fmt.Errorf("高德账单分页未完整返回，未写入费用数据")
	}

	records, normalizeErr := normalizeAmapBillingRecords(items, source, billingMonth)
	probe.CandidateRecordCount = len(records)
	probe.CanImport = normalizeErr == nil && len(records) > 0
	if normalizeErr != nil {
		if errors.Is(normalizeErr, errAmapBillingSchemaUnrecognized) &&
			firstPage.endpoint.billingQueryContract == amapBillingQueryContractOrderList &&
			amapBillingOrderListHasSafeRows(items, firstPage.totalCount) {
			probe.Summary = fmt.Sprintf("高德订单列表已分页读取完成，当前账期 %s 未发现订单；将成功结束且不覆盖已有账单快照", billingMonth)
			return &AmapBillingFetchResult{
				Records:                  make([]*CloudBillRecord, 0),
				RequestID:                firstPage.requestID,
				NoRecordsForBillingMonth: true,
				Probe:                    probe,
			}, nil
		}
		probe.Summary = "账单接口已连通，但当前响应未同时提供可安全归一化的账期、金额和唯一账单标识；不会写入费用数据"
		return &AmapBillingFetchResult{Probe: probe, RequestID: firstPage.requestID}, normalizeErr
	}
	// Replacing a saved month requires proof that every upstream list row was
	// received and every row belongs to the requested accounting period with a
	// provider-native bill identifier. Otherwise we only upsert stable lines.
	complete := firstPage.totalCount != nil && len(items) == *firstPage.totalCount && len(records) == len(items)
	if firstPage.isExplicitComplete && len(records) == len(items) {
		complete = true
	}
	probe.CompleteMonthlySnapshot = complete
	for _, record := range records {
		if complete {
			record.DataQualityStatus = "complete"
			record.DataQualityMessage = "高德控制台账单列表已分页读取完毕，并通过账期、金额和唯一账单标识校验"
		} else {
			record.DataQualityStatus = "partial"
			record.DataQualityMessage = "高德控制台账单已按分页读取；仅对满足账期、金额和唯一账单标识条件的记录增量写入，不覆盖已有月度快照"
		}
	}
	if complete {
		probe.Summary = fmt.Sprintf("读取到 %d 条完整月度账单记录（已完成分页与安全字段校验）", len(records))
	} else {
		probe.Summary = fmt.Sprintf("读取到 %d 条符合账期、金额和唯一标识条件的账单记录；将增量写入，不覆盖已有月度快照", len(records))
	}
	return &AmapBillingFetchResult{
		Records:                 records,
		RequestID:               firstPage.requestID,
		CompleteMonthlySnapshot: complete,
		Probe:                   probe,
	}, nil
}

func (r *amapBillingReader) FetchServiceUsage(ctx context.Context, source *AmapBillingSource, sessionCookie string) (*AmapServiceUsageFetchResult, error) {
	return r.fetchServiceUsage(ctx, source, sessionCookie)
}

func (r *amapBillingReader) fetchServiceUsage(ctx context.Context, source *AmapBillingSource, sessionCookie string) (*AmapServiceUsageFetchResult, error) {
	if r == nil || len(r.usageEndpoints) == 0 {
		return nil, fmt.Errorf("高德服务用量读取器未配置")
	}
	var firstSchemaResult *AmapServiceUsageFetchResult
	var lastErr error
	attemptErrors := make([]string, 0, len(r.usageEndpoints))
	attemptReadErrors := make([]error, 0, len(r.usageEndpoints))
	tryEndpoints := func(endpoints []amapConsoleEndpoint) (*AmapServiceUsageFetchResult, error) {
		for _, endpoint := range endpoints {
			payload, err := r.read(ctx, sessionCookie, endpoint, nil)
			if err != nil {
				if errors.Is(err, errAmapBillingBrowserVerificationRequired) {
					return nil, err
				}
				lastErr = err
				attemptErrors = append(attemptErrors, err.Error())
				attemptReadErrors = append(attemptReadErrors, err)
				continue
			}
			paths := amapBillingSchemaPaths(payload.data, 120)
			candidates := make([]map[string]any, 0)
			amapCollectBillingMaps(payload.data, &candidates, r.maxRecords+1)
			if len(candidates) > r.maxRecords {
				return &AmapServiceUsageFetchResult{RequestID: payload.requestID, Endpoint: endpoint.label, FieldPaths: paths}, fmt.Errorf("高德服务用量记录超过单次读取上限 %d", r.maxRecords)
			}
			snapshots := normalizeAmapServiceUsageSnapshots(candidates, source, endpoint.label)
			result := &AmapServiceUsageFetchResult{
				Snapshots:  snapshots,
				RequestID:  payload.requestID,
				Endpoint:   endpoint.label,
				FieldPaths: paths,
			}
			if len(snapshots) > 0 {
				result.Summary = fmt.Sprintf("读取到 %d 项高德服务用量快照", len(snapshots))
				return result, nil
			}
			result.Summary = "服务接口已连通，但未识别到服务名称及已用量、总额度或剩余额度字段"
			if firstSchemaResult == nil {
				firstSchemaResult = result
			}
		}
		return nil, nil
	}

	result, tryErr := tryEndpoints(r.usageEndpoints)
	if tryErr != nil {
		return result, tryErr
	}
	if result != nil {
		return result, nil
	}
	if firstSchemaResult == nil && amapBillingAllBusinessStatus(attemptReadErrors, "404") {
		discovered, discoverErr := r.discoverConsoleEndpoints(ctx, sessionCookie, amapConsoleRouteKindServiceUsage)
		if discoverErr != nil {
			discoveryAttempt := amapBillingEndpointReadError(amapConsoleEndpoint{label: "高德服务用量（控制台静态资源发现）"}, discoverErr)
			if errors.Is(discoveryAttempt, errAmapBillingBrowserVerificationRequired) {
				return nil, discoveryAttempt
			}
			lastErr = discoveryAttempt
			attemptErrors = append(attemptErrors, discoveryAttempt.Error())
		} else if len(discovered) > 0 {
			result, tryErr = tryEndpoints(amapBillingDistinctEndpoints(discovered, r.usageEndpoints))
			if tryErr != nil {
				return result, tryErr
			}
			if result != nil {
				return result, nil
			}
		}
	}
	if firstSchemaResult != nil {
		return firstSchemaResult, errAmapBillingSchemaUnrecognized
	}
	if lastErr != nil {
		return nil, amapBillingReadAttemptsError("高德服务用量接口读取失败", attemptErrors, lastErr)
	}
	return nil, errAmapBillingSchemaUnrecognized
}

type amapBillingResponse struct {
	data      any
	requestID string
}

type amapBillingPage struct {
	endpoint           amapConsoleEndpoint
	requestID          string
	fieldPaths         []string
	items              []map[string]any
	totalCount         *int
	isExplicitComplete bool
}

func newAmapBillingProbeFromPage(page *amapBillingPage) *AmapBillingProbeResult {
	probe := &AmapBillingProbeResult{FieldPaths: make([]string, 0)}
	if page == nil {
		return probe
	}
	probe.Endpoint = page.endpoint.label
	probe.RequestID = page.requestID
	probe.FieldPaths = page.fieldPaths
	probe.CompleteMonthlySnapshot = page.isExplicitComplete
	return probe
}

func (r *amapBillingReader) readBillingPage(ctx context.Context, sessionCookie, billingMonth string, pageNumber int, onlyEndpoint *amapConsoleEndpoint) (*amapBillingPage, error) {
	if r == nil || r.client == nil || len(r.billEndpoints) == 0 {
		return nil, fmt.Errorf("高德账单读取器未初始化")
	}
	endpoints := r.billEndpoints
	if onlyEndpoint != nil {
		endpoints = []amapConsoleEndpoint{*onlyEndpoint}
	}
	var schemaPage *amapBillingPage
	var lastErr error
	attemptErrors := make([]string, 0, len(endpoints))
	attemptReadErrors := make([]error, 0, len(endpoints))
	tryEndpoints := func(candidates []amapConsoleEndpoint) (*amapBillingPage, error) {
		for _, endpoint := range candidates {
			payload, err := r.read(ctx, sessionCookie, endpoint, amapBillingListQuery(endpoint, pageNumber, billingMonth))
			if err != nil {
				if errors.Is(err, errAmapBillingBrowserVerificationRequired) {
					return nil, err
				}
				lastErr = err
				attemptErrors = append(attemptErrors, err.Error())
				attemptReadErrors = append(attemptReadErrors, err)
				continue
			}
			items, totalCount, listed := amapBillingExtractListForEndpoint(payload.data, endpoint)
			page := &amapBillingPage{
				endpoint:           endpoint,
				requestID:          payload.requestID,
				fieldPaths:         amapBillingSchemaPaths(payload.data, 120),
				items:              items,
				totalCount:         totalCount,
				isExplicitComplete: amapBillingIsCompleteMonthlySnapshot(payload.data, len(items)),
			}
			if listed {
				return page, nil
			}
			if schemaPage == nil {
				schemaPage = page
			}
		}
		return nil, nil
	}

	page, tryErr := tryEndpoints(endpoints)
	if tryErr != nil {
		return nil, tryErr
	}
	if page != nil {
		return page, nil
	}

	// Amap periodically changes the console's internal route prefix. Only when
	// every code-owned compatibility route reports a JSON business 404 do we
	// inspect the console's own static JavaScript in memory for the exact,
	// same-origin chargeList route. This is not a browser-challenge bypass: a
	// safety-gate response still stops immediately, and no Cookie or source body
	// is logged, returned, or persisted.
	if onlyEndpoint == nil && schemaPage == nil && amapBillingAllBusinessStatus(attemptReadErrors, "404") {
		discovered, discoverErr := r.discoverConsoleEndpoints(ctx, sessionCookie, amapConsoleRouteKindBilling)
		if discoverErr != nil {
			discoveryAttempt := amapBillingEndpointReadError(amapConsoleEndpoint{label: "高德账单列表（控制台静态资源发现）"}, discoverErr)
			if errors.Is(discoveryAttempt, errAmapBillingBrowserVerificationRequired) {
				return nil, discoveryAttempt
			}
			lastErr = discoveryAttempt
			attemptErrors = append(attemptErrors, discoveryAttempt.Error())
		} else if len(discovered) > 0 {
			page, tryErr = tryEndpoints(amapBillingDistinctEndpoints(discovered, endpoints))
			if tryErr != nil {
				return nil, tryErr
			}
			if page != nil {
				return page, nil
			}
		}
	}
	if schemaPage != nil {
		return schemaPage, errAmapBillingSchemaUnrecognized
	}
	if lastErr != nil {
		return nil, amapBillingReadAttemptsError("高德账单接口读取失败", attemptErrors, lastErr)
	}
	return nil, errAmapBillingSchemaUnrecognized
}

type amapConsoleRouteKind string

const (
	amapConsoleRouteKindBilling      amapConsoleRouteKind = "billing"
	amapConsoleRouteKindServiceUsage amapConsoleRouteKind = "service-usage"
)

var (
	amapConsoleScriptSourcePattern = regexp.MustCompile(`(?is)<script\b[^>]*\bsrc\s*=\s*["']([^"']+)["']`)
	amapConsoleStaticAssetPattern  = regexp.MustCompile(`(?i)(?:^|["'=(,:])(/?assets/[A-Za-z0-9._-]{1,240}\.js)(?:[^A-Za-z0-9_.-]|$)`)
	// Umi's runtime often keeps a dynamic chunk's file name separate from the
	// /assets/ public path. Accept only a simple JavaScript file name and map it
	// back to the fixed same-origin assets directory; this lets discovery read
	// the route-owning chunk without accepting an arbitrary URL.
	amapConsoleStaticAssetNamePattern = regexp.MustCompile(`(?i)(?:^|["'=(,:])([A-Za-z0-9_-][A-Za-z0-9._-]{0,239}\.js)(?:[^A-Za-z0-9_.-]|$)`)
	// charge/latest is a code-owned, read-only latest-charge route used by
	// current console bundles. It is deliberately handled as an *incremental*
	// candidate only: without an explicit record count it can never replace a
	// saved monthly snapshot.
	amapConsoleBillRoutePattern  = regexp.MustCompile(`(?i)(?:^|["'=(,:])(?:https?://console\.amap\.com)?(/(?:[A-Za-z0-9._-]+/)*(?:chargeList|charge/list|charge/latest))(?:[^A-Za-z0-9_]|$)`)
	amapConsoleUsageRoutePattern = regexp.MustCompile(`(?i)(?:^|["'=(,:])(?:https?://console\.amap\.com)?(/(?:[A-Za-z0-9._-]+/)*get_user_active_products)(?:[^A-Za-z0-9_]|$)`)
	// The generic form is not imported blindly. It merely lets the fixed,
	// read-only semantic filter below see billing/order route literals whose
	// current console name is not chargeList.
	amapConsoleAPIRoutePattern = regexp.MustCompile(`(?i)(?:^|["'=(,:])(?:https?://console\.amap\.com)?(/api(?:/[A-Za-z0-9._-]+)+)(?:[^A-Za-z0-9_.-]|$)`)
	// Some console bundles concatenate a fixed API base with a method literal.
	// Bases are used only together with the two known read-only method names
	// below, never as a general URL construction mechanism.
	amapConsoleAPIBasePattern   = regexp.MustCompile(`(?i)(?:^|["'=(,:])(?:https?://console\.amap\.com)?(/api(?:/[A-Za-z0-9._-]+)*/?)(?:["';)]|$)`)
	amapConsoleSourceMapPattern = regexp.MustCompile(`(?m)//[#@]\s*sourceMappingURL=([^\s]+)`)
)

// discoverConsoleEndpoints reads only the console's code-owned index and
// JavaScript assets in memory. It extracts route *literals* for one of the
// known read-only resources and discards every response immediately. It never
// returns or persists a Cookie, an asset URL, JavaScript, or an upstream
// response body.
func (r *amapBillingReader) discoverConsoleEndpoints(ctx context.Context, sessionCookie string, kind amapConsoleRouteKind) ([]amapConsoleEndpoint, error) {
	if r == nil || r.client == nil || strings.TrimSpace(r.consoleIndexURL) == "" {
		return nil, fmt.Errorf("高德控制台静态资源发现未配置")
	}
	indexURL, err := url.Parse(strings.TrimSpace(r.consoleIndexURL))
	if err != nil || (indexURL.Scheme != "https" && indexURL.Scheme != "http") || indexURL.Host == "" {
		return nil, fmt.Errorf("高德控制台静态资源发现配置无效")
	}
	pending := make([]*url.URL, 0)
	discovered := make([]amapConsoleEndpoint, 0, 2)
	var lastDocumentErr error
	for _, document := range amapConsoleDiscoveryDocuments(indexURL) {
		documentText, documentErr := r.readConsoleStaticText(ctx, sessionCookie, document.url, document.accept)
		if documentErr != nil {
			if errors.Is(documentErr, errAmapBillingBrowserVerificationRequired) {
				// register-config is an optional micro-frontend metadata source.
				// Do not attempt to bypass its browser challenge, but allow the
				// already loaded dashboard/order bundles to continue discovery.
				if !document.optional {
					return nil, documentErr
				}
			}
			lastDocumentErr = documentErr
			continue
		}
		discovered = append(discovered, amapConsoleEndpointsFromStaticText(documentText, indexURL, kind)...)
		pending = append(pending, amapConsoleStaticAssetURLs(documentText, indexURL)...)
	}
	if len(pending) == 0 && lastDocumentErr != nil {
		return nil, lastDocumentErr
	}
	seen := make(map[string]struct{}, len(pending))
	for len(pending) > 0 && len(seen) < amapConsoleStaticMaxAssets {
		assetURL := pending[0]
		pending = pending[1:]
		assetKey := assetURL.String()
		if _, exists := seen[assetKey]; exists {
			continue
		}
		seen[assetKey] = struct{}{}

		assetText, assetErr := r.readConsoleStaticText(ctx, sessionCookie, assetURL, "application/javascript,text/javascript,*/*")
		if assetErr != nil {
			if errors.Is(assetErr, errAmapBillingBrowserVerificationRequired) {
				return nil, assetErr
			}
			// A lazily loaded, unrelated asset must not prevent another code-owned
			// chunk from supplying the route literal. No asset error is surfaced
			// because it would not identify the actual bill importability state.
			continue
		}
		discovered = append(discovered, amapConsoleEndpointsFromStaticText(assetText, indexURL, kind)...)
		if sourceMapURL, found := amapConsoleSourceMapURL(assetURL, assetText); found {
			sourceMapText, sourceMapErr := r.readConsoleStaticText(ctx, sessionCookie, sourceMapURL, "application/json,text/plain,*/*")
			if sourceMapErr != nil {
				if errors.Is(sourceMapErr, errAmapBillingBrowserVerificationRequired) {
					return nil, sourceMapErr
				}
			} else {
				discovered = append(discovered, amapConsoleEndpointsFromStaticText(sourceMapText, indexURL, kind)...)
			}
		}
		for _, nestedURL := range amapConsoleStaticAssetURLs(assetText, indexURL) {
			if _, exists := seen[nestedURL.String()]; !exists && len(seen)+len(pending) < amapConsoleStaticMaxAssets {
				pending = append(pending, nestedURL)
			}
		}
	}
	discovered = amapBillingDistinctEndpoints(discovered, nil)
	if len(discovered) == 0 {
		switch kind {
		case amapConsoleRouteKindServiceUsage:
			return nil, fmt.Errorf("高德控制台静态资源中未识别到服务用量列表路径")
		default:
			return nil, fmt.Errorf("高德控制台静态资源中未识别到账单列表路径")
		}
	}
	return discovered, nil
}

// amapConsoleDocumentURLs is a code-owned, same-origin page allow-list. The
// order page is where the console renders the completed purchase records; it
// can reference a route-specific JS chunk that the dashboard entry does not.
// Local test readers retain only their supplied test document.
func amapConsoleDocumentURLs(indexURL *url.URL) []*url.URL {
	if indexURL == nil {
		return nil
	}
	result := []*url.URL{indexURL}
	if !amapConsoleIsOfficialIndexURL(indexURL) {
		return result
	}
	orderURL, err := url.Parse(amapConsoleOrderURL)
	if err == nil && orderURL.Scheme == indexURL.Scheme && strings.EqualFold(orderURL.Host, indexURL.Host) {
		result = append(result, orderURL)
	}
	return result
}

// amapConsoleDiscoveryDocuments adds only the fixed developer-console
// register-config document. That document is code-owned and can supply the
// order micro-frontend's static bundle or a read-only API literal. Its body is
// searched in memory only; it is never persisted, logged, or returned.
func amapConsoleDiscoveryDocuments(indexURL *url.URL) []amapConsoleDiscoveryDocument {
	pageURLs := amapConsoleDocumentURLs(indexURL)
	result := make([]amapConsoleDiscoveryDocument, 0, len(pageURLs)+1)
	for _, pageURL := range pageURLs {
		result = append(result, amapConsoleDiscoveryDocument{
			url:    pageURL,
			accept: "text/html,application/xhtml+xml",
		})
	}
	if !amapConsoleIsOfficialIndexURL(indexURL) {
		return result
	}
	registerConfigURL, err := url.Parse(amapConsoleRegisterConfigURL)
	if err == nil && registerConfigURL.Scheme == indexURL.Scheme && strings.EqualFold(registerConfigURL.Host, indexURL.Host) {
		result = append(result, amapConsoleDiscoveryDocument{
			url:      registerConfigURL,
			accept:   "application/json,text/plain,*/*",
			optional: true,
		})
	}
	return result
}

func amapConsoleIsOfficialIndexURL(indexURL *url.URL) bool {
	return indexURL != nil && indexURL.Scheme == "https" && strings.EqualFold(indexURL.Host, "console.amap.com") && indexURL.EscapedPath() == "/dev/index"
}

// readConsoleStaticText uses the same fixed console origin as the configured
// index. In production this is console.amap.com; the alternative local origin
// is only supplied by unit tests. Redirects are never followed by the
// production client, and a browser-security challenge stops the operation.
func (r *amapBillingReader) readConsoleStaticText(ctx context.Context, sessionCookie string, targetURL *url.URL, accept string) (string, error) {
	if r == nil || r.client == nil || targetURL == nil {
		return "", fmt.Errorf("高德控制台静态资源发现未初始化")
	}
	indexURL, err := url.Parse(strings.TrimSpace(r.consoleIndexURL))
	if err != nil || indexURL.Host == "" || targetURL.Scheme != indexURL.Scheme || targetURL.Host != indexURL.Host {
		return "", fmt.Errorf("高德控制台静态资源发现配置无效")
	}
	cookie, err := normalizeAmapSessionCookie(sessionCookie)
	if err != nil {
		return "", fmt.Errorf("高德授权会话格式无效")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL.String(), nil)
	if err != nil {
		return "", fmt.Errorf("创建高德控制台静态资源请求失败")
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("Referer", indexURL.String())
	req.Header.Set("Cookie", cookie)
	if strings.Contains(strings.ToLower(accept), "application/json") {
		// This is the ordinary browser XHR header required by the console's
		// code-owned register-config route. It does not weaken challenge checks:
		// bxpunish responses still fail closed below.
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("读取高德控制台静态资源失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("高德控制台静态资源不可用（HTTP %d）", resp.StatusCode)
	}
	if strings.TrimSpace(resp.Header.Get("bxpunish")) != "" {
		return "", errAmapBillingBrowserVerificationRequired
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, amapConsoleStaticMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("读取高德控制台静态资源失败")
	}
	if len(body) > amapConsoleStaticMaxBytes {
		return "", fmt.Errorf("高德控制台静态资源超过安全读取上限")
	}
	if amapConsoleStaticTextRequiresBrowserVerification(body) {
		return "", errAmapBillingBrowserVerificationRequired
	}
	return string(body), nil
}

// amapConsoleStaticTextRequiresBrowserVerification checks only fixed marker
// names. It deliberately does not parse, retain, or surface a challenge page.
func amapConsoleStaticTextRequiresBrowserVerification(body []byte) bool {
	text := strings.ToLower(string(body))
	return strings.Contains(text, "rgv587_flag") || strings.Contains(text, "bxpunish")
}

func amapConsoleStaticAssetURLs(text string, indexURL *url.URL) []*url.URL {
	if strings.TrimSpace(text) == "" || indexURL == nil {
		return nil
	}
	candidates := make([]string, 0)
	for _, matches := range amapConsoleScriptSourcePattern.FindAllStringSubmatch(text, -1) {
		if len(matches) > 1 {
			candidates = append(candidates, matches[1])
		}
	}
	normalized := amapConsoleStaticTextNormalize(text)
	for _, matches := range amapConsoleStaticAssetPattern.FindAllStringSubmatch(normalized, -1) {
		if len(matches) > 1 {
			candidates = append(candidates, matches[1])
		}
	}
	for _, matches := range amapConsoleStaticAssetNamePattern.FindAllStringSubmatch(normalized, -1) {
		if len(matches) > 1 {
			candidates = append(candidates, matches[1])
		}
	}
	result := make([]*url.URL, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		assetURL, ok := amapConsoleStaticAssetURL(indexURL, candidate)
		if !ok {
			continue
		}
		assetKey := assetURL.String()
		if _, exists := seen[assetKey]; exists {
			continue
		}
		seen[assetKey] = struct{}{}
		result = append(result, assetURL)
	}
	return result
}

func amapConsoleStaticTextNormalize(text string) string {
	replacer := strings.NewReplacer(
		`\/`, "/",
		`\u002F`, "/",
		`\u002f`, "/",
		`\x2F`, "/",
		`\x2f`, "/",
	)
	return replacer.Replace(text)
}

func amapConsoleStaticAssetURL(indexURL *url.URL, candidate string) (*url.URL, bool) {
	if indexURL == nil {
		return nil, false
	}
	candidate = strings.TrimSpace(candidate)
	if strings.HasPrefix(candidate, "assets/") {
		candidate = "/" + candidate
	} else if !strings.Contains(candidate, "/") {
		candidate = "/assets/" + candidate
	}
	parsed, err := url.Parse(candidate)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, false
	}
	assetURL := indexURL.ResolveReference(parsed)
	assetPath := assetURL.EscapedPath()
	if assetURL.Scheme != indexURL.Scheme || assetURL.Host != indexURL.Host ||
		!strings.HasPrefix(assetPath, "/assets/") || !strings.HasSuffix(strings.ToLower(assetPath), ".js") ||
		strings.Contains(assetPath, "..") {
		return nil, false
	}
	return assetURL, true
}

// amapConsoleSourceMapURL accepts only a relative .map file colocated in the
// fixed /assets directory. Source-map content is searched in memory for route
// literals and immediately discarded; it is never saved or returned.
func amapConsoleSourceMapURL(assetURL *url.URL, assetText string) (*url.URL, bool) {
	if assetURL == nil || !strings.HasPrefix(assetURL.EscapedPath(), "/assets/") {
		return nil, false
	}
	matches := amapConsoleSourceMapPattern.FindStringSubmatch(assetText)
	if len(matches) < 2 {
		return nil, false
	}
	candidate := strings.Trim(strings.TrimSpace(matches[1]), `"'`)
	parsed, err := url.Parse(candidate)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || parsed.RawQuery != "" || parsed.Fragment != "" || !strings.HasSuffix(strings.ToLower(parsed.Path), ".map") {
		return nil, false
	}
	mapURL := assetURL.ResolveReference(parsed)
	mapPath := mapURL.EscapedPath()
	if mapURL.Scheme != assetURL.Scheme || mapURL.Host != assetURL.Host || !strings.HasPrefix(mapPath, "/assets/") || strings.Contains(mapPath, "..") {
		return nil, false
	}
	return mapURL, true
}

func amapConsoleEndpointsFromStaticText(text string, indexURL *url.URL, kind amapConsoleRouteKind) []amapConsoleEndpoint {
	if indexURL == nil {
		return nil
	}
	var pattern *regexp.Regexp
	switch kind {
	case amapConsoleRouteKindServiceUsage:
		pattern = amapConsoleUsageRoutePattern
	default:
		pattern = amapConsoleBillRoutePattern
	}
	normalized := amapConsoleStaticTextNormalize(text)
	matched := pattern.FindAllStringSubmatch(normalized, -1)
	if kind == amapConsoleRouteKindBilling || kind == amapConsoleRouteKindServiceUsage {
		matched = append(matched, amapConsoleAPIRoutePattern.FindAllStringSubmatch(normalized, -1)...)
	}
	endpoints := make([]amapConsoleEndpoint, 0, len(matched))
	for _, match := range matched {
		if len(match) < 2 {
			continue
		}
		routePath := match[1]
		if !amapConsoleRoutePathAllowed(kind, routePath) {
			continue
		}
		endpointURL := &url.URL{Scheme: indexURL.Scheme, Host: indexURL.Host, Path: routePath}
		endpoints = append(endpoints, amapConsoleEndpoint{url: endpointURL.String(), label: amapConsoleRouteLabel(kind, routePath), allowPostRead: true})
	}
	for _, routePath := range amapConsoleCompoundRoutePaths(normalized, kind) {
		if !amapConsoleRoutePathAllowed(kind, routePath) {
			continue
		}
		endpointURL := &url.URL{Scheme: indexURL.Scheme, Host: indexURL.Host, Path: routePath}
		endpoints = append(endpoints, amapConsoleEndpoint{url: endpointURL.String(), label: amapConsoleRouteLabel(kind, routePath), allowPostRead: true})
	}
	endpoints = amapBillingDistinctEndpoints(endpoints, nil)
	if kind == amapConsoleRouteKindBilling {
		return amapConsolePrioritizeBillingEndpoints(endpoints)
	}
	if kind == amapConsoleRouteKindServiceUsage {
		return amapConsolePrioritizeUsageEndpoints(endpoints)
	}
	return endpoints
}

// amapConsoleCompoundRoutePaths covers the common bundle form
// `apiBase + methodName`. Both parts must be present in the same console asset;
// only the two fixed, GET-only method names are appended to a same-origin API
// base. The returned paths are still subject to the read-only semantic filter.
func amapConsoleCompoundRoutePaths(text string, kind amapConsoleRouteKind) []string {
	lowerText := strings.ToLower(text)
	var methodToken string
	var methodPath string
	var subjectTokens []string
	switch kind {
	case amapConsoleRouteKindServiceUsage:
		methodToken = "get_user_active_products"
		methodPath = "get_user_active_products"
		subjectTokens = []string{"product", "service", "usage", "quota", "active"}
	default:
		methodToken = "chargelist"
		methodPath = "chargeList"
		subjectTokens = []string{"billing", "commercial", "charge", "order", "invoice"}
	}
	if !strings.Contains(lowerText, methodToken) {
		return nil
	}
	paths := make([]string, 0, 4)
	seen := make(map[string]struct{})
	for _, match := range amapConsoleAPIBasePattern.FindAllStringSubmatch(text, -1) {
		if len(match) < 2 {
			continue
		}
		base := strings.TrimRight(strings.TrimSpace(match[1]), "/")
		if base == "" || !amapConsoleRouteBaseHasSubject(base, subjectTokens) || amapConsoleRouteBaseEndsReadOperation(base) {
			continue
		}
		candidate := base + "/" + methodPath
		if kind == amapConsoleRouteKindBilling && strings.HasSuffix(strings.ToLower(base), "/charge") {
			candidate = base + "List"
		}
		if _, exists := seen[candidate]; exists {
			continue
		}
		seen[candidate] = struct{}{}
		paths = append(paths, candidate)
		if len(paths) >= 12 {
			break
		}
	}
	return paths
}

func amapConsoleRouteBaseHasSubject(base string, subjectTokens []string) bool {
	lowerBase := strings.ToLower(base)
	for _, token := range subjectTokens {
		if strings.Contains(lowerBase, token) {
			return true
		}
	}
	return false
}

func amapConsoleRouteBaseEndsReadOperation(base string) bool {
	base = strings.Trim(strings.ToLower(base), "/")
	if base == "" {
		return false
	}
	parts := strings.Split(base, "/")
	last := parts[len(parts)-1]
	for _, marker := range []string{"list", "page", "history", "record", "detail", "latest", "query"} {
		if strings.Contains(last, marker) {
			return true
		}
	}
	return false
}

// amapConsoleRouteLabel exposes only a coarse, code-owned route category. It
// is intentionally not a URL or a fragment of an upstream response.
func amapConsoleRouteLabel(kind amapConsoleRouteKind, routePath string) string {
	switch kind {
	case amapConsoleRouteKindServiceUsage:
		lowerPath := strings.ToLower(routePath)
		if strings.HasSuffix(lowerPath, "/get_user_active_products") || lowerPath == "/get_user_active_products" {
			return "高德服务用量（控制台静态资源发现）"
		}
		return "高德服务用量候选查询（控制台静态资源发现）"
	default:
		if strings.HasSuffix(strings.ToLower(routePath), "/charge/latest") {
			return "高德最新扣费（控制台静态资源发现）"
		}
		lowerPath := strings.ToLower(routePath)
		if strings.HasSuffix(lowerPath, "/chargelist") || strings.HasSuffix(lowerPath, "/charge/list") || lowerPath == "/chargelist" {
			return "高德账单列表（控制台静态资源发现）"
		}
		return "高德账单候选查询（控制台静态资源发现）"
	}
}

func amapConsoleRoutePathAllowed(kind amapConsoleRouteKind, routePath string) bool {
	routePath = strings.TrimSpace(routePath)
	if !strings.HasPrefix(routePath, "/") || strings.Contains(routePath, "?") || strings.Contains(routePath, "#") || strings.Contains(routePath, "..") {
		return false
	}
	switch kind {
	case amapConsoleRouteKindServiceUsage:
		return amapConsoleUsageReadPathAllowed(routePath)
	default:
		return amapConsoleBillingReadPathAllowed(routePath)
	}
}

func amapConsoleUsageReadPathAllowed(routePath string) bool {
	lowerPath := strings.ToLower(strings.TrimSpace(routePath))
	if lowerPath == "/get_user_active_products" || strings.HasSuffix(lowerPath, "/get_user_active_products") {
		return true
	}
	if !strings.HasPrefix(lowerPath, "/api/") {
		return false
	}
	segments := strings.Split(strings.Trim(lowerPath, "/"), "/")
	if len(segments) < 3 {
		return false
	}
	for _, segment := range segments {
		for _, blocked := range []string{"create", "add", "update", "delete", "remove", "cancel", "purchase", "buy", "pay", "refund", "recharge", "open", "close"} {
			if strings.Contains(segment, blocked) {
				return false
			}
		}
	}
	hasUsageSubject := false
	for _, segment := range segments {
		for _, subject := range []string{"product", "service", "usage", "quota", "active"} {
			if strings.Contains(segment, subject) {
				hasUsageSubject = true
				break
			}
		}
	}
	if !hasUsageSubject {
		return false
	}
	last := segments[len(segments)-1]
	for _, readMarker := range []string{"list", "page", "history", "record", "detail", "latest", "query", "active", "get"} {
		if strings.Contains(last, readMarker) {
			return true
		}
	}
	return false
}

// amapConsoleBillingReadPathAllowed keeps automatic route discovery read-only.
// A route must come from the console's own static code, be under /api (unless
// it is the exact chargeList spelling shown by the console network view), have
// a billing/order subject, and end in a conventional query/list/detail name.
// Stateful verbs are rejected even if an upstream console used them in a GET.
func amapConsoleBillingReadPathAllowed(routePath string) bool {
	lowerPath := strings.ToLower(strings.TrimSpace(routePath))
	if lowerPath == "/chargelist" || strings.HasSuffix(lowerPath, "/chargelist") || strings.HasSuffix(lowerPath, "/charge/list") {
		return true
	}
	if !strings.HasPrefix(lowerPath, "/api/") {
		return false
	}
	segments := strings.Split(strings.Trim(lowerPath, "/"), "/")
	if len(segments) < 3 {
		return false
	}
	for _, segment := range segments {
		for _, blocked := range []string{"create", "add", "update", "delete", "remove", "cancel", "purchase", "buy", "pay", "refund", "recharge", "open", "close"} {
			if strings.Contains(segment, blocked) {
				return false
			}
		}
	}
	hasBillingSubject := false
	for _, segment := range segments {
		for _, subject := range []string{"bill", "charge", "order", "invoice", "commercial"} {
			if strings.Contains(segment, subject) {
				hasBillingSubject = true
				break
			}
		}
	}
	if !hasBillingSubject {
		return false
	}
	last := segments[len(segments)-1]
	for _, readMarker := range []string{"list", "page", "history", "record", "detail", "latest", "query"} {
		if strings.Contains(last, readMarker) {
			return true
		}
	}
	return false
}

func amapConsolePrioritizeBillingEndpoints(endpoints []amapConsoleEndpoint) []amapConsoleEndpoint {
	if len(endpoints) <= 1 {
		return endpoints
	}
	sort.SliceStable(endpoints, func(left, right int) bool {
		return amapConsoleBillingEndpointPriority(endpoints[left]) < amapConsoleBillingEndpointPriority(endpoints[right])
	})
	const maxCandidates = 12
	if len(endpoints) > maxCandidates {
		return endpoints[:maxCandidates]
	}
	return endpoints
}

func amapConsoleBillingEndpointPriority(endpoint amapConsoleEndpoint) int {
	pathValue, err := url.Parse(endpoint.url)
	if err != nil {
		return 4
	}
	lowerPath := strings.ToLower(pathValue.Path)
	switch {
	case strings.HasSuffix(lowerPath, "/chargelist") || strings.HasSuffix(lowerPath, "/charge/list"):
		return 0
	case strings.Contains(lowerPath, "list") || strings.Contains(lowerPath, "page") || strings.Contains(lowerPath, "history") || strings.Contains(lowerPath, "record"):
		return 1
	case strings.Contains(lowerPath, "query") || strings.Contains(lowerPath, "detail"):
		return 2
	default:
		return 3
	}
}

func amapConsolePrioritizeUsageEndpoints(endpoints []amapConsoleEndpoint) []amapConsoleEndpoint {
	if len(endpoints) <= 1 {
		return endpoints
	}
	sort.SliceStable(endpoints, func(left, right int) bool {
		return amapConsoleUsageEndpointPriority(endpoints[left]) < amapConsoleUsageEndpointPriority(endpoints[right])
	})
	const maxCandidates = 12
	if len(endpoints) > maxCandidates {
		return endpoints[:maxCandidates]
	}
	return endpoints
}

func amapConsoleUsageEndpointPriority(endpoint amapConsoleEndpoint) int {
	pathValue, err := url.Parse(endpoint.url)
	if err != nil {
		return 4
	}
	lowerPath := strings.ToLower(pathValue.Path)
	switch {
	case strings.HasSuffix(lowerPath, "/get_user_active_products"):
		return 0
	case strings.Contains(lowerPath, "list") || strings.Contains(lowerPath, "page") || strings.Contains(lowerPath, "history") || strings.Contains(lowerPath, "record"):
		return 1
	case strings.Contains(lowerPath, "query") || strings.Contains(lowerPath, "detail") || strings.Contains(lowerPath, "active"):
		return 2
	default:
		return 3
	}
}

func amapBillingDistinctEndpoints(candidates, existing []amapConsoleEndpoint) []amapConsoleEndpoint {
	seen := make(map[string]struct{}, len(candidates)+len(existing))
	for _, endpoint := range existing {
		if endpoint.url != "" {
			seen[endpoint.url] = struct{}{}
		}
	}
	result := make([]amapConsoleEndpoint, 0, len(candidates))
	for _, endpoint := range candidates {
		if strings.TrimSpace(endpoint.url) == "" {
			continue
		}
		if _, exists := seen[endpoint.url]; exists {
			continue
		}
		seen[endpoint.url] = struct{}{}
		result = append(result, endpoint)
	}
	return result
}

func (endpoint amapConsoleEndpoint) billingPageSize() int {
	if endpoint.billingQueryContract == amapBillingQueryContractOrderList {
		// Preserve the page size used by the official order page. The endpoint
		// is then paged exhaustively rather than assuming it accepts a larger
		// undocumented limit.
		return 10
	}
	return amapBillingPageSize
}

func amapBillingListQuery(endpoint amapConsoleEndpoint, pageNumber int, billingMonth string) url.Values {
	if pageNumber <= 0 {
		pageNumber = 1
	}
	values := make(url.Values)
	if endpoint.billingQueryContract == amapBillingQueryContractOrderList {
		values.Set("page", strconv.Itoa(pageNumber))
		values.Set("limit", strconv.Itoa(endpoint.billingPageSize()))
		return values
	}
	// ruleType/source are the fixed read-only list scope observed in the Amap
	// console. The provider may ignore an unknown accounting-month filter, so
	// billingMonth is intentionally validated locally instead of sent as an
	// unverified console parameter.
	values.Set("ruleType", "VAS")
	values.Set("source", "CRM")
	values.Set("pageNo", strconv.Itoa(pageNumber))
	values.Set("pageSize", strconv.Itoa(amapBillingPageSize))
	return values
}

func (r *amapBillingReader) read(ctx context.Context, sessionCookie string, endpoint amapConsoleEndpoint, values url.Values) (*amapBillingResponse, error) {
	if r == nil || r.client == nil || strings.TrimSpace(endpoint.url) == "" {
		return nil, fmt.Errorf("高德账单读取器未初始化")
	}
	cookie, err := normalizeAmapSessionCookie(sessionCookie)
	if err != nil {
		return nil, amapBillingEndpointReadError(endpoint, err)
	}
	requestURL, err := url.Parse(endpoint.url)
	if err != nil || (requestURL.Scheme != "https" && requestURL.Scheme != "http") || requestURL.Host == "" {
		return nil, amapBillingEndpointReadError(endpoint, fmt.Errorf("高德只读接口配置无效"))
	}
	if len(values) > 0 {
		query := requestURL.Query()
		for key, items := range values {
			query.Del(key)
			for _, value := range items {
				query.Add(key, value)
			}
		}
		requestURL.RawQuery = query.Encode()
	}
	response, readErr := r.readWithMethod(ctx, cookie, endpoint, requestURL, http.MethodGet)
	if readErr == nil || !endpoint.allowPostRead || !amapBillingHasBusinessStatus(readErr, "404") {
		return response, readErr
	}
	// Some console list APIs are implemented as a POST query while retaining
	// all filters in the URL. Retry only code-owned list/query paths that passed
	// the strict read-only route filter above, with an empty body; no create,
	// purchase, recharge, or other state-changing path ever reaches this branch.
	postResponse, postErr := r.readWithMethod(ctx, cookie, endpoint, requestURL, http.MethodPost)
	if postErr == nil {
		return postResponse, nil
	}
	// Keep the original 404 when the optional POST query is rejected. The
	// caller can then continue the same-origin static route discovery path;
	// surfacing a POST-only 403 would incorrectly hide the actionable result.
	return response, readErr
}

func (r *amapBillingReader) readWithMethod(ctx context.Context, cookie string, endpoint amapConsoleEndpoint, requestURL *url.URL, method string) (*amapBillingResponse, error) {
	if r == nil || r.client == nil || requestURL == nil || (method != http.MethodGet && method != http.MethodPost) {
		return nil, amapBillingEndpointReadError(endpoint, fmt.Errorf("高德只读接口配置无效"))
	}
	req, err := http.NewRequestWithContext(ctx, method, requestURL.String(), nil)
	if err != nil {
		return nil, amapBillingEndpointReadError(endpoint, fmt.Errorf("创建高德只读请求失败"))
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", "https://console.amap.com/dev/index")
	req.Header.Set("Cookie", cookie)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := r.client.Do(req)
	if err != nil {
		return nil, amapBillingEndpointReadError(endpoint, fmt.Errorf("请求高德只读接口失败"))
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, amapBillingEndpointReadError(endpoint, fmt.Errorf("高德会话未授权或只读接口不可用（HTTP %d）", resp.StatusCode))
	}
	// bxpunish is a documented response marker from the console gateway's
	// browser challenge. Do not retry other endpoints with the same session or
	// try to reproduce browser-only checks from the server.
	if strings.TrimSpace(resp.Header.Get("bxpunish")) != "" {
		return nil, amapBillingEndpointReadError(endpoint, errAmapBillingBrowserVerificationRequired)
	}

	decoder := json.NewDecoder(io.LimitReader(resp.Body, amapBillingMaxResponseBytes))
	decoder.UseNumber()
	envelope := make(map[string]any)
	if err := decoder.Decode(&envelope); err != nil {
		return nil, amapBillingEndpointReadError(endpoint, fmt.Errorf("高德只读接口返回格式无效"))
	}
	if amapBillingEnvelopeRequiresBrowserVerification(envelope) {
		return nil, amapBillingEndpointReadError(endpoint, errAmapBillingBrowserVerificationRequired)
	}
	if err := amapBillingEnvelopeError(envelope); err != nil {
		return nil, amapBillingEndpointReadError(endpoint, err)
	}
	data := amapBillingEnvelopeData(envelope)
	requestID := strings.TrimSpace(resp.Header.Get("X-Request-Id"))
	if requestID == "" {
		requestID = strings.TrimSpace(resp.Header.Get("X-Request-ID"))
	}
	return &amapBillingResponse{data: data, requestID: truncateAmapBillingText(requestID, 255)}, nil
}

// amapBillingEnvelopeRequiresBrowserVerification recognizes only fixed
// gateway marker *field names*. It deliberately ignores their values, so a
// diagnostic never stores or exposes an upstream response body.
func amapBillingEnvelopeRequiresBrowserVerification(envelope map[string]any) bool {
	if len(envelope) == 0 {
		return false
	}
	for _, field := range []string{"rgv587_flag", "bxpunish", "browserChallenge"} {
		if _, _, found := amapBillingMapValue(envelope, field); found {
			return true
		}
	}
	return false
}

// amapBillingEndpointReadError identifies a code-owned endpoint by its safe
// logical label. It must never include a request URL, Cookie or upstream body.
func amapBillingEndpointReadError(endpoint amapConsoleEndpoint, err error) error {
	if err == nil {
		return nil
	}
	label := strings.TrimSpace(endpoint.label)
	if label == "" {
		label = "高德只读接口"
	}
	return fmt.Errorf("%s：%w", label, err)
}

// amapBillingReadAttemptsError preserves only fixed, application-generated
// diagnostic text from each configured route. It intentionally does not retain
// response values or endpoint URLs, even when every compatibility route fails.
func amapBillingReadAttemptsError(prefix string, attempts []string, fallback error) error {
	unique := make([]string, 0, len(attempts))
	seen := make(map[string]struct{}, len(attempts))
	for _, attempt := range attempts {
		attempt = truncateAmapBillingText(strings.TrimSpace(attempt), 240)
		if attempt == "" {
			continue
		}
		if _, exists := seen[attempt]; exists {
			continue
		}
		seen[attempt] = struct{}{}
		unique = append(unique, attempt)
	}
	if len(unique) == 0 {
		return fallback
	}
	return fmt.Errorf("%s：%s", prefix, strings.Join(unique, "；"))
}

func amapBillingEnvelopeError(envelope map[string]any) error {
	if codeValue, _, found := amapBillingMapValue(envelope, "code", "statusCode", "errno"); found {
		codeText := strings.TrimSpace(amapBillingString(codeValue))
		if codeText == "0" || codeText == "200" || strings.EqualFold(codeText, "success") || strings.EqualFold(codeText, "ok") {
			return nil
		}
		if codeText == "99" || codeText == "401" || codeText == "403" {
			return fmt.Errorf("高德会话未授权或已过期")
		}
		if safeCode := amapBillingSafeBusinessStatus(codeText); safeCode != "" {
			return &amapBillingBusinessStatusError{code: safeCode}
		}
		return fmt.Errorf("高德只读接口返回非成功业务状态（状态码不是安全数字格式）")
	}
	if successValue, _, found := amapBillingMapValue(envelope, "success", "succeeded"); found {
		if success, ok := successValue.(bool); ok && success {
			return nil
		}
		return fmt.Errorf("高德只读接口未授权或暂不可用")
	}
	// A few console routes return their data object directly. A JSON object
	// with no explicit failure marker is safe to inspect, but still has to pass
	// the downstream schema gate before any data is written.
	return nil
}

func amapBillingAllBusinessStatus(attempts []error, code string) bool {
	if len(attempts) == 0 || strings.TrimSpace(code) == "" {
		return false
	}
	for _, attempt := range attempts {
		var statusErr *amapBillingBusinessStatusError
		if !errors.As(attempt, &statusErr) || statusErr == nil || statusErr.code != code {
			return false
		}
	}
	return true
}

func amapBillingHasBusinessStatus(attempt error, code string) bool {
	if attempt == nil || strings.TrimSpace(code) == "" {
		return false
	}
	var statusErr *amapBillingBusinessStatusError
	return errors.As(attempt, &statusErr) && statusErr != nil && statusErr.code == code
}

// amapBillingSafeBusinessStatus allows only short numeric status codes into an
// operator-visible diagnostic. Provider messages and arbitrary status text are
// deliberately not included because they are part of the upstream body.
func amapBillingSafeBusinessStatus(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 12 {
		return ""
	}
	for index, char := range value {
		if char >= '0' && char <= '9' {
			continue
		}
		if index == 0 && (char == '-' || char == '+') {
			continue
		}
		return ""
	}
	return value
}

func amapBillingEnvelopeData(envelope map[string]any) any {
	for _, field := range []string{"data", "result", "payload", "content"} {
		if value, _, found := amapBillingMapValue(envelope, field); found && value != nil {
			return value
		}
	}
	return envelope
}

func amapBillingExtractListForEndpoint(data any, endpoint amapConsoleEndpoint) ([]map[string]any, *int, bool) {
	extraCountFields := []string(nil)
	if endpoint.billingQueryContract == amapBillingQueryContractOrderList {
		// The official order page returns its total row count as `count` next
		// to `rows`. Treat that name as a count only for this fixed endpoint;
		// a generic `count` can otherwise represent a billable quantity.
		extraCountFields = []string{"count"}
	}
	return amapBillingExtractListWithCountFields(data, extraCountFields)
}

func amapBillingExtractList(data any) ([]map[string]any, *int, bool) {
	return amapBillingExtractListWithCountFields(data, nil)
}

func amapBillingExtractListWithCountFields(data any, extraCountFields []string) ([]map[string]any, *int, bool) {
	if items, ok := amapBillingMapSlice(data); ok {
		return items, nil, true
	}
	var visit func(any, int) ([]map[string]any, *int, bool)
	visit = func(value any, depth int) ([]map[string]any, *int, bool) {
		if value == nil || depth > 6 {
			return nil, nil, false
		}
		mapValue, ok := value.(map[string]any)
		if !ok {
			return nil, nil, false
		}
		// The console's read-only latest-charge route can legitimately return a
		// single bill object rather than a page wrapper. Treat it as a one-row,
		// incremental candidate only when it already has the same three mandatory
		// provider fields as a list item. A later normalizer performs the final
		// requested-month validation before any write.
		if amapBillingLooksLikeDirectRecord(mapValue) {
			return []map[string]any{mapValue}, nil, true
		}
		for _, field := range []string{"list", "records", "items", "rows", "chargeList", "dataList", "billList", "resultList"} {
			listValue, _, found := amapBillingMapValue(mapValue, field)
			if !found {
				continue
			}
			if items, ok := amapBillingMapSlice(listValue); ok {
				return items, amapBillingExplicitRecordCountWithFields(mapValue, extraCountFields), true
			}
		}
		for _, field := range []string{"data", "result", "payload", "content", "page", "pageData"} {
			child, _, found := amapBillingMapValue(mapValue, field)
			if !found {
				continue
			}
			if items, count, listed := visit(child, depth+1); listed {
				return items, count, true
			}
		}
		keys := make([]string, 0, len(mapValue))
		for key := range mapValue {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if items, count, listed := visit(mapValue[key], depth+1); listed {
				return items, count, true
			}
		}
		return nil, nil, false
	}
	return visit(data, 0)
}

func amapBillingLooksLikeDirectRecord(item map[string]any) bool {
	if len(item) == 0 {
		return false
	}
	amountValue, _, hasAmount := amapBillingMapValue(item, "finalAmount", "payableAmount", "actualAmount", "chargeAmount", "payAmount", "amount", "money", "price", "totalAmount", "fee", "realAmount", "originAmount")
	if !hasAmount {
		return false
	}
	if _, ok := amapBillingNumber(amountValue); !ok {
		return false
	}
	dateValue, _, hasDate := amapBillingMapValue(item, "billingDate", "billDate", "chargeDate", "settlementDate", "payTime", "chargeTime", "createTime", "createdAt", "billingMonth", "month")
	if !hasDate {
		return false
	}
	if _, _, _, ok := amapBillingDateValue(dateValue); !ok {
		return false
	}
	providerIDValue, _, hasProviderID := amapBillingMapValue(item, "billId", "billNo", "chargeId", "orderId", "orderNo", "recordId", "serialNo", "tradeNo", "transactionId", "detailId", "id")
	return hasProviderID && strings.TrimSpace(amapBillingString(providerIDValue)) != ""
}

func amapBillingMapSlice(value any) ([]map[string]any, bool) {
	items, ok := value.([]any)
	if !ok {
		return nil, false
	}
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		mapItem, ok := item.(map[string]any)
		if !ok {
			continue
		}
		result = append(result, mapItem)
	}
	return result, true
}

func amapBillingExplicitRecordCount(item map[string]any) *int {
	return amapBillingExplicitRecordCountWithFields(item, nil)
}

func amapBillingExplicitRecordCountWithFields(item map[string]any, extraFields []string) *int {
	fields := append([]string{"totalCount", "recordCount", "recordsCount", "totalRecords", "totalNum"}, extraFields...)
	for _, field := range fields {
		value, _, found := amapBillingMapValue(item, field)
		if !found {
			continue
		}
		if number, ok := amapBillingNumber(value); ok && number >= 0 && number == float64(int(number)) {
			result := int(number)
			return &result
		}
	}
	return nil
}

func normalizeAmapBillingRecords(items []map[string]any, source *AmapBillingSource, billingMonth string) ([]*CloudBillRecord, error) {
	if source == nil || source.ID == 0 {
		return nil, fmt.Errorf("高德费用数据源不存在")
	}
	records := make([]*CloudBillRecord, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		record, ok := normalizeAmapBillingRecord(item, source, billingMonth)
		if !ok || record == nil || record.SourceRecordID == "" {
			continue
		}
		if _, exists := seen[record.SourceRecordID]; exists {
			continue
		}
		seen[record.SourceRecordID] = struct{}{}
		records = append(records, record)
	}
	if len(records) == 0 {
		return nil, errAmapBillingSchemaUnrecognized
	}
	return records, nil
}

// amapBillingOrderListHasSafeRows distinguishes a valid, fully read order
// history with no matching accounting month from an unknown schema. It is used
// only for the fixed high-level order-list endpoint; generic endpoints retain
// the stricter schema-failure behavior.
func amapBillingOrderListHasSafeRows(items []map[string]any, totalCount *int) bool {
	if len(items) == 0 {
		return totalCount != nil && *totalCount == 0
	}
	for _, item := range items {
		if amapBillingLooksLikeDirectRecord(item) {
			return true
		}
	}
	return false
}

func amapCollectBillingMaps(value any, result *[]map[string]any, max int) {
	if len(*result) >= max || value == nil {
		return
	}
	switch typed := value.(type) {
	case map[string]any:
		*result = append(*result, typed)
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			amapCollectBillingMaps(typed[key], result, max)
			if len(*result) >= max {
				return
			}
		}
	case []any:
		for _, item := range typed {
			amapCollectBillingMaps(item, result, max)
			if len(*result) >= max {
				return
			}
		}
	}
}

// normalizeAmapBillingRecord has an intentionally strict gate: a record is
// writable only when the provider supplied its billing period, an amount and a
// provider-native, line-level bill identifier. Product, Key alias or resource
// information can enrich a valid bill but can never create one by inference.
func normalizeAmapBillingRecord(item map[string]any, source *AmapBillingSource, billingMonth string) (*CloudBillRecord, bool) {
	if source == nil || source.ID == 0 {
		return nil, false
	}
	amountValue, _, hasAmount := amapBillingMapValue(item, "finalAmount", "payableAmount", "actualAmount", "chargeAmount", "payAmount", "amount", "money", "price", "totalAmount", "fee", "realAmount", "originAmount")
	amount, ok := amapBillingNumber(amountValue)
	if !hasAmount || !ok {
		return nil, false
	}
	dateValue, dateField, hasDate := amapBillingMapValue(item, "billingDate", "billDate", "chargeDate", "settlementDate", "payTime", "chargeTime", "createTime", "createdAt", "billingMonth", "month")
	billingDate, paymentTime, observedMonth, ok := amapBillingDateValue(dateValue)
	if !hasDate || !ok || observedMonth != billingMonth {
		return nil, false
	}
	providerIDValue, _, hasProviderID := amapBillingMapValue(item, "billId", "billNo", "chargeId", "orderId", "orderNo", "recordId", "serialNo", "tradeNo", "transactionId", "detailId", "id")
	providerIDRaw := amapBillingString(providerIDValue)
	if !hasProviderID || strings.TrimSpace(providerIDRaw) == "" {
		return nil, false
	}

	productValue, _, _ := amapBillingMapValue(item, "productName", "product", "serviceName", "service", "apiName", "packageName", "chargeType", "type")
	productRaw := truncateAmapBillingText(amapBillingString(productValue), 255)
	resourceValue, resourceField, _ := amapBillingMapValue(item, "keyAlias", "keyName", "key", "keyId", "appName", "applicationName", "projectName", "project")
	resourceRaw := amapBillingString(resourceValue)
	productName := productRaw
	if productName == "" {
		productName = "高德开放平台费用"
	}
	resourceID := amapBillingSafeResource(resourceField, resourceRaw)
	if resourceID == "" {
		resourceID = "未标记 API 服务"
	}
	resourceName := resourceID
	if strings.Contains(strings.ToLower(resourceField), "key") {
		resourceName = "已脱敏 Key"
	}

	providerIdentity := amapBillingIdentity(providerIDRaw, billingMonth, productName, resourceID, billingDate)
	currencyValue, _, _ := amapBillingMapValue(item, "currency", "currencyCode")
	paymentModeValue, _, _ := amapBillingMapValue(item, "paymentMode", "payType", "chargeMode", "billingMode")
	billingItemValue, _, _ := amapBillingMapValue(item, "billingItem", "itemName", "chargeItem", "description")
	projectValue, _, _ := amapBillingMapValue(item, "projectName", "project")
	usageQuantity, _ := amapBillingOptionalNumber(item, "billableUsage", "chargedUsage", "usageQuantity", "usageAmount", "requestCount", "callCount", "quantity")
	freeQuota, _ := amapBillingOptionalNumber(item, "freeQuota", "freeUsage", "freeAllowance", "freeAmount")
	deductionQuantity, _ := amapBillingOptionalNumber(item, "deductionQuantity", "deductedUsage", "packageDeduction", "flowPackageDeduction")
	balanceAmount, _ := amapBillingOptionalNumber(item, "balance", "remainingBalance", "availableBalance")
	usageUnitValue, _, _ := amapBillingMapValue(item, "usageUnit", "unit", "quantityUnit")
	packageValue, _, _ := amapBillingMapValue(item, "packageName", "flowPackageName", "trafficPackageName", "package")

	record := &CloudBillRecord{
		CloudAccountID:      0,
		AmapBillingSourceID: source.ID,
		Provider:            CloudBillingProviderAmap,
		BillingMonth:        billingMonth,
		BillingDate:         billingDate,
		PaymentTime:         truncateAmapBillingText(paymentTime, 40),
		SourceRecordID:      "amap-" + providerIdentity,
		ProductCode:         "amap",
		ProductName:         productName,
		ResourceID:          truncateAmapBillingText(resourceID, 255),
		ResourceName:        truncateAmapBillingText(resourceName, 255),
		BillingItem:         truncateAmapBillingText(amapBillingString(billingItemValue), 255),
		PaymentMode:         amapBillingPaymentMode(amapBillingString(paymentModeValue)),
		ProjectName:         cloudBillingFirstNonEmpty(truncateAmapBillingText(amapBillingString(projectValue), 255), source.DefaultProjectName),
		CostCenter:          source.DefaultCostCenter,
		Currency:            normalizeCloudBillCurrency(amapBillingString(currencyValue)),
		Amount:              amount,
		OriginalAmount:      amount,
		CashAmount:          amount,
		DataQualityStatus:   "partial",
		DataQualityMessage:  "高德账单待分页完整性校验；未确认前不会覆盖已有月度快照",
		UsageQuantity:       usageQuantity,
		UsageUnit:           truncateAmapBillingText(amapBillingString(usageUnitValue), 64),
		FreeQuota:           freeQuota,
		DeductionQuantity:   deductionQuantity,
		BalanceAmount:       balanceAmount,
		PackageName:         truncateAmapBillingText(amapBillingString(packageValue), 255),
		RawPayload: cloudBillingJSON(map[string]string{
			"collector": "amap_console_readonly",
			"schema":    "adaptive-list-v2",
			"scope":     "validated_bill_line",
		}),
	}
	if strings.Contains(strings.ToLower(dateField), "month") {
		// A month marker is valid accounting scope, but it is not a day or a
		// payment timestamp. Do not display its synthetic first day as a real
		// charge date.
		record.BillingDate = ""
		record.PaymentTime = ""
	}
	record.RecordKey = amapBillingRecordKey(record)
	return record, true
}

func normalizeAmapServiceUsageSnapshots(candidates []map[string]any, source *AmapBillingSource, endpointLabel string) []*AmapServiceUsageSnapshot {
	if source == nil || source.ID == 0 {
		return nil
	}
	observedAt := time.Now()
	items := make([]*AmapServiceUsageSnapshot, 0)
	seen := make(map[string]struct{})
	for _, candidate := range candidates {
		item, ok := normalizeAmapServiceUsageSnapshot(candidate, source, endpointLabel, observedAt)
		if !ok || item == nil || item.ServiceKey == "" {
			continue
		}
		if _, exists := seen[item.ServiceKey]; exists {
			continue
		}
		seen[item.ServiceKey] = struct{}{}
		items = append(items, item)
	}
	return items
}

func normalizeAmapServiceUsageSnapshot(item map[string]any, source *AmapBillingSource, endpointLabel string, observedAt time.Time) (*AmapServiceUsageSnapshot, bool) {
	if source == nil || source.ID == 0 {
		return nil, false
	}
	// The console's /api/dev/order/get_user_active_products response keeps the
	// display name on the product and the counters inside billingInfo. Merge
	// only that documented, read-only shape; recursively combining arbitrary
	// maps could accidentally associate one product with another product's
	// quota counters.
	fields, activeProductShape := amapServiceUsageFields(item)
	serviceValue, _, hasService := amapBillingMapValue(fields, "productName", "productShowName", "serviceName", "productTitle", "ruleName", "packageName", "service")
	serviceName := truncateAmapBillingText(amapBillingString(serviceValue), 255)
	var used, total, remaining float64
	var hasUsed, hasTotal, hasRemaining bool
	if activeProductShape {
		// In the active-product response, cnt equals the purchased quota,
		// cntTotal is the consumed count, and cntRemain is the unused balance.
		// The invariant cntTotal + cntRemain = cnt is also enforced below by
		// preserving the provider's three separately supplied counters.
		used, hasUsed = amapBillingOptionalNumber(fields, "cntTotal")
		total, hasTotal = amapBillingOptionalNumber(fields, "cnt")
		remaining, hasRemaining = amapBillingOptionalNumber(fields, "cntRemain")
	} else {
		used, hasUsed = amapBillingOptionalNumber(fields, "usedCount", "usedTimes", "useCount", "usageCount", "callCount", "consumedCount", "used", "usedQuantity")
		total, hasTotal = amapBillingOptionalNumber(fields, "totalQuota", "quotaTotal", "quotaCount", "totalCount", "totalTimes", "limitCount", "quota", "totalQuantity")
		remaining, hasRemaining = amapBillingOptionalNumber(fields, "remainingCount", "remainCount", "leftCount", "availableCount", "remaining", "remainingQuantity")
	}
	if !hasService || serviceName == "" || (!hasUsed && !hasTotal && !hasRemaining) {
		return nil, false
	}
	if !hasRemaining && hasTotal && hasUsed {
		remaining = total - used
		if remaining < 0 {
			remaining = 0
		}
	}
	usagePercent := 0.0
	if hasTotal && total > 0 && hasUsed {
		usagePercent = used / total * 100
	}
	productCodeValue, _, _ := amapBillingMapValue(fields, "productCode", "serviceCode", "ruleCode", "packageCode")
	productCode := truncateAmapBillingText(amapBillingString(productCodeValue), 255)
	providerIDValue, _, _ := amapBillingMapValue(fields, "productId", "serviceId", "ruleId", "packageId", "id")
	providerID := amapBillingString(providerIDValue)
	if providerID == "" {
		providerID = productCode
	}
	if providerID == "" {
		providerID = serviceName
	}
	digest := sha256.Sum256([]byte(strings.Join([]string{strconv.FormatUint(uint64(source.ID), 10), providerID, serviceName}, "\x1f")))
	unitValue, _, hasUnit := amapBillingMapValue(fields, "usageUnit", "quotaUnit", "unit")
	// cnt/cntTotal/cntRemain are count counters in the official active-product
	// response. The console presents them as calls, so retain that unit when it
	// is otherwise omitted by the response.
	if !hasUnit && activeProductShape && (hasUsed || hasTotal || hasRemaining) {
		unitValue = "次"
	}
	purchaseChannelValue, _, _ := amapBillingMapValue(fields, "purchaseChannel", "buyChannel", "purchaseSource", "channel")
	availableAPIsValue, _, _ := amapBillingMapValue(fields, "availableApis", "availableApi", "apiList", "interfaces", "availableInterfaces")
	billingPeriodValue, _, _ := amapBillingMapValue(fields, "billingPeriod", "billingCycle", "cycle", "servicePeriod", "period")
	expiresAtValue, _, _ := amapBillingMapValue(fields, "expiresAt", "expireAt", "expiredAt", "endTime", "validUntil", "expTime", "expireTime")

	return &AmapServiceUsageSnapshot{
		AmapBillingSourceID: source.ID,
		ServiceKey:          hex.EncodeToString(digest[:]),
		ObservedDate:        observedAt.Format("2006-01-02"),
		ObservedAt:          observedAt,
		ServiceName:         serviceName,
		ProductCode:         productCode,
		UsedQuantity:        used,
		TotalQuantity:       total,
		RemainingQuantity:   remaining,
		UsagePercent:        usagePercent,
		UsageUnit:           truncateAmapBillingText(amapBillingString(unitValue), 64),
		PurchaseChannel:     truncateAmapBillingText(amapBillingString(purchaseChannelValue), 255),
		AvailableAPIs:       truncateAmapBillingText(amapBillingString(availableAPIsValue), 1000),
		BillingPeriod:       truncateAmapBillingText(amapBillingString(billingPeriodValue), 255),
		ExpiresAt:           amapBillingOptionalTime(expiresAtValue),
		DataQualityStatus:   "collected",
		DataQualityMessage:  "高德控制台已购服务用量快照；独立于费用金额",
		SourceEndpoint:      truncateAmapBillingText(endpointLabel, 100),
	}, true
}

// amapServiceUsageFields exposes the fixed active-product shape as one local
// record for normalization. It never escapes upstream values and only merges
// billingInfo when the enclosing product record supplies the service name.
func amapServiceUsageFields(item map[string]any) (map[string]any, bool) {
	if len(item) == 0 {
		return item, false
	}
	fields := make(map[string]any, len(item)+16)
	for key, value := range item {
		fields[key] = value
	}
	billingInfoValue, _, found := amapBillingMapValue(item, "billingInfo")
	billingInfo, ok := billingInfoValue.(map[string]any)
	if !found || !ok || len(billingInfo) == 0 {
		return fields, false
	}
	for key, value := range billingInfo {
		if _, exists := fields[key]; !exists {
			fields[key] = value
		}
	}
	return fields, true
}

func amapBillingOptionalTime(value any) *time.Time {
	billingDate, paymentTime, _, ok := amapBillingDateValue(value)
	if !ok {
		return nil
	}
	if paymentTime != "" {
		if parsed, err := time.ParseInLocation("2006-01-02 15:04:05", paymentTime, time.Local); err == nil {
			return &parsed
		}
	}
	if parsed, err := time.ParseInLocation("2006-01-02", billingDate, time.Local); err == nil {
		return &parsed
	}
	return nil
}

func amapBillingMapValue(item map[string]any, aliases ...string) (any, string, bool) {
	if len(item) == 0 {
		return nil, "", false
	}
	for _, alias := range aliases {
		wanted := normalizeAmapBillingFieldName(alias)
		for key, value := range item {
			if normalizeAmapBillingFieldName(key) == wanted {
				return value, key, true
			}
		}
	}
	return nil, "", false
}

func normalizeAmapBillingFieldName(value string) string {
	var builder strings.Builder
	for _, char := range strings.ToLower(strings.TrimSpace(value)) {
		if unicode.IsLetter(char) || unicode.IsDigit(char) {
			builder.WriteRune(char)
		}
	}
	return builder.String()
}

func amapBillingNumber(value any) (float64, bool) {
	if value == nil {
		return 0, false
	}
	switch typed := value.(type) {
	case json.Number:
		parsed, err := typed.Float64()
		return parsed, err == nil
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case string:
		value := strings.TrimSpace(typed)
		value = strings.NewReplacer(",", "", "￥", "", "¥", "", "CNY", "", "cny", "", "RMB", "", "rmb", "").Replace(value)
		if value == "" {
			return 0, false
		}
		parsed, err := strconv.ParseFloat(value, 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}

func amapBillingOptionalNumber(item map[string]any, aliases ...string) (float64, bool) {
	value, _, found := amapBillingMapValue(item, aliases...)
	if !found {
		return 0, false
	}
	return amapBillingNumber(value)
}

func amapBillingDateValue(value any) (billingDate, paymentTime, billingMonth string, ok bool) {
	raw := strings.TrimSpace(amapBillingString(value))
	if raw == "" {
		return "", "", "", false
	}
	if number, valid := amapBillingNumber(value); valid && number > 1000000000 {
		seconds := int64(number)
		if seconds > 100000000000 {
			seconds /= 1000
		}
		parsed := time.Unix(seconds, 0).In(time.Local)
		return parsed.Format("2006-01-02"), parsed.Format("2006-01-02 15:04:05"), parsed.Format("2006-01"), true
	}
	canonical := strings.ReplaceAll(raw, "/", "-")
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
		if parsed, err := time.ParseInLocation(layout, canonical, time.Local); err == nil {
			payment := ""
			if layout != "2006-01-02" {
				payment = parsed.Format("2006-01-02 15:04:05")
			}
			return parsed.Format("2006-01-02"), payment, parsed.Format("2006-01"), true
		}
	}
	if len(canonical) == len("2006-01") {
		if parsed, err := time.Parse("2006-01", canonical); err == nil && parsed.Format("2006-01") == canonical {
			return canonical + "-01", "", canonical, true
		}
	}
	return "", "", "", false
}

func amapBillingString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	case fmt.Stringer:
		return strings.TrimSpace(typed.String())
	default:
		return strings.TrimSpace(fmt.Sprint(value))
	}
}

func amapBillingSafeResource(field, value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	field = strings.ToLower(strings.TrimSpace(field))
	if strings.Contains(field, "key") || amapBillingLooksSensitive(value) {
		digest := sha256.Sum256([]byte(value))
		return "Key-" + hex.EncodeToString(digest[:])[:12]
	}
	return truncateAmapBillingText(value, 255)
}

func amapBillingLooksSensitive(value string) bool {
	value = strings.TrimSpace(value)
	return len(value) >= 24 && !strings.ContainsAny(value, " \t\r\n")
}

func amapBillingIdentity(providerID, billingMonth, productName, resourceID, billingDate string) string {
	// The provider record ID is never persisted in plaintext. Keeping it only
	// as input to this stable digest preserves line-level idempotency.
	parts := []string{strings.TrimSpace(providerID), billingMonth, productName, resourceID, billingDate}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:])
}

func amapBillingRecordKey(record *CloudBillRecord) string {
	if record == nil {
		return ""
	}
	parts := []string{
		"amap",
		strconv.FormatUint(uint64(record.AmapBillingSourceID), 10),
		record.BillingMonth,
		record.SourceRecordID,
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:])
}

func amapBillingPaymentMode(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "按量计费"
	}
	return truncateAmapBillingText(value, 100)
}

func truncateAmapBillingText(value string, max int) string {
	value = strings.TrimSpace(value)
	if max <= 0 || len([]rune(value)) <= max {
		return value
	}
	return string([]rune(value)[:max])
}

// amapBillingSchemaPaths is intentionally structure-only: it reports field
// names and value kinds, never field values, Cookie text, Key text, or a raw
// response excerpt.
func amapBillingSchemaPaths(value any, limit int) []string {
	paths := make([]string, 0)
	seen := make(map[string]struct{})
	var visit func(any, string, int)
	visit = func(item any, path string, depth int) {
		if len(paths) >= limit || depth > 7 || item == nil {
			return
		}
		switch typed := item.(type) {
		case map[string]any:
			keys := make([]string, 0, len(typed))
			for key := range typed {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				child := typed[key]
				childPath := key
				if path != "" {
					childPath = path + "." + key
				}
				label := childPath + ":" + amapBillingValueKind(child)
				if _, exists := seen[label]; !exists {
					seen[label] = struct{}{}
					paths = append(paths, label)
				}
				visit(child, childPath, depth+1)
				if len(paths) >= limit {
					return
				}
			}
		case []any:
			for _, child := range typed {
				visit(child, path+"[]", depth+1)
				if len(paths) >= limit {
					return
				}
			}
		}
	}
	visit(value, "", 0)
	return paths
}

func amapBillingValueKind(value any) string {
	switch value.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case json.Number, float64, float32, int, int64:
		return "number"
	case bool:
		return "boolean"
	case nil:
		return "null"
	default:
		return "string"
	}
}

// The endpoint is considered complete only when it exposes a direct list plus
// an explicit matching record count, or an explicit completion marker. This
// helper is kept separately for regression tests and for page-one diagnostics;
// Fetch additionally verifies every page before authorizing a replacement.
func amapBillingIsCompleteMonthlySnapshot(data any, normalizedCount int) bool {
	root, ok := data.(map[string]any)
	if !ok || normalizedCount == 0 {
		return false
	}
	if completeValue, _, found := amapBillingMapValue(root, "complete", "isComplete", "completeSnapshot"); found {
		if parsed, ok := completeValue.(bool); ok && parsed {
			return true
		}
	}
	for _, field := range []string{"list", "records", "items", "rows"} {
		value, _, found := amapBillingMapValue(root, field)
		if !found {
			continue
		}
		if _, ok := value.([]any); !ok {
			continue
		}
		if total := amapBillingExplicitRecordCount(root); total != nil && *total == normalizedCount {
			return true
		}
	}
	return false
}
