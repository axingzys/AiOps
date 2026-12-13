package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"k8s.io/client-go/rest"
)

func TestResourceEventsStaleCursorRequiresExplicitResync(t *testing.T) {
	var objectReads atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "selfsubjectaccessreviews") {
			objectReads.Add(1)
			http.Error(w, "unexpected resource read", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"apiVersion":"authorization.k8s.io/v1","kind":"SelfSubjectAccessReview","status":{"allowed":true}}`)
	}))
	defer api.Close()
	h := &resourceEventsHandler{active: map[uint]int{}, configForUser: func(context.Context, uint, uint) (*rest.Config, error) { return &rest.Config{Host: api.URL}, nil }}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/clusters/:id/resource-events", func(c *gin.Context) { c.Set("user_id", uint(7)); h.Stream(c) })
	request := httptest.NewRequest(http.MethodGet, "/clusters/1/resource-events?namespace=team&kinds=Pod", nil)
	request.Header.Set("Last-Event-ID", "retention-expired-private-cursor")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	body := response.Body.String()
	if response.Code != 200 || !strings.Contains(body, "event: resync-required") || !strings.Contains(body, `"reason":"cursor-not-retained"`) || strings.Contains(body, "private-cursor") || strings.Contains(body, "resource-added") || objectReads.Load() != 0 {
		t.Fatalf("stale cursor replayed data or failed silently: status=%d body=%s", response.Code, body)
	}
	if len(h.active) != 0 {
		t.Fatal("resync connection retained quota")
	}
}
