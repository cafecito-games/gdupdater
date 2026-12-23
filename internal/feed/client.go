// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package feed publishes and consumes consistent-snapshot TUF repositories.
package feed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cafecito-games/gdupdater/internal/bundle"
	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/theupdateframework/go-tuf/v2/metadata"
	"github.com/theupdateframework/go-tuf/v2/metadata/config"
	"github.com/theupdateframework/go-tuf/v2/metadata/updater"
)

const descriptorLimit = 64 << 10

type descriptor struct {
	model.Release
	Minimum     int    `json:"minimum_build"`
	PackagePath string `json:"package"`
	Notes       string `json:"notes,omitempty"`
}

func descriptorName(target string) string { return "releases/" + target + ".json" }

func (d descriptor) validate(name string) error {
	if err := d.Release.Validate(); err != nil {
		return err
	}
	if name != descriptorName(d.Target) || d.PackagePath != d.Package() || d.Minimum < 0 || d.Minimum > d.Build {
		return errors.New("inconsistent release descriptor")
	}
	return nil
}

// Candidate identifies a release and its verified TUF target. The caller must
// compare the build to its current installation before offering an update.
type Candidate struct {
	Release model.Release
	Minimum int
	Notes   string
	Size    int64
	SHA256  string
	address string
	source  source
}

type client struct {
	*updater.Updater
	cfg    *config.UpdaterConfig
	source source
}

func classify(err error) error {
	if err == nil {
		return nil
	}
	var local *os.PathError
	var response *metadata.ErrDownloadHTTP
	switch {
	case model.Code(err) != "helper_failed", errors.As(err, &local), errors.Is(err, context.Canceled):
		return err
	case errors.Is(err, &metadata.ErrExpiredMetadata{}):
		return model.Error("expired", err)
	case errors.As(err, &response), errors.Is(err, context.DeadlineExceeded):
		return model.Error("offline", err)
	default:
		return model.Error("untrusted", err)
	}
}

// Some metadata decoders can panic on null JSON map values. Treat malformed
// documents as untrusted at the library boundary, never a successful refresh.
func refresh(ctx context.Context, s source, rootFile, cache string) (result *client, err error) {
	defer func() {
		if recover() != nil {
			result = nil
			err = errors.New("malformed TUF metadata")
		}
	}()
	if cache != "" {
		// go-tuf persists each rotated root but starts from LocalTrustedRoot on
		// every New. A bundled root must never overwrite a previously rotated one.
		stored := filepath.Join(cache, "root.json")
		if _, err := os.Lstat(stored); err == nil {
			rootFile = stored
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		} else if _, err := os.Lstat(filepath.Join(cache, "highest.json")); !errors.Is(err, os.ErrNotExist) {
			return nil, errors.New("previously trusted root missing")
		}
	}
	root, err := os.ReadFile(rootFile)
	if err != nil {
		return nil, err
	}
	cfg, err := config.New(s.base+"metadata/", root)
	if err != nil {
		return nil, err
	}
	if int64(len(root)) > cfg.RootMaxLength {
		return nil, errors.New("trusted root too large")
	}
	cfg.RemoteTargetsURL = s.base + "targets/"
	cfg.LocalMetadataDir = cache
	cfg.LocalTargetsDir = cache
	cfg.DisableLocalCache = cache == ""
	cfg.MaxDelegations = 0
	cfg.Fetcher = fetcher{ctx, s}
	up, err := updater.New(cfg)
	if err != nil {
		return nil, err
	}
	if err := up.Refresh(); err != nil {
		return nil, err
	}
	if cache != "" {
		// go-tuf v2.4.2 replaces files atomically but does not sync them.
		// Establish durability before returning any target to the caller.
		for _, role := range metadata.TOP_LEVEL_ROLE_NAMES {
			f, err := os.OpenFile(filepath.Join(cache, role+".json"), os.O_RDWR, 0)
			if err != nil {
				return nil, err
			}
			if err := errors.Join(f.Sync(), f.Close()); err != nil {
				return nil, err
			}
		}
		if err := model.SyncDir(cache); err != nil {
			return nil, err
		}
	}
	if !up.GetTrustedMetadataSet().Root.Signed.ConsistentSnapshot {
		return nil, errors.New("consistent snapshots required")
	}
	// Only metadata belongs in the persistent cache. All descriptors are small,
	// refreshed on each check and verified against newly authenticated targets.
	cfg.DisableLocalCache = true
	return &client{up, cfg, s}, nil
}

func validTarget(info *metadata.TargetFiles, limit int64) bool {
	return info != nil && info.Length > 0 && info.Length <= limit && len(info.Hashes) == 1 && len(info.Hashes["sha256"]) == sha256.Size
}

func (c *client) candidate(name string) (*Candidate, error) {
	info, err := c.GetTargetInfo(name)
	if err != nil {
		return nil, err
	}
	if !validTarget(info, descriptorLimit) {
		return nil, errors.New("invalid descriptor target")
	}
	_, data, err := c.DownloadTarget(info, "", "")
	if err != nil {
		return nil, err
	}
	var d descriptor
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, err
	}
	if err := d.validate(name); err != nil {
		return nil, err
	}
	payload, err := c.GetTargetInfo(d.PackagePath)
	if err != nil {
		return nil, err
	}
	if !validTarget(payload, model.MaxPackage) {
		return nil, errors.New("invalid payload target")
	}
	fetch := c.cfg.Fetcher
	c.cfg.Fetcher = resolveURL{}
	_, _, err = c.DownloadTarget(payload, "", "")
	c.cfg.Fetcher = fetch
	var address resolved
	if !errors.As(err, &address) {
		return nil, errors.New("cannot resolve payload URL")
	}
	return &Candidate{
		Release: d.Release, Minimum: d.Minimum, Notes: d.Notes, Size: payload.Length,
		SHA256: hex.EncodeToString(payload.Hashes["sha256"]), address: string(address), source: c.source,
	}, nil
}

// Check refreshes trusted metadata under an exclusive cache lock. It records
// the highest accepted identity even if that build later fails its trial.
func Check(ctx context.Context, current model.Release, rootFile, cacheDir string) (*Candidate, error) {
	if err := current.Validate(); err != nil {
		return nil, model.Error("incompatible", err)
	}
	s, err := repositorySource(current.Feed, false)
	if err != nil {
		return nil, model.Error("incompatible", err)
	}
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		return nil, err
	}
	lock, err := lockDirectory(cacheDir)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	c, err := refresh(ctx, s, rootFile, cacheDir)
	if err != nil {
		return nil, classify(err)
	}
	candidate, err := c.candidate(descriptorName(current.Target))
	if err != nil {
		return nil, classify(err)
	}
	next := candidate.Release
	if !current.SameInstall(next) || next.Build < current.Build || next.Build == current.Build && next != current {
		return nil, model.Error("untrusted", errors.New("release identity mismatch or downgrade"))
	}
	if err := remember(filepath.Join(cacheDir, "highest.json"), candidate); err != nil {
		return nil, classify(err)
	}
	return candidate, nil
}

type accepted struct {
	Release model.Release `json:"release"`
	SHA256  string        `json:"sha256"`
}

func remember(name string, c *Candidate) error {
	latest := accepted{c.Release, c.SHA256}
	var prior accepted
	if err := model.Read(name, &prior); err == nil {
		if err := prior.Release.Validate(); err != nil {
			return err
		}
		if latest == prior {
			return nil
		}
		if !prior.Release.SameInstall(c.Release) || c.Release.Build <= prior.Release.Build {
			return errors.New("published build regression or reuse")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return model.Write(name, latest)
}

// Verify uses a fresh client to inspect every currently published release and
// verify its payload, including the packaged identity, without running it.
func Verify(ctx context.Context, repository, root string) error {
	s, err := repositorySource(repository, true)
	if err != nil {
		return err
	}
	c, err := refresh(ctx, s, root, "")
	if err != nil {
		return classify(err)
	}
	var identity *model.Release
	for name := range c.GetTopLevelTargets() {
		if !strings.HasPrefix(name, "releases/") {
			continue
		}
		candidate, err := c.candidate(name)
		if err != nil {
			return classify(err)
		}
		if identity != nil && !sameFeed(*identity, candidate.Release) {
			return errors.New("mixed feeds in repository")
		}
		identity = &candidate.Release
		if err := inspect(ctx, candidate); err != nil {
			return err
		}
	}
	if identity == nil {
		return errors.New("no releases in repository")
	}
	return nil
}

func inspect(ctx context.Context, c *Candidate) error {
	tmp, err := os.MkdirTemp("", "gdupdater-verify-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	dest := filepath.Join(tmp, "payload")
	if err := c.Download(ctx, dest, nil); err != nil {
		return err
	}
	return bundle.Extract(dest, filepath.Join(tmp, "game"), c.Release)
}

func sameFeed(a, b model.Release) bool {
	return a.GameID == b.GameID && a.Channel == b.Channel && a.Feed == b.Feed
}
