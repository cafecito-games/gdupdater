// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/cafecito-games/gdupdater/internal/wintrial"
)

func pinTestParent(t *testing.T, s *session) {
	t.Helper()
	self, err := os.Executable()
	requireOK(t, err)
	parent, err := wintrial.Parent(self)
	requireOK(t, err)
	s.parentFD = parent
	t.Cleanup(func() { parent.Close() })
}

func TestUnwritablePreviousSelector(t *testing.T) {
	s := fixture(t, false)
	name := filepath.Join(s.game, "previous.json")
	requireOK(t, model.Write(name, s.current.Selector()))
	requireOK(t, os.Chmod(name, 0444))
	defer os.Chmod(name, 0600)
	if err := s.begin(t.Context()); model.Code(err) != "not_writable" {
		t.Fatalf("read-only selector: %v", err)
	}
	checkRestart(t, s, 41, "")
}
