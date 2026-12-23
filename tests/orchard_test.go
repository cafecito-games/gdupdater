// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build (linux || windows) && amd64 && e2e

package tests

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cafecito-games/gdupdater/internal/launch"
)

func TestSignedOrchard(t *testing.T) {
	f := setup(t)
	f.export(41, "apple")
	f.export(42, "pear")
	f.publish("repo", 41)
	digest := f.install()
	first := f.launch()
	pid := f.startup(41, false)
	f.assert(isWindows || pid == first.Process.Pid, "boot did not exec the game")
	f.assert(f.requests.Load() == 0, "network activity on initial startup")
	f.publish("repo", 42)
	f.run(f.cli, "verify", "--repository", f.URL+"/", "--root", "repo-keys/root.json")
	f.command("check")
	offered := f.expect(41, "available")
	f.assert(offered.Candidate == 42 && !offered.Required, "incorrect release or policy")
	f.command("download")
	p := f.expect(41, "progress")
	f.assert(p.Received > 0 && p.Received <= p.Total, "invalid progress")
	f.assert(f.expect(41, "ready").Candidate == 42, "wrong staged build")
	time.Sleep(300 * time.Millisecond)
	f.alive(pid)
	f.selected(41)
	f.command("hold_handoff")
	f.expect(41, "handoff_ready")
	time.Sleep(400 * time.Millisecond)
	f.alive(pid)
	f.selected(41)
	_, err := os.Stat(filepath.Join(f.game, "versions/42"))
	f.assert(os.IsNotExist(err), "candidate activated before exit")
	f.assert(f.launch().Wait() != nil, "a second launch was accepted during handoff")
	f.command("quit")
	f.expect(41, "quit")
	must(t, first.Wait())
	f.record("old game exited %d", first.ProcessState.ExitCode())
	f.startup(42, false)
	firstDir := filepath.Join(f.game, "versions/41")
	secondDir := filepath.Join(f.game, "versions/42")
	_, err = os.Stat(filepath.Join(firstDir, "retired-"+nativeName))
	must(t, err)
	_, err = os.Stat(filepath.Join(secondDir, "retired-"+nativeName))
	f.assert(os.IsNotExist(err), "retired native library leaked into the new build")
	agent := "gdupdater-agent" + filepath.Ext(f.cli)
	original, err := os.ReadFile(filepath.Join(firstDir, agent))
	must(t, err)
	replacement, err := os.ReadFile(filepath.Join(secondDir, agent))
	must(t, err)
	f.assert(!bytes.Equal(original, replacement), "update did not replace the helper")
	f.record("42 uses a new helper and omits the retired library retained by 41")
	f.assert(strings.Join(f.states, ",") == "CHECKING,AVAILABLE,DOWNLOADING,VERIFYING,READY,VERIFYING,HANDOFF", "unexpected states %v", f.states)
	f.assert(f.entryDigest() == digest, "stable entry changed")
	f.command("quit")
	f.expect(42, "quit")
	f.waitUnlocked()
	f.write(filepath.Join(f.game, "state/policy.json"), `{"leave_seconds":2}`)
	f.mode.Store(offline)
	count := f.requests.Load()
	reopened := f.launch()
	reopenedPID := f.startup(42, false)
	f.assert(count == f.requests.Load(), "offline launch attempted a request")
	f.command("check")
	f.assert(f.expect(42, "failed").Code == "offline", "unreachable feed not classified as offline")
	f.export(43, "crash")
	f.publish("foreign", 43)
	f.mode.Store(foreign)
	f.command("check")
	f.assert(f.expect(42, "failed").Code == "untrusted", "foreign root accepted")
	f.publish("repo", 43)
	f.mode.Store(corrupt)
	f.command("check")
	f.assert(f.expect(42, "available").Candidate == 43, "build 43 unavailable")
	f.command("download")
	f.expect(42, "progress")
	for {
		e := f.next()
		if e.Event == "progress" || e.Event == "state" {
			continue
		}
		f.assert(e.Event == "failed" && e.Code == "untrusted", "mutated bytes accepted")
		break
	}
	f.selected(42)
	f.mode.Store(slow)
	f.command("check")
	f.expect(42, "available")
	f.command("download")
	for range 100 {
		if f.blocked.Load() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	f.assert(f.blocked.Load(), "download never reached stalled origin")
	f.command("cancel")
	f.expect(42, "cancelled")
	f.mode.Store(normal)
	f.command("check")
	f.expect(42, "available")
	f.command("download")
	f.expect(42, "progress")
	f.expect(42, "ready")
	f.command("hold_handoff")
	f.expect(42, "handoff_ready")
	f.assert(f.expect(42, "failed").Code == "handoff_timeout", "old game stayed open without revocation")
	f.alive(reopenedPID)
	f.selected(42)
	f.command("check")
	f.assert(f.expect(42, "ready").Candidate == 43, "verified download lost after disarming")
	f.write(filepath.Join(f.game, "state/payload."+archiveSuffix), "changed after staging")
	f.command("install_and_restart")
	f.assert(f.expect(42, "failed").Code == "untrusted", "changed archive authorized")
	f.selected(42)
	f.command("check")
	f.expect(42, "available")
	f.command("download")
	f.expect(42, "progress")
	f.expect(42, "ready")
	f.write(filepath.Join(f.game, "state/staged/unexpected.txt"), "extra")
	f.command("install_and_restart")
	f.expect(42, "handoff_ready")
	f.expect(42, "quit")
	must(t, reopened.Wait())
	f.expect(43, "startup")
	f.assert(f.expect(43, "quit").Exit == 23, "expected startup failure")
	restored := f.startup(42, true)
	_, err = os.Stat(filepath.Join(f.game, "versions/43/unexpected.txt"))
	f.assert(os.IsNotExist(err), "unexpected staged file survived re-extraction")
	var journal struct{ Reason string }
	buf, err := os.ReadFile(filepath.Join(f.game, "state/transaction.json"))
	must(t, err)
	must(t, json.Unmarshal(buf, &journal))
	f.assert(journal.Reason == "exit_23_before_confirmation", "failure reason %q", journal.Reason)
	f.command("check")
	f.assert(f.expect(42, "up_to_date").Candidate == 43, "expected suppression of failed build 43")
	time.Sleep(400 * time.Millisecond)
	f.alive(restored)
	f.command("quit")
	f.expect(42, "quit")
	f.waitUnlocked()
	f.assert(strings.Join(f.sequence, ",") == "41,42,42,43,42", "unexpected sequence")
	f.assert(f.entryDigest() == digest, "stable entry changed on recovery")
	f.record("observed %s • %s • save and launcher preserved", strings.Join(f.sequence, " → "), journal.Reason)
}

func (f *fixture) waitUnlocked() {
	f.Helper()
	for range 200 {
		lease, err := launch.Acquire(f.game)
		if err == nil {
			lease.Close()
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	f.Fatal("game did not release installation lease")
}
