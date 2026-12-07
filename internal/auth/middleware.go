package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

type contextKey string

const (
	APIKeyIDKey          contextKey = "api_key_id"
	APIKeyPermissionsKey contextKey = "api_key_permissions"
)

// AuthMiddleware 认证中间件
type AuthMiddleware struct {
	keyManager *APIKeyManager
}

// NewAuthMiddleware 创建认证中间件
func NewAuthMiddleware(keyManager *APIKeyManager) *AuthMiddleware {
	return &AuthMiddleware{
		keyManager: keyManager,
	}
}

// RequireAPIKey 需要API密钥的中间件
func (m *AuthMiddleware) RequireAPIKey(permission string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			apiKey := m.extractAPIKey(r)
			if apiKey == "" {
				m.writeAuthError(w, "API key is required")
				return
			}

			keyInfo, err := m.keyManager.ValidateAPIKey(apiKey)
			if err != nil {
				m.writeAuthError(w, "invalid API key")
				return
			}

			if permission != "" && !m.keyManager.CheckPermission(apiKey, permission) {
				// 认证已通过、只是权限不够 → 403。用 401 会让客户端以为 key 不对，
				// 于是去换 key 而不是换权限；对 api:scan 这档尤其致命：
				// "拿 execute key 打 nuclei" 必须是一条清楚的 403。
				m.writePermissionError(w, permission)
				return
			}

			m.keyManager.UpdateLastUsed(apiKey)

			ctx := context.WithValue(r.Context(), APIKeyIDKey, keyInfo.ID)
			ctx = context.WithValue(ctx, APIKeyPermissionsKey, keyInfo.Permissions)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// OptionalAPIKey 可选API密钥的中间件（不强制要求）
func (m *AuthMiddleware) OptionalAPIKey() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			apiKey := m.extractAPIKey(r)
			if apiKey != "" {
				keyInfo, err := m.keyManager.ValidateAPIKey(apiKey)
				if err == nil {
					m.keyManager.UpdateLastUsed(apiKey)
					ctx := context.WithValue(r.Context(), APIKeyIDKey, keyInfo.ID)
					ctx = context.WithValue(ctx, APIKeyPermissionsKey, keyInfo.Permissions)
					r = r.WithContext(ctx)
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// extractAPIKey 从请求中提取API密钥
func (m *AuthMiddleware) extractAPIKey(r *http.Request) string {
	authHeader := r.Header.Get("Authorization")
	if authHeader != "" {
		if strings.HasPrefix(strings.ToLower(authHeader), "apikey ") {
			return strings.TrimSpace(authHeader[7:])
		}
		if strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
			return strings.TrimSpace(authHeader[7:])
		}
	}

	apiKeyHeader := r.Header.Get("X-API-Key")
	if apiKeyHeader != "" {
		return strings.TrimSpace(apiKeyHeader)
	}

	return ""
}

// writePermissionError 写 403：key 有效但缺少所需权限。
func (m *AuthMiddleware) writePermissionError(w http.ResponseWriter, permission string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"code":    "forbidden",
		"message": "insufficient permissions: " + permission,
		"status":  "error",
	})
}

// writeAuthError 写入认证错误响应
func (m *AuthMiddleware) writeAuthError(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"code":    "unauthorized",
		"message": message,
		"status":  "error",
	})
}

// APIKeyIDFromContext 从 context 中获取 API 密钥 ID。
func APIKeyIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v := ctx.Value(APIKeyIDKey); v != nil {
		if id, ok := v.(string); ok {
			return id
		}
	}
	return ""
}

// APIKeyPermissionsFromContext 从 context 中获取 API 密钥权限列表。
func APIKeyPermissionsFromContext(ctx context.Context) []string {
	if ctx == nil {
		return nil
	}
	if v := ctx.Value(APIKeyPermissionsKey); v != nil {
		if perms, ok := v.([]string); ok {
			return perms
		}
	}
	return nil
}

// HasAuthContext 报告 context 是否携带已认证的 API Key 上下文。
func HasAuthContext(ctx context.Context) bool {
	return ctx != nil && (ctx.Value(APIKeyIDKey) != nil || ctx.Value(APIKeyPermissionsKey) != nil)
}

// HasPermissionInContext 检查 context 中的 API Key 是否具备指定权限。
func HasPermissionInContext(ctx context.Context, permission string) bool {
	if permission == "" {
		return true
	}
	for _, p := range APIKeyPermissionsFromContext(ctx) {
		if p == permission || p == "admin" {
			return true
		}
	}
	return false
}

// GetAPIKeyID 从请求上下文中获取API密钥ID
func GetAPIKeyID(r *http.Request) string {
	return APIKeyIDFromContext(r.Context())
}

// GetAPIKeyPermissions 从请求上下文中获取API密钥权限
func GetAPIKeyPermissions(r *http.Request) []string {
	if perms := APIKeyPermissionsFromContext(r.Context()); perms != nil {
		return perms
	}
	return []string{}
}

// HasPermission 检查请求是否具有特定权限
func HasPermission(r *http.Request, permission string) bool {
	return HasPermissionInContext(r.Context(), permission)
}
