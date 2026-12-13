package asset

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aliyun/alibaba-cloud-sdk-go/services/bssopenapi"
	tencenterrors "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/errors"
)

type aliyunBillingRoundTripperFunc func(*http.Request) (*http.Response, error)

func (fn aliyunBillingRoundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestAliyunCloudBillingClientUsesHTTPSAndRetriesTransientErrors(t *testing.T) {
	client, err := newAliyunCloudBillingClient(&CloudAccount{AccessKey: "test-ak", SecretKey: "test-sk"})
	if err != nil {
		t.Fatalf("newAliyunCloudBillingClient: %v", err)
	}

	attempts := 0
	client.SetTransport(aliyunBillingRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
		attempts++
		if request.URL.Scheme != "https" {
			t.Fatalf("scheme = %q, want https", request.URL.Scheme)
		}
		if request.URL.Host != "business.aliyuncs.com" {
			t.Fatalf("host = %q, want business.aliyuncs.com", request.URL.Host)
		}
		if request.Method != http.MethodPost {
			t.Fatalf("method = %q, want POST", request.Method)
		}
		if request.URL.Query().Get("Action") != "QueryInstanceBill" {
			t.Fatal("expected QueryInstanceBill action")
		}
		if attempts == 1 {
			return nil, errors.New("temporary DNS error")
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{
              "Success": true,
              "RequestId": "test-request",
              "Data": {"TotalCount": 0, "Items": {"Item": []}}
            }`)),
		}, nil
	}))

	response, err := client.QueryInstanceBill(newAliyunCloudBillingRequest("2026-08", 1))
	if err != nil {
		t.Fatalf("QueryInstanceBill: %v", err)
	}
	if response == nil || !response.Success {
		t.Fatal("expected a successful response")
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}
}

func TestWrapAliyunCloudBillingRequestErrorDoesNotExposeURL(t *testing.T) {
	err := wrapAliyunCloudBillingRequestError(&url.Error{
		Op:  "Post",
		URL: "https://business.aliyuncs.com/?AccessKeyId=test-ak&Signature=test-signature",
		Err: errors.New("lookup business.aliyuncs.com: i/o timeout"),
	})
	if strings.Contains(err.Error(), "test-ak") || strings.Contains(err.Error(), "test-signature") {
		t.Fatalf("signed URL leaked: %v", err)
	}
	if !strings.Contains(err.Error(), "lookup business.aliyuncs.com") {
		t.Fatalf("expected concise transport cause: %v", err)
	}
}

func TestNewAliyunCloudBillRecordMapsProviderTimes(t *testing.T) {
	account := &CloudAccount{}
	account.ID = 42
	record := newAliyunCloudBillRecord(account, "2026-07", bssopenapi.Item{
		RecordID:          "record-1",
		SubOrderId:        "sub-order-1",
		InstanceID:        "i-example",
		PaymentTime:       "2026-07-10 23:35:15",
		UsageStartTime:    "2026-07-10 23:35:14",
		UsageEndTime:      "2027-01-10 23:35:14",
		ServicePeriod:     "6",
		ServicePeriodUnit: "Month",
	}, 1, 0)

	if got, want := record.PaymentTime, "2026-07-10 23:35:15"; got != want {
		t.Fatalf("PaymentTime = %q, want %q", got, want)
	}
	if got, want := record.UsageStartTime, "2026-07-10 23:35:14"; got != want {
		t.Fatalf("UsageStartTime = %q, want %q", got, want)
	}
	if got, want := record.UsageEndTime, "2027-01-10 23:35:14"; got != want {
		t.Fatalf("UsageEndTime = %q, want %q", got, want)
	}
	if got, want := record.ProviderRecordID, "record-1"; got != want {
		t.Fatalf("ProviderRecordID = %q, want %q", got, want)
	}
	if got, want := record.SubOrderID, "sub-order-1"; got != want {
		t.Fatalf("SubOrderID = %q, want %q", got, want)
	}
	if got, want := record.ServicePeriod, "6"; got != want {
		t.Fatalf("ServicePeriod = %q, want %q", got, want)
	}
	if got, want := record.ServicePeriodUnit, "Month"; got != want {
		t.Fatalf("ServicePeriodUnit = %q, want %q", got, want)
	}
}

func TestNewAliyunCloudBillingDetailRequestUsesQueryBillOverHTTPS(t *testing.T) {
	req := newAliyunCloudBillingDetailRequest("2026-07", 2)
	if got, want := req.GetActionName(), "QueryBill"; got != want {
		t.Fatalf("action = %q, want %q", got, want)
	}
	if got, want := strings.ToLower(req.GetScheme()), "https"; got != want {
		t.Fatalf("scheme = %q, want %q", got, want)
	}
	if got, want := req.GetMethod(), "POST"; got != want {
		t.Fatalf("method = %q, want %q", got, want)
	}
	if got, want := req.BillingCycle, "2026-07"; got != want {
		t.Fatalf("billing cycle = %q, want %q", got, want)
	}
	if got, want := string(req.PageNum), "2"; got != want {
		t.Fatalf("page number = %q, want %q", got, want)
	}
	if got, want := string(req.PageSize), "300"; got != want {
		t.Fatalf("page size = %q, want %q", got, want)
	}
	if got, want := string(req.IsHideZeroCharge), "true"; got != want {
		t.Fatalf("is hide zero charge = %q, want %q", got, want)
	}
}

func TestNewAliyunCloudBillingDailyDateRequestUsesDescribeInstanceBillDailyOverHTTPS(t *testing.T) {
	req := newAliyunCloudBillingDailyDateRequest("2026-07", "2026-07-10", "next-token")
	if got, want := req.GetActionName(), "DescribeInstanceBill"; got != want {
		t.Fatalf("action = %q, want %q", got, want)
	}
	if got, want := strings.ToLower(req.GetScheme()), "https"; got != want {
		t.Fatalf("scheme = %q, want %q", got, want)
	}
	if got, want := req.GetMethod(), "POST"; got != want {
		t.Fatalf("method = %q, want %q", got, want)
	}
	if got, want := req.BillingCycle, "2026-07"; got != want {
		t.Fatalf("billing cycle = %q, want %q", got, want)
	}
	if got, want := req.BillingDate, "2026-07-10"; got != want {
		t.Fatalf("billing date = %q, want %q", got, want)
	}
	if got, want := req.Granularity, "DAILY"; got != want {
		t.Fatalf("granularity = %q, want %q", got, want)
	}
	if got, want := string(req.MaxResults), "300"; got != want {
		t.Fatalf("max results = %q, want %q", got, want)
	}
	if got, want := req.NextToken, "next-token"; got != want {
		t.Fatalf("next token = %q, want %q", got, want)
	}
	if got, want := string(req.IsHideZeroCharge), "true"; got != want {
		t.Fatalf("is hide zero charge = %q, want %q", got, want)
	}
}

func TestAliyunCloudBillingMonthDaysUsesShanghaiCalendarAndDoesNotQueryFutureDays(t *testing.T) {
	shanghai := time.FixedZone("CST", 8*60*60)
	completed, err := aliyunCloudBillingMonthDays("2026-07", time.Date(2026, time.August, 2, 9, 0, 0, 0, shanghai))
	if err != nil {
		t.Fatalf("completed month days: %v", err)
	}
	if got, want := len(completed), 31; got != want || completed[0] != "2026-07-01" || completed[len(completed)-1] != "2026-07-31" {
		t.Fatalf("completed month days = %#v, want 2026-07-01 through 2026-07-31", completed)
	}
	current, err := aliyunCloudBillingMonthDays("2026-08", time.Date(2026, time.August, 2, 9, 0, 0, 0, shanghai))
	if err != nil {
		t.Fatalf("current month days: %v", err)
	}
	if got, want := strings.Join(current, ","), "2026-08-01,2026-08-02"; got != want {
		t.Fatalf("current month days = %q, want %q", got, want)
	}
	if _, err := aliyunCloudBillingMonthDays("2026-09", time.Date(2026, time.August, 2, 9, 0, 0, 0, shanghai)); err == nil {
		t.Fatal("future month should be rejected")
	}
}

func TestNewAliyunCloudBillDateEnrichmentUsesResourceIdentityAndDay(t *testing.T) {
	detail := newAliyunCloudBillDateEnrichment(bssopenapi.Item{
		ResourceInstanceId: "i-resource",
		ProductCode:        "ecs",
		ProductType:        "ecs.g7",
		BillingItem:        "InstanceType",
		SubscriptionType:   "PayAsYouGo",
		BizType:            "PayAsYouGoBill",
		Region:             "cn-guangzhou",
		ZoneName:           "华南3（广州）",
	}, "2026-07-10")
	if detail.ResourceID != "i-resource" || detail.ProductCode != "ecs" || detail.BillingDate != "2026-07-10" {
		t.Fatalf("unexpected date enrichment: %#v", detail)
	}
}

func TestNewAliyunCloudBillDetailStageMapsQueryBillTimesAndStableIDs(t *testing.T) {
	account := &CloudAccount{}
	account.ID = 42
	observedAt := time.Date(2026, time.September, 1, 2, 20, 0, 0, time.FixedZone("CST", 8*60*60))
	detail, err := newAliyunCloudBillDetailStage(account, "2026-07", bssopenapi.Item{
		RecordID:             "record-1",
		SubOrderId:           "sub-order-1",
		PaymentTransactionID: "transaction-1",
		InstanceID:           "i-example",
		ProductCode:          "ecs",
		ProductType:          "ecs.g7",
		PaymentTime:          "2026-07-10 23:35:15",
		UsageStartTime:       "2026-07-10 23:35:14",
		UsageEndTime:         "2027-01-10 23:35:14",
		ServicePeriod:        "6",
		ServicePeriodUnit:    "Month",
	}, "request-1", observedAt)
	if err != nil {
		t.Fatalf("newAliyunCloudBillDetailStage() error = %v", err)
	}
	if got, want := detail.ProviderRecordID, "record-1"; got != want {
		t.Fatalf("provider record ID = %q, want %q", got, want)
	}
	if got, want := detail.SubOrderID, "sub-order-1"; got != want {
		t.Fatalf("sub-order ID = %q, want %q", got, want)
	}
	if got, want := detail.PaymentTransactionID, "transaction-1"; got != want {
		t.Fatalf("payment transaction ID = %q, want %q", got, want)
	}
	if got, want := detail.PaymentTime, "2026-07-10 23:35:15"; got != want {
		t.Fatalf("payment time = %q, want %q", got, want)
	}
	if got, want := detail.UsageStartTime, "2026-07-10 23:35:14"; got != want {
		t.Fatalf("usage start time = %q, want %q", got, want)
	}
	if got, want := detail.UsageEndTime, "2027-01-10 23:35:14"; got != want {
		t.Fatalf("usage end time = %q, want %q", got, want)
	}
	if got, want := detail.ServicePeriod, "6"; got != want {
		t.Fatalf("service period = %q, want %q", got, want)
	}
	if got, want := detail.ServicePeriodUnit, "Month"; got != want {
		t.Fatalf("service period unit = %q, want %q", got, want)
	}
	if got, want := detail.PeriodKind, AliyunBillDetailPeriodBillingUsage; got != want {
		t.Fatalf("period kind = %q, want %q", got, want)
	}
	if got, want := detail.ProviderRequestID, "request-1"; got != want {
		t.Fatalf("request ID = %q, want %q", got, want)
	}
	if !detail.ObservedAt.Equal(observedAt.UTC()) {
		t.Fatalf("observed at = %s, want %s", detail.ObservedAt, observedAt.UTC())
	}
	if detail.RawPayload == "" {
		t.Fatal("expected raw QueryBill payload")
	}
}

func TestNewAliyunCloudBillDetailStageRejectsMissingRecordID(t *testing.T) {
	_, err := newAliyunCloudBillDetailStage(&CloudAccount{}, "2026-07", bssopenapi.Item{}, "request-1", time.Now())
	if err == nil || !strings.Contains(err.Error(), "RecordID") {
		t.Fatalf("newAliyunCloudBillDetailStage() error = %v, want missing RecordID", err)
	}
}

func TestTencentCloudBillingProviderUsesSharedThrottle(t *testing.T) {
	provider := newTencentCloudBillingProvider(100)
	if provider.limiter == nil {
		t.Fatal("expected Tencent billing request limiter")
	}
	if got := provider.limiter.Burst(); got != 1 {
		t.Fatalf("limiter burst = %d, want 1", got)
	}
	if got := float64(provider.limiter.Limit()); got != 4 {
		t.Fatalf("limiter rate = %v, want 4 QPS", got)
	}

	clientProfile := newTencentCloudBillingClientProfile()
	if clientProfile.HttpProfile.Endpoint != "billing.tencentcloudapi.com" {
		t.Fatalf("endpoint = %q, want billing.tencentcloudapi.com", clientProfile.HttpProfile.Endpoint)
	}
}

func TestTencentCloudBillingRetriesRetryableProviderErrors(t *testing.T) {
	calls := 0
	var waits []time.Duration
	err := retryTencentCloudBillingRequestWithWait(
		context.Background(),
		func() error {
			calls++
			switch calls {
			case 1:
				return tencenterrors.NewTencentCloudSDKError("RequestLimitExceeded", "rate limited", "request-id")
			case 2:
				return tencenterrors.NewTencentCloudSDKError("FailedOperation.SummaryDataNotReady", "not ready", "request-id")
			}
			return nil
		},
		func(_ context.Context, delay time.Duration) error {
			waits = append(waits, delay)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("retryTencentCloudBillingRequestWithWait: %v", err)
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
	if len(waits) != 2 || waits[0] != time.Second || waits[1] != 2*time.Second {
		t.Fatalf("waits = %v, want [1s 2s]", waits)
	}
}

func TestTencentCloudBillingDoesNotRetryOtherProviderErrors(t *testing.T) {
	calls := 0
	err := retryTencentCloudBillingRequestWithWait(
		context.Background(),
		func() error {
			calls++
			return tencenterrors.NewTencentCloudSDKError("AuthFailure.SignatureFailure", "invalid signature", "request-id")
		},
		func(context.Context, time.Duration) error {
			t.Fatal("must not wait for a non-retryable error")
			return nil
		},
	)
	if err == nil {
		t.Fatal("expected provider error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestTencentCloudBillingRetryStopsWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	err := retryTencentCloudBillingRequestWithWait(
		ctx,
		func() error {
			calls++
			return tencenterrors.NewTencentCloudSDKError("RequestLimitExceeded", "rate limited", "request-id")
		},
		func(context.Context, time.Duration) error {
			cancel()
			return ctx.Err()
		},
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestTencentCloudBillingRetryStopsAtLimit(t *testing.T) {
	calls := 0
	waits := 0
	err := retryTencentCloudBillingRequestWithWait(
		context.Background(),
		func() error {
			calls++
			return tencenterrors.NewTencentCloudSDKError("RequestLimitExceeded", "rate limited", "request-id")
		},
		func(context.Context, time.Duration) error {
			waits++
			return nil
		},
	)
	if err == nil {
		t.Fatal("expected rate-limit error after retries are exhausted")
	}
	if calls != tencentCloudBillRetryTimes+1 {
		t.Fatalf("calls = %d, want %d", calls, tencentCloudBillRetryTimes+1)
	}
	if waits != tencentCloudBillRetryTimes {
		t.Fatalf("waits = %d, want %d", waits, tencentCloudBillRetryTimes)
	}
}
