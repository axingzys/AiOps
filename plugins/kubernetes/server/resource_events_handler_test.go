package server

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"k8s.io/client-go/rest"
)

func TestResourceStreamReauthorizationAndMetadataOnly(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(fmt.Sprint("revoked=", revoked), func(t *testing.T) {
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.Contains(r.URL.Path, "selfsubjectaccessreviews") {
					_, _ = io.WriteString(w, `{"apiVersion":"authorization.k8s.io/v1","kind":"SelfSubjectAccessReview","status":{"allowed":true}}`)
					return
				}
				if r.URL.Query().Get("watch") == "true" {
					_, _ = io.WriteString(w, "{\"type\":\"MODIFIED\",\"object\":{\"apiVersion\":\"v1\",\"kind\":\"Pod\",\"metadata\":{\"name\":\"web\",\"namespace\":\"ns\",\"uid\":\"id\",\"resourceVersion\":\"8\",\"annotations\":{\"config\":\"PRIVATE\"}},\"status\":{\"phase\":\"Running\"}}}\n")
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					return
				}
				_, _ = io.WriteString(w, `{"apiVersion":"v1","kind":"PodList","metadata":{"resourceVersion":"7"},"items":[]}`)
			}))
			defer api.Close()
			var calls atomic.Int32
			h := &resourceEventsHandler{active: map[uint]int{}, configForUser: func(context.Context, uint, uint) (*rest.Config, error) {
				if calls.Add(1) > 1 && revoked {
					return nil, fmt.Errorf("revoked")
				}
				return &rest.Config{Host: api.URL}, nil
			}}
			gin.SetMode(gin.TestMode)
			router := gin.New()
			router.GET("/clusters/:id/resource-events", func(c *gin.Context) { c.Set("user_id", uint(7)); h.Stream(c) })
			app := httptest.NewServer(router)
			defer app.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, "GET", app.URL+"/clusters/1/resource-events?namespace=ns&kinds=Pod", nil)
			response, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			want := "resource-updated"
			if revoked {
				want = "authorization-changed"
			}
			reader := bufio.NewScanner(response.Body)
			found := false
			all := ""
			for reader.Scan() {
				line := reader.Text()
				all += line
				if strings.HasPrefix(line, "event: "+want) {
					found = true
				}
				if found && strings.HasPrefix(line, "data:") {
					break
				}
			}
			if !found || strings.Contains(all, "PRIVATE") {
				t.Fatalf("unsafe or missing stream event: %s", all)
			}
			if revoked && strings.Contains(all, "resource-updated") {
				t.Fatal("resource escaped after revocation")
			}
			cancel()
		})
	}
}

func TestResourceStreamRequiresNamespaceAndSupportedKind(t *testing.T) {
	for _, query := range []string{"", "?namespace=ns&kinds=Secret"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("user_id", uint(7))
		c.Params = gin.Params{{Key: "id", Value: "1"}}
		c.Request = httptest.NewRequest("GET", "/events"+query, nil)
		(&resourceEventsHandler{}).Stream(c)
		if w.Code != 400 {
			t.Fatalf("invalid scope accepted: %d", w.Code)
		}
	}
}

func TestResourceStreamRejectsContradictoryOrIncompleteAuthorization(t *testing.T) {
	for _, status := range []string{`{"allowed":true,"denied":true}`, `{"allowed":true,"evaluationError":"backend unavailable"}`} {
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"apiVersion":"authorization.k8s.io/v1","kind":"SelfSubjectAccessReview","status":`+status+`}`)
		}))
		kinds, err := resourceStreamKinds("Pod")
		if err != nil {
			t.Fatal(err)
		}
		if canStreamResources(context.Background(), &rest.Config{Host: api.URL}, kinds, "ns") {
			t.Fatal("uncertain authorization granted")
		}
		api.Close()
	}
}
