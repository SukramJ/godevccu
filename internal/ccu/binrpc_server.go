// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

package ccu

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"

	"sukramj.dev/go-hmrpc/binrpc"
)

// binrpcState holds the optional BIN-RPC listener. It is separate from
// the HTTP server's fields so a simulator run without a CUxD interface
// carries no extra lifecycle.
type binrpcState struct {
	mu       sync.Mutex
	srv      *binrpc.Server
	listener net.Listener
	wg       sync.WaitGroup

	// resumeAddr is the address a suspended listener rebinds; see
	// restart.go.
	resumeAddr string
}

// StartBINRPC binds a BIN-RPC listener on addr and serves the same
// method set as the XML-RPC surface — CUxD answers `listDevices`,
// `getValue`, `setValue`, `ping`, `init` and the rest over BIN-RPC, so
// sharing the mux is what makes the simulated interface behave like the
// real one instead of a subset of it.
//
// Callbacks in the other direction are wrapped in `system.multicall`;
// that happens in [binrpcRemote], keyed off the registered URL's scheme.
func (s *Server) StartBINRPC(addr string) error {
	s.binrpc.mu.Lock()
	defer s.binrpc.mu.Unlock()
	if s.binrpc.srv != nil {
		return fmt.Errorf("ccu: BIN-RPC listener already started")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("ccu: bin-rpc start: listen %s: %w", addr, err)
	}
	srv := binrpc.NewServer(s.rpcHandler(), binrpc.WithLogger(s.logger))
	s.binrpc.srv = srv
	s.binrpc.listener = ln
	s.binrpc.wg.Go(func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, binrpc.ErrServerClosed) {
			s.logger.Error("ccu: bin-rpc serve stopped", "err", serveErr)
		}
	})
	return nil
}

// BINRPCLocalAddr returns the bound BIN-RPC address, or nil when no
// listener is running. Callers resolve an ephemeral port through it.
func (s *Server) BINRPCLocalAddr() net.Addr {
	s.binrpc.mu.Lock()
	defer s.binrpc.mu.Unlock()
	if s.binrpc.listener == nil {
		return nil
	}
	return s.binrpc.listener.Addr()
}

// StopBINRPC shuts the listener down and waits for in-flight handlers.
// Safe to call when none was started.
func (s *Server) StopBINRPC() error { return s.stopBINRPC(context.Background()) }

// stopBINRPC is [Server.StopBINRPC] that waits no longer than ctx: the
// connections are closed by then, and a handler still at work ends by itself.
func (s *Server) stopBINRPC(ctx context.Context) error {
	s.binrpc.mu.Lock()
	srv := s.binrpc.srv
	s.binrpc.srv = nil
	s.binrpc.listener = nil
	s.binrpc.mu.Unlock()

	if srv == nil {
		return nil
	}
	done := make(chan error, 1)
	go func() {
		err := srv.Close()
		s.binrpc.wg.Wait()
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("ccu: bin-rpc stop: %w", ctx.Err())
	}
}
