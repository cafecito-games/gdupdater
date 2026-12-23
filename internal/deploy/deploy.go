// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux || darwin

// Package deploy publishes a signed repository to a static server's local
// document root. It has no signing authority and never removes old objects.
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/cafecito-games/gdupdater/internal/feed"
	"golang.org/x/sys/unix"
)

const timestamp = "metadata/timestamp.json"

// Options configures one repository deployment. Expected must be the SHA-256
// of the deployed timestamp observed before publishing, or "empty" on creation.
// Origin is the HTTPS base URL visible to players, ending in a slash.
type Options struct {
	Repository string
	Webroot    string
	Root       string
	Origin     string
	Expected   string
}

func lock(dir string) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("repository or webroot busy: %w", err)
	}
	return f, nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func current(root *os.Root) (string, error) {
	data, err := readMetadata(root, timestamp)
	if errors.Is(err, os.ErrNotExist) {
		return "empty", nil
	}
	if err != nil {
		return "", err
	}
	return digest(data), nil
}

// Run installs immutable objects, atomically switches the timestamp last,
// then verifies the public HTTPS feed. A verification error after the switch
// requires investigation or a retry, never a timestamp rollback.
func Run(ctx context.Context, o Options) error { return deploy(ctx, o, nil) }

func deploy(ctx context.Context, o Options, afterWrite func(string) error) error {
	u, err := url.Parse(o.Origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" ||
		u.Fragment != "" || !strings.HasSuffix(o.Origin, "/") {
		return errors.New("expected an HTTPS distribution URL ending in /")
	}
	if o.Expected != "empty" {
		sum, err := hex.DecodeString(o.Expected)
		if err != nil || len(sum) != sha256.Size {
			return errors.New("expected the previous timestamp SHA-256 or empty")
		}
	}
	if o.Repository == "" || o.Webroot == "" || o.Root == "" {
		return errors.New("repository, webroot and trusted root required")
	}
	source, err := filepath.EvalSymlinks(o.Repository)
	if err != nil {
		return err
	}
	destination, err := filepath.EvalSymlinks(o.Webroot)
	if err != nil {
		return err
	}
	source, err = filepath.Abs(source)
	if err != nil {
		return err
	}
	destination, err = filepath.Abs(destination)
	if err != nil {
		return err
	}
	if source == "/" || destination == "/" || strings.HasPrefix(source+"/", destination+"/") || strings.HasPrefix(destination+"/", source+"/") {
		return errors.New("use separate repository and webroot directories")
	}
	for _, dir := range []string{source, destination} {
		f, err := lock(dir)
		if err != nil {
			return err
		}
		defer f.Close()
	}
	src, err := os.OpenRoot(source)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenRoot(destination)
	if err != nil {
		return err
	}
	defer dst.Close()
	base, err := current(dst)
	if err != nil {
		return err
	}
	next, err := current(src)
	if err != nil {
		return err
	}
	if base != o.Expected && base != next {
		return errors.New("stale publisher: deployed timestamp changed")
	}
	if err := feed.Verify(ctx, source, o.Root); err != nil {
		return fmt.Errorf("verify proposed release: %w", err)
	}
	plan, err := inspect(src, o.Root, o.Origin)
	if err != nil {
		return err
	}
	if plan.objects[len(plan.objects)-1].hash != next {
		return errors.New("source timestamp changed during verification")
	}
	deployed := map[string]object{}
	if base != "empty" && base != next {
		prior, err := inspect(dst, o.Root, o.Origin)
		if err != nil {
			return fmt.Errorf("deployed state: %w", err)
		}
		if err := plan.advances(prior); err != nil {
			return err
		}
		for _, obj := range prior.objects {
			deployed[obj.name] = obj
		}
	}
	swept := map[string]bool{}
	for _, obj := range plan.objects {
		dir := path.Dir(obj.name)
		if swept[dir] {
			continue
		}
		swept[dir] = true
		if err := sweep(dst, dir); err != nil {
			return fmt.Errorf("remove interrupted writes in %s: %w", dir, err)
		}
	}
	if base != next {
		for _, obj := range plan.objects {
			if err := ctx.Err(); err != nil {
				return err
			}
			if obj.name == timestamp {
				now := time.Now()
				if plan.stamp.Signed.IsExpired(now) || plan.snapshot.Signed.IsExpired(now) ||
					plan.targets.Signed.IsExpired(now) || plan.roots[len(plan.roots)-1].Signed.IsExpired(now) {
					return errors.New("proposed metadata expired during publication")
				}
			}
			written, err := put(ctx, src, dst, obj, base, deployed)
			if err != nil {
				return fmt.Errorf("publish %s: %w", obj.name, err)
			}
			if written && afterWrite != nil {
				if err := afterWrite(obj.name); err != nil {
					return err
				}
			}
		}
	}
	if err := verifyPublic(ctx, o, next); err != nil {
		return fmt.Errorf("timestamp committed but public verification failed: %w", err)
	}
	return nil
}

func verifyPublic(ctx context.Context, o Options, want string) error {
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.Origin+timestamp, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Cache-Control", "no-cache")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, metadataLimit+1))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK || digest(data) != want {
		return errors.New("expected timestamp not visible through distribution URL")
	}
	return feed.Verify(ctx, o.Origin, o.Root)
}
