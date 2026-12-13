package rbac

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestParseTokenAcceptsOnlyHumanSessionTokens(t *testing.T) {
	service := NewAuthService("test-only", nil)
	for _, kind := range []string{"", "mfa", "mfa_setup", "agent", "auth"} {
		signed, err := service.signToken(7, "test", 0, kind, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.ParseToken(signed)
		if (err == nil) != (kind == "auth") {
			t.Fatalf("unexpected result for token kind %q: %v", kind, err)
		}
	}
}

func TestSessionRevalidatesVersionAccountAndCurrentTimeout(t *testing.T) {
	ctx := context.Background()
	service := NewAuthService("test-only", nil)
	isActive := true
	version := uint64(5)
	service.SetSessionUserLookup(func(context.Context, uint) (bool, uint64, error) { return isActive, version, nil })
	timeout := time.Hour
	required := false
	service.sessionPolicy = func(context.Context) (time.Duration, bool, error) { return timeout, required, nil }
	service.mfaEnrolled = func(context.Context, uint) (bool, error) { return false, nil }
	signed, _, err := service.IssueSession(ctx, 9, "test", version)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := service.ParseToken(signed)
	if err != nil {
		t.Fatal(err)
	}
	auth := NewAuthMiddleware(service)
	if err := auth.ValidateSession(ctx, claims); err != nil {
		t.Fatal(err)
	}
	isActive = false
	if err := auth.ValidateSession(ctx, claims); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("disabled account retained access")
	}
	isActive = true
	version++
	if err := auth.ValidateSession(ctx, claims); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("revoked account version retained access")
	}
	if _, _, err := service.IssueSession(ctx, 9, "test", claims.TokenVersion); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("stale password verification could issue a fresh login")
	}
	claims.TokenVersion = version
	claims.IssuedAt = jwt.NewNumericDate(time.Now().Add(-10 * time.Minute))
	if err := auth.ValidateSession(ctx, claims); err != nil {
		t.Fatal(err)
	}
	timeout = 5 * time.Minute
	if err := auth.ValidateSession(ctx, claims); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("new timeout was not applied to existing session")
	}
	timeout = time.Hour
	required = true
	if err := auth.ValidateSession(ctx, claims); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("an unenrolled user retained access after the MFA policy was enforced")
	}
}
