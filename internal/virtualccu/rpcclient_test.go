// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ.

package virtualccu_test

import (
	"net/http"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/binrpc"
	"sukramj.dev/go-hmrpc/xmlrpc"
)

// testCallTimeout bounds one test call, so a server that never answers
// fails the test instead of hanging it.
const testCallTimeout = 10 * time.Second

// newXMLRPCClient returns an XML-RPC client for url.
func newXMLRPCClient(t testing.TB, url string) *xmlrpc.Client {
	t.Helper()
	c, err := xmlrpc.NewClient(url, xmlrpc.WithHTTPClient(&http.Client{Timeout: testCallTimeout}))
	if err != nil {
		t.Fatalf("xmlrpc.NewClient(%q): %v", url, err)
	}
	return c
}

// newBINRPCClient returns a BIN-RPC client for addr ("host:port").
func newBINRPCClient(t testing.TB, addr string) *binrpc.Client {
	t.Helper()
	c, err := binrpc.NewClient(addr, binrpc.WithIOTimeout(testCallTimeout))
	if err != nil {
		t.Fatalf("binrpc.NewClient(%q): %v", addr, err)
	}
	return c
}
