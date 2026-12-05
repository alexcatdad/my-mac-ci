// Package version reports which MMC build is running.
package version

import "runtime/debug"

// Value is set at release time with
// -ldflags "-X github.com/alexcatdad/my-mac-ci/internal/version.Value=<CalVer>".
var Value string

// String is the release version, or "dev-<commit>" for a local build, with
// "-dirty" when the working tree had changes.
func String() string {
	if Value != "" {
		return Value
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	return fromBuildInfo(info.Settings)
}

func fromBuildInfo(settings []debug.BuildSetting) string {
	revision, dirty := "", false
	for _, s := range settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if revision == "" {
		return "dev"
	}
	if len(revision) > 7 {
		revision = revision[:7]
	}
	if dirty {
		revision += "-dirty"
	}
	return "dev-" + revision
}
