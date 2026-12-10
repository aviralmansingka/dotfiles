package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mission.local/prototype/internal/platform"
)

const (
	launchPending = "pending"
	launchClaimed = "claimed"
	launchFailed  = "failed"
)

type Launch struct {
	Handle         string `json:"handle"`
	Repo           string `json:"repo"`
	Requested      string `json:"requested_at"`
	State          string `json:"state"`
	OwnerWorkspace string `json:"owner_workspace,omitempty"`
	OwnerLabel     string `json:"owner_label,omitempty"`
	OwnerCommon    string `json:"owner_common,omitempty"`
	ClaimedBy      string `json:"claimed_by,omitempty"`
	LaunchID       string `json:"launch_id,omitempty"`
	Workspace      string `json:"workspace,omitempty"`
	Pane           string `json:"pane,omitempty"`
	SessionFile    string `json:"session_file,omitempty"`
	Error          string `json:"error,omitempty"`
	Updated        string `json:"updated_at,omitempty"`
}

type launchOwner struct {
	Workspace string
	Label     string
	Common    string
}

func (l Launch) live() bool { return l.State == launchPending || l.State == launchClaimed }

func launchFile(dir, handle string) string {
	return filepath.Join(dir, "launches", strings.ReplaceAll(handle, "/", "--")+".json")
}

func readLaunch(dir, handle string) (Launch, bool) {
	var l Launch
	b, e := os.ReadFile(launchFile(dir, handle))
	if e != nil || json.Unmarshal(b, &l) != nil || l.Handle != handle {
		return Launch{}, false
	}
	return l, true
}

func launches(dir string) map[string]Launch {
	out := map[string]Launch{}
	entries, e := os.ReadDir(filepath.Join(dir, "launches"))
	if e != nil {
		return out
	}
	for _, v := range entries {
		if v.IsDir() || !strings.HasSuffix(v.Name(), ".json") {
			continue
		}
		var l Launch
		b, e := os.ReadFile(filepath.Join(dir, "launches", v.Name()))
		if e != nil || json.Unmarshal(b, &l) != nil || l.Handle == "" {
			continue
		}
		out[l.Handle] = l
	}
	return out
}

func requestLaunch(dir string, owner launchOwner, handle, repo string, now time.Time) (Launch, bool, error) {
	if l, ok := readLaunch(dir, handle); ok && l.live() {
		return l, false, nil
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	l := Launch{Handle: handle, Repo: repo, Requested: stamp, State: launchPending, Updated: stamp,
		OwnerWorkspace: owner.Workspace, OwnerLabel: owner.Label, OwnerCommon: owner.Common}
	b, e := json.MarshalIndent(l, "", "  ")
	if e != nil {
		return Launch{}, false, e
	}
	if e := os.MkdirAll(filepath.Dir(launchFile(dir, handle)), 0o700); e != nil {
		return Launch{}, false, e
	}
	return l, true, platform.AtomicWrite(launchFile(dir, handle), append(b, '\n'))
}
