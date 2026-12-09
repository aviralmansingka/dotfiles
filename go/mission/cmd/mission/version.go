package main

import (
	"fmt"
	"runtime/debug"
	"strings"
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
