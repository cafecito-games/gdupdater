// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Command release plans a stable version from git tags or stamps that
// version into a disposable source tree at the current working directory.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 2 {
		switch args[0] {
		case "next":
			return next(args[1], in, out)
		case "stamp":
			return stamp(args[1])
		}
	}
	return errors.New("usage: release next patch|minor|major or release stamp MAJOR.MINOR.PATCH")
}

type version [3]uint64

func parse(text string) (version, error) {
	var v version
	parts := strings.Split(text, ".")
	if len(parts) != len(v) {
		return v, fmt.Errorf("expected MAJOR.MINOR.PATCH, got %q", text)
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil || strconv.FormatUint(n, 10) != part {
			return v, fmt.Errorf("invalid version %q", text)
		}
		v[i] = n
	}
	return v, nil
}

func next(part string, in io.Reader, out io.Writer) error {
	index := slices.Index([]string{"major", "minor", "patch"}, part)
	if index < 0 {
		return fmt.Errorf("invalid version bump %q", part)
	}
	var latest version
	tags := bufio.NewScanner(in)
	for tags.Scan() {
		text, ok := strings.CutPrefix(tags.Text(), "v")
		if !ok || text == "" || strings.Trim(text, "0123456789.") != "" {
			continue
		}
		v, err := parse(text)
		if err != nil {
			return fmt.Errorf("malformed numeric tag %q: %w", tags.Text(), err)
		}
		if slices.Compare(v[:], latest[:]) > 0 {
			latest = v
		}
	}
	if err := tags.Err(); err != nil {
		return err
	}
	if latest[index] == math.MaxUint64 {
		return fmt.Errorf("%s version overflow", part)
	}
	latest[index]++
	clear(latest[index+1:])
	_, err := fmt.Fprintf(out, "%d.%d.%d\n", latest[0], latest[1], latest[2])
	return err
}

// Validate all four originals before changing any file. Only the literal
// itself changes, preserving surrounding whitespace and line endings.
func stamp(target string) error {
	if _, err := parse(target); err != nil {
		return err
	}
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer root.Close()
	files := []struct{ name, key string }{
		{"internal/model/model.go", `(?:(?:const|var)[ \t]+)?Version`},
		{"addons/gdupdater/game_updater.gd", `const[ \t]+_VERSION[ \t]*:[ \t]*String`},
		{"addons/gdupdater/plugin.cfg", "version"},
		{"packaging/gpm-package.toml", "version"},
	}
	var original string
	for _, file := range files {
		data, err := root.ReadFile(file.name)
		if err != nil {
			return err
		}
		re := regexp.MustCompile(`(?m)^[ \t]*` + file.key + `[ \t]*=[ \t]*([^\r\n]*)`)
		matches := re.FindAllSubmatchIndex(data, 2)
		if len(matches) != 1 {
			return fmt.Errorf("%s: expected exactly one version declaration", file.name)
		}
		start, end := matches[0][2], matches[0][3]
		literal := strings.TrimRight(string(data[start:end]), " \t")
		old, err := strconv.Unquote(literal)
		if err != nil || strconv.Quote(old) != literal {
			return fmt.Errorf("%s: invalid version literal", file.name)
		}
		if _, err := parse(strings.TrimSuffix(old, "-dev")); err != nil {
			return fmt.Errorf("%s: %w", file.name, err)
		}
		if original != "" && original != old {
			return fmt.Errorf("%s: version %q disagrees with %q", file.name, old, original)
		}
		original = old
		tmp := file.name + ".stamp"
		f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
		defer root.Remove(tmp)
		_, err = fmt.Fprintf(f, "%s%q%s", data[:start], target, data[start+len(literal):])
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	for _, file := range files {
		if err := root.Rename(file.name+".stamp", file.name); err != nil {
			return err
		}
	}
	return nil
}
