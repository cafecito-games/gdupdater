// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build (linux || windows) && amd64

package agent

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/cafecito-games/gdupdater/internal/launch"
	"github.com/cafecito-games/gdupdater/internal/model"
)

func attach() (*session, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(self)
	game := filepath.Dir(filepath.Dir(dir))
	s := &session{game: game, state: filepath.Join(game, "state"), root: filepath.Join(dir, "root.json"), pid: os.Getppid()}
	if err := model.Read(filepath.Join(dir, "release.json"), &s.current); err != nil {
		return nil, err
	}
	r, exe, err := launch.Resolve(game, s.current.Selector())
	if err != nil || r != s.current || dir != launch.BuildDir(game, r.Build) || s.pid <= 1 {
		return nil, errors.New("invalid installation")
	}
	if err := launch.Directory(s.state); err != nil {
		return nil, err
	}
	if err := s.readPolicy(); err != nil {
		return nil, err
	}
	return s.bind(exe)
}

func (s *session) selector() string { return filepath.Join(s.game, "current.json") }

func (s *session) begin(ctx context.Context) error {
	var active model.Selector
	if err := model.Read(s.selector(), &active); err != nil {
		return err
	}
	if active != s.current.Selector() || os.Getppid() != s.pid {
		return invalidState
	}
	if err := model.Write(filepath.Join(s.game, "previous.json"), active); err != nil {
		return err
	}
	if err := writable(filepath.Join(s.game, "versions")); err != nil {
		return err
	}
	if _, err := os.Lstat(launch.BuildDir(s.game, s.selected.Release.Build)); !errors.Is(err, os.ErrNotExist) {
		return model.Error("busy", errors.New("existing candidate directory requires repair"))
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.tx = transaction{Protocol: 1, ID: rand.Text(), Previous: active, Next: s.selected.Release.Build, Digest: s.selected.SHA256}
	return s.save("armed")
}

// reconcile runs only under the inherited installation lease. A new launcher
// cannot get it while either a trial or its supervisor survives.
func (s *session) reconcile() error {
	var active model.Selector
	if err := model.Read(s.selector(), &active); err != nil {
		return err
	}
	err := model.Read(s.journal(), &s.tx)
	if errors.Is(err, os.ErrNotExist) && active == s.current.Selector() {
		return nil
	}
	if err != nil {
		return err
	}
	t := s.tx
	next := t.Previous
	next.Build = t.Next
	if err := t.validate(); err != nil {
		return err
	}
	if active == next && active == s.current.Selector() {
		if t.Phase == "confirmed" {
			return nil
		}
		if t.Phase == "trial" {
			// A crash may have separated the selector write from the final
			// journal write. Both the selector and its acknowledgment must
			// be durable before we finish that interrupted commit.
			var receipt acknowledgement
			if t.PID <= 1 || model.Read(s.receipt(), &receipt) != nil || receipt != t.ack() {
				return invalidState
			}
			if err := s.save("confirmed"); err != nil {
				return err
			}
			s.settle()
			return nil
		}
		return invalidState
	}
	if active != t.Previous {
		return invalidState
	}
	if s.current.Selector() == next {
		// A fast child may have started before the supervisor recorded its PID.
		for range 100 {
			if s.tx.Phase != "starting" {
				break
			}
			time.Sleep(10 * time.Millisecond)
			if err := model.Read(s.journal(), &s.tx); err != nil {
				return err
			}
		}
		if s.tx.Phase != "trial" || s.tx.PID != s.pid || s.tx.ID != t.ID {
			return invalidState
		}
		return nil
	}
	if s.current.Selector() != active {
		return invalidState
	}
	switch t.Phase {
	case "failed", "reported", "disarmed":
		return nil
	case "armed":
		return s.save("disarmed")
	case "trial", "starting":
		s.tx.Reason = "supervisor_interrupted"
		if err := s.save("failed"); err != nil {
			return err
		}
		s.abandon()
		return nil
	default:
		return invalidState
	}
}

func (s *session) confirm(ctx context.Context) error {
	if s.tx.Phase != "trial" {
		return nil
	}
	if s.pid <= 1 || s.tx.PID != s.pid {
		return invalidState
	}
	return s.acknowledge(ctx)
}

func (s *session) start(sel model.Selector) (*exec.Cmd, error) {
	_, exe, err := launch.Resolve(s.game, sel)
	if err != nil {
		return nil, err
	}
	return launch.Restart(exe, s.lease)
}

// supervise owns the same lease across the gap between processes. Dismissing
// an update, EOF and a missed quit deadline can never start a candidate.
func (s *session) supervise() error {
	if !s.waitForExit() {
		if err := s.save("disarmed"); err != nil {
			return err
		}
		return model.Error("handoff_timeout", errors.New("old process is still alive"))
	}
	return s.activate()
}

// activate requires the old game to have exited with the lease still held.
func (s *session) activate() error {
	if err := s.save("starting"); err != nil {
		return errors.Join(err, s.restore("journal_failed"))
	}
	// Player files might have changed during the quit grace period.
	if err := s.extract(context.Background()); err != nil {
		if code := model.Code(err); code == "no_space" || code == "not_writable" {
			return s.restore(code)
		}
		return s.restore("archive_changed")
	}
	dest := launch.BuildDir(s.game, s.tx.Next)
	if err := install(s.stage(), dest); err != nil {
		return s.restore("install_failed")
	}
	if err := model.SyncDir(filepath.Dir(dest)); err != nil {
		return s.restore("sync_failed")
	}
	return s.superviseTrial()
}

// superviseTrial starts an installed candidate exactly once. Only the
// matching live candidate may advance the ordinary launch selector.
func (s *session) superviseTrial() error {
	next := s.selected.Release.Selector()
	child, err := s.start(next)
	if err != nil {
		return s.restore("launch_failed")
	}
	s.tx.PID = child.Process.Pid
	s.tx.Deadline = time.Now().Add(s.trial).UnixMilli()
	if err := s.save("trial"); err != nil {
		_ = child.Wait()
		return s.restore("journal_failed")
	}
	exited := make(chan error, 1)
	go func() { exited <- child.Wait() }()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-exited:
			return s.restore(exitReason(err))
		case <-ticker.C:
			if time.Now().UnixMilli() >= s.tx.Deadline {
				// Revoke the receipt, but do not start a second game until this one exits.
				s.tx.Reason = "confirmation_timeout"
				if err := s.save("failed"); err != nil {
					return err
				}
				<-exited
				return s.restore(s.tx.Reason)
			}
			var a acknowledgement
			if model.Read(s.receipt(), &a) != nil || a != s.tx.ack() {
				continue
			}
			select {
			case err := <-exited:
				return s.restore(exitReason(err))
			default:
			}
			if err := model.Write(s.selector(), next); err != nil {
				return err
			}
			if err := s.save("confirmed"); err != nil {
				return err
			}
			s.settle()
			return nil
		}
	}
}

func exitReason(err error) string {
	if e, ok := errors.AsType[*exec.ExitError](err); ok {
		return fmt.Sprintf("exit_%d_before_confirmation", e.ExitCode())
	}
	return "exit_before_confirmation"
}

// settle releases what a confirmed update no longer needs. Only the confirmed
// build and the one it replaced stay installed.
func (s *session) settle() {
	_ = os.Remove(s.receipt())
	_ = os.Remove(s.archive())
	_ = os.Remove(s.stagedStamp())
	s.prune(s.tx.Next, s.tx.Previous.Build)
}

// prune removes every installed build except those named. The caller holds
// the installation lease, so none of the removed builds can be running.
func (s *session) prune(keep ...int) {
	versions := filepath.Dir(launch.BuildDir(s.game, 0))
	entries, err := os.ReadDir(versions)
	if err != nil {
		return
	}
	for _, entry := range entries {
		build, err := strconv.Atoi(entry.Name())
		if err != nil || strconv.Itoa(build) != entry.Name() || slices.Contains(keep, build) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(versions, entry.Name()))
	}
	_ = model.SyncDir(versions)
}

// abandon removes the stopped candidate of a failed transaction. Arming found
// that path absent under the lease, so this updater created whatever is there,
// and the same digest is never offered again.
func (s *session) abandon() {
	if s.tx.Next > s.tx.Previous.Build {
		_ = os.RemoveAll(launch.BuildDir(s.game, s.tx.Next))
	}
}

// restore returns the player to the previous build. The old game must come
// back even when the journal cannot be written, for example on a full disk.
// Its own helper then reconciles the interrupted transaction.
func (s *session) restore(reason string) error {
	s.tx.Reason = reason
	saved := s.save("failed")
	_ = os.Remove(s.receipt())
	s.abandon()
	old, err := s.start(s.tx.Previous)
	if err != nil {
		return errors.Join(saved, model.Error("launch_failed", err))
	}
	return errors.Join(saved, old.Process.Release())
}
