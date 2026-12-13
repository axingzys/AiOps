// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const capabilityOperationHandlerTestUID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

func TestCapabilityOperationEventsHandlerChecksClusterDBScopeBeforeRead(t *testing.T) {
	useCase := &capabilityOperationEventsUseCaseStub{}
	handler := newCapabilityOperationEventsHandlerForTest(useCase, func(context.Context, uint, uint) error {
		return errCapabilityV2ClusterReadDenied
	}, nil, nil)

	recorder := serveCapabilityOperationHandlerRequest(http.MethodGet, "/clusters/20/operations/"+capabilityOperationHandlerTestUID+"/events", nil, handler.ListEvents)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", recorder.Code, recorder.Body.String())
	}
	if useCase.readCount() != 0 {
		t.Fatal("event store was read before cluster scope authorization")
	}
}

func TestCapabilityOperationEventsHandlerResumesFromLastEventID(t *testing.T) {
	useCase := &capabilityOperationEventsUseCaseStub{
		readFn: func(_ context.Context, _ uint64, _ string, after uint64, _ int) (k8sservice.CapabilityOperationEventBatch, error) {
			if after != 7 {
				t.Fatalf("after sequence = %d, want 7", after)
			}
			return capabilityOperationHandlerBatch(true, 7, k8sservice.CapabilityOperationEvent{
				Sequence: 8, Type: "operation.terminal", StepKey: "done", Level: "info", Code: "OPERATION_SUCCEEDED",
				Message: "Operation completed.", Details: json.RawMessage(`{}`), CreatedAt: "2026-09-05T10:00:08Z",
			}), nil
		},
	}
	handler := newCapabilityOperationEventsHandlerForTest(useCase, allowCapabilityOperationCluster, nil, nil)
	headers := http.Header{"Last-Event-ID": []string{"7"}, "Authorization": []string{"Bearer middleware-owned-token"}}
	recorder := serveCapabilityOperationHandlerRequest(http.MethodGet, "/clusters/20/operations/"+capabilityOperationHandlerTestUID+"/stream", headers, handler.Stream)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, "event: operation.snapshot") || !strings.Contains(body, "id: 8\nevent: operation.terminal") {
		t.Fatalf("missing snapshot or replayed terminal event: %s", body)
	}
	if strings.Contains(body, "id: 7\n") {
		t.Fatalf("Last-Event-ID event was replayed twice: %s", body)
	}
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Fatalf("Content-Type = %q", got)
	}
}

func TestCapabilityOperationEventsHandlerReturns410BeforeStartingExpiredStream(t *testing.T) {
	useCase := &capabilityOperationEventsUseCaseStub{
		readFn: func(context.Context, uint64, string, uint64, int) (k8sservice.CapabilityOperationEventBatch, error) {
			return k8sservice.CapabilityOperationEventBatch{}, k8sservice.ErrCapabilityOperationCursorExpired
		},
	}
	handler := newCapabilityOperationEventsHandlerForTest(useCase, allowCapabilityOperationCluster, nil, nil)
	headers := http.Header{"Last-Event-ID": []string{"3"}}
	recorder := serveCapabilityOperationHandlerRequest(http.MethodGet, "/clusters/20/operations/"+capabilityOperationHandlerTestUID+"/stream", headers, handler.Stream)

	if recorder.Code != http.StatusGone {
		t.Fatalf("status = %d, want 410; body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"code":"EVENT_CURSOR_EXPIRED"`) {
		t.Fatalf("missing stable cursor error: %s", recorder.Body.String())
	}
	if strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatal("expired cursor incorrectly started an SSE response")
	}
}

func TestCapabilityOperationEventsHandlerRejectsLiveStreamOutsideKindAllowlist(t *testing.T) {
	useCase := &capabilityOperationEventsUseCaseStub{
		liveStreamFn: func(context.Context, uint64, string) error {
			return k8sservice.ErrCapabilityOperationLiveStreamDisabled
		},
	}
	handler := newCapabilityOperationEventsHandlerForTest(useCase, allowCapabilityOperationCluster, nil, nil)
	recorder := serveCapabilityOperationHandlerRequest(http.MethodGet, "/clusters/20/operations/"+capabilityOperationHandlerTestUID+"/stream", nil, handler.Stream)

	if recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(), `"code":"OPERATION_STREAM_DISABLED"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if useCase.readCount() != 0 {
		t.Fatal("denied live stream reached event read")
	}
}

func TestCapabilityOperationEventsHandlerEmitsInjectedFifteenSecondHeartbeat(t *testing.T) {
	useCase := &capabilityOperationEventsUseCaseStub{
		readFn: func(context.Context, uint64, string, uint64, int) (k8sservice.CapabilityOperationEventBatch, error) {
			return capabilityOperationHandlerBatch(false, 0), nil
		},
	}
	tickers := newCapabilityOperationTickerFactoryStub()
	now := time.Date(2026, 9, 5, 10, 0, 15, 0, time.UTC)
	handler := newCapabilityOperationEventsHandlerForTest(useCase, allowCapabilityOperationCluster, tickers, func() time.Time { return now })

	gin.SetMode(gin.TestMode)
	router := capabilityOperationTestRouter(handler.Stream)
	request := httptest.NewRequest(http.MethodGet, "/clusters/20/operations/"+capabilityOperationHandlerTestUID+"/stream", nil)
	ctx, cancel := context.WithCancel(request.Context())
	request = request.WithContext(ctx)
	recorder := newHeartbeatNotifyingRecorder()
	done := make(chan struct{})
	go func() {
		router.ServeHTTP(recorder, request)
		close(done)
	}()

	pollTicker := tickers.waitForTicker(t, capabilityOperationStreamPollInterval)
	heartbeatTicker := tickers.waitForTicker(t, capabilityOperationStreamHeartbeatInterval)
	heartbeatTicker.channel <- now
	select {
	case <-recorder.heartbeatWritten:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("heartbeat was not written")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stream did not stop after request cancellation")
	}

	body := recorder.Body.String()
	if !strings.Contains(body, "event: heartbeat") || !strings.Contains(body, `"observedAt":"2026-09-05T10:00:15Z"`) {
		t.Fatalf("heartbeat payload missing: %s", body)
	}
	if !pollTicker.stoppedValue() || !heartbeatTicker.stoppedValue() {
		t.Fatal("stream tickers were not stopped")
	}
}

func TestCapabilityOperationEventsHandlerCancelRequiresIdempotencyKey(t *testing.T) {
	useCase := &capabilityOperationEventsUseCaseStub{}
	handler := newCapabilityOperationEventsHandlerForTest(useCase, allowCapabilityOperationCluster, nil, nil)
	recorder := serveCapabilityOperationHandlerRequest(http.MethodPost, "/clusters/20/operations/"+capabilityOperationHandlerTestUID+"/cancel", nil, handler.Cancel)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"code":"INVALID_IDEMPOTENCY_KEY"`) || useCase.cancelCount() != 0 {
		t.Fatalf("missing idempotency rejection or mutation reached service: %s", recorder.Body.String())
	}
}

func TestCapabilityOperationEventsHandlerCancelReturns202AndUsesMiddlewareActor(t *testing.T) {
	requestedAt := "2026-09-05T10:00:00Z"
	useCase := &capabilityOperationEventsUseCaseStub{
		cancelFn: func(_ context.Context, request k8sservice.CapabilityOperationCancellationRequest) (k8sservice.CapabilityOperationCancellationResult, error) {
			if request.ClusterID != 20 || request.OperationUID != capabilityOperationHandlerTestUID || request.IdempotencyKey != "cancel-key-0001" {
				t.Fatalf("unexpected cancellation request: %#v", request)
			}
			if request.ActorID != 7 || request.ActorName != "test-operator" {
				t.Fatalf("actor did not come from middleware context: %#v", request)
			}
			return k8sservice.CapabilityOperationCancellationResult{
				SchemaVersion: "capability-v2", OperationID: request.OperationUID, Status: model.OperationStatusRunning,
				Accepted: true, CancelRequestedAt: requestedAt,
			}, nil
		},
	}
	handler := newCapabilityOperationEventsHandlerForTest(useCase, allowCapabilityOperationCluster, nil, func() time.Time {
		return time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	})
	headers := http.Header{"Idempotency-Key": []string{"cancel-key-0001"}}
	recorder := serveCapabilityOperationHandlerRequest(http.MethodPost, "/clusters/20/operations/"+capabilityOperationHandlerTestUID+"/cancel", headers, handler.Cancel)

	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"accepted":true`) || !strings.Contains(recorder.Body.String(), `"schemaVersion":"capability-v2"`) {
		t.Fatalf("unexpected cancellation response: %s", recorder.Body.String())
	}
}

func TestCapabilityOperationEventsHandlerCancelRequiresExactSchemaVersion(t *testing.T) {
	useCase := &capabilityOperationEventsUseCaseStub{}
	handler := newCapabilityOperationEventsHandlerForTest(useCase, allowCapabilityOperationCluster, nil, nil)
	for _, body := range []string{"", `{}`, `{"schemaVersion":"capability-v3"}`, `{"schemaVersion":"capability-v2","future":true}`} {
		recorder := serveCapabilityOperationHandlerRequestWithBody(
			http.MethodPost,
			"/clusters/20/operations/"+capabilityOperationHandlerTestUID+"/cancel",
			body,
			http.Header{"Idempotency-Key": []string{"cancel-key-0001"}},
			handler.Cancel,
		)
		if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"code":"INVALID_OPERATION_CANCELLATION"`) {
			t.Errorf("body=%q status=%d response=%s", body, recorder.Code, recorder.Body.String())
		}
	}
	if useCase.cancelCount() != 0 {
		t.Fatalf("invalid cancellation bodies reached service %d times", useCase.cancelCount())
	}
}

func TestCapabilityOperationEventsHandlerMapsDisabledCancelGateWithoutStartingWork(t *testing.T) {
	useCase := &capabilityOperationEventsUseCaseStub{
		cancelFn: func(context.Context, k8sservice.CapabilityOperationCancellationRequest) (k8sservice.CapabilityOperationCancellationResult, error) {
			return k8sservice.CapabilityOperationCancellationResult{}, k8sservice.ErrCapabilityOperationCancellationDisabled
		},
	}
	handler := newCapabilityOperationEventsHandlerForTest(useCase, allowCapabilityOperationCluster, nil, nil)
	headers := http.Header{"Idempotency-Key": []string{"cancel-key-0001"}}
	recorder := serveCapabilityOperationHandlerRequest(http.MethodPost, "/clusters/20/operations/"+capabilityOperationHandlerTestUID+"/cancel", headers, handler.Cancel)

	if recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(), `"code":"MANAGED_WRITES_DISABLED"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestCapabilityOperationEventsHandlerRejectsInvalidCursor(t *testing.T) {
	useCase := &capabilityOperationEventsUseCaseStub{}
	handler := newCapabilityOperationEventsHandlerForTest(useCase, allowCapabilityOperationCluster, nil, nil)
	headers := http.Header{"Last-Event-ID": []string{"1\r\nmalicious"}}
	recorder := serveCapabilityOperationHandlerRequest(http.MethodGet, "/clusters/20/operations/"+capabilityOperationHandlerTestUID+"/events", headers, handler.ListEvents)
	if recorder.Code != http.StatusBadRequest || useCase.readCount() != 0 {
		t.Fatalf("status=%d reads=%d body=%s", recorder.Code, useCase.readCount(), recorder.Body.String())
	}
}

func TestCapabilityOperationEventsHandlerSourceStartsNoGoroutineAndLeavesAuthorizationToMiddleware(t *testing.T) {
	source, err := parser.ParseFile(token.NewFileSet(), "capability_operation_events_handler.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(source, func(node ast.Node) bool {
		if _, ok := node.(*ast.GoStmt); ok {
			t.Error("operation event HTTP handler must not start a goroutine")
		}
		return true
	})
	encoded, err := os.ReadFile("capability_operation_events_handler.go")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(bytes.ToLower(encoded), []byte(`getheader("authorization")`)) {
		t.Fatal("handler parsed Authorization itself instead of using middleware identity")
	}
}

func serveCapabilityOperationHandlerRequest(method, target string, headers http.Header, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	body := ""
	if method == http.MethodPost {
		body = `{"schemaVersion":"capability-v2"}`
	}
	return serveCapabilityOperationHandlerRequestWithBody(method, target, body, headers, handler)
}

func serveCapabilityOperationHandlerRequestWithBody(method, target, body string, headers http.Header, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	router := capabilityOperationTestRouter(handler)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	for key, values := range headers {
		for _, value := range values {
			request.Header.Add(key, value)
		}
	}
	router.ServeHTTP(recorder, request)
	return recorder
}

func capabilityOperationTestRouter(handler gin.HandlerFunc) *gin.Engine {
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", uint(7))
		c.Set("username", "test-operator")
		c.Next()
	})
	router.GET("/clusters/:id/operations/:operationId/events", handler)
	router.GET("/clusters/:id/operations/:operationId/stream", handler)
	router.POST("/clusters/:id/operations/:operationId/cancel", handler)
	return router
}

func allowCapabilityOperationCluster(context.Context, uint, uint) error { return nil }

func capabilityOperationHandlerBatch(terminal bool, after uint64, events ...k8sservice.CapabilityOperationEvent) k8sservice.CapabilityOperationEventBatch {
	status := model.OperationStatusRunning
	if terminal {
		status = model.OperationStatusSucceeded
	}
	next := after
	if len(events) > 0 {
		next = events[len(events)-1].Sequence
	}
	return k8sservice.CapabilityOperationEventBatch{
		SchemaVersion: "capability-v2",
		Operation: k8sservice.CapabilityOperationSnapshot{
			ID: capabilityOperationHandlerTestUID, ClusterID: "20", Status: status,
		},
		Items: events, AfterSequence: after, NextSequence: next, Terminal: terminal,
	}
}

type capabilityOperationEventsUseCaseStub struct {
	mu sync.Mutex

	readFn       func(context.Context, uint64, string, uint64, int) (k8sservice.CapabilityOperationEventBatch, error)
	liveStreamFn func(context.Context, uint64, string) error
	cancelFn     func(context.Context, k8sservice.CapabilityOperationCancellationRequest) (k8sservice.CapabilityOperationCancellationResult, error)

	reads   int
	cancels int
}

func (stub *capabilityOperationEventsUseCaseStub) ReadEvents(ctx context.Context, clusterID uint64, uid string, after uint64, limit int) (k8sservice.CapabilityOperationEventBatch, error) {
	stub.mu.Lock()
	stub.reads++
	fn := stub.readFn
	stub.mu.Unlock()
	if fn == nil {
		return capabilityOperationHandlerBatch(false, after), nil
	}
	return fn(ctx, clusterID, uid, after, limit)
}

func (stub *capabilityOperationEventsUseCaseStub) RequestCancellation(ctx context.Context, request k8sservice.CapabilityOperationCancellationRequest) (k8sservice.CapabilityOperationCancellationResult, error) {
	stub.mu.Lock()
	stub.cancels++
	fn := stub.cancelFn
	stub.mu.Unlock()
	if fn == nil {
		return k8sservice.CapabilityOperationCancellationResult{}, nil
	}
	return fn(ctx, request)
}

func (stub *capabilityOperationEventsUseCaseStub) AuthorizeLiveStream(ctx context.Context, clusterID uint64, operationUID string) error {
	stub.mu.Lock()
	fn := stub.liveStreamFn
	stub.mu.Unlock()
	if fn == nil {
		return nil
	}
	return fn(ctx, clusterID, operationUID)
}

func (stub *capabilityOperationEventsUseCaseStub) readCount() int {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return stub.reads
}

func (stub *capabilityOperationEventsUseCaseStub) cancelCount() int {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return stub.cancels
}

type capabilityOperationTickerStub struct {
	channel chan time.Time
	mu      sync.Mutex
	stopped bool
}

func (ticker *capabilityOperationTickerStub) Channel() <-chan time.Time { return ticker.channel }

func (ticker *capabilityOperationTickerStub) Stop() {
	ticker.mu.Lock()
	ticker.stopped = true
	ticker.mu.Unlock()
}

func (ticker *capabilityOperationTickerStub) stoppedValue() bool {
	ticker.mu.Lock()
	defer ticker.mu.Unlock()
	return ticker.stopped
}

type capabilityOperationTickerFactoryStub struct {
	mu      sync.Mutex
	tickers map[time.Duration]*capabilityOperationTickerStub
	created chan time.Duration
}

func newCapabilityOperationTickerFactoryStub() *capabilityOperationTickerFactoryStub {
	return &capabilityOperationTickerFactoryStub{
		tickers: make(map[time.Duration]*capabilityOperationTickerStub),
		created: make(chan time.Duration, 2),
	}
}

func (factory *capabilityOperationTickerFactoryStub) NewTicker(interval time.Duration) CapabilityOperationStreamTicker {
	factory.mu.Lock()
	ticker := &capabilityOperationTickerStub{channel: make(chan time.Time, 1)}
	factory.tickers[interval] = ticker
	factory.mu.Unlock()
	factory.created <- interval
	return ticker
}

func (factory *capabilityOperationTickerFactoryStub) waitForTicker(t *testing.T, interval time.Duration) *capabilityOperationTickerStub {
	t.Helper()
	deadline := time.After(time.Second)
	for {
		factory.mu.Lock()
		ticker := factory.tickers[interval]
		factory.mu.Unlock()
		if ticker != nil {
			return ticker
		}
		select {
		case <-factory.created:
		case <-deadline:
			t.Fatalf("ticker %s was not created", interval)
		}
	}
}

type heartbeatNotifyingRecorder struct {
	*httptest.ResponseRecorder
	heartbeatWritten chan struct{}
	once             sync.Once
}

func newHeartbeatNotifyingRecorder() *heartbeatNotifyingRecorder {
	return &heartbeatNotifyingRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		heartbeatWritten: make(chan struct{}),
	}
}

func (recorder *heartbeatNotifyingRecorder) Write(value []byte) (int, error) {
	written, err := recorder.ResponseRecorder.Write(value)
	if bytes.Contains(value, []byte("event: heartbeat")) {
		recorder.once.Do(func() { close(recorder.heartbeatWritten) })
	}
	return written, err
}
