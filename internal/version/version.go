// Package version provides the version shared by the CLI and protocol servers.
package version

import (
	"runtime/debug"
	"strings"
)

// release is set by GoReleaser's linker flags.
var release string

// Current returns the release version, the installed module version, or "dev".
func Current() string {
	info, _ := debug.ReadBuildInfo()
	return resolve(release, info)
}

func resolve(embedded string, info *debug.BuildInfo) string {
	if embedded != "" {
		return embedded
	}
	if info != nil && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "dev"
}
