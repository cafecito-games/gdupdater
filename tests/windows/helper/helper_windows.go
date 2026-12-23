// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Command helper is the Windows GUI probe's supervisor. Only test exports
// with the fixed builds 41-43 may use it. No network or updater policy.
package main

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cafecito-games/gdupdater/internal/wintrial"
)

func main() {
	self, err := os.Executable()
	if err != nil {
		os.Exit(2)
	}
	dir := filepath.Dir(self)
	game := filepath.Dir(filepath.Dir(dir))
	from, err := strconv.Atoi(filepath.Base(dir))
	if err != nil || (from != 41 && from != 42) {
		os.Exit(3)
	}
	if err := supervise(game, from); err != nil {
		os.WriteFile(filepath.Join(game, "error"), []byte(err.Error()), 0600)
		os.Exit(1)
	}
}

func supervise(game string, from int) error {
	next := from + 1
	exe := func(build int) string { return filepath.Join(game, "versions", strconv.Itoa(build), "Orchard.exe") }
	write := func(name, value string) error { return os.WriteFile(filepath.Join(game, name), []byte(value), 0600) }
	parent, err := wintrial.Parent(exe(from))
	if err != nil {
		return err
	}
	defer parent.Close()
	guard, err := wintrial.Acquire(game)
	if err != nil {
		return err
	}
	defer guard.Close()
	selector, err := os.ReadFile(filepath.Join(game, "current.json"))
	if err != nil || string(selector) != fmt.Sprintf(`{"schema":1,"build":%d}`, from) {
		return fmt.Errorf("wrong selector for %d", from)
	}
	token := rand.Text()
	if err := write("trial", token); err != nil {
		return err
	}
	defer os.Remove(filepath.Join(game, "trial"))
	if err := write(fmt.Sprintf("armed-%d", from), strconv.Itoa(int(parent.PID))); err != nil {
		return err
	}
	exited, code, err := parent.Wait(30 * time.Second)
	if err != nil || !exited || code != 0 {
		return fmt.Errorf("parent exit=%v code=%d err=%v", exited, code, err)
	}
	trial, err := wintrial.Start(exe(next))
	if err != nil {
		return err
	}
	defer trial.Close()
	ack := filepath.Join(game, fmt.Sprintf("ack-%d-%d", next, trial.PID))
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); {
		exited, code, err := trial.Wait(30 * time.Millisecond)
		if err != nil {
			return err
		}
		if exited {
			if next != 43 || code != 43 {
				return fmt.Errorf("unexpected exit build=%d code=%d", next, code)
			}
			recovered, err := wintrial.Start(exe(from))
			if err != nil {
				return err
			}
			defer recovered.Close()
			return write("restored", fmt.Sprintf("%d %d %d", trial.PID, code, recovered.PID))
		}
		data, err := os.ReadFile(ack)
		if err == nil && strings.TrimSpace(string(data)) == token {
			if err := guard.Commit([]byte(fmt.Sprintf(`{"schema":1,"build":%d}`, next))); err != nil {
				return err
			}
			return write("confirmed", strconv.Itoa(int(trial.PID)))
		}
	}
	return fmt.Errorf("unconfirmed live trial %d, refusing a second launch", trial.PID)
}
