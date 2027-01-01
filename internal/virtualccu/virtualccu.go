// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

// Package virtualccu wires the XML-RPC server, JSON-RPC server, ReGa
// engine and state manager into a single orchestrator. It is the Go
// equivalent of pydevccu/server.VirtualCCU.
package virtualccu

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"

	"sukramj.dev/godevccu/internal/ccu"
	"sukramj.dev/godevccu/internal/devicelogic"
	"sukramj.dev/godevccu/internal/hmconst"
	"sukramj.dev/godevccu/internal/jsonrpc"
	"sukramj.dev/godevccu/internal/rega"
	"sukramj.dev/godevccu/internal/session"
	"sukramj.dev/godevccu/internal/ssdp"
	"sukramj.dev/godevccu/internal/state"
)

// EphemeralPort instructs [New] / [Start] to bind the corresponding
// listener on an OS-assigned port. The resolved port can be read back
// after [VirtualCCU.Start] via [VirtualCCU.XMLRPCAddr] / [VirtualCCU.JSONRPCAddr]
// or via [VirtualCCU.Config], and is written back into the underlying
// configuration so downstream consumers (e.g. JSON-RPC's
// `Interface.listInterfaces`) report the real port, not the sentinel.
//
// We use a negative sentinel rather than the canonical zero of
// [net.Listen] so that a freshly zero-valued [Config] continues to fall
// back to the canonical HomeMatic ports — that matches the historical
// behaviour and is friendlier to callers who construct Config{} without
// going through [Defaults].
const EphemeralPort = -1

// Config configures [New].
//
// Port fields support three values:
//   - 0  → fall back to the canonical default ([Defaults]).
//   - >0 → bind that exact TCP port.
//   - <0 (use [EphemeralPort]) → bind an OS-assigned port; the
//     resolved port is observable after [VirtualCCU.Start].
type Config struct {
	Mode        hmconst.BackendMode
	Host        string
	XMLRPCPort  int
	JSONRPCPort int
	// BINRPCPort enables the BIN-RPC (`xmlrpc_bin://`) listener, the
	// transport CUxD speaks exclusively. 0 leaves it disabled — pydevccu
	// has no CUxD, so a run only gets one when it asks. Accepts
	// [EphemeralPort]; the resolved port is written back into [Config].
	BINRPCPort    int
	Username      string
	Password      string
	AuthEnabled   bool
	Devices       []string
	Persistence   bool
	Serial        string
	SetupDefaults bool
	EnableLogic   bool
	LogicConfig   devicelogic.Config
	Logger        *slog.Logger
	// StartNotReady boots the CCU in its "still warming up" state: the
	// JSON-RPC web API answers 503 and /ise/checkrega.cgi reports "not ready"
	// until [VirtualCCU.SetReady](true) is called. Models an add-on co-started
	// with a (re)booting CCU. Defaults to false (immediately ready).
	StartNotReady bool
	// DisableValueChange leaves out the ValueChange.* JSON-RPC methods
	// (long polling of system variable values), so system.listMethods
	// does not list them and a call answers like any unknown method —
	// a CCU whose firmware predates them. The zero value serves them.
	DisableValueChange bool
	// Realism opts into the behaviours where a real CCU differs from
	// pydevccu. The zero value keeps the established pydevccu-shaped
	// behaviour; see [Realism] and [RealismCCU].
	Realism Realism
	// InterfacePorts models the CCU's separate interface processes:
	// each key ("BidCos-RF", "HmIP-RF", "BidCos-Wired",
	// "VirtualDevices") gets its own listener, its own callback
	// registry and only the devices belonging to that protocol family.
	// Accepts [EphemeralPort]; resolved ports are written back. A nil
	// map keeps the single-endpoint behaviour, where XMLRPCPort serves
	// every device.
	InterfacePorts map[string]int
	// RegaScriptPort serves HomeMatic Script under /tclrega.exe, the
	// endpoint a CCU answers scripts on (8181) and the only way
	// ccu-jack attaches to a central. 0 leaves it disabled; accepts
	// [EphemeralPort], and the resolved port is written back.
	//
	// Scripts run through the interpreter in internal/regavm rather
	// than the pattern matcher, so a script the matcher has never seen
	// still produces real output.
	RegaScriptPort int
	// TLS enables the HTTPS twins of the API ports (the CCU exposes
	// 42001/42010/49292/42000 alongside the plaintext ports, and 443
	// alongside 80). The zero value leaves TLS off.
	TLS TLSConfig
	// OnSetValue is forwarded to [ccu.Options.OnSetValue]. The hook
	// is invoked synchronously after every successful PutParamset
	// write. Tests use it to model CCU-side echo events for ACTION
	// DPs (e.g. AUTO_MODE→CONTROL_MODE on RF thermostats) by
	// re-entering through FireEvent. Nil disables the hook.
	OnSetValue func(address, valueKey string, value any)
}

// Defaults returns a Config with the canonical HomeMatic ports
// (RF = 2001 for XML-RPC, 80 for the CCU/OpenCCU web API).
func Defaults() Config {
	return Config{
		Mode:        hmconst.BackendModeOpenCCU,
		Host:        hmconst.IPLocalhostV4,
		XMLRPCPort:  hmconst.PortRF,
		JSONRPCPort: 80,
		Username:    "Admin",
		Password:    "",
		AuthEnabled: true,
		Serial:      "GODEVCCU0001",
	}
}

// VirtualCCU bundles the simulator services.
type VirtualCCU struct {
	cfg    Config
	logger *slog.Logger

	state   *state.Manager
	session *session.Manager

	xmlrpc  *ccu.Server
	jsonrpc *jsonrpc.Server
	rega    *rega.Engine

	// interfaces holds the per-protocol listeners when
	// [Config.InterfacePorts] is set; empty otherwise.
	interfaces []*interfaceInstance

	// ssdp announces the simulator on the network when discovery is
	// enabled.
	ssdp *ssdp.Responder

	// regaScript serves the HomeMatic Script endpoint when
	// [Config.RegaScriptPort] is set.
	regaScript *regaServer

	// tlsCert and tlsKey are the resolved certificate material shared
	// by every TLS listener.
	tlsCert []byte
	tlsKey  []byte

	mu      sync.Mutex
	running bool
}

// New constructs a VirtualCCU according to cfg. Defaults from
// [Defaults] are merged in for unset fields.
func New(cfg Config) (*VirtualCCU, error) {
	def := Defaults()
	if cfg.Host == "" {
		cfg.Host = def.Host
	}
	switch {
	case cfg.XMLRPCPort == 0:
		cfg.XMLRPCPort = def.XMLRPCPort
	case cfg.XMLRPCPort < 0:
		cfg.XMLRPCPort = 0 // ephemeral: let the OS pick at bind time
	}
	switch {
	case cfg.JSONRPCPort == 0:
		cfg.JSONRPCPort = def.JSONRPCPort
	case cfg.JSONRPCPort < 0:
		cfg.JSONRPCPort = 0
	}
	if cfg.Username == "" {
		cfg.Username = def.Username
	}
	if cfg.Mode == 0 {
		cfg.Mode = def.Mode
	}
	if cfg.Serial == "" {
		cfg.Serial = def.Serial
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	stateMgr := state.New(cfg.Mode, cfg.Serial)
	if cfg.SetupDefaults {
		state.SetupDefaults(stateMgr)
	}
	sessionMgr := session.New(cfg.Username, cfg.Password, 0, cfg.AuthEnabled)

	return &VirtualCCU{
		cfg:     cfg,
		logger:  logger,
		state:   stateMgr,
		session: sessionMgr,
	}, nil
}

// State returns the underlying state manager (handy for fixtures).
func (v *VirtualCCU) State() *state.Manager { return v.state }

// Session returns the session manager.
func (v *VirtualCCU) Session() *session.Manager { return v.session }

// RPC returns the XML-RPC RPCFunctions facade. Only valid after Start.
func (v *VirtualCCU) RPC() *ccu.RPCFunctions {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.xmlrpc == nil {
		return nil
	}
	return v.xmlrpc.RPC()
}

// SimulateDeviceEvent emulates an unsolicited device-originated value
// change (e.g. a sensor reporting a new reading) and delivers it to
// every registered subscriber, exactly as
// [ccu.RPCFunctions.SimulateDeviceEvent] does. Only valid after Start.
func (v *VirtualCCU) SimulateDeviceEvent(address, valueKey string, value any) error {
	rpc := v.RPC()
	if rpc == nil {
		return errors.New("virtualccu: not running")
	}
	return rpc.SimulateDeviceEvent(address, valueKey, value)
}

// XMLRPCAddr returns the local XML-RPC address (only after Start).
func (v *VirtualCCU) XMLRPCAddr() net.Addr {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.xmlrpc == nil {
		return nil
	}
	return v.xmlrpc.LocalAddr()
}

// BINRPCAddr returns the local BIN-RPC address, or nil when the run did
// not enable the CUxD transport (only meaningful after Start).
func (v *VirtualCCU) BINRPCAddr() net.Addr {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.xmlrpc == nil {
		return nil
	}
	return v.xmlrpc.BINRPCLocalAddr()
}

// JSONRPCAddr returns the local JSON-RPC address (only after Start).
func (v *VirtualCCU) JSONRPCAddr() net.Addr {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.jsonrpc == nil {
		return nil
	}
	return v.jsonrpc.LocalAddr()
}

// Mode returns the configured backend mode.
func (v *VirtualCCU) Mode() hmconst.BackendMode { return v.cfg.Mode }

// Config returns a copy of the resolved configuration. After [Start]
// the XMLRPCPort / JSONRPCPort fields reflect the real bound port,
// even if the caller passed [EphemeralPort].
func (v *VirtualCCU) Config() Config {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cfg
}

// IsRunning reports whether Start was called and Stop hasn't been
// invoked yet.
func (v *VirtualCCU) IsRunning() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.running
}

// Start launches the XML-RPC server (always) and the JSON-RPC server
// (in CCU/OpenCCU mode).
//
// A start that fails gives every port back.
func (v *VirtualCCU) Start() error {
	v.mu.Lock()
	if v.running {
		v.mu.Unlock()
		return errors.New("virtualccu: already running")
	}
	err := v.startLocked()
	var stop []func() error
	if err != nil {
		stop = v.takeServersLocked()
	}
	v.mu.Unlock()
	_ = stopAll(stop)
	return err
}

func (v *VirtualCCU) startLocked() error {
	version := ""
	if v.cfg.Mode != hmconst.BackendModeHomegear {
		version = hmconst.CCUFirmwareVersion
	}
	if v.cfg.TLS.Enabled {
		cert, key, err := v.cfg.TLS.resolve()
		if err != nil {
			return err
		}
		v.tlsCert, v.tlsKey = cert, key
	}

	// With separate interface listeners configured, each protocol
	// family gets its own instance and the shared endpoint below only
	// backs the JSON-RPC handlers.
	if len(v.cfg.InterfacePorts) > 0 {
		var err error
		if v.interfaces, err = v.startInterfaces(version); err != nil {
			return err
		}
	}

	rpcFns, err := ccu.NewRPCFunctions(ccu.Options{
		Devices:       v.cfg.Devices,
		Persistence:   v.cfg.Persistence,
		Version:       version,
		Logger:        v.logger,
		OnSetValue:    v.cfg.OnSetValue,
		NormalizeData: v.cfg.Realism.NormalizeData,
	})
	if err != nil {
		return err
	}
	if err := v.applyRealism(rpcFns); err != nil {
		return err
	}
	v.xmlrpc = ccu.NewServer(ccu.ServerConfig{
		Address:     net.JoinHostPort(v.cfg.Host, strconv.Itoa(v.cfg.XMLRPCPort)),
		Logger:      v.logger,
		RPC:         rpcFns,
		EnableLogic: v.cfg.EnableLogic,
		LogicConfig: v.cfg.LogicConfig,
	})
	// A booting CCU refuses every remote API port, not just the web
	// API, so the XML-RPC surface shares the readiness gate.
	v.xmlrpc.SetReady(!v.cfg.StartNotReady)
	v.applyServerRealism(v.xmlrpc)
	if err := v.xmlrpc.Start(); err != nil {
		return fmt.Errorf("virtualccu: xml-rpc start: %w", err)
	}
	// When the caller asked for an ephemeral port (cfg.XMLRPCPort == 0
	// at this point), the listener now knows the real number — write it
	// back so listInterfaces and the JSON-RPC handler advertise the
	// actual XML-RPC endpoint, not 0.
	if addr, ok := v.xmlrpc.LocalAddr().(*net.TCPAddr); ok && addr != nil {
		v.cfg.XMLRPCPort = addr.Port
	}
	if v.cfg.TLS.Enabled && len(v.interfaces) == 0 {
		addr := net.JoinHostPort(v.cfg.Host, strconv.Itoa(tlsBindPort(v.cfg.TLS, v.cfg.XMLRPCPort)))
		if err := v.xmlrpc.StartTLS(addr, v.tlsCert, v.tlsKey); err != nil {
			return err
		}
	}

	if err := v.startRegaScript(); err != nil {
		return err
	}

	// BIN-RPC is opt-in: only a run that configured a port gets the CUxD
	// transport. EphemeralPort (<0) becomes 0 so the OS assigns one, and
	// the resolved number is written back like XMLRPCPort's.
	if v.cfg.BINRPCPort != 0 {
		bindPort := max(v.cfg.BINRPCPort, 0)
		if err := v.xmlrpc.StartBINRPC(net.JoinHostPort(v.cfg.Host, strconv.Itoa(bindPort))); err != nil {
			return fmt.Errorf("virtualccu: bin-rpc start: %w", err)
		}
		if addr, ok := v.xmlrpc.BINRPCLocalAddr().(*net.TCPAddr); ok && addr != nil {
			v.cfg.BINRPCPort = addr.Port
		}
	}

	v.rega = rega.New(v.state, rpcFns)

	if v.cfg.Mode != hmconst.BackendModeHomegear {
		handlers := jsonrpc.NewHandlers(v.state, v.session, rpcFns, v.rega, v.cfg.XMLRPCPort)
		handlers.RealisticSchema = v.cfg.Realism.JSONSchema
		handlers.RegaIDs = v.cfg.Realism.RegaIDs
		handlers.DisableValueChange = v.cfg.DisableValueChange
		if v.cfg.Realism.RegaIDs {
			// Assign the ids up front, in catalogue order. They were
			// assigned lazily, on the first call that reported one, so a
			// room's channel ids stayed empty until something happened to
			// have asked for those channels by another route first —
			// which made every room and function assignment resolve to
			// nothing on a fresh client, the exact failure the ids exist
			// to prevent.
			v.state.RegisterAddresses(deviceAddresses(rpcFns))
		}
		handlers.Interfaces = v.interfaceInventory()
		v.jsonrpc = jsonrpc.NewServer(jsonrpc.Config{
			Address:  net.JoinHostPort(v.cfg.Host, strconv.Itoa(v.cfg.JSONRPCPort)),
			Handlers: handlers,
			Logger:   v.logger,
		})
		v.jsonrpc.SetReady(!v.cfg.StartNotReady)
		v.jsonrpc.SetCCUErrorModel(v.cfg.Realism.ErrorModel)
		v.jsonrpc.SetExtraRoutes(jsonrpc.ExtraRoutes{
			BackupAPI: v.cfg.Realism.BackupAPI,
			UPnP:      v.cfg.Realism.Discovery,
		})
		if v.cfg.Realism.BackupAPI {
			v.state.SetBackupCompletionDelay(backupCompletionDelay)
		}
		if err := v.jsonrpc.Start(); err != nil {
			return fmt.Errorf("virtualccu: json-rpc start: %w", err)
		}
		if addr, ok := v.jsonrpc.LocalAddr().(*net.TCPAddr); ok && addr != nil {
			v.cfg.JSONRPCPort = addr.Port
		}
		if v.cfg.TLS.Enabled {
			tlsAddr := net.JoinHostPort(v.cfg.Host, strconv.Itoa(bindablePort(v.cfg.TLS.jsonRPCPort())))
			if err := v.jsonrpc.StartTLS(tlsAddr, v.tlsCert, v.tlsKey); err != nil {
				return err
			}
			if v.cfg.TLS.Redirect {
				port := v.cfg.TLS.jsonRPCPort()
				if addr, ok := v.jsonrpc.TLSLocalAddr().(*net.TCPAddr); ok && addr != nil {
					port = addr.Port
				}
				v.jsonrpc.SetHTTPSRedirect(port)
			}
		}
		if v.cfg.Realism.Discovery {
			if err := v.startDiscovery(); err != nil {
				v.logger.Warn("virtualccu: discovery disabled", "err", err)
			}
		}
	}
	v.running = true
	return nil
}

// SetReady toggles the simulated CCU boot state. Pass false to make the
// remote APIs answer 503 and /ise/checkrega.cgi report "not ready"
// (modelling a CCU still warming up); pass true once it has "finished
// booting". This covers the XML-RPC surface as well as the JSON-RPC web
// API — a real CCU refuses both while booting. Safe for concurrent use;
// may be called while the CCU is running.
func (v *VirtualCCU) SetReady(ready bool) {
	v.mu.Lock()
	jsonSrv := v.jsonrpc
	xmlSrvs := []*ccu.Server{v.xmlrpc}
	for _, instance := range v.interfaces {
		xmlSrvs = append(xmlSrvs, instance.server)
	}
	v.mu.Unlock()
	if jsonSrv != nil {
		jsonSrv.SetReady(ready)
	}
	for _, srv := range xmlSrvs {
		if srv != nil {
			srv.SetReady(ready)
		}
	}
}

// Ready reports the current simulated boot state. Returns true in Homegear
// mode (no JSON-RPC readiness gate) and before Start.
func (v *VirtualCCU) Ready() bool {
	v.mu.Lock()
	srv := v.jsonrpc
	v.mu.Unlock()
	return srv == nil || srv.Ready()
}

// Stop shuts every server down. The calls in work get 5 s in all. What
// [Config.Persistence] keeps is saved; a failed save is an error that names the
// file.
func (v *VirtualCCU) Stop() error {
	v.mu.Lock()
	if !v.running {
		v.mu.Unlock()
		return nil
	}
	v.running = false
	stop := v.takeServersLocked()
	v.mu.Unlock()
	return stopAll(stop)
}

// takeServersLocked forgets every server and returns how to stop it. They are
// stopped without the lock: a call in work can need it (an OnSetValue hook that
// asks for RPC).
func (v *VirtualCCU) takeServersLocked() []func() error {
	var stop []func() error
	if v.ssdp != nil {
		stop = append(stop, v.ssdp.Stop)
	}
	if v.regaScript != nil {
		stop = append(stop, v.regaScript.stop)
	}
	if v.jsonrpc != nil {
		stop = append(stop, v.jsonrpc.Stop)
	}
	if v.xmlrpc != nil {
		stop = append(stop, v.xmlrpc.Stop)
	}
	for _, instance := range v.interfaces {
		stop = append(stop, instance.server.Stop)
	}
	v.ssdp, v.regaScript, v.jsonrpc, v.xmlrpc, v.interfaces = nil, nil, nil, nil, nil
	return stop
}

// stopAll runs every function at once and joins their errors.
func stopAll(stop []func() error) error {
	errs := make([]error, len(stop))
	var wg sync.WaitGroup
	for i, f := range stop {
		wg.Go(func() { errs[i] = f() })
	}
	wg.Wait()
	return errors.Join(errs...)
}

// InterfaceAddr returns the bound address of a per-protocol listener,
// or nil when that interface was not configured. Only meaningful after
// Start.
func (v *VirtualCCU) InterfaceAddr(name string) net.Addr {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, instance := range v.interfaces {
		if instance.name == name {
			return instance.server.LocalAddr()
		}
	}
	return nil
}

// InterfaceRPC returns the RPC facade of a per-protocol listener, or
// nil. Fixtures use it to drive one interface in isolation.
func (v *VirtualCCU) InterfaceRPC(name string) *ccu.RPCFunctions {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, instance := range v.interfaces {
		if instance.name == name {
			return instance.rpc
		}
	}
	return nil
}

// TLSAddr returns the bound HTTPS address of the web API, or nil when
// TLS is off.
func (v *VirtualCCU) TLSAddr() net.Addr {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.jsonrpc == nil {
		return nil
	}
	return v.jsonrpc.TLSLocalAddr()
}

// XMLRPCTLSAddr returns the bound HTTPS address of the XML-RPC surface,
// or nil when TLS is off.
func (v *VirtualCCU) XMLRPCTLSAddr() net.Addr {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.xmlrpc == nil {
		return nil
	}
	return v.xmlrpc.TLSLocalAddr()
}

// DiscoveryAddr returns the SSDP responder's bound address, or nil when
// discovery is off.
func (v *VirtualCCU) DiscoveryAddr() net.Addr {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ssdp == nil {
		return nil
	}
	return v.ssdp.LocalAddr()
}

// deviceAddresses lists every device and channel address the simulator
// has loaded, parents before their children, so ids follow the
// catalogue rather than map iteration.
func deviceAddresses(rpcFns *ccu.RPCFunctions) []string {
	if rpcFns == nil {
		return nil
	}
	descs := rpcFns.ListDevices()
	out := make([]string, 0, len(descs))
	for _, d := range descs {
		if addr, _ := d["ADDRESS"].(string); addr != "" {
			out = append(out, addr)
		}
	}
	return out
}
