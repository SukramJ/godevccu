// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

package ccu_test

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"sukramj.dev/godevccu/internal/ccu"
)

// A save replaces the file, so a write that breaks off leaves the former state.
func TestStateFilesAreReplaced(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "db.json")
	rpc, err := ccu.NewRPCFunctions(ccu.Options{Devices: []string{"HmIP-SWSD"}, Persistence: true, PersistencePath: path})
	if err != nil {
		t.Fatal(err)
	}
	if err := rpc.EnableInitPersistence(); err != nil {
		t.Fatal(err)
	}
	for _, save := range []struct {
		path   string
		save   func() error
		change func()
	}{
		{path, rpc.SaveParamsets, func() { _ = rpc.SetValue("VCU2822385:1", "SMOKE_DETECTOR_COMMAND", 1, true) }},
		{path + ".init.json", rpc.SaveRegistrations, func() { rpc.Init("http://127.0.0.1:1", "a") }},
	} {
		if err := save.save(); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(save.path)
		if err != nil {
			t.Fatal(err)
		}
		former := save.path + ".former"
		if err := os.Link(save.path, former); err != nil {
			t.Skip("no hard links:", err)
		}
		save.change()
		if err := save.save(); err != nil {
			t.Fatal(err)
		}
		if after, _ := os.ReadFile(save.path); string(after) == string(before) {
			t.Errorf("%s: the change was not saved", save.path)
		}
		if kept, _ := os.ReadFile(former); string(kept) != string(before) {
			t.Errorf("%s was written in place", save.path)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

// An interface that cannot come back whole stays stopped, and can be resumed
// once the port is free.
func TestResumeIsWholeOrNot(t *testing.T) {
	rpc, err := ccu.NewRPCFunctions(ccu.Options{Devices: []string{"HmIP-SWSD"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := ccu.NewServer(ccu.ServerConfig{Address: "127.0.0.1:0", RPC: rpc})
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Stop() }()
	if err := srv.StartBINRPC("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	main, bin := srv.LocalAddr().String(), srv.BINRPCLocalAddr().String()
	if err := srv.Suspend(); err != nil {
		t.Fatal(err)
	}
	taken, err := net.Listen("tcp", bin)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Resume(false); err == nil {
		t.Error("resumed without its BIN-RPC port")
	}
	if !srv.Suspended() {
		t.Error("counts as resumed")
	}
	if c, err := net.Dial("tcp", main); err == nil {
		_ = c.Close()
		t.Error("half of the interface serves")
	}
	_ = taken.Close()
	if err := srv.Resume(false); err != nil {
		t.Fatalf("Resume with the port free: %v", err)
	}
	if a := srv.BINRPCLocalAddr(); a == nil || a.String() != bin {
		t.Errorf("BIN-RPC on %v, want %s", a, bin)
	}
}
