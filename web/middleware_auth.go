package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/unimap-icp-hunter/project/internal/logger"
)

type contextKey string

const (
	authContextKey contextKey = "auth"
)

type AuthInfo struct {
	Authenticated bool
	Token        string
	IsAdmin      bool
}

func WithAuthInfo(ctx context.Context, authInfo AuthInfo) context.Context {
	return context.WithValue(ctx, authContextKey, authInfo)
}

func GetAuthInfo(ctx context.Context) (AuthInfo, bool) {
	authInfo, ok := ctx.Value(authContextKey).(AuthInfo)
	return authInfo, ok
}

func (s *Server) adminAuthMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			authInfo := AuthInfo{Authenticated: false, IsAdmin: false}

			if s.isPublicPath(r.URL.Path) {
				next.ServeHTTP(w, r.WithContext(WithAuthInfo(ctx, authInfo)))
				return
			}

			if s.getSessionToken(r) != "" {
				authInfo.Authenticated = true
				authInfo.IsAdmin = true
				next.ServeHTTP(w, r.WithContext(WithAuthInfo(ctx, authInfo)))
				return
			}

			token := r.Header.Get("X-Admin-Token")
			if token == "" {
				token = extractBearerToken(r.Header.Get("Authorization"))
			}
			adminToken := s.adminToken()
			if adminToken != "" && token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(adminToken)) == 1 {
				authInfo.Authenticated = true
				authInfo.Token = token
				authInfo.IsAdmin = true
				next.ServeHTTP(w, r.WithContext(WithAuthInfo(ctx, authInfo)))
				return
			}

			if isBrowserRequest(r) {
				http.Redirect(w, r, "/login", http.StatusFound)
				return
			}
			writeJSON(w, http.StatusUnauthorized, map[string]string{
				"error": "unauthorized: valid admin token required",
			})
		})
	}
}

func isBrowserRequest(r *http.Request) bool {
	return r.Method == http.MethodGet &&
		strings.Contains(r.Header.Get("Accept"), "text/html")
}

func isScreenshotBridgePath(path string) bool {
	return strings.HasPrefix(path, "/api/screenshot/bridge/")
}

func (s *Server) isPublicPath(path string) bool {
	publicPrefixes := []string{
		"/static/",
		"/screenshots/",
		"/api/screenshot/bridge/",
	}
	for _, prefix := range publicPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	publicExact := []string{
		"/health",
		"/health/ready",
		"/health/live",
		"/login",
		"/api/login",
		"/api/logout",
	}
	for _, p := range publicExact {
		if path == p {
			return true
		}
	}
	return false
}

func generateRandomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "fallback-token-" + string(rune(48)) + string(rune(48)) + string(rune(48)) + string(rune(48))
	}
	return hex.EncodeToString(b)
}

func maskTokenForLog(token string) string {
	if len(token) <= 8 {
		return "****"
	}
	return token[:4] + "****" + token[len(token)-4:]
}

func (s *Server) adminToken() string {
	if s.config == nil || !s.config.Web.Auth.Enabled {
		return ""
	}
	token := s.config.Web.Auth.AdminToken
	if token != "" {
		return token
	}
	s.configMutex.Lock()
	defer s.configMutex.Unlock()
	if s.config.Web.Auth.AdminToken != "" {
		return s.config.Web.Auth.AdminToken
	}
	token = generateRandomToken()
	s.config.Web.Auth.AdminToken = token
	logger.Warnf("Admin token was not configured; auto-generated a random token: %s (save this to config.yaml)", maskTokenForLog(token))
	return token
}
