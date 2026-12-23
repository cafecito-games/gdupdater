// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build !darwin || !arm64

package bundle

import (
	"errors"

	"github.com/cafecito-games/gdupdater/internal/model"
)

// Linux may prepare a fresh export but cannot seal or package an application.
func checkMacSource(string) error { return nil }

func checkAppleTrust(string, model.Release) error {
	return errors.New("Apple security assessment requires Apple Silicon macOS")
}
