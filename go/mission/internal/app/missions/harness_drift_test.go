package missions

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

type helpClaim struct {
	path []string
	word string
}

func helpClaims(h Harness) []helpClaim {
	claims := []helpClaim{}
	for _, template := range [][]string{h.Interactive, h.Headless, h.Resume, h.ResumeHeadless, append([]string{h.Binary}, h.Model...)} {
		path, subcommands := []string{}, true
		for _, part := range template[1:] {
			switch {
			case strings.Contains(part, "{"):
				subcommands = false
			case strings.HasPrefix(part, "-"):
				subcommands = false
				claims = append(claims, helpClaim{path: append([]string{}, path...), word: strings.SplitN(part, "=", 2)[0]})
			case subcommands:
				claims = append(claims, helpClaim{path: append([]string{}, path...), word: part})
				path = append(path, part)
			}
		}
	}
	return claims
}

func TestHarnessTemplatesMatchInstalledHelp(t *testing.T) {
	for _, h := range Harnesses {
		t.Run(h.Name, func(t *testing.T) {
			bin, e := exec.LookPath(h.Binary)
			if e != nil {
				t.Skipf("%s is not installed", h.Binary)
			}
			helps := map[string]string{}
			for _, c := range helpClaims(h) {
				key := strings.Join(c.path, " ")
				if _, ok := helps[key]; !ok {
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					out, e := exec.CommandContext(ctx, bin, append(append([]string{}, c.path...), "--help")...).CombinedOutput()
					cancel()
					if e != nil && len(out) == 0 {
						t.Fatalf("%s %s --help: %v", h.Binary, key, e)
					}
					helps[key] = string(out)
				}
				if !regexp.MustCompile(`(^|[\s,\[(])` + regexp.QuoteMeta(c.word) + `([\s,=\])]|$)`).MatchString(helps[key]) {
					t.Errorf("%s %s --help does not list %s", h.Binary, key, c.word)
				}
			}
		})
	}
}
