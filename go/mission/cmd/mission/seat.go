package main

import (
	"os"
	"path/filepath"
	"strings"
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func loginShell() string {
	if sh := os.Getenv("SHELL"); filepath.IsAbs(sh) {
		if st, e := os.Stat(sh); e == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return sh
		}
	}
	return "/bin/sh"
}

func text(v any) string {
	s, _ := v.(string)
	return s
}
