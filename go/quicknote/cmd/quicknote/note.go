package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

type Entry struct {
	Title string
	Body  string
}

type Result struct {
	OK        bool   `json:"ok"`
	Path      string `json:"path"`
	Title     string `json:"title"`
	Created   bool   `json:"created"`
	Duplicate bool   `json:"duplicate,omitempty"`
	Appended  bool   `json:"appended,omitempty"`
	DryRun    bool   `json:"dry_run,omitempty"`
}

const fleetingTag = "fleeting"

func noteBody(slug, title, detail string, captured time.Time) string {
	var quoted strings.Builder
	fmt.Fprintf(&quoted, "> [!FLEETING] %s", strings.TrimSpace(title))
	for _, line := range quoteLines(detail) {
		quoted.WriteString("\n> " + line)
	}
	return "---\nid: " + slug + "\naliases: []\ntags: [" + fleetingTag +
		"]\ncaptured: " + captured.Format(time.RFC3339) + "\n---\n\n" + quoted.String() + "\n"
}

func quoteLines(detail string) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(detail, "\r\n", "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

func slug(text string) string {
	var words []string
	var word strings.Builder
	flush := func() {
		if word.Len() > 0 {
			words = append(words, strings.ToLower(word.String()))
			word.Reset()
		}
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			word.WriteRune(r)
			continue
		}
		if unicode.Is(unicode.Mn, r) || r == '\'' || r == '\u2019' {
			continue
		}
		flush()
	}
	flush()
	name := strings.Join(words, "-")
	if len(name) > 60 {
		name = strings.Trim(name[:60], "-")
		if i := strings.LastIndex(name, "-"); i > 0 {
			name = name[:i]
		}
	}
	if name == "" {
		name = "untitled-thought"
	}
	return name
}

func vaultDir(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	for _, key := range []string{"QUICKNOTE_VAULT", "VAULT_DIR"} {
		if v := os.Getenv(key); v != "" {
			return v
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "vault"
	}
	return filepath.Join(home, "vault")
}

func relPath(path string) string {
	home, err := os.UserHomeDir()
	if err == nil && strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}

func noteFile(vault string, e Entry) string {
	return filepath.Join(vault, "0_inbox", fleetingTag, slug(e.Title)+".md")
}

func Append(vault string, e Entry, dry bool) (Result, error) {
	title := strings.TrimSpace(e.Title)
	if title == "" {
		return Result{}, errors.New("empty note")
	}
	path := noteFile(vault, e)
	res := Result{OK: true, Path: path, Title: title, Created: true, DryRun: dry}

	body := noteBody(slug(title), title, e.Body, time.Now())
	for i := 2; ; i++ {
		existing, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return res, err
		}
		if strings.Contains(string(existing), "> [!FLEETING] "+title) {
			res.Created = false
			res.Duplicate = true
			extra := quoteLines(e.Body)
			if len(extra) > 0 && !strings.Contains(string(existing), "> "+extra[0]) {
				res.Appended = true
				if dry {
					return res, nil
				}
				appendErr := appendLines(path, extra)
				return res, appendErr
			}
			return res, nil
		}
		base := strings.TrimSuffix(noteFile(vault, e), ".md")
		path = fmt.Sprintf("%s-%d.md", base, i)
		res.Path = path
	}
	if dry {
		return res, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return res, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return res, err
	}
	defer f.Close()
	if _, err := f.WriteString(body); err != nil {
		return res, err
	}
	return res, nil
}

func appendLines(path string, lines []string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	for _, line := range lines {
		if _, err := f.WriteString("> " + line + "\n"); err != nil {
			return err
		}
	}
	return nil
}

func report(res Result, jsonOut bool) {
	if jsonOut {
		fmt.Println(jsonText(res))
		return
	}
	if res.Appended {
		fmt.Println("+ " + relPath(res.Path) + " (detail added)")
		return
	}
	if res.Duplicate {
		fmt.Println("= " + relPath(res.Path) + " (already captured)")
		return
	}
	fmt.Println("→ " + relPath(res.Path))
}

func check(err error) int {
	if err == nil {
		return 0
	}
	fmt.Fprintln(os.Stderr, "quicknote: "+err.Error())
	return 1
}
