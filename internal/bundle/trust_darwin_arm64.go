// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"path/filepath"

	"github.com/cafecito-games/gdupdater/internal/macbundle"
	"github.com/cafecito-games/gdupdater/internal/model"
)

func checkAppleTrust(app string, r model.Release) error {
	absolute, err := filepath.Abs(app)
	if err != nil {
		return err
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return err
	}
	return macbundle.Validate(canonical, macbundle.Identity{BundleID: r.GameID, TeamID: r.Publisher})
}
