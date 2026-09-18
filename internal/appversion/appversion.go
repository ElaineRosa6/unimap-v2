package appversion

import (
	"fmt"
	"runtime/debug"
)

// These variables can be overridden by -ldflags at build time.
var (
	Version   = "2.0.0"
	GitCommit = "unknown"
	BuildTime = "unknown"
)

func Short() string {
	return Version
}

func Full() string {
	info := Current()
	return fmt.Sprintf("%s (commit=%s, built=%s, modified=%t)", info.Version, info.GitCommit, info.BuildTime, info.Modified)
}

// Info identifies the binary, including uncommitted source changes.
type Info struct {
	Version   string `json:"version"`
	GitCommit string `json:"commit"`
	BuildTime string `json:"built"`
	Modified  bool   `json:"modified"`
}

func Current() Info {
	build, _ := debug.ReadBuildInfo()
	return fromBuildInfo(build)
}

func fromBuildInfo(build *debug.BuildInfo) Info {
	info := Info{Version: Version, GitCommit: GitCommit, BuildTime: BuildTime}
	if build != nil {
		for _, setting := range build.Settings {
			switch setting.Key {
			case "vcs.revision":
				if info.GitCommit == "unknown" {
					info.GitCommit = setting.Value
				}
			case "vcs.modified":
				info.Modified = setting.Value == "true"
			}
		}
	}
	return info
}
