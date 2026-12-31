package tui

import (
	"errors"
	"os"
	"strings"

	p "remoteagent/internal/protocol"
)

type Language string

const (
	Chinese Language = "zh"
	English Language = "en"
)

func ParseLanguage(value string) (Language, error) {
	if value == "" {
		value = os.Getenv("RA_TUI_LANG")
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return "", nil
	case "zh":
		return Chinese, nil
	case "en":
		return English, nil
	default:
		return "", errors.New("invalid TUI language: use --lang zh or --lang en")
	}
}

func (l Language) Text(zh, en string) string {
	if l == English {
		return en
	}
	return zh
}

func ascii(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}

// The manager and older hosts may return localized diagnostics. Use the
// stable protocol code when those messages cannot be read in an ASCII console.
func (l Language) fault(f *p.Fault) string {
	detail := strings.TrimSpace(f.Message + " " + f.Hint)
	if l != English {
		return "× " + detail
	}
	if !ascii(detail) {
		detail = map[p.Code]string{
			p.Invalid:      "Invalid arguments or configuration.",
			p.Denied:       "Access denied. Check the device fingerprint and pairing.",
			p.Unreachable:  "Connection failed. Check the manager, device and routes.",
			p.Unknown:      "Result unknown. Verify the original request before retrying.",
			p.Unsupported:  "This operation is unavailable on the target.",
			p.Confirmation: "This operation requires confirmation.",
			p.Missing:      "Device, task or session not found.",
			p.Conflict:     "State changed. Check your configuration and reselect the device.",
			p.Failure:      "Operation failed. Check the target and request status.",
			p.Busy:         "The target is busy.",
		}[f.Code]
	}
	return "! " + string(f.Code) + " - " + detail
}
