// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package feed

import (
	"crypto"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/cafecito-games/gdupdater/internal/bundle"
	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/sigstore/sigstore/pkg/signature"
	"github.com/theupdateframework/go-tuf/v2/metadata"
	"github.com/theupdateframework/go-tuf/v2/metadata/trustedmetadata"
)

// Init creates an empty signed repository and disposable Ed25519 keys for test
// use only. Separate the root key from online signing roles in production.
func Init(repository, keys string) error {
	for _, dir := range []string{repository, keys} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	lock, err := lockDirectory(repository)
	if err != nil {
		return err
	}
	defer lock.Close()
	for _, dir := range []string{repository, keys} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(entries) != 0 {
			return errors.New("initialization requires empty repository and key directories")
		}
	}
	if err := separateKeys(repository, keys); err != nil {
		return err
	}
	root := metadata.Root(expiry(365))
	for _, role := range metadata.TOP_LEVEL_ROLE_NAMES {
		pub, priv, err := ed25519.GenerateKey(nil)
		if err != nil {
			return err
		}
		key, err := metadata.KeyFromPublicKey(pub)
		if err != nil {
			return err
		}
		if err := root.Signed.AddKey(key, role); err != nil {
			return err
		}
		name := filepath.Join(keys, role+".key")
		file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = file.Write(priv.Seed())
		if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
			return err
		}
	}
	p := publisher{repository: repository, keys: keys, root: root}
	data, err := sign(p, metadata.ROOT, root)
	if err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(keys, "root.json"), data); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(repository, "metadata", "1.root.json"), data); err != nil {
		return err
	}
	return p.commit(1, metadata.Targets(), false)
}

func separateKeys(repository, keys string) error {
	if keys == "" || repository == "" {
		return errors.New("repository and key directories required")
	}
	absolute := func(dir string) (string, error) {
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return "", err
		}
		return filepath.Abs(resolved)
	}
	repo, err := absolute(repository)
	if err != nil {
		return err
	}
	dir, err := absolute(keys)
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(repo, dir)
	if err != nil {
		return err
	}
	reverse, err := filepath.Rel(dir, repo)
	if err != nil {
		return err
	}
	if filepath.IsLocal(relative) || filepath.IsLocal(reverse) {
		return errors.New("key and repository directories must be separate")
	}
	return nil
}

func expiry(days int) time.Time {
	return time.Now().UTC().Truncate(time.Second).AddDate(0, 0, days)
}

type publisher struct {
	repository string
	keys       string
	root       *metadata.Metadata[metadata.RootType]
	pending    []object
}

func sign[T metadata.Roles](p publisher, role string, m *metadata.Metadata[T]) ([]byte, error) {
	name := filepath.Join(p.keys, role+".key")
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) || info.Size() != ed25519.SeedSize {
		return nil, fmt.Errorf("expected private 0600 Ed25519 seed for %s", role)
	}
	seed, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("incorrect key size")
	}
	signer, err := signature.LoadSigner(ed25519.NewKeyFromSeed(seed), crypto.Hash(0))
	if err != nil {
		return nil, err
	}
	m.ClearSignatures()
	if _, err := m.Sign(signer); err != nil {
		return nil, err
	}
	if err := p.root.VerifyDelegate(role, m); err != nil {
		return nil, err
	}
	return m.ToBytes(false)
}

// Publish validates all records under a single-writer lock, retaining other
// targets. An empty records slice renews the signed metadata without a build.
// Dry runs validate the inputs, including online signing keys, without writes.
func Publish(repository, keys string, records []model.Record, minimum int, dryRun bool) error {
	if err := separateKeys(repository, keys); err != nil {
		return err
	}
	lock, err := lockDirectory(repository)
	if err != nil {
		return err
	}
	defer lock.Close()
	rootData, err := os.ReadFile(filepath.Join(keys, "root.json"))
	if err != nil {
		return err
	}
	trusted, err := trustedmetadata.New(rootData)
	if err != nil {
		return err
	}
	if trusted.Root.Signed.IsExpired(time.Now()) || !trusted.Root.Signed.ConsistentSnapshot {
		return errors.New("publisher root expired or incompatible")
	}
	p := publisher{repository: repository, keys: keys, root: trusted.Root}
	targets, err := p.current()
	if err != nil {
		return err
	}
	// Read only committed descriptors. A multi-platform publication also
	// has new descriptors in memory that do not exist on disk until commit.
	previous := map[string]descriptor{}
	for name, info := range targets.Signed.Targets {
		if strings.HasPrefix(name, "releases/") {
			d, err := p.previous(name, info)
			if err != nil {
				return err
			}
			previous[d.Target] = d
		}
	}
	seen := map[string]bool{}
	for i, record := range records {
		r := record.Release
		if i > 0 && !sameFeed(records[0].Release, r) {
			return errors.New("mixed feeds")
		}
		for _, prior := range previous {
			if !sameFeed(prior.Release, r) || prior.Target == r.Target && prior.Build > r.Build {
				return errors.New("mixed feed or decreasing build")
			}
		}
		target := record.Release.Target
		if seen[target] {
			return errors.New("multiple release records for one target")
		}
		seen[target] = true
		if err := p.merge(targets.Signed.Targets, record, minimum); err != nil {
			return err
		}
	}
	if len(records) > 0 && len(p.pending) == 0 {
		return nil
	}
	version := targets.Signed.Version + 1
	// A crash before timestamp publication can leave unreachable versioned
	// objects. Skip those versions without overwriting or pruning anything.
	for ; version > 0; version++ {
		_, err := os.Lstat(p.metadataPath(version, metadata.TARGETS))
		if errors.Is(err, os.ErrNotExist) {
			return p.commit(version, targets, dryRun)
		}
		if err != nil {
			return err
		}
	}
	return errors.New("metadata version exhausted")
}

func (p publisher) metadataPath(version int64, role string) string {
	return filepath.Join(p.repository, "metadata", fmt.Sprintf("%d.%s.json", version, role))
}

// Use the signed timestamp as the sole committed pointer. Unlike a player,
// the publisher must be able to re-sign a chain after online roles expire.
func (p publisher) current() (result *metadata.Metadata[metadata.TargetsType], err error) {
	defer func() {
		if recover() != nil {
			result = nil
			err = errors.New("malformed publisher metadata")
		}
	}()
	stamp, err := metadata.Timestamp().FromFile(filepath.Join(p.repository, "metadata", "timestamp.json"))
	if err != nil {
		return nil, err
	}
	if err := p.root.VerifyDelegate(metadata.TIMESTAMP, stamp); err != nil {
		return nil, err
	}
	version := stamp.Signed.Version
	snapshot := metadata.Snapshot()
	targets := metadata.Targets()
	if err := readRole(p, version, metadata.SNAPSHOT, stamp.Signed.Meta["snapshot.json"], snapshot); err != nil {
		return nil, err
	}
	if err := readRole(p, version, metadata.TARGETS, snapshot.Signed.Meta["targets.json"], targets); err != nil {
		return nil, err
	}
	if version < 1 || snapshot.Signed.Version != version || targets.Signed.Version != version || targets.Signed.Delegations != nil {
		return nil, errors.New("unsupported metadata layout")
	}
	return targets, nil
}

func readRole[T metadata.Roles](p publisher, version int64, role string, ref *metadata.MetaFiles, m *metadata.Metadata[T]) error {
	if ref == nil || ref.Version != version || ref.Length <= 0 || ref.Length > metadataLimit || len(ref.Hashes["sha256"]) != sha256.Size {
		return errors.New("invalid role reference")
	}
	data, err := os.ReadFile(p.metadataPath(version, role))
	if err != nil {
		return err
	}
	if err := ref.VerifyLengthHashes(data); err != nil {
		return err
	}
	if _, err := m.FromBytes(data); err != nil {
		return err
	}
	return p.root.VerifyDelegate(role, m)
}

func targetPath(repository string, info *metadata.TargetFiles) string {
	dir, name := path.Split(info.Path)
	return filepath.Join(repository, "targets", dir, hex.EncodeToString(info.Hashes["sha256"])+"."+name)
}

func (p publisher) previous(name string, info *metadata.TargetFiles) (descriptor, error) {
	var prior descriptor
	if !validTarget(info, descriptorLimit) || !filepath.IsLocal(name) || info.Path != name {
		return prior, errors.New("invalid previous descriptor")
	}
	data, err := os.ReadFile(targetPath(p.repository, info))
	if err != nil {
		return prior, err
	}
	if err := info.VerifyLengthHashes(data); err != nil {
		return prior, err
	}
	if err := json.Unmarshal(data, &prior); err != nil {
		return prior, err
	}
	return prior, prior.validate(name)
}

// The initial archive is distributed separately. Pin its identity alongside
// the update payload to prevent reusing a build with a different bootstrap.
type initialArchive struct {
	Digest string `json:"initial_sha256"`
	Length int64  `json:"initial_size"`
}

func (p *publisher) merge(targets map[string]*metadata.TargetFiles, record model.Record, minimum int) error {
	r := record.Release
	name := descriptorName(r.Target)
	d := descriptor{r, minimum, r.Package(), record.Notes}
	if err := d.validate(name); err != nil {
		return err
	}
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if len(data) > descriptorLimit {
		return errors.New("release descriptor too large")
	}
	if err := validateArtifact(record.Initial, record.InitialSize, record.InitialSHA256, io.Discard); err != nil {
		return fmt.Errorf("initial archive: %w", err)
	}
	if err := validateArtifact(record.Payload, record.Size, record.SHA256, io.Discard); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	tmp, err := os.MkdirTemp("", "gdupdater-publish-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := bundle.Extract(record.Payload, filepath.Join(tmp, "game"), r); err != nil {
		return err
	}
	digest, err := hex.DecodeString(record.SHA256)
	if err != nil {
		return err
	}
	initial := initialArchive{record.InitialSHA256, record.InitialSize}
	custom, err := json.Marshal(initial)
	if err != nil {
		return err
	}
	payload := &metadata.TargetFiles{Path: r.Package(), Length: record.Size, Hashes: metadata.Hashes{"sha256": digest}, Custom: (*json.RawMessage)(&custom)}
	info, err := metadata.TargetFile().FromBytes(name, data, "sha256")
	if err != nil {
		return err
	}
	if existing := targets[r.Package()]; existing != nil {
		var original initialArchive
		if !payload.Equal(*existing) || existing.Custom == nil || json.Unmarshal(*existing.Custom, &original) != nil || original != initial {
			return errors.New("cannot replace immutable release archives")
		}
		if prior := targets[name]; prior != nil && info.Equal(*prior) {
			return nil
		}
	}
	targets[r.Package()] = payload
	targets[name] = info
	p.pending = append(p.pending, object{info: payload, file: record.Payload}, object{info: info, data: data})
	return nil
}

func reference(version int64, data []byte) *metadata.MetaFiles {
	sum := sha256.Sum256(data)
	return &metadata.MetaFiles{Length: int64(len(data)), Hashes: metadata.Hashes{"sha256": sum[:]}, Version: version}
}

func (p publisher) commit(version int64, targets *metadata.Metadata[metadata.TargetsType], dryRun bool) error {
	targets.Signed.Version = version
	targets.Signed.Expires = expiry(30)
	t, err := sign(p, metadata.TARGETS, targets)
	if err != nil {
		return err
	}
	if len(t) > metadataLimit {
		return errors.New("targets exceed client metadata limit")
	}
	snapshot := metadata.Snapshot(expiry(7))
	snapshot.Signed.Version = version
	snapshot.Signed.Meta["targets.json"] = reference(version, t)
	s, err := sign(p, metadata.SNAPSHOT, snapshot)
	if err != nil {
		return err
	}
	stamp := metadata.Timestamp(expiry(1))
	stamp.Signed.Version = version
	stamp.Signed.Meta["snapshot.json"] = reference(version, s)
	ts, err := sign(p, metadata.TIMESTAMP, stamp)
	if err != nil || dryRun {
		return err
	}
	for _, obj := range p.pending {
		if err := obj.store(p.repository); err != nil {
			return err
		}
	}
	if err := writeAtomic(p.metadataPath(version, metadata.TARGETS), t); err != nil {
		return err
	}
	if err := writeAtomic(p.metadataPath(version, metadata.SNAPSHOT), s); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(p.repository, "metadata", "timestamp.json"), ts)
}

type object struct {
	info *metadata.TargetFiles
	file string
	data []byte
}

func (obj object) store(repository string) error {
	dest := targetPath(repository, obj.info)
	hash := hex.EncodeToString(obj.info.Hashes["sha256"])
	if _, err := os.Lstat(dest); err == nil {
		return validateArtifact(dest, obj.info.Length, hash, io.Discard)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return replaceFile(dest, func(w io.Writer) error {
		if obj.file != "" {
			return validateArtifact(obj.file, obj.info.Length, hash, w)
		}
		_, err := w.Write(obj.data)
		return err
	})
}

func validateArtifact(name string, size int64, digest string, w io.Writer) error {
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != size || size <= 0 || size > model.MaxPackage {
		return errors.New("invalid artifact type or size")
	}
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, hash), io.LimitReader(f, size+1))
	if err != nil {
		return err
	}
	if n != size || hex.EncodeToString(hash.Sum(nil)) != digest {
		return errors.New("artifact length or SHA-256 mismatch")
	}
	return nil
}
