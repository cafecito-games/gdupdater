// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package agent

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cafecito-games/gdupdater/internal/feed"
	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/unix"
)

func macSession(t *testing.T) *session {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(home, "Orchard Trial ☕.app")
	for _, dir := range []string{filepath.Join(home, "Library", "Application Support"), filepath.Join(app, "Contents", "MacOS")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	r := model.Release{Schema: 1, GameID: "org.example.orchard", Channel: "stable", Target: model.MacOS, Build: 41, Version: "0.6.0", Feed: "https://example.org/", Entrypoint: "Trial Process", Publisher: "ABCDE12345", BootstrapProtocol: 1}
	state, err := supportDir(home, app, r)
	if err != nil {
		t.Fatal(err)
	}
	next := r
	next.Build++
	s := &session{current: r, state: state, game: app, parentFD: -1, pid: os.Getppid(), selected: &feed.Candidate{Release: next},
		tx: transaction{Protocol: 1, ID: rand.Text(), Previous: r.Selector(), Next: 42, Digest: strings.Repeat("a", 64), Deadline: time.Now().Add(time.Minute).UnixMilli()}}
	t.Cleanup(s.close)
	return s
}

func TestMacRelocationAdvice(t *testing.T) {
	reply := failure(model.Error("not_writable", os.ErrPermission))
	advice, _ := reply["message"].(string)
	if reply["code"] != "not_writable" || !strings.Contains(advice, "Finder") || !strings.Contains(advice, "~/Applications") {
		t.Fatalf("missing Finder installation guidance: %v", reply)
	}
}

func TestMacSupportAndRetention(t *testing.T) {
	s := macSession(t)
	other := s.current
	other.Channel = "preview"
	alt, err := supportDir(filepath.Dir(s.game), s.game, other)
	if err != nil || alt == s.state {
		t.Fatalf("channel state alias: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(s.stage(), "Different Name.app"), 0700); err != nil {
		t.Fatal(err)
	}
	retained, err := s.retainPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(s.stage()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(retained); err != nil || filepath.Base(retained) != filepath.Base(s.game) {
		t.Fatalf("backup was not preserved: %v", err)
	}
	if err := os.Chmod(s.state, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := supportDir(filepath.Dir(s.game), s.game, s.current); err == nil {
		t.Fatal("public state accepted")
	}
}

func TestMacInterruptedExchange(t *testing.T) {
	for _, c := range []struct {
		phase string
		build int
		want  string
	}{
		{"armed", 41, "disarmed"}, {"starting", 41, "failed"}, {"starting", 42, "manual"},
		{"trial", 41, "failed"}, {"trial", 42, "manual"}, {"recovering", 41, "failed"},
		{"recovering", 42, "manual"}, {"failed", 41, "failed"}, {"confirmed", 42, "confirmed"},
	} {
		t.Run(fmt.Sprintf("%s-%d", c.phase, c.build), func(t *testing.T) {
			s := macSession(t)
			s.current.Build = c.build
			if err := s.save(c.phase); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				err := s.reconcile()
				if c.want == "manual" {
					if model.Code(err) != "launch_failed" || s.tx.Phase != c.phase {
						t.Fatalf("candidate accepted: %s, %v", s.tx.Phase, err)
					}
				} else if err != nil || s.tx.Phase != c.want {
					t.Fatalf("recovered as %s: %v", s.tx.Phase, err)
				}
				if err := s.lease.Close(); err != nil {
					t.Fatal(err)
				}
				s.lease = nil
			}
		})
	}
}

func TestMacLeaseTransfer(t *testing.T) {
	old := macSession(t)
	if err := old.lock(); err != nil {
		t.Fatal(err)
	}
	if err := old.save("trial"); err != nil {
		t.Fatal(err)
	}
	child := &session{game: old.game, state: old.state, current: old.selected.Release, pid: os.Getppid(), parentFD: -1}
	defer child.close()
	if !errors.Is(child.lock(), unix.EWOULDBLOCK) {
		t.Fatal("two leases")
	}
	t.Setenv(trialEnv, "stale")
	if child.reconcile() == nil {
		t.Fatal("second instance received trial privileges")
	}
	t.Setenv(trialEnv, old.tx.ID)
	if err := child.reconcile(); err != nil {
		t.Fatal(err)
	}
	if _, err := child.handle(t.Context(), "check", nil); err == nil {
		t.Fatal("trial checked for updates")
	}
	done := make(chan error, 1)
	go func() { done <- child.confirm(t.Context()) }()
	deadline := time.Now().Add(3 * time.Second)
	var a acknowledgement
	for model.Read(old.receipt(), &a) != nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond * 10)
	}
	old.tx.PID = os.Getppid()
	if a != old.tx.ack() {
		t.Fatalf("receipt does not identify trial parent: %+v", a)
	}
	if err := old.save("confirmed"); err != nil {
		t.Fatal(err)
	}
	if err := old.lease.Close(); err != nil {
		t.Fatal(err)
	}
	old.lease = nil
	if err := <-done; err != nil || child.lease == nil {
		t.Fatalf("lease transfer: %v", err)
	}
}

func TestMacProcessFixture(t *testing.T) {
	if os.Getenv("GDUPDATER_PROCESS_FIXTURE") != "1" {
		return
	}
	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func TestMacExitAndProcessIdentity(t *testing.T) {
	s := macSession(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(s.game, "Contents", "MacOS", s.current.Entrypoint)
	if err := os.WriteFile(exe, data, 0700); err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), exe, "-test.run=^TestMacProcessFixture$")
	child.Env = []string{"GDUPDATER_PROCESS_FIXTURE=1"}
	child.Stderr = os.Stderr
	in, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("child startup: %q: %v", line, err)
	}
	s.pid = child.Process.Pid
	s.parentFD, err = watchExit(s.pid)
	if err != nil {
		t.Fatal(err)
	}
	s.leave = 20 * time.Millisecond
	if s.waitForExit() {
		t.Fatal("running process reported dead")
	}
	if err := appProcess(s.game, s.current, s.pid); err != nil {
		t.Fatal(err)
	}
	if appProcess(s.game, s.current, 0) == nil {
		t.Fatal("missed running executable")
	}
	a := s.tx.ack()
	a.PID = s.pid
	s.tx.Phase = "trial"
	if !s.liveReceipt(a) {
		t.Fatal("refused live receipt")
	}
	a.PID = os.Getpid()
	if s.liveReceipt(a) {
		t.Fatal("accepted unrelated process")
	}
	if err := in.Close(); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	s.leave = 2 * time.Second
	if !s.waitForExit() {
		t.Fatal("exit event lost after process reaped")
	}
	if err := appProcess(s.game, s.current, 0); err != nil {
		t.Fatal(err)
	}
}
