package vaultfs

import (
	"bytes"
	"strings"

	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/domain/mission"
)

func ParseMarkdown(b []byte, v any) (string, error) {
	if len(b) > 16<<20 {
		return "", mission.Problem("too_large", "note exceeds 16 MiB")
	}
	if !bytes.HasPrefix(b, []byte("---\n")) {
		return "", mission.Problem("invalid_note", "missing YAML frontmatter")
	}
	p := bytes.Index(b[4:], []byte("\n---\n"))
	if p < 0 {
		return "", mission.Problem("invalid_note", "unclosed YAML frontmatter")
	}
	p += 4
	if e := yaml.Unmarshal(b[4:p], v); e != nil {
		return "", e
	}
	return strings.TrimSpace(string(b[p+5:])), nil
}
