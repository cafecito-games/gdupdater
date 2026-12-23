// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Command gdupdater prepares and publishes direct-download Godot game exports.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/cafecito-games/gdupdater/internal/bundle"
	"github.com/cafecito-games/gdupdater/internal/feed"
	"github.com/cafecito-games/gdupdater/internal/model"
)

const usage = `usage: gdupdater COMMAND [options] [--json]
  version
  init    --repository DIR --keys DIR
  prepare --config FILE --target NAME --channel NAME --build N --version LABEL
          --root FILE --input EXPORT --output NEW_DIR [--dry-run]
  package --input PREPARED --output NEW_DIR [--notes TEXT]
  publish --repository DIR [--keys DIR] --input PACKAGES [--input PACKAGES ...]
          [--minimum-build N] [--dry-run]
  renew   --repository DIR [--keys DIR] [--dry-run]
  verify  --repository DIR_OR_HTTPS_URL --root FILE
For publish and renew, --keys defaults to GDUPDATER_KEYS_DIR when set.`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(stdout, usage)
		return 0
	}
	command := args[0]
	machine := slices.Contains(args, "--json")
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.BoolVar(&machine, "json", machine, "use machine-readable output")
	var opts bundle.Options
	var repo, keys, notes string
	var minimum int
	var inputs []string

	// Register flags only for the command that consumes them. A misspelled
	// or misplaced option must not silently change a release.
	writesRepository := command == "init" || command == "publish" || command == "renew"
	if writesRepository || command == "verify" {
		f.StringVar(&repo, "repository", "", "repository directory or verification URL")
	}
	if writesRepository {
		var defaultKeys string
		if command == "publish" || command == "renew" {
			defaultKeys = os.Getenv("GDUPDATER_KEYS_DIR")
		}
		f.StringVar(&keys, "keys", defaultKeys, "separate key directory")
	}
	if command == "prepare" || command == "verify" {
		f.StringVar(&opts.Root, "root", "", "trusted root")
	}
	if command == "prepare" || command == "package" {
		f.StringVar(&opts.Input, "input", "", "source directory")
		f.StringVar(&opts.Output, "output", "", "new output directory")
	}
	if command == "prepare" || command == "publish" || command == "renew" {
		f.BoolVar(&opts.DryRun, "dry-run", false, "validate without writing")
	}
	switch command {
	case "prepare":
		f.StringVar(&opts.Config, "config", "", "project TOML")
		f.StringVar(&opts.Channel, "channel", "", "release channel")
		f.StringVar(&opts.Target, "target", "", "runtime target")
		f.StringVar(&opts.Version, "version", "", "display version")
		f.IntVar(&opts.Build, "build", 0, "build number")
	case "package":
		f.StringVar(&notes, "notes", "", "plain text release notes")
	case "publish":
		f.Func("input", "package directory", func(dir string) error {
			inputs = append(inputs, dir)
			return nil
		})
		f.IntVar(&minimum, "minimum-build", 0, "minimum playable build")
	}
	fail := func(status int, err error) int {
		if machine {
			code := model.Code(err)
			if status == 2 {
				code = "usage"
			} else if code == "helper_failed" {
				code = command + "_failed"
			}
			json.NewEncoder(stderr).Encode(map[string]string{"command": command, "code": code, "message": err.Error()})
		} else {
			fmt.Fprintln(stderr, "gdupdater:", err)
			if status == 2 {
				fmt.Fprintln(stderr, usage)
			}
		}
		return status
	}
	if err := f.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, usage)
			return 0
		}
		return fail(2, err)
	}
	if f.NArg() != 0 {
		return fail(2, errors.New("unexpected positional argument"))
	}
	var missing string
	f.VisitAll(func(option *flag.Flag) {
		switch option.Name {
		case "json", "notes", "dry-run", "minimum-build":
			return
		case "input":
			if command == "publish" && len(inputs) > 0 && !slices.Contains(inputs, "") {
				return
			}
		}
		if option.Value.String() == "" || (option.Name == "build" && opts.Build == 0) {
			missing = option.Name
		}
	})
	if missing != "" {
		return fail(2, fmt.Errorf("required option --%s", missing))
	}

	result := map[string]any{"command": command}
	var err error
	switch command {
	case "version":
		result["version"], result["host"], result["target"] = model.Version, model.Target, model.Target
		if !machine {
			fmt.Fprintln(stdout, "gdupdater", model.Version, model.Target)
			return 0
		}
	case "init":
		result["repository"] = repo
		err = feed.Init(repo, keys)
	case "prepare":
		result["output"], result["dry_run"] = opts.Output, opts.DryRun
		result["release"], err = bundle.Prepare(opts)
	case "package":
		result["output"] = opts.Output
		result["record"], err = bundle.Package(opts.Input, opts.Output, notes)
	case "publish":
		var records []model.Record
		for _, input := range inputs {
			r, err := bundle.ReadRecord(input)
			if err != nil {
				return fail(1, err)
			}
			if r.Release.Target == model.MacOS && model.Target != model.MacOS {
				result["macos_trust"] = "not_assessed_on_this_host"
			}
			records = append(records, r)
		}
		result["repository"], result["records"] = repo, records
		result["dry_run"], result["minimum_build"] = opts.DryRun, minimum
		err = feed.Publish(repo, keys, records, minimum, opts.DryRun)
	case "verify":
		result["repository"] = repo
		if model.Target != model.MacOS {
			result["macos_trust"] = "not_assessed_on_this_host"
		}
		err = feed.Verify(context.Background(), repo, opts.Root)
	case "renew":
		result["repository"], result["dry_run"] = repo, opts.DryRun
		err = feed.Publish(repo, keys, nil, 0, opts.DryRun)
	default:
		return fail(2, errors.New("unknown command"))
	}
	if err != nil {
		return fail(1, err)
	}
	enc := json.NewEncoder(stdout)
	if !machine {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(result); err != nil {
		return fail(1, err)
	}
	return 0
}
