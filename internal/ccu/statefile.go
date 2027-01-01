// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

package ccu

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// The files kept with [Options.Persistence]: the paramset values and the
// registered clients. A save replaces a file, so one that breaks off (a full
// disk, a kill) leaves the former state. A file that cannot be read is an error
// and is left alone: taken for "nothing kept", it would be overwritten at the
// next stop.

// writeStateFile replaces the file at path with data.
func writeStateFile(path string, data []byte, perm fs.FileMode) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return fmt.Errorf("ccu: write %s: %w", path, err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
			err = fmt.Errorf("ccu: write %s: %w", path, err)
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Chmod(perm); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// readStateFile decodes the JSON file at path into the first of targets it
// fits. It reports false when there is no such file.
func readStateFile(path string, targets ...any) (bool, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path is caller-configured
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("ccu: read %s: %w", path, err)
	}
	var first error
	for _, target := range targets {
		if err := json.Unmarshal(raw, target); err == nil {
			return true, nil
		} else if first == nil {
			first = err
		}
	}
	return false, fmt.Errorf("ccu: %s is damaged; repair or remove it: %w", path, first)
}
