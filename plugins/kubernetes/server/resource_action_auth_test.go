package server

import (
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPauseWorkloadRequiresAuthenticatedUserBeforeClusterClient(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/pause", strings.NewReader(`{"clusterId":1,"namespace":"ns","name":"web","type":"Deployment","paused":true}`))
	c.Request.Header.Set("Content-Type", "application/json")
	(&ResourceHandler{}).PauseWorkload(c)
	if w.Code != 401 {
		t.Fatalf("unauthenticated pause accepted: %d", w.Code)
	}
}
