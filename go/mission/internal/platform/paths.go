package platform

import (
	"os"
	"path/filepath"

	"github.com/charmbracelet/x/term"
)

func Fallback(v, d string) string {
	if v != "" {
		return v
	}
	return d
}

func Terminal() bool { return term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()) }

func ArtifactPath(dir, artifact string) string {
	return filepath.Join(dir, filepath.FromSlash(artifact))
}

func Machine() string { h, _ := os.Hostname(); return h }
