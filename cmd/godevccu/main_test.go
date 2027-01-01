// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestClearPorts(t *testing.T) {
	file := filepath.Join(t.TempDir(), "ports.json")
	for range 2 { // with the file of an earlier run, then without
		if err := clearPorts(file); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("still there: %v", err)
		}
	}
	if err := writePorts(file, map[string]int{"xml-rpc": 1}); err != nil {
		t.Fatal(err)
	}
	if err := clearPorts(file); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the ports of the earlier run are still there: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(file, "occupied"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := clearPorts(file); err == nil {
		t.Error("a file that cannot be removed is no error")
	}
}
