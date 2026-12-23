// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package agent serves the local Godot protocol and supervises one installation.
package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/cafecito-games/gdupdater/internal/bundle"
	"github.com/cafecito-games/gdupdater/internal/feed"
	"github.com/cafecito-games/gdupdater/internal/launch"
	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/unix"
)

type session struct {
	game, state, root string
	current           model.Release
	lease             *os.File
	pid, parentFD     int
	tx                transaction
	selected          *feed.Candidate
	ready             bool
	leave, trial      time.Duration
}

func (s *session) readPolicy() error {
	// Local policy can extend or shorten grace periods, never change trust.
	policy := struct {
		Leave int `json:"leave_seconds"`
		Trial int `json:"trial_seconds"`
	}{30, 90}
	err := model.Read(filepath.Join(s.state, "policy.json"), &policy)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if policy.Leave < 1 || policy.Leave > 900 || policy.Trial < 1 || policy.Trial > 900 {
		return errors.New("invalid local grace period")
	}
	s.leave = time.Duration(policy.Leave) * time.Second
	s.trial = time.Duration(policy.Trial) * time.Second
	return nil
}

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
	if s.lease, err = launch.Inherited(game); err != nil {
		return nil, err
	}
	if s.parentFD, err = unix.PidfdOpen(s.pid, 0); err != nil {
		s.lease.Close()
		return nil, err
	}
	parent, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", s.pid))
	if err != nil || os.Getppid() != s.pid || parent != exe {
		s.close()
		return nil, errors.New("unexpected game process")
	}
	return s, nil
}

func (s *session) close() {
	unix.Close(s.parentFD)
	s.lease.Close()
}

func (s *session) refresh(ctx context.Context) (*feed.Candidate, error) {
	return feed.Check(ctx, s.current, s.root, filepath.Join(s.state, "trust"))
}

func (s *session) archive() string {
	return filepath.Join(s.state, "payload.tar.gz")
}

func (s *session) stage() string {
	return filepath.Join(s.state, "staged")
}

// Never use a staged directory as a source of trust. Regenerate it from
// authenticated bytes at handoff, including executable permissions.
func (s *session) extract(ctx context.Context) error {
	c := s.selected
	if err := os.RemoveAll(s.stage()); err != nil {
		return err
	}
	return bundle.ExtractVerified(ctx, s.archive(), s.stage(), c.Release, c.Size, c.SHA256)
}

func (s *session) offer(event string) message {
	c := s.selected
	return message{"event": event, "build": c.Release.Build, "channel": c.Release.Channel, "version": c.Release.Version,
		"required": s.current.Build < c.Minimum, "size_bytes": c.Size, "notes": c.Notes}
}

func (s *session) check(ctx context.Context) (message, error) {
	c, err := s.refresh(ctx)
	if err != nil {
		return nil, err
	}
	s.selected = nil
	s.ready = false
	if c.Release.Build == s.current.Build || (s.tx.failed() && s.tx.Next == c.Release.Build && s.tx.Digest == c.SHA256) {
		return event("up_to_date"), nil
	}
	s.selected = c
	var saved staged
	if model.Read(filepath.Join(s.state, "staged.json"), &saved) == nil && saved == s.stamp() && s.extract(ctx) == nil {
		s.ready = true
		return s.offer("ready"), nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return s.offer("available"), nil
}

type staged struct {
	Build  int    `json:"build"`
	Digest string `json:"sha256"`
}

func (s *session) stamp() staged {
	return staged{s.selected.Release.Build, s.selected.SHA256}
}

func (s *session) download(ctx context.Context, send func(message)) (message, error) {
	c := s.selected
	if c == nil || s.ready {
		return nil, invalidState
	}
	var disk unix.Statfs_t
	if err := unix.Statfs(s.state, &disk); err != nil {
		return nil, err
	}
	if disk.Bavail*uint64(disk.Bsize) < uint64(c.Size) {
		return nil, unix.ENOSPC
	}
	partial := filepath.Join(s.state, "download.partial")
	if err := os.Remove(partial); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	err := c.Download(ctx, partial, func(n int64) { send(message{"event": "progress", "received": min(n, c.Size), "total": c.Size}) })
	if err != nil {
		return nil, err
	}
	defer os.Remove(partial)
	send(event("verifying"))
	if err := os.Rename(partial, s.archive()); err != nil {
		return nil, err
	}
	if err := s.extract(ctx); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := model.Write(filepath.Join(s.state, "staged.json"), s.stamp()); err != nil {
		return nil, err
	}
	s.ready = true
	return s.offer("ready"), nil
}

func (s *session) arm(ctx context.Context) (message, error) {
	if !s.ready || s.selected == nil {
		return nil, invalidState
	}
	c, err := s.refresh(ctx)
	if err != nil {
		return nil, err
	}
	if c.Release != s.selected.Release || c.SHA256 != s.selected.SHA256 || c.Size != s.selected.Size {
		return nil, model.Error("untrusted", errors.New("staged release withdrawn"))
	}
	if err := s.extract(ctx); err != nil {
		return nil, err
	}
	if err := s.begin(ctx); err != nil {
		return nil, err
	}
	return event("handoff_ready"), nil
}
