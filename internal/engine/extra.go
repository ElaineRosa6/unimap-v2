package engine

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
)

// collectJSONFieldNames walks a struct type (recursing into anonymous embedded
// fields) collecting the JSON tag name of every exported field.
func collectJSONFieldNames(t reflect.Type, known map[string]bool) {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" { // unexported
			continue
		}
		if f.Anonymous {
			collectJSONFieldNames(f.Type, known)
			continue
		}
		tag := f.Tag.Get("json")
		name := strings.Split(tag, ",")[0]
		if name != "" && name != "-" {
			known[name] = true
		}
	}
}

// jsonFieldNames returns the set of JSON tag names that the given struct
// (or struct pointer) knows how to decode. Used by rawUnknown to decide which
// top-level response keys are "known" and which must be preserved as extras.
func jsonFieldNames(v interface{}) map[string]bool {
	known := map[string]bool{}
	collectJSONFieldNames(reflect.TypeOf(v), known)
	return known
}

// rawUnknown decodes v from data, and returns every top-level JSON key that
// v's type does not declare. Undeclared keys carry engine-specific fields that
// encoding/json would otherwise silently drop.
//
// It must be called with a pointer to a type that has NO custom UnmarshalJSON
// (the standard type-alias pattern) to avoid recursion.
func rawUnknown(data []byte, v interface{}) (map[string]interface{}, error) {
	if err := json.Unmarshal(data, v); err != nil {
		return nil, err
	}
	known := jsonFieldNames(v)

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	extra := make(map[string]interface{})
	for key, val := range raw {
		if known[key] {
			continue
		}
		var decoded interface{}
		if err := json.Unmarshal(val, &decoded); err == nil {
			extra[key] = decoded
		}
	}
	return extra, nil
}

// extraValue 把上游解出来的值整理成能进 Extra 的形态：标量统一成字符串，map 与
// slice 保留原结构。
//
// 标量必须转字符串：executor.extractString 只认 string，数字原样放进去会被静默
// 丢掉——asn: 8972 发成 JSON 数字时，"查过了，这家没有 ASN" 和 "字段没解析出来"
// 在下游看起来一模一样。map / slice 不拍平，它们本来就是给需要结构的调用方用的。
func extraValue(v interface{}) (interface{}, bool) {
	switch t := v.(type) {
	case nil:
		return nil, false
	case string:
		if t == "" {
			return nil, false
		}
		return t, true
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(t), true
	case map[string]interface{}, []interface{}:
		return t, true
	default:
		return nil, false
	}
}

// mergeExtra 把 src 并进 dst，跳过整理后为空的键——写空字符串会让下游读成
// "查过了，这家没有这个字段"，而实际原因是上游这次没给。
func mergeExtra(dst, src map[string]interface{}) {
	for k, v := range src {
		if s, ok := extraValue(v); ok {
			dst[k] = s
		}
	}
}

// mergeExtraMissing 把 src 并进 dst，但保留 dst 中已有的非空值（已知字段优先）。
func mergeExtraMissing(dst, src map[string]interface{}) {
	for k, v := range src {
		if existing, exists := dst[k]; exists && existing != nil && existing != "" {
			continue
		}
		if s, ok := extraValue(v); ok {
			dst[k] = s
		}
	}
}

// mergeFlatUnknown 把"未声明键"的原始报文解码后扁平并进 dst。
//
// Censys 与 DayDayMap 的 UnmarshalJSON 用声明键名清单挑出未声明的键，留下的
// 是 map[string]json.RawMessage。原来它们被整体塞进一个嵌套键（Censys 的
// censys_service.unknown、DayDayMap 的 unknown），下游 correlationFingerprints
// 从 Extra 顶层按键名找 cert / icon，埋在两层下面的值它够不着——上游新加一个
// 指纹字段照样等于没发。
//
// 只扁平写入，不替换原来的嵌套那份：那份是给人核对的原始留痕。
func mergeFlatUnknown(dst map[string]interface{}, unknown map[string]json.RawMessage) {
	if len(unknown) == 0 {
		return
	}
	decoded := make(map[string]interface{}, len(unknown))
	for key, raw := range unknown {
		var value interface{}
		if json.Unmarshal(raw, &value) != nil {
			continue
		}
		decoded[key] = value
	}
	mergeExtraMissing(dst, decoded)
}
