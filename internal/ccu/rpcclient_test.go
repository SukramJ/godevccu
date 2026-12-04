// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ.

package ccu_test

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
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

// unmarshalXML decodes an XML document the way xml.Unmarshal does, and
// also accepts the ISO-8859-1 declaration the simulator's callbacks
// carry, which encoding/xml rejects without a charset reader.
func unmarshalXML(data []byte, v any) error { // v: any, as for xml.Unmarshal.
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(label string, in io.Reader) (io.Reader, error) {
		if !strings.EqualFold(label, "ISO-8859-1") {
			return nil, fmt.Errorf("unsupported charset %q", label)
		}
		raw, err := io.ReadAll(in)
		if err != nil {
			return nil, err
		}
		runes := make([]rune, len(raw))
		for i, b := range raw {
			runes[i] = rune(b)
		}
		return strings.NewReader(string(runes)), nil
	}
	return d.Decode(v)
}
