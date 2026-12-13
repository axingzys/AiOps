package mfa

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp/totp"
	mfabiz "github.com/ydcloud-dy/opshub/internal/biz/mfa"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	mfaservice "github.com/ydcloud-dy/opshub/internal/service/mfa"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/logger"
	"go.uber.org/zap"
)

type mfaLoginTestRepository struct {
	mfabiz.Repository
	setting *mfabiz.UserMFA
	logs    []mfabiz.MFALog
}

func (r *mfaLoginTestRepository) WithUserSession(_ context.Context, _ uint, _ uint64, fn func(mfabiz.Repository) error) error {
	return fn(r)
}

func (r *mfaLoginTestRepository) DeleteUserTrustedDevices(context.Context, uint) error { return nil }

func (r *mfaLoginTestRepository) DeleteMFA(context.Context, uint) error {
	r.setting = nil
	return nil
}

func (r *mfaLoginTestRepository) GetUserMFA(_ context.Context, userID uint) (*mfabiz.UserMFA, error) {
	if r.setting == nil || r.setting.UserID != userID {
		return nil, nil
	}
	setting := *r.setting
	return &setting, nil
}

func (r *mfaLoginTestRepository) CreateMFA(_ context.Context, setting *mfabiz.UserMFA) error {
	copy := *setting
	r.setting = &copy
	return nil
}

func (r *mfaLoginTestRepository) UpdateMFA(ctx context.Context, setting *mfabiz.UserMFA) error {
	return r.CreateMFA(ctx, setting)
}

func (r *mfaLoginTestRepository) CreateLog(_ context.Context, entry *mfabiz.MFALog) error {
	r.logs = append(r.logs, *entry)
	return nil
}

type mfaLoginTestUserRepository struct{ rbacbiz.UserRepo }

const mfaLoginTestPasswordHash = "$2a$10$test-password-hash-must-never-reach-login-response"

func (mfaLoginTestUserRepository) GetByID(_ context.Context, userID uint) (*rbacbiz.SysUser, error) {
	if userID != 7 {
		return nil, os.ErrNotExist
	}
	user := &rbacbiz.SysUser{Username: "mfa-test-user", Password: mfaLoginTestPasswordHash, Status: 1}
	user.ID = userID
	return user, nil
}

func newMFALoginTestRouter(t *testing.T) (*gin.Engine, *rbacservice.AuthService, string, string, *mfaLoginTestRepository) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previousLogger := logger.Log
	logger.Log = zap.NewNop()
	t.Cleanup(func() { logger.Log = previousLogger })
	repo := &mfaLoginTestRepository{}
	useCase := mfabiz.NewUseCase(repo, "OpsHub MFA test", []byte("test-only-mfa-encryption-key"))
	setup, err := useCase.SetupMFA(context.Background(), 7, "mfa-test-user", 0, "", false)
	if err != nil {
		t.Fatal(err)
	}
	// Generate the authenticator's code with an independent implementation, then
	// use the real encryption, verification and login service paths.
	code, err := totp.GenerateCode(setup.Secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := useCase.VerifyAndEnableMFA(context.Background(), 7, 0, setup.EnrollmentID, code, "127.0.0.1", "test", false); err != nil {
		t.Fatalf("could not enable test MFA: %v", err)
	}
	auth := rbacservice.NewAuthService("test-only-mfa-login-jwt-key", nil)
	mfaToken, err := auth.GenerateMFAToken(7, "mfa-test-user")
	if err != nil {
		t.Fatal(err)
	}
	service := mfaservice.NewService(useCase, auth, rbacbiz.NewUserUseCase(mfaLoginTestUserRepository{}))
	router := gin.New()
	NewHTTPServer(service).RegisterPublicRoutes(router.Group("/api/v1/public"))
	return router, auth, mfaToken, code, repo
}

func TestMFALoginSetsVerifiedSessionCookie(t *testing.T) {
	for _, tc := range []struct {
		name, scheme, forwardedProto string
		secure                       bool
	}{{"http", "http", "", false}, {"direct-https", "https", "", true}, {"proxied-https", "http", "https", true}} {
		t.Run(tc.name, func(t *testing.T) {
			router, auth, mfaToken, code, repo := newMFALoginTestRouter(t)
			payload, err := json.Marshal(map[string]any{"mfaToken": mfaToken, "code": code, "rememberDevice": false})
			if err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, tc.scheme+"://opshub.example/api/v1/public/auth/mfa/login", bytes.NewReader(payload))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("X-Forwarded-Proto", tc.forwardedProto)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Fatalf("MFA login HTTP status=%d", response.Code)
			}
			if bytes.Contains(response.Body.Bytes(), []byte(mfaLoginTestPasswordHash)) {
				t.Fatal("MFA login exposed the stored password hash")
			}
			var result struct {
				Code int `json:"code"`
				Data struct {
					Token string `json:"token"`
				} `json:"data"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			cookies := response.Result().Cookies()
			if result.Code != 0 || len(cookies) != 3 {
				t.Fatal("successful MFA login did not issue scoped cookies")
			}
			for i, path := range []string{"/", "/api/v1/desktop-sessions", "/oauth2/authorize"} {
				cookie := cookies[i]
				if cookie.Name != "opshub_session" || !cookie.HttpOnly || cookie.Secure != tc.secure || cookie.Path != path || cookie.SameSite != http.SameSiteLaxMode {
					t.Fatalf("incorrect session cookie policy: %+v", cookie)
				}
				if path == "/" {
					if cookie.MaxAge >= 0 || cookie.Value != "" {
						t.Fatal("broad cookie was not expired")
					}
					continue
				}
				if cookie.Value == "" || cookie.Value == mfaToken || cookie.Value != result.Data.Token || cookie.MaxAge != 3600 {
					t.Fatal("session cookie does not contain the final login token")
				}
				claims, err := auth.ParseToken(cookie.Value)
				if err != nil || claims.UserID != 7 || claims.Username != "mfa-test-user" || claims.TokenType != "auth" {
					t.Fatal("session cookie is not a verified authentication token")
				}
			}
			if last := repo.logs[len(repo.logs)-1]; last.Action != "verify" || !last.Success {
				t.Fatal("successful response skipped actual MFA verification")
			}
		})
	}
}

func TestMFALoginFailureDoesNotSetSessionCookie(t *testing.T) {
	for _, scenario := range []string{"invalid-code", "invalid-mfa-token"} {
		t.Run(scenario, func(t *testing.T) {
			router, _, mfaToken, code, repo := newMFALoginTestRouter(t)
			if scenario == "invalid-code" {
				code = "not-a-valid-code"
			} else {
				mfaToken = "not-a-valid-token"
			}
			payload, err := json.Marshal(map[string]string{"mfaToken": mfaToken, "code": code})
			if err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, "https://opshub.example/api/v1/public/auth/mfa/login", bytes.NewReader(payload))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized || len(response.Header().Values("Set-Cookie")) != 0 {
				t.Fatalf("failed MFA response status=%d cookie count=%d", response.Code, len(response.Header().Values("Set-Cookie")))
			}
			if scenario == "invalid-code" {
				if last := repo.logs[len(repo.logs)-1]; last.Action != "verify" || last.Success {
					t.Fatal("invalid code did not reach actual MFA verification")
				}
			}
		})
	}
}

func TestMFARebindKeepsCurrentFactorUntilConfirmed(t *testing.T) {
	_, auth, _, currentCode, repo := newMFALoginTestRouter(t)
	instance := mfabiz.NewUseCase(repo, "OpsHub MFA test", []byte("test-only-mfa-encryption-key"))
	service := mfaservice.NewService(instance, auth, rbacbiz.NewUserUseCase(mfaLoginTestUserRepository{}))
	middleware := rbacservice.NewAuthMiddleware(auth)
	middleware.SetActiveUserCheck(func(context.Context, uint) (bool, error) { return true, nil })
	jwtToken, err := auth.GenerateToken(7, "mfa-test-user")
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	NewHTTPServer(service).RegisterRoutes(router.Group("/api/v1", middleware.AuthRequired()))
	api := func(path string, data any, want int) *httptest.ResponseRecorder {
		t.Helper()
		payload, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(payload))
		request.Header.Set("Authorization", "Bearer "+jwtToken)
		request.Header.Set("Content-Type", "application/json")
		result := httptest.NewRecorder()
		router.ServeHTTP(result, request)
		if result.Code != want {
			t.Fatalf("%s got %d want %d", path, result.Code, want)
		}
		return result
	}
	before := *repo.setting
	api("/api/v1/mfa/setup", map[string]string{}, http.StatusBadRequest)
	api("/api/v1/mfa/disable", map[string]string{"code": "abcdef"}, http.StatusBadRequest)
	if !repo.setting.IsEnabled() || repo.setting.TOTPSecret != before.TOTPSecret || repo.setting.EnrollmentID != "" {
		t.Fatal("unverified requests changed the current factor")
	}

	created := api("/api/v1/mfa/setup", map[string]string{"currentCode": currentCode}, http.StatusOK)
	var body struct {
		Data mfabiz.MFASetupResponse `json:"data"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Data.EnrollmentID == "" || !repo.setting.IsEnabled() || repo.setting.TOTPSecret != before.TOTPSecret {
		t.Fatal("staging replacement modified the enabled factor")
	}
	api("/api/v1/mfa/enable", map[string]string{"enrollmentId": body.Data.EnrollmentID, "code": "abcdef"}, http.StatusBadRequest)
	if !repo.setting.IsEnabled() || repo.setting.TOTPSecret != before.TOTPSecret {
		t.Fatal("incorrect code modified the enabled factor")
	}
	newCode, err := totp.GenerateCode(body.Data.Secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	api("/api/v1/mfa/enable", map[string]string{"enrollmentId": body.Data.EnrollmentID, "code": newCode}, http.StatusOK)
	if !repo.setting.IsEnabled() || repo.setting.TOTPSecret == before.TOTPSecret || repo.setting.EnrollmentID != "" {
		t.Fatal("verified enrollment did not replace the enabled factor")
	}
	api("/api/v1/mfa/enable", map[string]string{"enrollmentId": body.Data.EnrollmentID, "code": newCode}, http.StatusBadRequest)
}
