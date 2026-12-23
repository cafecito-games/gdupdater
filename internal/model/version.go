// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"regexp"
	"runtime/debug"
	"strings"
)

var releaseTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func init() {
	info, _ := debug.ReadBuildInfo()
	Version = installedVersion(Version, info)
}

// installedVersion returns the version a tool reports. A release tag points
// at source that still carries the development version, because only the
// release build stamps its checkout. `go install …@vX.Y.Z` therefore takes
// X.Y.Z from the module version. A build inside a source checkout keeps the
// source version so that it continues to agree with the addon beside it.
func installedVersion(source string, info *debug.BuildInfo) string {
	if info == nil || !strings.HasSuffix(source, "-dev") || !releaseTag.MatchString(info.Main.Version) {
		return source
	}
	for _, setting := range info.Settings {
		if strings.HasPrefix(setting.Key, "vcs") {
			return source
		}
	}
	return strings.TrimPrefix(info.Main.Version, "v")
}
