// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

package ccu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/value"
	"sukramj.dev/go-hmrpc/xmlrpc"
	"sukramj.dev/godevccu/internal/devicelogic"
)

// Server is the threaded XML-RPC server wrapping [RPCFunctions]. It is
// the Go equivalent of pydevccu/ccu.py:ServerThread.
type Server struct {
	logger *slog.Logger
	addr   string

	rpc      *RPCFunctions
	mux      *hmrpc.Mux
	handler  http.Handler
	httpSrv  *http.Server
	listener net.Listener

	binrpc binrpcState
	tls    tlsState

	// authenticator guards the XML-RPC surface with HTTP basic auth
	// when set; see basicauth.go.
	authenticator Authenticator

	// faultCodes reports the HomeMatic fault catalogue instead of the
	// generic -1; see faults.go.
	faultCodes bool

	// faults holds the injected misbehaviour; see faultinject.go.
	faults faultInjector

	// suspended is true while the interface process is stopped and
	// resumeAddr the address it rebinds; see restart.go.
	suspended  bool
	resumeAddr string
	// served is closed once the plaintext listener's Serve returned —
	// on Windows the port is only free after that; see restart.go.
	served chan struct{}

	// ready models the CCU boot state. A booting CCU refuses every
	// remote API port with 503 — not just the web API — so a client
	// that probes XML-RPC during startup sees the same "still coming
	// up" answer it would get from real hardware.
	ready atomic.Bool

	mu          sync.Mutex
	logics      []devicelogic.Device
	running     bool
	logicCfg    devicelogic.Config
	enableLogic bool
}

// ServerConfig configures [NewServer].
type ServerConfig struct {
	Address     string
	Logger      *slog.Logger
	RPC         *RPCFunctions
	EnableLogic bool
	LogicConfig devicelogic.Config
}

// NewServer wires the given RPCFunctions into an XML-RPC HTTP listener.
func NewServer(cfg ServerConfig) *Server {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	mux := hmrpc.NewMux()

	s := &Server{
		logger:      logger,
		addr:        cfg.Address,
		rpc:         cfg.RPC,
		mux:         mux,
		enableLogic: cfg.EnableLogic,
		logicCfg:    cfg.LogicConfig,
	}
	s.ready.Store(true)
	// A string a client stored in UTF-8 (a name, metadata) is answered as
	// character references rather than refused with HTTP 500.
	s.handler = xmlrpc.NewServer(s.rpcHandler(), xmlrpc.WithLogger(logger), xmlrpc.WithResponseCharacterReferences())
	s.registerMethods()
	return s
}

// SetReady toggles the boot state. While false every request to the
// XML-RPC surface is answered with 503; see [Server.ready].
func (s *Server) SetReady(ready bool) { s.ready.Store(ready) }

// Ready reports the boot state.
func (s *Server) Ready() bool { return s.ready.Load() }

// readyGate answers 503 while the simulated CCU is still booting and
// otherwise passes the request through to the XML-RPC handler.
func (s *Server) readyGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.ready.Load() {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "CCU not ready yet")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Addr returns the configured listen address.
func (s *Server) Addr() string { return s.addr }

// RPC returns the underlying RPCFunctions.
func (s *Server) RPC() *RPCFunctions { return s.rpc }

// LocalAddr returns the listener address (only valid after Start, and
// nil while the interface is stopped).
func (s *Server) LocalAddr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener == nil {
		return nil
	}
	return s.listener.Addr()
}

// Start begins serving on the configured address.
func (s *Server) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return errors.New("ccu: server already running")
	}
	if err := s.listenLocked(s.addr); err != nil {
		return err
	}
	s.rpc.SetActive(true)
	s.running = true
	if s.enableLogic {
		s.startLogic()
	}
	return nil
}

// stopLimit bounds the wait for the calls in work when a server stops.
const stopLimit = 5 * time.Second

// Stop tears the server down, its TLS and BIN-RPC listeners included, and saves
// what [Options.Persistence] keeps. A failed save is an error. It is safe to
// call multiple times.
func (s *Server) Stop() error {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return nil
	}
	s.running = false
	s.suspended = false
	for _, d := range s.logics {
		go d.Stop()
	}
	s.logics = nil
	s.rpc.SetActive(false)
	srv := s.httpSrv
	s.httpSrv = nil
	s.listener = nil
	s.mu.Unlock()

	s.rpc.stopTimers()
	// Saved before the wait, which can take longer than a caller that ends the
	// process allows, and again after it, for the calls answered meanwhile.
	_ = s.rpc.save()

	ctx, cancel := context.WithTimeout(context.Background(), stopLimit)
	defer cancel()
	errs := make([]error, 3)
	var wg sync.WaitGroup
	wg.Go(func() { errs[0] = shutdown(ctx, srv) })
	wg.Go(func() { errs[1] = s.stopTLS(ctx) })
	wg.Go(func() { errs[2] = s.stopBINRPC(ctx) })
	s.releaseHeldCalls()
	wg.Wait()
	s.rpc.stopDispatchers()
	return errors.Join(append(errs, s.rpc.save())...)
}

// shutdown closes srv: gracefully until ctx ends, then with the connections
// still open.
func shutdown(ctx context.Context, srv *http.Server) error {
	if srv == nil {
		return nil
	}
	err := srv.Shutdown(ctx)
	if err != nil {
		_ = srv.Close()
	}
	return err
}

// listenLocked binds addr and serves the XML-RPC surface on it. The
// caller holds the lock.
func (s *Server) listenLocked(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("ccu: listen: %w", err)
	}
	s.listener = ln
	srv := &http.Server{
		Handler:           s.readyGate(s.basicAuthGate(s.handler)),
		ReadHeaderTimeout: 30 * time.Second,
	}
	s.httpSrv = srv
	served := make(chan struct{})
	s.served = served
	go func() {
		defer close(served)
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger.Error("ccu: serve failed", "err", err)
		}
	}()
	return nil
}

func (s *Server) startLogic() {
	cfg := s.logicCfg
	if cfg.Interval == 0 && cfg.StartupDelay == 0 {
		cfg = devicelogic.DefaultConfig()
	}
	for typeName := range s.rpc.SupportedDevices() {
		ctor, ok := devicelogic.Registry[typeName]
		if !ok {
			continue
		}
		dev := ctor(s.rpc, cfg.StartupDelay, cfg.Interval)
		s.logics = append(s.logics, dev)
	}
}

// registerMethods wires every public XML-RPC method to the mux.
func (s *Server) registerMethods() {
	rpc := s.rpc
	mux := s.mux

	mux.Handle("listDevices", func(_ context.Context, _ []value.Value) (value.Value, error) {
		return toValue(any(toAnySlice(rpc.ListDevices()))), nil
	})

	mux.Handle("ping", func(_ context.Context, params []value.Value) (value.Value, error) {
		caller := ""
		if len(params) > 0 {
			caller, _ = value.AsString(params[0])
		}
		return value.Bool(rpc.Ping(caller)), nil
	})

	mux.Handle("getVersion", func(_ context.Context, _ []value.Value) (value.Value, error) {
		return value.String(rpc.GetVersion()), nil
	})

	mux.Handle("getServiceMessages", func(_ context.Context, _ []value.Value) (value.Value, error) {
		answer, err := rpc.ServiceMessagesAnswer()
		if err != nil {
			return nil, s.faultFromErr(err)
		}
		return toValue(answer), nil
	})

	mux.Handle("listBidcosInterfaces", func(_ context.Context, _ []value.Value) (value.Value, error) {
		return toValue(any(toAnySlice(rpc.ListBidcosInterfaces()))), nil
	})

	mux.Handle("getAllSystemVariables", func(_ context.Context, _ []value.Value) (value.Value, error) {
		return toValue(any(rpc.GetAllSystemVariables())), nil
	})

	mux.Handle("getSystemVariable", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 1 {
			return nil, fmt.Errorf("getSystemVariable: name required")
		}
		name, _ := value.AsString(params[0])
		return value.String(rpc.GetSystemVariable(name)), nil
	})

	mux.Handle("setSystemVariable", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 2 {
			return nil, fmt.Errorf("setSystemVariable: name and value required")
		}
		name, _ := value.AsString(params[0])
		rpc.SetSystemVariable(name, value.Go(params[1]))
		return value.Nil{}, nil
	})

	mux.Handle("deleteSystemVariable", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 1 {
			return nil, fmt.Errorf("deleteSystemVariable: name required")
		}
		name, _ := value.AsString(params[0])
		rpc.DeleteSystemVariable(name)
		return value.Nil{}, nil
	})

	mux.Handle("getDeviceDescription", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 1 {
			return nil, fmt.Errorf("getDeviceDescription: address required")
		}
		address, _ := value.AsString(params[0])
		d, err := rpc.GetDeviceDescription(address)
		if err != nil {
			return nil, s.faultFromErr(err)
		}
		return toValue(any(d)), nil
	})

	mux.Handle("getParamsetDescription", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 2 {
			return nil, fmt.Errorf("getParamsetDescription: address and paramset required")
		}
		address, _ := value.AsString(params[0])
		paramsetType, _ := value.AsString(params[1])
		d, err := rpc.GetParamsetDescription(address, paramsetType)
		if err != nil {
			return nil, s.faultFromErr(err)
		}
		return toValue(any(d)), nil
	})

	mux.Handle("getParamset", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 2 {
			return nil, fmt.Errorf("getParamset: address and paramsetKey required")
		}
		address, _ := value.AsString(params[0])
		key, _ := value.AsString(params[1])
		d, err := rpc.GetParamset(address, key)
		if err != nil {
			return nil, s.faultFromErr(err)
		}
		return toValue(any(d)), nil
	})

	mux.Handle("getValue", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 2 {
			return nil, fmt.Errorf("getValue: address and valueKey required")
		}
		address, _ := value.AsString(params[0])
		valueKey, _ := value.AsString(params[1])
		v, err := rpc.GetValue(address, valueKey)
		if err != nil {
			return nil, s.faultFromErr(err)
		}
		return toValue(v), nil
	})

	mux.Handle("setValue", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 3 {
			return nil, fmt.Errorf("setValue: address, valueKey, value required")
		}
		address, _ := value.AsString(params[0])
		valueKey, _ := value.AsString(params[1])
		newValue := value.Go(params[2])
		force := false
		if len(params) > 3 {
			force, _ = value.AsBool(params[3])
		}
		if err := rpc.ClientSetValue(address, valueKey, newValue, force); err != nil {
			return nil, s.faultFromErr(err)
		}
		return value.String(""), nil
	})

	mux.Handle("putParamset", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 3 {
			return nil, fmt.Errorf("putParamset: address, paramsetKey, paramset required")
		}
		address, _ := value.AsString(params[0])
		key, _ := value.AsString(params[1])
		raw := value.Go(params[2])
		paramset, _ := raw.(map[string]any)
		force := false
		if len(params) > 3 {
			force, _ = value.AsBool(params[3])
		}
		if err := rpc.ClientPutParamset(address, key, paramset, force); err != nil {
			return nil, s.faultFromErr(err)
		}
		return value.Nil{}, nil
	})

	mux.Handle("init", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 1 {
			return nil, fmt.Errorf("init: url required")
		}
		url, _ := value.AsString(params[0])
		ifID := ""
		if len(params) > 1 {
			ifID, _ = value.AsString(params[1])
		}
		return value.String(rpc.Init(url, ifID)), nil
	})

	mux.Handle("getMetadata", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 2 {
			return nil, fmt.Errorf("getMetadata: object_id and data_id required")
		}
		objectID, _ := value.AsString(params[0])
		dataID, _ := value.AsString(params[1])
		v, err := rpc.GetMetadata(objectID, dataID)
		if err != nil {
			return nil, s.faultFromErr(err)
		}
		return toValue(v), nil
	})

	mux.Handle("setMetadata", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 3 {
			return nil, fmt.Errorf("setMetadata: address, data_id, value required")
		}
		addr, _ := value.AsString(params[0])
		dataID, _ := value.AsString(params[1])
		return value.Bool(rpc.SetMetadata(addr, dataID, value.Go(params[2]))), nil
	})

	mux.Handle("getAllMetadata", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 1 {
			return nil, fmt.Errorf("getAllMetadata: object_id required")
		}
		objectID, _ := value.AsString(params[0])
		all, err := rpc.AllMetadata(objectID)
		if err != nil {
			return nil, s.faultFromErr(err)
		}
		return toValue(any(all)), nil
	})

	// determineParameter asks the CCU to re-read a parameter. Clients
	// call it with either (address, parameter) or the CCU's own
	// (address, paramsetKey, parameterId).
	mux.Handle("determineParameter", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 2 {
			return nil, fmt.Errorf("determineParameter: address and parameter required")
		}
		address, _ := value.AsString(params[0])
		second, _ := value.AsString(params[1])
		third := ""
		if len(params) > 2 {
			third, _ = value.AsString(params[2])
		}
		ok, err := rpc.DetermineParameter(address, second, third)
		if err != nil {
			return nil, s.faultFromErr(err)
		}
		return value.Bool(ok), nil
	})

	mux.Handle("getParamsetId", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 2 {
			return nil, fmt.Errorf("getParamsetId: address and paramset_type required")
		}
		address, _ := value.AsString(params[0])
		paramsetType, _ := value.AsString(params[1])
		id, err := rpc.GetParamsetID(address, paramsetType)
		if err != nil {
			return nil, s.faultFromErr(err)
		}
		return value.String(id), nil
	})

	mux.Handle("activateLinkParamset", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 2 {
			return nil, fmt.Errorf("activateLinkParamset: address and peer_address required")
		}
		address, _ := value.AsString(params[0])
		peer, _ := value.AsString(params[1])
		longPress := false
		if len(params) > 2 {
			longPress, _ = value.AsBool(params[2])
		}
		ok, err := rpc.ActivateLinkParamset(address, peer, longPress)
		if err != nil {
			return nil, s.faultFromErr(err)
		}
		return value.Bool(ok), nil
	})

	mux.Handle("getLinkInfo", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 2 {
			return nil, fmt.Errorf("getLinkInfo: sender and receiver required")
		}
		sender, _ := value.AsString(params[0])
		receiver, _ := value.AsString(params[1])
		info, err := rpc.GetLinkInfo(sender, receiver)
		if err != nil {
			return nil, s.faultFromErr(err)
		}
		return toValue(any(info)), nil
	})

	mux.Handle("setLinkInfo", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 4 {
			return nil, fmt.Errorf("setLinkInfo: sender, receiver, name and description required")
		}
		sender, _ := value.AsString(params[0])
		receiver, _ := value.AsString(params[1])
		name, _ := value.AsString(params[2])
		description, _ := value.AsString(params[3])
		ok, err := rpc.SetLinkInfo(sender, receiver, name, description)
		if err != nil {
			return nil, s.faultFromErr(err)
		}
		return value.Bool(ok), nil
	})

	mux.Handle("rssiInfo", func(_ context.Context, _ []value.Value) (value.Value, error) {
		return toValue(any(rpc.RssiInfo())), nil
	})

	mux.Handle("getSuppressedServiceMessages", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 1 {
			return nil, fmt.Errorf("getSuppressedServiceMessages: channel address required")
		}
		address, _ := value.AsString(params[0])
		return toValue(any(rpc.SuppressedServiceMessages(address))), nil
	})

	mux.Handle("suppressServiceMessages", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 2 {
			return nil, fmt.Errorf("suppressServiceMessages: channel address and suppress flag required")
		}
		address, _ := value.AsString(params[0])
		parameterID := ""
		suppressIdx := 1
		if len(params) > 2 {
			parameterID, _ = value.AsString(params[1])
			suppressIdx = 2
		}
		suppress, _ := value.AsBool(params[suppressIdx])
		return value.Bool(rpc.SuppressServiceMessage(address, parameterID, suppress)), nil
	})

	mux.Handle("addLink", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 4 {
			return nil, fmt.Errorf("addLink: 4 params required")
		}
		s1, _ := value.AsString(params[0])
		s2, _ := value.AsString(params[1])
		s3, _ := value.AsString(params[2])
		s4, _ := value.AsString(params[3])
		return value.Bool(rpc.AddLink(s1, s2, s3, s4)), nil
	})

	mux.Handle("removeLink", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 2 {
			return nil, fmt.Errorf("removeLink: 2 params required")
		}
		s1, _ := value.AsString(params[0])
		s2, _ := value.AsString(params[1])
		return value.Bool(rpc.RemoveLink(s1, s2)), nil
	})

	mux.Handle("getLinkPeers", func(_ context.Context, params []value.Value) (value.Value, error) {
		addr := ""
		if len(params) > 0 {
			addr, _ = value.AsString(params[0])
		}
		return toValue(any(rpc.GetLinkPeers(addr))), nil
	})

	mux.Handle("getLinks", func(_ context.Context, params []value.Value) (value.Value, error) {
		addr := ""
		flags := 0
		if len(params) > 0 {
			addr, _ = value.AsString(params[0])
		}
		if len(params) > 1 {
			flags, _ = value.AsInt(params[1])
		}
		return toValue(any(rpc.GetLinks(addr, flags))), nil
	})

	mux.Handle("getInstallMode", func(_ context.Context, _ []value.Value) (value.Value, error) {
		return value.Int(int32(rpc.GetInstallMode())), nil
	})

	mux.Handle("setInstallMode", func(_ context.Context, params []value.Value) (value.Value, error) {
		on := true
		duration := 60
		mode := 1
		address := ""
		if len(params) > 0 {
			on, _ = value.AsBool(params[0])
		}
		if len(params) > 1 {
			duration, _ = value.AsInt(params[1])
		}
		if len(params) > 2 {
			mode, _ = value.AsInt(params[2])
		}
		if len(params) > 3 {
			address, _ = value.AsString(params[3])
		}
		return value.Bool(rpc.SetInstallMode(on, duration, mode, address)), nil
	})

	mux.Handle("reportValueUsage", func(_ context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 3 {
			return nil, fmt.Errorf("reportValueUsage: 3 params required")
		}
		ch, _ := value.AsString(params[0])
		valueID, _ := value.AsString(params[1])
		ref, _ := value.AsInt(params[2])
		return value.Bool(rpc.ReportValueUsage(ch, valueID, ref)), nil
	})

	mux.Handle("installFirmware", func(_ context.Context, params []value.Value) (value.Value, error) {
		address := ""
		if len(params) > 0 {
			address, _ = value.AsString(params[0])
		}
		return value.Bool(rpc.InstallFirmware(address)), nil
	})

	mux.Handle("updateFirmware", func(_ context.Context, params []value.Value) (value.Value, error) {
		address := ""
		if len(params) > 0 {
			address, _ = value.AsString(params[0])
		}
		return value.Bool(rpc.UpdateFirmware(address)), nil
	})

	mux.Handle("clientServerInitialized", func(_ context.Context, params []value.Value) (value.Value, error) {
		ifID := ""
		if len(params) > 0 {
			ifID, _ = value.AsString(params[0])
		}
		return value.Bool(rpc.ClientServerInitialized(ifID)), nil
	})

	mux.Handle("deleteDevice", func(ctx context.Context, params []value.Value) (value.Value, error) {
		if len(params) < 1 {
			return nil, fmt.Errorf("deleteDevice: address required")
		}
		address, _ := value.AsString(params[0])
		flags := 0
		if len(params) >= 2 {
			flags, _ = value.AsInt(params[1])
		}
		// DeleteDevice is idempotent and never returns an error to the caller.
		// The flags parameter is accepted for wire compatibility; see RPCFunctions.DeleteDevice.
		rpc.DeleteDevice(ctx, address, flags)
		return value.Int(0), nil
	})
}

// faultFromErr translates an internal error into an XML-RPC fault,
// classifying it by cause when the catalogue is enabled.
func (s *Server) faultFromErr(err error) error {
	if err == nil {
		return nil
	}
	if fault, ok := errors.AsType[*hmrpc.Fault](err); ok {
		return fault
	}
	s.mu.Lock()
	catalogue := s.faultCodes
	s.mu.Unlock()
	return &hmrpc.Fault{Code: hmrpc.FaultCode(faultCodeFor(err, catalogue)), Message: err.Error()}
}
