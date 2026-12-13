package asset

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
)

type stubNetworkDeviceRepo struct {
	devices map[uint]*asset.NetworkDevice
	getErr  error
}

func (r *stubNetworkDeviceRepo) List(_ context.Context, _ asset.NetworkDeviceQuery) ([]asset.NetworkDevice, int64, error) {
	rows := make([]asset.NetworkDevice, 0, len(r.devices))
	for _, item := range r.devices {
		rows = append(rows, *item)
	}
	return rows, int64(len(rows)), nil
}

func (r *stubNetworkDeviceRepo) Get(_ context.Context, id uint) (*asset.NetworkDevice, error) {
	if r.getErr != nil {
		return nil, r.getErr
	}
	device, ok := r.devices[id]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	copyDevice := *device
	return &copyDevice, nil
}

func (r *stubNetworkDeviceRepo) Save(_ context.Context, _ *asset.NetworkDevice) error {
	return nil
}

func (r *stubNetworkDeviceRepo) Delete(_ context.Context, _ uint) error {
	return nil
}

func TestNetworkDeviceServiceGet(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &stubNetworkDeviceRepo{
		devices: map[uint]*asset.NetworkDevice{
			7: {
				ID:             7,
				Name:           "华为防火墙 192.168.0.1",
				DeviceType:     "firewall",
				Address:        "https://192.168.0.1:8443",
				CredentialID:   3,
				CredentialName: "华为防火墙 Web 管理",
				Remark:         "主出口防火墙",
			},
		},
	}
	svc := NewNetworkDeviceService(repo, nil)
	router := gin.New()
	router.GET("/api/v1/network-devices/:id", svc.Get)

	t.Run("returns device payload when present", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/network-devices/7", nil)
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected HTTP 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Code int `json:"code"`
			Data struct {
				Device     asset.NetworkDevice `json:"device"`
				CanManage  bool                `json:"canManage"`
				CanBind    bool                `json:"canBind"`
				CanMonitor bool                `json:"canMonitor"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}
		if body.Code != 0 || body.Data.Device.ID != 7 || body.Data.Device.Name != "华为防火墙 192.168.0.1" {
			t.Fatalf("unexpected payload: %+v", body)
		}
	})

	decodeCode := func(t *testing.T, rec *httptest.ResponseRecorder) int {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("expected envelope HTTP 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("failed to decode envelope: %v", err)
		}
		return body.Code
	}

	t.Run("returns 404 business code when missing", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/network-devices/99", nil)
		router.ServeHTTP(rec, req)
		if got := decodeCode(t, rec); got != http.StatusNotFound {
			t.Fatalf("expected business code 404, got %d", got)
		}
	})

	t.Run("returns 400 business code on invalid id", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/network-devices/not-a-number", nil)
		router.ServeHTTP(rec, req)
		if got := decodeCode(t, rec); got != http.StatusBadRequest {
			t.Fatalf("expected business code 400, got %d", got)
		}
	})

	t.Run("returns 500 business code on repo failure", func(t *testing.T) {
		repo.getErr = errors.New("db unavailable")
		defer func() { repo.getErr = nil }()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/network-devices/7", nil)
		router.ServeHTTP(rec, req)
		if got := decodeCode(t, rec); got != http.StatusInternalServerError {
			t.Fatalf("expected business code 500, got %d", got)
		}
	})
}
