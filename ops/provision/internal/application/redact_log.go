package application

import (
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type RedactingLogger struct {
	inner ports.Logger
}

var _ ports.Logger = RedactingLogger{}

func NewRedactingLogger(inner ports.Logger) ports.Logger {
	if inner == nil {
		return NoopLogger{}
	}
	return RedactingLogger{inner: inner}
}

type NoopLogger struct{}

func (NoopLogger) Info(string, ...any) {}

func (NoopLogger) Warn(string, ...any) {}

func (NoopLogger) Error(string, ...any) {}

func (l RedactingLogger) Info(msg string, kv ...any) {
	l.inner.Info(domain.SanitizeMessage(msg), redactArgs(kv)...)
}

func (l RedactingLogger) Warn(msg string, kv ...any) {
	l.inner.Warn(domain.SanitizeMessage(msg), redactArgs(kv)...)
}

func (l RedactingLogger) Error(msg string, kv ...any) {
	l.inner.Error(domain.SanitizeMessage(msg), redactArgs(kv)...)
}

func redactArgs(kv []any) []any {
	if len(kv) == 0 {
		return nil
	}
	out := make([]any, len(kv))
	for i, value := range kv {
		if i%2 == 0 {
			if key, ok := value.(string); ok {
				out[i] = key
				continue
			}
		}
		if i%2 == 1 && sensitiveKeyAt(kv, i-1) {
			out[i] = redactedPlaceholder
			continue
		}
		out[i] = redactValue(value)
	}
	return out
}

const redactedPlaceholder = "[redacted]"

func sensitiveKeyAt(kv []any, index int) bool {
	key, ok := kv[index].(string)
	return ok && domain.SensitiveKey(key)
}

func redactValue(value any) any {
	switch v := value.(type) {
	case string:
		return domain.SanitizeMessage(v)
	case []byte:
		return domain.SanitizeMessage(string(v))
	case error:
		return domain.SanitizeMessage(v.Error())
	default:
		return value
	}
}
