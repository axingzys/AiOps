package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestNodeDrainHTTPDoesNotReportPartialOrTimedOutSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, test := range []struct {
		name    string
		batch   bool
		results []NodeDrainResult
		status  int
	}{
		{"singleFailure", false, []NodeDrainResult{{NodeName: "n1", Message: "PDB blocked"}}, http.StatusConflict},
		{"singleTimeout", false, []NodeDrainResult{{NodeName: "n1", TimedOut: true}}, http.StatusGatewayTimeout},
		{"partialBatch", true, []NodeDrainResult{{NodeName: "n1", Success: true}, {NodeName: "n2"}}, http.StatusMultiStatus},
		{"success", false, []NodeDrainResult{{NodeName: "n1", Success: true}}, http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			writeNodeDrainResponse(ctx, test.results, test.batch)
			if recorder.Code != test.status {
				t.Fatalf("HTTP %d: %s", recorder.Code, recorder.Body.String())
			}
			var body struct {
				Code int `json:"code"`
				Data struct {
					Success bool `json:"success"`
				} `json:"data"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if test.status != http.StatusOK && (body.Code == 0 || body.Data.Success) {
				t.Fatalf("failure reported success: %s", recorder.Body.String())
			}
		})
	}
}

func TestNodeDrainRequestOptionsDecodeAtTopLevel(t *testing.T) {
	var req BatchDrainNodesRequest
	if err := json.Unmarshal([]byte(`{"clusterId":1,"nodeNames":["n1"],"force":true,"ignoreDaemonsets":false,"timeout":90}`), &req); err != nil {
		t.Fatal(err)
	}
	if !req.Force || req.IgnoreDaemonsets == nil || *req.IgnoreDaemonsets || req.Timeout != 90 {
		t.Fatalf("options = %#v", req)
	}
}
