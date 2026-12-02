package config

import (
	"fmt"
	"runtime/debug"
)

// Build information. Release builds set these with
//
//	-ldflags "-X github.com/mizbancloud/cli/pkg/config.Version=v1.2.3
//	          -X github.com/mizbancloud/cli/pkg/config.Commit=<sha>
//	          -X github.com/mizbancloud/cli/pkg/config.BuildDate=<RFC 3339>"
var (
	Version   = "dev"
	Commit    = ""
	BuildDate = ""
)

// BuildInfo returns version, commit and build date. Values not injected by
// ldflags fall back to what the Go toolchain embedded (module version for
// `go install ...@vX`, VCS revision and time for builds from a git checkout).
func BuildInfo() (version, commit, date string) {
	version, commit, date = Version, Commit, BuildDate
	if info, ok := debug.ReadBuildInfo(); ok {
		if version == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
			version = info.Main.Version
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				if commit == "" {
					commit = s.Value
				}
			case "vcs.time":
				if date == "" {
					date = s.Value
				}
			}
		}
	}
	if len(commit) > 12 {
		commit = commit[:12]
	}
	if commit == "" {
		commit = "unknown"
	}
	if date == "" {
		date = "unknown"
	}
	return version, commit, date
}

// VersionString is the one-line version shown by `mizban --version`.
func VersionString() string {
	v, c, d := BuildInfo()
	return fmt.Sprintf("%s (commit %s, built %s)", v, c, d)
}
