// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/cafecito-games/gdupdater/internal/launch"
	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/unix"
)

// Only the confirmed selector authorizes an ordinary launch. In particular,
// losing the supervisor during a trial never exposes the trial to the boot path.
type transaction struct {
	Protocol int            `json:"protocol"`
	ID       string         `json:"id"`
	Phase    string         `json:"phase"`
	Previous model.Selector `json:"previous"`
	Next     int            `json:"next"`
	Digest   string         `json:"sha256"`
	PID      int            `json:"pid,omitempty"`
	Deadline int64          `json:"deadline_ms,omitempty"`
	Reason   string         `json:"reason,omitempty"`
}

func (t transaction) failed() bool { return t.Phase == "failed" || t.Phase == "reported" }

type acknowledgement struct {
	Protocol int    `json:"protocol"`
	ID       string `json:"id"`
	Build    int    `json:"build"`
	PID      int    `json:"pid"`
}

func (t transaction) ack() acknowledgement {
	return acknowledgement{1, t.ID, t.Next, t.PID}
}

func (s *session) selector() string { return filepath.Join(s.game, "current.json") }
func (s *session) journal() string  { return filepath.Join(s.state, "transaction.json") }
func (s *session) receipt() string  { return filepath.Join(s.state, "ack.json") }

func (s *session) save(phase string) error {
	s.tx.Phase = phase
	return model.Write(s.journal(), s.tx)
}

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
	if err := unix.Access(filepath.Join(s.game, "versions"), unix.W_OK); err != nil {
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
	if t.Protocol != 1 || t.ID == "" || t.Previous.Validate() != nil || next.Validate() != nil ||
		t.Next <= t.Previous.Build || len(t.Digest) != 64 {
		return invalidState
	}
	if active == next && active == s.current.Selector() {
		if t.Phase == "confirmed" {
			return nil
		}
		if t.Phase == "trial" {
			return s.save("confirmed")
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
		return s.save("failed")
	default:
		return invalidState
	}
}

func (s *session) confirm(ctx context.Context) error {
	if s.tx.Phase != "trial" {
		return nil
	}
	var t transaction
	if err := model.Read(s.journal(), &t); err != nil {
		return err
	}
	if t != s.tx || t.PID != s.pid || t.Next != s.current.Build || time.Now().UnixMilli() >= t.Deadline {
		return invalidState
	}
	if err := model.Write(s.receipt(), t.ack()); err != nil {
		return err
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return model.Error("launch_failed", errors.New("no supervisor commit"))
		case <-tick.C:
			var latest transaction
			if err := model.Read(s.journal(), &latest); err != nil {
				return err
			}
			if t.ID != latest.ID || latest.failed() {
				return invalidState
			}
			if latest.Phase == "confirmed" {
				s.tx = latest
				return nil
			}
		}
	}
}

func (s *session) start(sel model.Selector) (*exec.Cmd, error) {
	_, exe, err := launch.Resolve(s.game, sel)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	cmd.Env = launch.DesktopEnv()
	cmd.ExtraFiles = []*os.File{s.lease}
	return cmd, cmd.Start()
}

// waitForExit uses the original kernel process handle even after pipe EOF,
// parent reparenting, or numeric PID reuse.
func (s *session) waitForExit() bool {
	deadline := time.Now().Add(s.leave)
	for time.Now().Before(deadline) {
		poll := []unix.PollFd{{Fd: int32(s.parentFD), Events: unix.POLLIN}}
		n, err := unix.Poll(poll, int(time.Until(deadline).Milliseconds())+1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		return err == nil && n == 1 && poll[0].Revents&unix.POLLIN != 0
	}
	return false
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
	if err := s.save("starting"); err != nil {
		return err
	}
	// Player files might have changed during the quit grace period.
	if err := s.extract(context.Background()); err != nil {
		return s.restore("archive_changed")
	}
	dest := launch.BuildDir(s.game, s.tx.Next)
	if err := unix.Renameat2(unix.AT_FDCWD, s.stage(), unix.AT_FDCWD, dest, unix.RENAME_NOREPLACE); err != nil {
		return s.restore("install_failed")
	}
	if err := model.SyncDir(filepath.Dir(dest)); err != nil {
		return s.restore("sync_failed")
	}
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
			_ = os.Remove(s.receipt())
			_ = os.Remove(s.archive())
			_ = os.Remove(filepath.Join(s.state, "staged.json"))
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

func (s *session) restore(reason string) error {
	s.tx.Reason = reason
	if err := s.save("failed"); err != nil {
		return err
	}
	_ = os.Remove(s.receipt())
	old, err := s.start(s.tx.Previous)
	if err != nil {
		return model.Error("launch_failed", err)
	}
	return old.Process.Release()
}
