// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package agent serves the local Godot protocol and supervises one installation.
package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/cafecito-games/gdupdater/internal/bundle"
	"github.com/cafecito-games/gdupdater/internal/feed"
	"github.com/cafecito-games/gdupdater/internal/model"
)

type session struct {
	game, state, root string
	current           model.Release
	lease             *os.File
	pid               int
	parentFD          parentHandle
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

func (s *session) refresh(ctx context.Context) (*feed.Candidate, error) {
	return feed.Check(ctx, s.current, s.root, filepath.Join(s.state, "trust"))
}

func (s *session) archive() string {
	return filepath.Join(s.state, filepath.Base(s.current.Package()))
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
	if s.tx.failed() && s.tx.Next == c.Release.Build && s.tx.Digest == c.SHA256 {
		return message{"event": "up_to_date", "suppressed_build": s.tx.Next}, nil
	}
	if c.Release.Build == s.current.Build {
		return event("up_to_date"), nil
	}
	s.selected = c
	// A launch must not pay for hashing or unpacking a multi-gigabyte package
	// the player may decline again. Installation authenticates every byte.
	var saved staged
	if model.Read(s.stagedStamp(), &saved) == nil && saved == s.stamp() {
		if info, err := os.Lstat(s.archive()); err == nil && info.Mode().IsRegular() && info.Size() == c.Size {
			s.ready = true
			return s.offer("ready"), nil
		}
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

func (s *session) stagedStamp() string  { return filepath.Join(s.state, "staged.json") }
func (s *session) partial() string      { return filepath.Join(s.state, "download.partial") }
func (s *session) partialStamp() string { return filepath.Join(s.state, "download.json") }

// discard removes a cached package that failed authentication so the next
// check offers a new download instead of the same unusable archive.
func (s *session) discard() {
	_ = os.Remove(s.stagedStamp())
	_ = os.Remove(s.archive())
	_ = os.RemoveAll(s.stage())
}

func (s *session) download(ctx context.Context, send func(message)) (message, error) {
	c := s.selected
	if c == nil || s.ready {
		return nil, invalidState
	}
	// Resume only the prefix of this exact package. A prefix of any other
	// build would be downloaded in full and then rejected.
	var begun staged
	var resumed int64
	if model.Read(s.partialStamp(), &begun) != nil || begun != s.stamp() {
		if err := os.Remove(s.partial()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err := model.Write(s.partialStamp(), s.stamp()); err != nil {
			return nil, err
		}
	} else if info, err := os.Lstat(s.partial()); err == nil && info.Mode().IsRegular() {
		resumed = min(info.Size(), c.Size)
	}
	if err := bundle.CheckSpace(s.state, c.Size-resumed); err != nil {
		return nil, err
	}
	err := c.Download(ctx, s.partial(), func(n int64) { send(message{"event": "progress", "received": min(n, c.Size), "total": c.Size}) })
	if err != nil {
		return nil, err
	}
	defer os.Remove(s.partial())
	_ = os.Remove(s.partialStamp())
	send(event("verifying"))
	if err := model.Replace(s.partial(), s.archive()); err != nil {
		return nil, err
	}
	if err := s.extract(ctx); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := model.Write(s.stagedStamp(), s.stamp()); err != nil {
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
	// Authenticate the cached bytes while the game can still report a
	// failure. The one extraction happens after it exits, from these bytes.
	if err := bundle.VerifyArchive(ctx, s.archive(), c.Size, c.SHA256); err != nil {
		if ctx.Err() == nil {
			s.discard()
		}
		return nil, err
	}
	if err := s.begin(ctx); err != nil {
		return nil, err
	}
	return event("handoff_ready"), nil
}
