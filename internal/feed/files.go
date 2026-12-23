// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package feed

import (
	"io"
	"os"
	"path/filepath"

	"github.com/cafecito-games/gdupdater/internal/model"
)

func writeAtomic(name string, data []byte) error {
	return replaceFile(name, func(w io.Writer) error { _, err := w.Write(data); return err })
}

func replaceFile(name string, write func(io.Writer) error) error {
	if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
		return err
	}
	return model.ReplaceFile(name, write)
}
