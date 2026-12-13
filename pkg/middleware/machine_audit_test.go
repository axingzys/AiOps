package middleware

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestMachineErrorsKeepFirstChangeSummaryRecoveryAndIdentity(t *testing.T) {
	l := newMachineAuditLimiter()
	now := time.Now()
	if emit, _, _ := l.observe("a", "401", true, now); !emit {
		t.Fatal("first error lost")
	}
	for i := 0; i < 30; i++ {
		if emit, _, _ := l.observe("a", "401", true, now.Add(time.Minute)); emit {
			t.Fatal("duplicate emitted")
		}
	}
	if emit, n, _ := l.observe("a", "401", true, now.Add(10*time.Minute)); !emit || n != 30 {
		t.Fatalf("summary lost: %t %d", emit, n)
	}
	if emit, _, _ := l.observe("a", "503", true, now.Add(11*time.Minute)); !emit {
		t.Fatal("different failure suppressed")
	}
	if emit, _, _ := l.observe("b", "503", true, now.Add(11*time.Minute)); !emit {
		t.Fatal("another identity suppressed")
	}
	if emit, _, recovered := l.observe("a", "", false, now.Add(12*time.Minute)); !emit || !recovered {
		t.Fatal("recovery lost")
	}
	if emit, _, _ := l.observe("a", "", false, now.Add(13*time.Minute)); emit {
		t.Fatal("normal transport added audit")
	}
	if emit, _, _ := l.observe("a", "401", true, now.Add(14*time.Minute)); !emit {
		t.Fatal("new failure after recovery lost")
	}
}

func TestMachineAuditIsBoundedAndDoesNotIncludeTokens(t *testing.T) {
	l := newMachineAuditLimiter()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 400; j++ {
				l.observe(fmt.Sprintf("%d:%d", n, j), "401", true, time.Now())
			}
		}(i)
	}
	wg.Wait()
	if len(l.states) > 2048 {
		t.Fatal("unbounded error map")
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/api/v1/public/agents/report", nil)
	c.Request.Header.Set("Authorization", "Bearer first-secret")
	a := machineAuditIdentity(c)
	c.Request.Header.Set("Authorization", "Bearer second-secret")
	b := machineAuditIdentity(c)
	if a == b {
		t.Fatal("different credentials merged")
	}
	if strings.Contains(a, "first-secret") || strings.Contains(b, "second-secret") {
		t.Fatal("raw token in aggregation key")
	}
	if machineBusinessErrorKey([]byte(`{"code":401,"message":"expired"}`)) == machineBusinessErrorKey([]byte(`{"code":401,"message":"disabled"}`)) {
		t.Fatal("different business errors collapsed")
	}
	if routineMachineAuditProtocol("POST", "/api/v1/system/config") || routineMachineAuditProtocol("GET", "/api/v1/public/agents/report") {
		t.Fatal("human action or wrong verb throttled")
	}
}

func TestMissingMetricsDoesNotTouchAuditStore(t *testing.T) {
	r := gin.New()
	r.Use(AuditLogOperation(nil))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if w.Code != 404 {
		t.Fatal("metrics response changed")
	}
}
