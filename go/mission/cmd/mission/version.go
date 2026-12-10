package main

import (
	"context"
	"fmt"
	"os/exec"
	"runtime/debug"
	"strings"
	"time"
)

const versionUnknown = "unknown"

var (
	buildRevision string
	buildTime     string
)

func versionLine() string {
	info, ok := debug.ReadBuildInfo()
	return stampLine(buildStamp{buildRevision, buildTime}, info, ok)
}

type buildStamp struct {
	revision string
	time     string
}

func stampLine(ld buildStamp, info *debug.BuildInfo, ok bool) string {
	version, revision, at := versionUnknown, versionUnknown, versionUnknown
	if ok && info != nil {
		if v := strings.TrimSpace(info.Main.Version); v != "" {
			version = v
		}
		revision = buildSetting(info, "vcs.revision")
		at = buildSetting(info, "vcs.time")
	}
	if v := strings.TrimSpace(ld.revision); v != "" {
		revision = v
	}
	if v := strings.TrimSpace(ld.time); v != "" {
		at = v
	}
	if revision == "" {
		revision = versionUnknown
	}
	if at == "" {
		at = versionUnknown
	}
	return fmt.Sprintf("mission %s rev %s time %s", version, revision, at)
}

var rexVersionArgs = []string{"--version"}

var rexVersionRead = rexVersion

const rexVersionTimeout = 2 * time.Second

func rexVersion() string {
	ctx, cancel := context.WithTimeout(context.Background(), rexVersionTimeout)
	defer cancel()
	out, e := exec.CommandContext(ctx, "rex", rexVersionArgs...).CombinedOutput()
	if e != nil {
		return versionUnknown
	}
	return firstLine(string(out))
}

func firstLine(out string) string {
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			l = strings.TrimSpace(strings.TrimPrefix(l, "rex"))
			if l == "" {
				return versionUnknown
			}
			return l
		}
	}
	return versionUnknown
}

func versionSummary(rex string) string {
	if rex = strings.TrimSpace(rex); rex == "" {
		rex = versionUnknown
	}
	return versionLine() + " on rex " + rex
}

func buildSetting(info *debug.BuildInfo, key string) string {
	for _, s := range info.Settings {
		if s.Key == key {
			return strings.TrimSpace(s.Value)
		}
	}
	return ""
}
