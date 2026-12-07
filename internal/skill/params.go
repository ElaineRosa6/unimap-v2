package skill

import (
	"context"
	"fmt"
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/auth"
)

type permissionedSkill interface {
	RequiredPermission() string
}

// AuthorizeSkill enforces skill-level declared permissions when an auth context is active.
func AuthorizeSkill(ctx context.Context, sk Skill) error {
	ps, ok := sk.(permissionedSkill)
	if !ok {
		return nil
	}
	if perm := ps.RequiredPermission(); perm != "" && auth.HasAuthContext(ctx) && !auth.HasPermissionInContext(ctx, perm) {
		return fmt.Errorf("insufficient permissions: %s", perm)
	}
	return nil
}

func paramString(params map[string]interface{}, key string) string {
	value, _ := params[key].(string)
	return value
}

func paramNonEmptyString(params map[string]interface{}, key, fallback string) string {
	if value, ok := params[key].(string); ok && value != "" {
		return value
	}
	return fallback
}

func paramInt(params map[string]interface{}, key string, fallback int) int {
	switch value := params[key].(type) {
	case float64:
		return int(value)
	case int:
		return value
	default:
		return fallback
	}
}

func paramBool(params map[string]interface{}, key string, fallback bool) bool {
	switch value := params[key].(type) {
	case bool:
		return value
	case string:
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true", "yes", "1":
			return true
		case "false", "no", "0":
			return false
		default:
			return fallback
		}
	default:
		return fallback
	}
}

func paramStringSlice(params map[string]interface{}, key string) []string {
	switch value := params[key].(type) {
	case []string:
		return value
	case []interface{}:
		result := make([]string, 0, len(value))
		for _, item := range value {
			if text, ok := item.(string); ok {
				result = append(result, text)
			}
		}
		return result
	default:
		return nil
	}
}

func paramStringMap(params map[string]interface{}, key string) (map[string]string, bool, error) {
	raw, exists := params[key]
	if !exists || raw == nil {
		return nil, false, nil
	}

	switch value := raw.(type) {
	case map[string]string:
		result := make(map[string]string, len(value))
		for name, query := range value {
			result[name] = query
		}
		return result, true, nil
	case map[string]interface{}:
		result := make(map[string]string, len(value))
		for name, query := range value {
			text, ok := query.(string)
			if !ok {
				return nil, true, ErrInvalidParameter(key)
			}
			result[name] = text
		}
		return result, true, nil
	default:
		return nil, true, ErrInvalidParameter(key)
	}
}

// paramObjectSlice normalizes object arrays arriving from MCP ([]interface{}) or REST ([]map[string]interface{}).
func paramObjectSlice(params map[string]interface{}, key string) []map[string]interface{} {
	switch value := params[key].(type) {
	case []map[string]interface{}:
		return value
	case []interface{}:
		objects := make([]map[string]interface{}, 0, len(value))
		for _, item := range value {
			if object, ok := item.(map[string]interface{}); ok {
				objects = append(objects, object)
			}
		}
		return objects
	default:
		return nil
	}
}

func mapStringValue(object map[string]interface{}, key string) string {
	value, _ := object[key].(string)
	return strings.TrimSpace(value)
}
