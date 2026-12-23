// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/cafecito-games/gdupdater/internal/macbundle"
	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/unix"
)

func (s *session) identity() macbundle.Identity {
	return macbundle.Identity{BundleID: s.current.GameID, TeamID: s.current.Publisher}
}

// An ordinary game owns the installation lease. Only the just-launched trial
// may send its receipt while the previous build's helper still holds it.
func (s *session) reconcile() error {
	if s.state == "" {
		if err := s.prepareState(); err != nil {
			return err
		}
	}
	err := s.lock()
	if err != nil && !errors.Is(err, unix.EWOULDBLOCK) {
		return err
	}
	if err := model.Read(s.journal(), &s.tx); err != nil {
		if errors.Is(err, os.ErrNotExist) && s.lease != nil {
			return nil
		}
		return invalidState
	}
	t := s.tx
	if err := t.validate(); err != nil {
		return err
	}
	next := t.Previous
	next.Build = t.Next
	active := s.current.Selector()
	if s.lease == nil {
		if active != next || t.Phase != "trial" || t.ID != os.Getenv(trialEnv) || t.PID != 0 || t.Deadline <= time.Now().UnixMilli() {
			return invalidState
		}
		return nil
	}
	// An interrupted exchange may have left either build at the installed
	// path. Never swap a live app or bless an unsupervised candidate.
	if active == next {
		if t.Phase == "confirmed" {
			return nil
		}
		return model.Error("launch_failed", errors.New("restore the previous application from Application Support"))
	}
	if active != t.Previous {
		return invalidState
	}
	switch t.Phase {
	case "failed", "reported", "disarmed":
		return nil
	case "armed":
		return s.save("disarmed")
	case "starting", "trial", "recovering":
		s.tx.Reason = "supervisor_interrupted"
		return s.save("failed")
	}
	return invalidState
}

func (s *session) confirm(ctx context.Context) error {
	if s.tx.Phase != "trial" {
		return nil
	}
	if os.Getppid() != s.pid || s.lease != nil || os.Getenv(trialEnv) != s.tx.ID {
		return invalidState
	}
	trial := s.tx
	if err := s.acknowledge(ctx); err != nil {
		return err
	}
	// The supervisor releases its lease after the durable commit. No update
	// operations are accepted by this helper until the lease changes hands.
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	defer func() {
		if s.lease == nil {
			s.tx = trial
		}
	}()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		err := s.lock()
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return invalidState
		case <-tick.C:
		}
	}
}

func (s *session) begin(ctx context.Context) error {
	if s.lease == nil {
		return invalidState
	}
	if err := macbundle.CheckLocation(s.game); err != nil {
		return model.Error("not_writable", err)
	}
	if err := macbundle.Validate(s.game, s.identity()); err != nil {
		return model.Error("untrusted", err)
	}
	if err := appProcess(s.game, s.current, s.pid); err != nil {
		return invalidState
	}
	active, err := applicationRelease(s.game)
	if err != nil || active != s.current || os.Getppid() != s.pid {
		return invalidState
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.tx = transaction{Protocol: 1, ID: rand.Text(), Previous: s.current.Selector(), Next: s.selected.Release.Build, Digest: s.selected.SHA256}
	return s.save("armed")
}

// An attempt owns a fresh backup path outside disposable staging. Generate
// this path only in the supervisor which created the random transaction ID.
// Never derive a recovery path from a journal supplied by the filesystem.
func (s *session) retainPath() (string, error) {
	entries, err := os.ReadDir(s.stage())
	if err != nil {
		return "", err
	}
	if len(entries) != 1 || !entries[0].IsDir() || filepath.Ext(entries[0].Name()) != ".app" {
		return "", invalidState
	}
	attempts := filepath.Join(s.state, "attempts")
	if err := os.Mkdir(attempts, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(attempts)
	if err != nil || resolved != attempts {
		return "", invalidState
	}
	attempt := filepath.Join(attempts, s.tx.ID)
	if err := os.Mkdir(attempt, 0700); err != nil {
		return "", err
	}
	dest := filepath.Join(attempt, "previous")
	if err := os.Mkdir(dest, 0700); err != nil {
		return "", err
	}
	app := filepath.Join(dest, filepath.Base(s.game))
	if err := unix.RenamexNp(filepath.Join(s.stage(), entries[0].Name()), app, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY); err != nil {
		return "", err
	}
	for _, dir := range []string{dest, attempt, attempts, s.state} {
		if err := model.SyncDir(dir); err != nil {
			return "", err
		}
	}
	return app, nil
}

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
	if err := s.extract(context.Background()); err != nil {
		return s.restoreApp("archive_changed", "")
	}
	retained, err := s.retainPath()
	if err != nil {
		return s.restoreApp("install_failed", "")
	}
	if err := appProcess(s.game, s.current, 0); err != nil {
		return err
	}
	if r, err := applicationRelease(s.game); err != nil || r != s.current {
		return invalidState
	}
	if r, err := applicationRelease(retained); err != nil || r != s.selected.Release {
		return s.restoreApp("candidate_changed", "")
	}
	if err := macbundle.Exchange(s.game, retained, s.identity()); err != nil {
		if errors.Is(err, macbundle.ErrExchanged) {
			return err
		}
		return s.restoreApp("exchange_failed", "")
	}
	if r, err := applicationRelease(s.game); err != nil || r != s.selected.Release {
		return s.restoreApp("candidate_changed", retained)
	}
	s.tx.Deadline = time.Now().Add(s.trial).UnixMilli()
	if err := s.save("trial"); err != nil {
		return s.restoreApp("journal_failed", retained)
	}
	if err := appProcess(s.game, s.selected.Release, 0); err != nil {
		return err
	}
	opener, err := openApp(s.game, s.tx.ID)
	if err != nil {
		return s.restoreApp("launch_failed", retained)
	}
	exited := make(chan struct{})
	go func() { _ = opener.Wait(); close(exited) }()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-exited:
			return s.restoreApp("exit_before_confirmation", retained)
		case <-ticker.C:
			if time.Now().UnixMilli() >= s.tx.Deadline {
				// Revoke first, then wait. Never replace a running app.
				s.tx.Reason = "confirmation_timeout"
				if err := s.save("recovering"); err != nil {
					return err
				}
				<-exited
				return s.restoreApp(s.tx.Reason, retained)
			}
			var a acknowledgement
			if model.Read(s.receipt(), &a) != nil || !s.liveReceipt(a) {
				continue
			}
			select {
			case <-exited:
				return s.restoreApp("exit_before_confirmation", retained)
			default:
			}
			s.tx.PID = a.PID
			if err := s.save("confirmed"); err != nil {
				return err
			}
			_ = os.Remove(s.receipt())
			_ = os.Remove(s.archive())
			_ = os.Remove(s.stagedStamp())
			// The confirmed game waits only briefly for the lease. Hand it
			// over before deleting whole applications.
			stale := s.staleAttempts()
			_ = s.lease.Close()
			s.lease = nil
			for _, attempt := range stale {
				_ = os.RemoveAll(attempt)
			}
			return nil
		}
	}
}

// staleAttempts lists every attempt except the one this supervisor just
// confirmed, which holds the replaced app. Each older attempt holds a whole
// application. List them under the lease: a later update adds its own.
func (s *session) staleAttempts() []string {
	attempts := filepath.Join(s.state, "attempts")
	entries, err := os.ReadDir(attempts)
	if err != nil {
		return nil
	}
	var stale []string
	for _, entry := range entries {
		if entry.Name() != s.tx.ID {
			stale = append(stale, filepath.Join(attempts, entry.Name()))
		}
	}
	return stale
}

// open -W supervises LaunchServices; its PID is not the game's PID. Bind
// confirmation to the one process mapping the new executable at this path.
func (s *session) liveReceipt(a acknowledgement) bool {
	expected := s.tx.ack()
	expected.PID = a.PID
	if a != expected || a.PID <= 1 || s.tx.Phase != "trial" || time.Now().UnixMilli() >= s.tx.Deadline {
		return false
	}
	return appProcess(s.game, s.selected.Release, a.PID) == nil && time.Now().UnixMilli() < s.tx.Deadline
}

func (s *session) restoreApp(reason, previous string) error {
	s.tx.Reason = reason
	if err := s.save("recovering"); err != nil {
		return err
	}
	_ = os.Remove(s.receipt())
	if previous != "" {
		backup, err := applicationRelease(previous)
		if err != nil || backup != s.current {
			return invalidState
		}
		if err := appProcess(s.game, s.selected.Release, 0); err != nil {
			return err
		}
		if err := macbundle.Restore(s.game, previous, s.identity()); err != nil {
			return err
		}
	} else if err := macbundle.Validate(s.game, s.identity()); err != nil {
		return err
	}
	active, err := applicationRelease(s.game)
	if err != nil || active != s.current {
		return invalidState
	}
	if err := s.save("failed"); err != nil {
		return err
	}
	// The verified previous app is installed again. What remains in this
	// attempt is the stopped candidate, which is never offered again.
	_ = os.RemoveAll(filepath.Join(s.state, "attempts", s.tx.ID))
	if err := appProcess(s.game, s.current, 0); err != nil {
		return err
	}
	if err := s.lease.Close(); err != nil {
		return err
	}
	s.lease = nil
	old, err := openApp(s.game, "")
	if err != nil {
		return model.Error("launch_failed", err)
	}
	return old.Process.Release()
}
