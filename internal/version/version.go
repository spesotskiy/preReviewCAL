// Package version reports build-time and module build information.
package version

import (
	"fmt"
	"runtime/debug"
	"strings"
)

// These variables can be overridden at build time with -ldflags -X.
var (
	Version = "dev"
	Commit  = ""
	Date    = ""
)

// BuildInfo contains the resolved version and source build metadata.
type BuildInfo struct {
	Version string
	Commit  string
	Date    string
}

// Info resolves linker-provided metadata, falling back to Go's embedded
// module build information where linker metadata was not supplied.
func Info() BuildInfo {
	build, _ := debug.ReadBuildInfo()
	return resolve(Version, Commit, Date, build)
}

// String formats the current build information for display.
func String() string {
	return format(Info())
}

func format(info BuildInfo) string {
	details := make([]string, 0, 2)
	if info.Commit != "" {
		details = append(details, info.Commit)
	}
	if info.Date != "" {
		details = append(details, info.Date)
	}
	if len(details) == 0 {
		return fmt.Sprintf("prereviewcal %s", info.Version)
	}
	return fmt.Sprintf("prereviewcal %s (%s)", info.Version, strings.Join(details, ", "))
}

func resolve(version, commit, date string, build *debug.BuildInfo) BuildInfo {
	if (version == "" || version == "dev") && build != nil &&
		build.Main.Version != "" && build.Main.Version != "(devel)" {
		version = build.Main.Version
	}
	if version == "" {
		version = "dev"
	}
	if commit == "" {
		commit = setting(build, "vcs.revision")
		if len(commit) > 12 {
			commit = commit[:12]
		}
	}
	if date == "" {
		date = setting(build, "vcs.time")
	}
	return BuildInfo{Version: version, Commit: commit, Date: date}
}

func setting(build *debug.BuildInfo, key string) string {
	if build == nil {
		return ""
	}
	for _, setting := range build.Settings {
		if setting.Key == key {
			return setting.Value
		}
	}
	return ""
}
