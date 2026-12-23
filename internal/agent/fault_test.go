// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build (linux || windows) && amd64

package agent

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cafecito-games/gdupdater/internal/feed"
	"github.com/cafecito-games/gdupdater/internal/launch"
	"github.com/cafecito-games/gdupdater/internal/model"
)

const probeName = "GDUpdater Trial Probe.exe"

// TestMain runs the trial subprocess only when launched from its fixture
// version directory. The production executable has no test modes or hooks.
func TestMain(m *testing.M) {
	self, err := os.Executable()
	if err != nil {
		os.Exit(1)
	}
	if filepath.Base(self) == probeName {
		os.Exit(trialProbe(filepath.Dir(self)))
	}
	os.Exit(m.Run())
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T, native bool) *session {
	t.Helper()
	s := installed(t)
	s.pid = os.Getppid()
	s.current.Entrypoint = probeName
	next := s.current
	next.Build++
	s.selected = &feed.Candidate{Release: next, SHA256: strings.Repeat("a", 64), Size: 32}
	data := []byte("executable marker")
	if native {
		self, err := os.Executable()
		requireOK(t, err)
		data, err = os.ReadFile(self)
		requireOK(t, err)
	}
	for _, r := range []model.Release{s.current, next} {
		dir := s.stage()
		if r == s.current {
			dir = launch.BuildDir(s.game, r.Build)
		}
		requireOK(t, os.MkdirAll(dir, 0700))
		requireOK(t, model.Write(filepath.Join(dir, "release.json"), r))
		requireOK(t, os.WriteFile(filepath.Join(dir, r.Entrypoint), data, 0700))
		requireOK(t, os.WriteFile(filepath.Join(dir, "game.pck"), []byte(strconv.Itoa(r.Build)), 0600))
		if r == s.current {
			requireOK(t, os.WriteFile(filepath.Join(dir, "legacy-library"), []byte("old"), 0600))
		}
	}
	requireOK(t, os.WriteFile(s.archive(), []byte("damaged after staging"), 0600))
	requireOK(t, model.Write(filepath.Join(s.state, "staged.json"), s.stamp()))
	return s
}

func checkRestart(t *testing.T, s *session, want int, phase string) {
	t.Helper()
	for range 2 {
		lease, err := launch.Acquire(s.game)
		requireOK(t, err)
		var active model.Selector
		requireOK(t, model.Read(s.selector(), &active))
		if active.Build != want {
			t.Fatalf("selected %d instead of %d", active.Build, want)
		}
		current, exe, err := launch.Resolve(s.game, active)
		requireOK(t, err)
		pack, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "game.pck"))
		requireOK(t, err)
		_, libErr := os.Stat(filepath.Join(filepath.Dir(exe), "legacy-library"))
		if string(pack) != strconv.Itoa(want) || (want == 41 && libErr != nil) || (want == 42 && !errors.Is(libErr, os.ErrNotExist)) {
			t.Fatal("mixed build contents")
		}
		restarted := &session{game: s.game, state: s.state, current: current, lease: lease}
		requireOK(t, restarted.reconcile())
		if restarted.tx.Phase != phase {
			t.Fatalf("recovered %q instead of %q", restarted.tx.Phase, phase)
		}
		requireOK(t, lease.Close())
	}
}

// Abruptly exit with the live OS lock and no deferred cleanup at each
// persistence boundary. Only completed writes are visible to the next launch.
func TestCrashCutoff(t *testing.T) {
	cut := os.Getenv("GDUPDATER_CRASH_CUTOFF")
	if cut == "" {
		return
	}
	game, err := os.Getwd()
	requireOK(t, err)
	s := &session{game: game, state: filepath.Join(game, "state"), pid: os.Getppid(), selected: new(feed.Candidate)}
	requireOK(t, model.Read(filepath.Join(launch.BuildDir(game, 41), "release.json"), &s.current))
	requireOK(t, model.Read(filepath.Join(s.stage(), "release.json"), &s.selected.Release))
	s.selected.SHA256 = strings.Repeat("a", 64)
	s.lease, err = launch.Acquire(game)
	requireOK(t, err)
	at := func(name string, err error) {
		requireOK(t, err)
		if name == cut {
			os.Exit(83)
		}
	}
	at("armed", s.begin(t.Context()))
	if cut == "disarmed" {
		pinTestParent(t, s)
		s.leave = 20 * time.Millisecond
		if err := s.supervise(); model.Code(err) != "handoff_timeout" {
			t.Fatalf("parent is still alive: %v", err)
		}
		at("disarmed", nil)
	}
	at("starting", s.save("starting"))
	dest := launch.BuildDir(game, 42)
	at("installed", install(s.stage(), dest))
	at("synced", model.SyncDir(filepath.Dir(dest)))
	s.tx.PID = os.Getpid()
	s.tx.Deadline = time.Now().Add(time.Minute).UnixMilli()
	at("trial", s.save("trial"))
	at("acknowledged", model.Write(s.receipt(), s.tx.ack()))
	if strings.HasPrefix(cut, "recovery-") {
		s.tx.Reason = "confirmation_timeout"
		at("recovery-failed", s.save("failed"))
		at("recovery-revoked", os.Remove(s.receipt()))
		at("recovery-reported", s.save("reported"))
	}
	at("selected", model.Write(s.selector(), s.selected.Release.Selector()))
	at("confirmed", s.save("confirmed"))
	at("receipt-removed", os.Remove(s.receipt()))
	at("payload-removed", os.Remove(s.archive()))
	at("stage-removed", os.Remove(filepath.Join(s.state, "staged.json")))
	t.Fatalf("unknown cutoff %s", cut)
}

func TestPreflightFailure(t *testing.T) {
	t.Run("no-space", func(t *testing.T) {
		s := fixture(t, false)
		// Exercise the volume's real free-space check without filling it.
		s.selected.Size = math.MaxInt64
		_, err := s.download(t.Context(), func(message) { t.Fatal("download started") })
		if model.Code(err) != "no_space" {
			t.Fatalf("unexpected result: %v", err)
		}
		checkRestart(t, s, 41, "")
	})
	t.Run("destination-occupied", func(t *testing.T) {
		s := fixture(t, false)
		dest := launch.BuildDir(s.game, 42)
		requireOK(t, os.Mkdir(dest, 0700))
		sentinel := filepath.Join(dest, "unrelated")
		requireOK(t, os.WriteFile(sentinel, []byte("preserve"), 0600))
		if err := s.begin(t.Context()); model.Code(err) != "busy" {
			t.Fatalf("accepted occupied destination: %v", err)
		}
		data, err := os.ReadFile(sentinel)
		if err != nil || string(data) != "preserve" {
			t.Fatal("overwrote existing installation")
		}
		checkRestart(t, s, 41, "")
	})
}

func TestCrashRecovery(t *testing.T) {
	self, err := os.Executable()
	requireOK(t, err)
	for _, c := range []struct {
		cut   string
		build int
		phase string
	}{
		{"armed", 41, "disarmed"}, {"disarmed", 41, "disarmed"}, {"starting", 41, "failed"},
		{"installed", 41, "failed"}, {"synced", 41, "failed"}, {"trial", 41, "failed"},
		{"acknowledged", 41, "failed"}, {"recovery-failed", 41, "failed"},
		{"recovery-revoked", 41, "failed"}, {"recovery-reported", 41, "reported"},
		{"selected", 42, "confirmed"}, {"confirmed", 42, "confirmed"},
		{"receipt-removed", 42, "confirmed"}, {"payload-removed", 42, "confirmed"}, {"stage-removed", 42, "confirmed"},
	} {
		t.Run(c.cut, func(t *testing.T) {
			s := fixture(t, false)
			cmd := exec.CommandContext(t.Context(), self, "-test.run=^TestCrashCutoff$")
			cmd.Dir = s.game
			cmd.Env = append(os.Environ(), "GDUPDATER_CRASH_CUTOFF="+c.cut)
			output, err := cmd.CombinedOutput()
			if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != 83 {
				t.Fatalf("cutoff not reached: %v: %s", err, output)
			}
			checkRestart(t, s, c.build, c.phase)
		})
	}
}

func TestAmbiguousCommit(t *testing.T) {
	s := fixture(t, false)
	requireOK(t, s.begin(t.Context()))
	s.tx.PID = os.Getpid()
	requireOK(t, s.save("trial"))
	s.current = s.selected.Release
	requireOK(t, model.Write(s.selector(), s.current.Selector()))
	if s.reconcile() == nil {
		t.Fatal("selected trial without receipt")
	}
	stale := s.tx.ack()
	stale.ID = "stale"
	requireOK(t, model.Write(s.receipt(), stale))
	if s.reconcile() == nil {
		t.Fatal("committed stale receipt")
	}
	var stored transaction
	requireOK(t, model.Read(s.journal(), &stored))
	if stored.Phase != "trial" {
		t.Fatal("rewrote an ambiguous journal")
	}
}

func trialProbe(dir string) int {
	game := filepath.Dir(filepath.Dir(dir))
	s := &session{game: game, state: filepath.Join(game, "state"), pid: os.Getpid()}
	var scenario string
	if model.Read(filepath.Join(s.state, "scenario.json"), &scenario) != nil ||
		model.Read(filepath.Join(dir, "release.json"), &s.current) != nil || s.reconcile() != nil {
		return 90
	}
	log := func(value string) bool {
		f, err := os.OpenFile(filepath.Join(s.state, "runs"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
		if err != nil {
			return false
		}
		_, err = fmt.Fprintln(f, value)
		return f.Close() == nil && err == nil
	}
	if lease, err := launch.Acquire(game); model.Code(err) != "busy" {
		if lease != nil {
			lease.Close()
		}
		return 91
	}
	if s.current.Build == 41 {
		if !s.tx.failed() || !log("restored") {
			return 92
		}
		if scenario == "crash" {
			return 23
		}
		return 0
	}
	if s.tx.Phase != "trial" || !log("started") {
		return 93
	}
	switch scenario {
	case "crash":
		return 17
	case "valid":
		if s.confirm(context.Background()) != nil || !log("confirmed") {
			return 94
		}
		return 0
	case "stale":
		a := s.tx.ack()
		a.ID = "earlier"
		if model.Write(s.receipt(), a) != nil {
			return 95
		}
	}
	// Stay alive past revocation. A second game must never be launched over us.
	until := time.Now().Add(8 * time.Second)
	for time.Now().Before(until) {
		var latest transaction
		if model.Read(s.journal(), &latest) == nil && latest.failed() {
			if s.confirm(context.Background()) == nil {
				return 96
			}
			if scenario == "late" && model.Write(s.receipt(), s.tx.ack()) != nil {
				return 97
			}
			if !log("revoked") {
				return 98
			}
			return 0
		}
		time.Sleep(10 * time.Millisecond)
	}
	return 99
}

func TestSupervisedTrials(t *testing.T) {
	for _, c := range []struct{ scenario, events, reason string }{
		{"valid", "started confirmed", ""},
		{"crash", "started restored", "exit_17_before_confirmation"},
		{"missing", "started revoked restored", "confirmation_timeout"},
		{"late", "started revoked restored", "confirmation_timeout"},
		{"stale", "started revoked restored", "confirmation_timeout"},
		{"changed-archive", "restored", "archive_changed"},
	} {
		t.Run(c.scenario, func(t *testing.T) {
			s := fixture(t, true)
			requireOK(t, model.Write(filepath.Join(s.state, "scenario.json"), c.scenario))
			for _, stale := range []string{"39", "40"} {
				requireOK(t, os.MkdirAll(filepath.Join(s.game, "versions", stale), 0700))
			}
			unrelated := filepath.Join(s.game, "versions", "notes")
			requireOK(t, os.Mkdir(unrelated, 0700))
			var err error
			s.lease, err = launch.Acquire(s.game)
			requireOK(t, err)
			defer s.lease.Close()
			requireOK(t, s.begin(t.Context()))
			if c.scenario == "changed-archive" {
				requireOK(t, s.activate())
			} else {
				requireOK(t, s.save("starting"))
				requireOK(t, install(s.stage(), launch.BuildDir(s.game, 42)))
				s.trial = 5 * time.Second
				if c.reason == "confirmation_timeout" {
					s.trial = 1500 * time.Millisecond
				}
				requireOK(t, s.superviseTrial())
			}
			requireOK(t, s.lease.Close())
			until := time.Now().Add(10 * time.Second)
			for {
				lease, err := launch.Acquire(s.game)
				if err == nil {
					requireOK(t, lease.Close())
					break
				}
				if model.Code(err) != "busy" || time.Now().After(until) {
					t.Fatalf("lease still held: %v", err)
				}
				time.Sleep(20 * time.Millisecond)
			}
			log, err := os.ReadFile(filepath.Join(s.state, "runs"))
			requireOK(t, err)
			if got := strings.Join(strings.Fields(string(log)), " "); got != c.events || s.tx.Reason != c.reason {
				t.Fatalf("launches %q, reason %q", got, s.tx.Reason)
			}
			present := func(name string) bool {
				_, err := os.Lstat(filepath.Join(s.game, "versions", name))
				return err == nil
			}
			if !present("41") || !present("notes") {
				t.Fatal("removed the previous build or an unrelated directory")
			}
			if c.scenario == "valid" {
				// Only the confirmed build and the one it replaced remain.
				if present("39") || present("40") || !present("42") {
					t.Fatal("confirmed update kept builds older than the previous one")
				}
				checkRestart(t, s, 42, "confirmed")
			} else {
				// A failed attempt removes only its own candidate.
				if present("42") || !present("39") || !present("40") {
					t.Fatal("failed update left its candidate or pruned other builds")
				}
				checkRestart(t, s, 41, "failed")
			}
		})
	}
}
