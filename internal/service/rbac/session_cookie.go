package rbac

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	sessionCookieName        = "opshub_session"
	desktopSessionCookiePath = "/api/v1/desktop-sessions"
	oauthSessionCookiePath   = "/oauth2/authorize"
)

func desktopPlaybackCookiePath(c *gin.Context) bool {
	return (c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead) &&
		strings.HasPrefix(c.Request.URL.Path, desktopSessionCookiePath+"/") &&
		strings.HasSuffix(c.Request.URL.Path, "/recording/play")
}

func secureSessionCookie(c *gin.Context) bool {
	return c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")
}

func WriteSessionCookies(c *gin.Context, token string, ttl time.Duration) {
	// Expire the broad legacy cookie. Only native playback and OAuth redirects need cookies.
	writePlatformCookie(c, sessionCookieName, "", "/", -1)
	for _, path := range []string{desktopSessionCookiePath, oauthSessionCookiePath} {
		writePlatformCookie(c, sessionCookieName, token, path, int(ttl/time.Second))
	}
}

func ClearSessionCookies(c *gin.Context) {
	for _, path := range []string{"/", desktopSessionCookiePath, oauthSessionCookiePath} {
		writePlatformCookie(c, sessionCookieName, "", path, -1)
	}
}

func WriteTrustedDeviceCookie(c *gin.Context, token string, maxAge int) {
	writePlatformCookie(c, "mfa_trusted_device", token, "/api/v1/public", maxAge)
}

func writePlatformCookie(c *gin.Context, name, token, path string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: name, Value: token, Path: path, MaxAge: maxAge, Secure: secureSessionCookie(c),
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}
