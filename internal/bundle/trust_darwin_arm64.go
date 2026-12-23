// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"errors"
	"path/filepath"

	"github.com/cafecito-games/gdupdater/internal/macbundle"
	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/unix"
)

func checkMacSource(path string) error {
	// Only release local exports. Never make a downloaded app installable
	// by copying its files without their quarantine attribute.
	_, err := unix.Lgetxattr(path, "com.apple.quarantine", nil)
	if errors.Is(err, unix.ENOATTR) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("quarantined release input: use a fresh local export")
}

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
