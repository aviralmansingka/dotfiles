package domain

import (
	"regexp"
	"strings"
)

const maxSanitizedMessageLen = 200

var secretValuePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]+`),
	regexp.MustCompile(`(?i)\bbasic\s+[A-Za-z0-9+/=]+`),
	regexp.MustCompile(`(?i)\b(api[_-]?key|token|secret|secret[_-]?id|password|passwd|credential|authorization|cookie|private[_-]?key|access[_-]?key|client[_-]?secret|refresh[_-]?token|bearer)\b\s*[:=]\s*"?[^\s"',;]+`),
	regexp.MustCompile(`([a-z][a-z0-9+.-]*://)[^/@\s]+@`),
	regexp.MustCompile(`(?i)\b(tskey-[A-Za-z0-9_-]+|hvs\.[A-Za-z0-9_-]+|gh[pousr]_[A-Za-z0-9]{16,}|AKIA[0-9A-Z]{16})\b`),
	regexp.MustCompile(`\b[A-Fa-f0-9]{40,}\b`),
	regexp.MustCompile(`\b[A-Za-z0-9+/]{60,}={0,2}\b`),
}

var whitespaceRun = regexp.MustCompile(`\s+`)

var sensitiveKeyMarkers = []string{
	"password", "passwd", "passphrase", "secret", "token", "apikey", "api_key", "api-key",
	"credential", "authorization", "cookie", "private_key", "private-key", "access_key",
	"access-key", "bearer", "salt",
}

func SensitiveKey(name string) bool {
	normalized := strings.ToLower(strings.TrimSpace(name))
	if normalized == "" {
		return false
	}
	for _, marker := range sensitiveKeyMarkers {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

func SanitizeMessage(message string) string {
	out := strings.TrimSpace(message)
	if out == "" {
		return "operation failed"
	}
	for _, pattern := range secretValuePatterns {
		out = pattern.ReplaceAllStringFunc(out, func(match string) string {
			if idx := strings.IndexAny(match, ":="); idx > 0 {
				key := strings.TrimSpace(match[:idx])
				if strings.ContainsAny(key, " \t") {
					return "[redacted]"
				}
				return key + "=[redacted]"
			}
			if strings.HasPrefix(strings.ToLower(match), "bearer") || strings.HasPrefix(strings.ToLower(match), "basic") {
				return "[redacted]"
			}
			if strings.Contains(match, "://") {
				return match[:strings.Index(match, "://")+3] + "[redacted]@"
			}
			return "[redacted]"
		})
	}
	out = whitespaceRun.ReplaceAllString(out, " ")
	if len(out) > maxSanitizedMessageLen {
		out = out[:maxSanitizedMessageLen] + "…"
	}
	return out
}
