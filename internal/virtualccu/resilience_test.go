// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

package virtualccu_test

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"sukramj.dev/godevccu/internal/ccu"
	"sukramj.dev/godevccu/internal/hmconst"
	"sukramj.dev/godevccu/internal/virtualccu"
)

const (
	smokeChannel = "VCU2822385:1"
	smokeCommand = "SMOKE_DETECTOR_COMMAND"
)

// keptConfig is a run with kept files, one interface listener and every port
// chosen by the system.
func keptConfig() virtualccu.Config {
	return virtualccu.Config{
		Mode: hmconst.BackendModeOpenCCU, Host: "127.0.0.1",
		XMLRPCPort: virtualccu.EphemeralPort, JSONRPCPort: virtualccu.EphemeralPort,
		InterfacePorts: map[string]int{"HmIP-RF": virtualccu.EphemeralPort},
		Devices:        []string{"HmIP-SWSD"},
		Persistence:    true, Realism: virtualccu.Realism{PersistInit: true},
	}
}

func started(t *testing.T, cfg virtualccu.Config) *virtualccu.VirtualCCU {
	t.Helper()
	v, err := virtualccu.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = v.Stop() })
	return v
}

func stopped(t *testing.T, v *virtualccu.VirtualCCU) {
	t.Helper()
	if err := v.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func wantCommand(t *testing.T, rpc *ccu.RPCFunctions, want string) {
	t.Helper()
	got, err := rpc.GetValue(smokeChannel, smokeCommand)
	if err != nil || fmt.Sprint(got) != want {
		t.Errorf("value %v, %v; want %s", got, err, want)
	}
}

// Each interface keeps its own values and clients over a restart.
func TestInterfacesKeepTheirStateOverARestart(t *testing.T) {
	t.Chdir(t.TempDir())
	client := httptest.NewServer(http.NotFoundHandler())
	defer client.Close()

	v := started(t, keptConfig())
	rpc := v.InterfaceRPC("HmIP-RF")
	if err := rpc.SetValue(smokeChannel, smokeCommand, 1, true); err != nil {
		t.Fatal(err)
	}
	rpc.Init(client.URL, "client")
	stopped(t, v)

	v = started(t, keptConfig())
	wantCommand(t, v.InterfaceRPC("HmIP-RF"), "1")
	if !v.InterfaceRPC("HmIP-RF").ClientServerInitialized("client") {
		t.Error("the interface forgot its client")
	}
	if v.RPC().ClientServerInitialized("client") {
		t.Error("the shared endpoint took over the interface's client")
	}
}

// The common file of an earlier release gives an interface its first values.
func TestInterfaceTakesValuesOfTheCommonFile(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg := keptConfig()
	cfg.InterfacePorts = nil
	v := started(t, cfg)
	if err := v.RPC().SetValue(smokeChannel, smokeCommand, 1, true); err != nil {
		t.Fatal(err)
	}
	stopped(t, v)

	v = started(t, keptConfig())
	rpc := v.InterfaceRPC("HmIP-RF")
	wantCommand(t, rpc, "1")
	if err := rpc.SetValue(smokeChannel, smokeCommand, 2, true); err != nil {
		t.Fatal(err)
	}
	stopped(t, v)
	// Once it has a file of its own, the common one counts no more.
	wantCommand(t, started(t, keptConfig()).InterfaceRPC("HmIP-RF"), "2")
}

// A state file that cannot be read ends the start and stays as it is.
func TestDamagedStateFileEndsTheStart(t *testing.T) {
	for _, file := range []string{"paramsets_db.json", "paramsets_db.json.init.json"} {
		for _, content := range []string{`{"VCU`, "", "null"} {
			t.Run(fmt.Sprintf("%s=%q", file, content), func(t *testing.T) {
				t.Chdir(t.TempDir())
				if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
				cfg := keptConfig()
				cfg.InterfacePorts = nil
				v, err := virtualccu.New(cfg)
				if err != nil {
					t.Fatal(err)
				}
				if err := v.Start(); err == nil || !strings.Contains(err.Error(), file) {
					t.Errorf("Start: %v, want an error that names %s", err, file)
				}
				_ = v.Stop()
				if got, err := os.ReadFile(file); err != nil || string(got) != content {
					t.Errorf("the file holds %q, %v", got, err)
				}
			})
		}
	}
}

// A failed save is an error of Stop, and the ports are free all the same.
func TestStopReportsAFailedSave(t *testing.T) {
	t.Chdir(t.TempDir())
	v := started(t, keptConfig())
	port := v.Config().XMLRPCPort
	for _, f := range []string{"paramsets_db.json", "paramsets_db-HmIP-RF.json"} {
		_ = os.Remove(f)
		if err := os.MkdirAll(f+"/occupied", 0o700); err != nil {
			t.Fatal(err)
		}
	}
	err := v.Stop()
	for _, f := range []string{"paramsets_db.json", "paramsets_db-HmIP-RF.json"} {
		if err == nil || !strings.Contains(err.Error(), f) {
			t.Errorf("Stop: %v, want it to name %s", err, f)
		}
	}
	listenOn(t, port)
}

func listenOn(t *testing.T, port int) {
	t.Helper()
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Errorf("still taken: %v", err)
		return
	}
	_ = ln.Close()
}

// A start that fails halfway gives every port back.
func TestFailedStartFreesThePorts(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	port := taken.Addr().(*net.TCPAddr).Port
	for name, set := range map[string]func(*virtualccu.Config){
		"XML-RPC":  func(c *virtualccu.Config) { c.XMLRPCPort = port },
		"ReGa":     func(c *virtualccu.Config) { c.RegaScriptPort = port },
		"BIN-RPC":  func(c *virtualccu.Config) { c.BINRPCPort = port },
		"JSON-RPC": func(c *virtualccu.Config) { c.JSONRPCPort = port },
		"interface": func(c *virtualccu.Config) {
			c.InterfacePorts["VirtualDevices"] = port
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := keptConfig()
			cfg.Persistence = false
			cfg.Realism = virtualccu.Realism{}
			cfg.RegaScriptPort = virtualccu.EphemeralPort
			cfg.TLS = virtualccu.TLSConfig{Enabled: true, XMLRPCPort: virtualccu.EphemeralPort, JSONRPCPort: virtualccu.EphemeralPort}
			set(&cfg)
			v, err := virtualccu.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := v.Start(); err == nil {
				t.Fatal("started on a taken port")
			}
			got := v.Config()
			for _, p := range []int{got.InterfacePorts["HmIP-RF"], got.RegaScriptPort, got.XMLRPCPort} {
				if p > 0 && p != port {
					listenOn(t, p)
				}
			}
			if v.RPC() != nil {
				t.Error("RPC() answers for a CCU that did not start")
			}
		})
	}
}

// The stop does not wait for what only the stop itself releases.
func TestStopIsQuick(t *testing.T) {
	quick := func(t *testing.T, v *virtualccu.VirtualCCU) {
		t.Helper()
		begin := time.Now()
		if err := v.Stop(); err != nil {
			t.Errorf("Stop: %v", err)
		}
		if d := time.Since(begin); d > 2*time.Second {
			t.Errorf("Stop took %v", d)
		}
	}
	plain := func() virtualccu.Config {
		cfg := keptConfig()
		cfg.Persistence, cfg.Realism = false, virtualccu.Realism{}
		return cfg
	}
	t.Run("a hook that asks for RPC", func(t *testing.T) {
		cfg := plain()
		entered := make(chan struct{})
		var v *virtualccu.VirtualCCU
		cfg.OnSetValue = func(string, string, any) {
			close(entered)
			time.Sleep(200 * time.Millisecond)
			_ = v.RPC()
		}
		v = started(t, cfg)
		go func() {
			resp, err := http.Post("http://"+v.InterfaceAddr("HmIP-RF").String(), "text/xml", strings.NewReader(
				`<?xml version="1.0"?><methodCall><methodName>setValue</methodName><params><param><value>`+smokeChannel+
					`</value></param><param><value>`+smokeCommand+`</value></param><param><value><i4>1</i4></value></param></params></methodCall>`))
			if err == nil {
				_ = resp.Body.Close()
			}
		}()
		<-entered
		quick(t, v)
	})
	t.Run("a hang over TLS", func(t *testing.T) {
		cfg := plain()
		cfg.InterfacePorts = nil
		cfg.TLS = virtualccu.TLSConfig{Enabled: true, XMLRPCPort: virtualccu.EphemeralPort, JSONRPCPort: virtualccu.EphemeralPort}
		v := started(t, cfg)
		if err := v.InjectFault("*", ccu.FaultRule{Hang: true}); err != nil {
			t.Fatal(err)
		}
		c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // the simulator's own certificate
		go func() {
			resp, err := c.Post("https://"+v.XMLRPCTLSAddr().String(), "text/xml", bytes.NewBufferString(
				`<?xml version="1.0"?><methodCall><methodName>ping</methodName><params></params></methodCall>`))
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		}()
		time.Sleep(300 * time.Millisecond)
		quick(t, v)
	})
}

// The end of the simulated boot reaches the interface listeners too.
func TestReadyReachesTheInterfaces(t *testing.T) {
	cfg := keptConfig()
	cfg.Persistence, cfg.Realism, cfg.StartNotReady = false, virtualccu.Realism{}, true
	v := started(t, cfg)
	status := func() int {
		resp, err := http.Post("http://"+v.InterfaceAddr("HmIP-RF").String(), "text/xml", strings.NewReader(
			`<?xml version="1.0"?><methodCall><methodName>getVersion</methodName><params></params></methodCall>`))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := status(); got != http.StatusServiceUnavailable {
		t.Errorf("status %d while booting", got)
	}
	v.SetReady(true)
	if got := status(); got != http.StatusOK {
		t.Errorf("status %d after the boot", got)
	}
}
