package harness

import (
	"encoding/json"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

var agyCommands = []string{
	"git add", "git commit", "git status", "git diff", "git log", "ls", "cat",
	"mission complete", "mission fail", "mission reply", "mission read",
}

const agyGuidance = "Only these commands run in this session, and nobody can approve others: git add, git commit, git status, git diff, git log, ls, cat, mission complete, mission fail, mission reply, and mission read. Run each one alone from the worktree, without pipes, redirects, or git -C. Create and edit files with your file tools, only in the worktree and next to your briefing."

func (h Harness) Grant(c mission.Claim) (args []string, revoke func(), err error) {
	revoke = func() {}
	if h.Name != "agy" {
		return nil, revoke, nil
	}
	name := "mission-" + strings.ReplaceAll(c.Handle, "/", "-") + "-" + c.Attempt.Step
	body, e := agyProject(name, c.Attempt.ID, c.Attempt.Cwd, filepath.Dir(c.Environment["MISSION_ARTIFACT"]))
	if e != nil {
		return nil, revoke, e
	}
	file := fillPath("~/.gemini/config/projects/"+name+".json", "", "")
	if e = os.MkdirAll(filepath.Dir(file), 0o700); e != nil {
		return nil, revoke, e
	}
	if e = os.WriteFile(file, body, 0o600); e != nil {
		return nil, revoke, e
	}
	hangup, done := make(chan os.Signal, 1), make(chan struct{})
	signal.Notify(hangup, syscall.SIGHUP)
	remove := func() {
		if now, e := os.ReadFile(file); e == nil && string(now) == string(body) {
			_ = os.Remove(file)
		}
	}
	go func() {
		select {
		case <-hangup:
			remove()
			signal.Reset(syscall.SIGHUP)
			_ = syscall.Kill(os.Getpid(), syscall.SIGHUP)
		case <-done:
		}
	}()
	return []string{"--project", name}, func() {
		signal.Stop(hangup)
		close(done)
		remove()
	}, nil
}

func agyProject(id, run, cwd, artifacts string) ([]byte, error) {
	allow := []string{}
	for _, c := range agyCommands {
		allow = append(allow, "command("+c+")")
	}
	for _, dir := range []string{cwd, artifacts} {
		if !filepath.IsAbs(dir) || strings.ContainsAny(dir, "()*?[") {
			return nil, mission.Problem("invalid_grant", "agy cannot be limited to the folder %q", dir)
		}
		allow = append(allow, "write_file("+dir+")")
	}
	folder := url.URL{Scheme: "file", Path: cwd}
	return json.MarshalIndent(map[string]any{
		"id": id, "name": id + " " + run,
		"projectResources": map[string]any{"resources": []any{map[string]string{"folderUri": folder.String()}}},
		"permissionGrants": map[string]any{"permissionGrants": map[string]any{"allow": allow}},
	}, "", "  ")
}

func (h Harness) latestConversation(cwd string, since time.Time) (id, file string) {
	raw, e := os.ReadFile(fillPath(h.Latest, "", ""))
	if e != nil {
		return "", ""
	}
	var byDir map[string]string
	if json.Unmarshal(raw, &byDir) != nil {
		return "", ""
	}
	for dir, id := range byDir {
		if id == "" || !sameDir(dir, cwd) {
			continue
		}
		file := h.TranscriptPattern(cwd, id)
		if info, e := os.Stat(file); e == nil && !info.ModTime().Before(since.Add(-mtimeSlack)) {
			return id, file
		}
	}
	return "", ""
}
