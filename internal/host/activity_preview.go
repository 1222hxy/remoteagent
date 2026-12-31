package host

import (
	"encoding/json"
	"regexp"
	"strings"
)

var secretField = regexp.MustCompile(`(?i)token|secret|password|passwd|api[_-]?key|authorization|cookie|credential|private[_-]?key|^((session_)?key|data|chars|stdin|input|content|base64|chunks|headers|text|url|payload|body|lines|matches|snippet|env)$`)
var secretValue = regexp.MustCompile(`(?i)(?:\b(?:bearer|basic)\s+|ra_device_|RA1\.|(?:[\w-]*(?:password|passwd|token|secret|api[_-]?key|authorization|cookie)\b["']?\s*(?:[:=]\s*|\s+)))(?:"[^"]*"|'[^']*'|[^\s]+).*`)

// RedactActivity is for local diagnostics, never for the actual MCP response.
func RedactActivity(s string) string {
	return secretValue.ReplaceAllString(s, "[redacted]")
}

func redactJSON(v any, depth int) any {
	if depth > 10 {
		return "[omitted]"
	}
	switch x := v.(type) {
	case map[string]any:
		for k, value := range x {
			if k == "old_text" || k == "new_text" || secretField.MatchString(k) {
				x[k] = "[redacted]"
			} else {
				x[k] = redactJSON(value, depth+1)
			}
		}
	case []any:
		for i := range x {
			x[i] = redactJSON(x[i], depth+1)
		}
	case string:
		return RedactActivity(x)
	}
	return v
}

func activityJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return resultPreview("", raw)
}
func resultPreview(tool string, data json.RawMessage) string {
	if len(data) == 0 {
		return ""
	}
	if tool == "take_screenshot" || tool == "read_lines" || tool == "grep_files" || tool == "read_file" {
		return `{"preview":"[content hidden]"}`
	}
	var v any
	if json.Unmarshal(data, &v) != nil {
		return ""
	}
	raw, err := json.MarshalIndent(redactJSON(v, 0), "", "  ")
	if err != nil {
		return ""
	}
	if len(raw) > 8192 {
		return strings.ToValidUTF8(string(raw[:8192]), "") + "\n... [truncated]"
	}
	return string(raw)
}
