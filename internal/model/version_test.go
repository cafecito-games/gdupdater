// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"runtime/debug"
	"testing"
)

func TestInstalledVersion(t *testing.T) {
	checkout := []debug.BuildSetting{{Key: "vcs", Value: "git"}, {Key: "vcs.revision", Value: "8978ea6"}}
	for _, test := range []struct {
		name, source, module string
		settings             []debug.BuildSetting
		want                 string
	}{
		{"module install", "0.1.0-dev", "v1.2.3", nil, "1.2.3"},
		{"multiple digits", "0.1.0-dev", "v10.20.30", nil, "10.20.30"},
		{"stamped release", "1.2.3", "v9.9.9", nil, "1.2.3"},
		{"local build", "0.1.0-dev", "(devel)", nil, "0.1.0-dev"},
		{"test binary", "0.1.0-dev", "", nil, "0.1.0-dev"},
		{"pseudo-version", "0.1.0-dev", "v0.1.1-0.20261223101500-8978ea6f0c1d", nil, "0.1.0-dev"},
		{"untagged pseudo-version", "0.1.0-dev", "v0.0.0-20261223101500-8978ea6f0c1d", nil, "0.1.0-dev"},
		{"prerelease", "0.1.0-dev", "v1.2.3-rc.1", nil, "0.1.0-dev"},
		{"modified checkout", "0.1.0-dev", "v1.2.3+dirty", checkout, "0.1.0-dev"},
		{"checkout at a tag", "0.1.0-dev", "v1.2.3", checkout, "0.1.0-dev"},
		{"missing prefix", "0.1.0-dev", "1.2.3", nil, "0.1.0-dev"},
		{"leading zero", "0.1.0-dev", "v1.02.3", nil, "0.1.0-dev"},
	} {
		info := &debug.BuildInfo{Main: debug.Module{Version: test.module}, Settings: test.settings}
		if got := installedVersion(test.source, info); got != test.want {
			t.Errorf("%s: installedVersion(%q, %q) = %q, want %q", test.name, test.source, test.module, got, test.want)
		}
	}
	if got := installedVersion("0.1.0-dev", nil); got != "0.1.0-dev" {
		t.Errorf("without build information: got %q", got)
	}
}
