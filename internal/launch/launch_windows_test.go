// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package launch

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/cafecito-games/gdupdater/internal/model"
)

// Exercise the two different handle transfers. The boot process supplies an
// inheritable lease to its game, which passes only stdio to its helper.
func TestLeaseRelay(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const pattern = "-test.run=^TestLeaseRelay$"
	game := os.Getenv("GDUPDATER_TEST_DIR")
	switch os.Getenv("GDUPDATER_TEST_ROLE") {
	case "agent":
		lease, err := Inherited(game)
		if err != nil {
			t.Fatal(err)
		}
		defer lease.Close()
		if _, err := Acquire(game); model.Code(err) != "busy" {
			t.Fatal("lease not held", err)
		}
		if err := os.WriteFile(filepath.Join(game, "agent-verified"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		return
	case "game":
		agent := exec.Command(self, pattern)
		agent.Env = append(os.Environ(), "GDUPDATER_TEST_ROLE=agent")
		if out, err := agent.CombinedOutput(); err != nil {
			t.Fatalf("agent failed: %v %s", err, out)
		}
		return
	}
	game = filepath.Join(t.TempDir(), "Orchard 果樹園")
	if err := os.MkdirAll(filepath.Join(game, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	lease, err := Acquire(game)
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GDUPDATER_TEST_ROLE=game", "GDUPDATER_TEST_DIR="+game)
	child, err := start(self, []string{pattern}, env, lease)
	lease.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(game, "agent-verified")); err != nil {
		t.Fatal(err)
	}
	fresh, err := Acquire(game)
	if err != nil {
		t.Fatal("stale lease", err)
	}
	fresh.Close()
}
