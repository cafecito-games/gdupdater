// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/cafecito-games/gdupdater/internal/model"
)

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

func (s *session) journal() string { return filepath.Join(s.state, "transaction.json") }
func (s *session) receipt() string { return filepath.Join(s.state, "ack.json") }

func (s *session) save(phase string) error {
	s.tx.Phase = phase
	return model.Write(s.journal(), s.tx)
}

func (t transaction) validate() error {
	next := t.Previous
	next.Build = t.Next
	if t.Protocol != 1 || t.ID == "" || t.Previous.Validate() != nil || next.Validate() != nil ||
		t.Next <= t.Previous.Build || len(t.Digest) != 64 {
		return invalidState
	}
	return nil
}

// The supervised game can acknowledge its own launch offline, without first
// taking an update lock held by the old supervisor.
func (s *session) acknowledge(ctx context.Context) error {
	var t transaction
	if err := model.Read(s.journal(), &t); err != nil {
		return err
	}
	if t != s.tx || t.Next != s.current.Build || time.Now().UnixMilli() >= t.Deadline {
		return invalidState
	}
	receipt := t.ack()
	receipt.PID = s.pid
	if err := model.Write(s.receipt(), receipt); err != nil {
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
			// The supervisor replaces this file while we poll it. A read
			// that collides with the replacement is retried until the deadline.
			var latest transaction
			if err := model.Read(s.journal(), &latest); err != nil {
				continue
			}
			if t.ID != latest.ID || latest.failed() {
				return invalidState
			}
			if latest.Phase == "confirmed" {
				if latest.ack() != receipt {
					return invalidState
				}
				s.tx = latest
				return nil
			}
		}
	}
}
