// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

package ccu

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/binrpc"
	"sukramj.dev/go-hmrpc/value"
	"sukramj.dev/go-hmrpc/xmlrpc"
)

// binrpcURLScheme is the scheme of a BIN-RPC callback URL, as the CCU
// and its consumers write it.
const binrpcURLScheme = "xmlrpc_bin://"

// callbackTimeout bounds one XML-RPC callback round trip.
const callbackTimeout = 10 * time.Second

// binrpcCallbackTimeout bounds the dial and the I/O of one BIN-RPC
// callback.
const binrpcCallbackTimeout = 15 * time.Second

// remoteCaller is a registered callback receiver. Both transports the
// simulator can push over satisfy it, so every fan-out site stays
// transport-agnostic.
type remoteCaller interface {
	Call(ctx context.Context, method string, params []value.Value) (value.Value, error)
	URL() string
}

// xmlrpcRemote pushes callbacks over HTTP XML-RPC. Calls are serialised
// per receiver, so a receiver sees its callbacks in the order the
// simulator made them.
type xmlrpcRemote struct {
	url    string
	mu     sync.Mutex
	client *xmlrpc.Client
}

func (r *xmlrpcRemote) Call(ctx context.Context, method string, params []value.Value) (value.Value, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.client.Call(ctx, method, params...)
}

func (r *xmlrpcRemote) URL() string { return r.url }

// binrpcRemote pushes callbacks over BIN-RPC the way CUxD does: wrapped
// in a `system.multicall` envelope, always, even for a single event.
//
// The wrapping lives here rather than at the call sites so that a
// consumer talking to the simulated CUxD interface sees exactly the
// envelope real CUxD sends. A simulator that delivered bare calls would
// let a consumer that cannot parse the envelope pass every test.
type binrpcRemote struct {
	url    string
	client *binrpc.Client
}

func (r binrpcRemote) Call(ctx context.Context, method string, params []value.Value) (value.Value, error) {
	if method == "system.multicall" {
		// A batch the dispatcher built is already the envelope.
		return r.client.Call(ctx, method, params...)
	}
	if params == nil {
		params = []value.Value{}
	}
	envelope := value.Array{
		value.Struct{Members: []value.Member{
			{Name: "methodName", Value: value.String(method)},
			{Name: "params", Value: value.Array(params)},
		}},
	}
	return r.client.Call(ctx, "system.multicall", envelope)
}

func (r binrpcRemote) URL() string { return r.url }

// unreachableRemote stands for a callback URL no client can be built
// for. Every push fails as a transport failure, so the registration is
// dropped on the first event, the way an unreachable receiver is.
type unreachableRemote struct {
	url string
	err error
}

func (r unreachableRemote) Call(context.Context, string, []value.Value) (value.Value, error) {
	return nil, fmt.Errorf("%w: %w", hmrpc.ErrNoConnection, r.err)
}

func (r unreachableRemote) URL() string { return r.url }

// newRemote builds the callback client for url, picking the transport
// from its scheme: `xmlrpc_bin://` means BIN-RPC, anything else HTTP
// XML-RPC.
func newRemote(url string) remoteCaller {
	if addr, ok := strings.CutPrefix(url, binrpcURLScheme); ok {
		client, err := binrpc.NewClient(addr,
			binrpc.WithDialTimeout(binrpcCallbackTimeout),
			binrpc.WithIOTimeout(binrpcCallbackTimeout))
		if err != nil {
			return unreachableRemote{url: url, err: err}
		}
		return binrpcRemote{url: url, client: client}
	}
	client, err := xmlrpc.NewClient(url, xmlrpc.WithHTTPClient(&http.Client{Timeout: callbackTimeout}),
		// A string a client stored in UTF-8 reaches the receiver intact.
		xmlrpc.WithCharacterReferences())
	if err != nil {
		return unreachableRemote{url: url, err: err}
	}
	return &xmlrpcRemote{url: url, client: client}
}

// isTransportFailure reports whether a callback failed because the
// receiver could not be reached or the connection broke, as opposed to
// the receiver answering with an error. Only a transport failure ends
// a registration: a CCU keeps delivering to a receiver that answers.
func isTransportFailure(err error) bool {
	return errors.Is(err, hmrpc.ErrNoConnection)
}

// newRemote builds the callback client for url and records every call
// it makes in the callback log; see callbacklog.go.
func (r *RPCFunctions) newRemote(url string) remoteCaller {
	return &loggedRemote{inner: newRemote(url), log: r.callbackLog, interfaceID: r.interfaceID}
}

// registration is one logic layer registered through init: the
// interface id it is called back with, and the client that reaches it.
type registration struct {
	interfaceID string
	client      remoteCaller
}

// remoteEntry is a registration together with the key it is stored
// under — the interface id by default, the url with init semantics.
type remoteEntry struct {
	key string
	registration
}

// snapshotRemotesLocked copies the registrations so callbacks can be
// made without the lock. The caller must hold the lock.
func (r *RPCFunctions) snapshotRemotesLocked() []remoteEntry {
	out := make([]remoteEntry, 0, len(r.remotes))
	for key, reg := range r.remotes {
		out = append(out, remoteEntry{key: key, registration: reg})
	}
	return out
}
