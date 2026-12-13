package asset

import (
	"encoding/json"
	"regexp"
	"strings"
)

var hostInspectionKeyValuePattern = regexp.MustCompile(`(?i)(password|passwd|pwd|token|secret|access[_-]?key|private[_-]?key|authorization|credential)(\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,;&]+)`)
var hostInspectionFlagPattern = regexp.MustCompile(`(?i)(--(?:password|passwd|pwd|token|secret|access[_-]?key|private[_-]?key|authorization|credential)[=\s]+)("[^"]*"|'[^']*'|[^\s,;&]+)`)
var hostInspectionSensitiveKeyPattern = regexp.MustCompile(`(?i)^(password|passwd|pwd|token|secret|access[_-]?key|private[_-]?key|authorization|credential)$`)

var hostInspectionSensitivePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(password|passwd|pwd|token|secret|access[_-]?key|private[_-]?key|authorization|credential)(\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,;&]+)`),
	regexp.MustCompile(`(?i)(--(?:password|passwd|pwd|token|secret|access[_-]?key|private[_-]?key|authorization|credential)[=\s]+)("[^"]*"|'[^']*'|[^\s,;&]+)`),
}

func sanitizeInspectionText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	value = maskInspectionSensitiveText(value)
	if len([]rune(value)) > 1000 {
		runes := []rune(value)
		value = string(runes[:1000]) + "..."
	}
	return value
}

func sanitizeInspectionJSON(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var value any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return sanitizeInspectionText(raw)
	}
	sanitized := sanitizeInspectionJSONValue(value, "")
	data, err := json.Marshal(sanitized)
	if err != nil {
		return sanitizeInspectionText(raw)
	}
	return string(data)
}

func sanitizeInspectionJSONValue(value any, key string) any {
	if hostInspectionSensitiveKeyPattern.MatchString(strings.TrimSpace(key)) {
		return "******"
	}
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for itemKey, itemValue := range typed {
			result[itemKey] = sanitizeInspectionJSONValue(itemValue, itemKey)
		}
		return result
	case []any:
		result := make([]any, 0, len(typed))
		for _, item := range typed {
			result = append(result, sanitizeInspectionJSONValue(item, ""))
		}
		return result
	case string:
		return sanitizeInspectionText(typed)
	default:
		return value
	}
}

func maskInspectionSensitiveText(value string) string {
	value = hostInspectionKeyValuePattern.ReplaceAllString(value, `${1}${2}******`)
	value = hostInspectionFlagPattern.ReplaceAllString(value, `${1}******`)
	return value
}
