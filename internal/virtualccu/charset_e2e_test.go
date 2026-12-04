// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ.

package virtualccu_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"sukramj.dev/go-hmrpc/value"
)

// TestStringBeyondLatin1RoundTrips pins that a string a client stores in
// UTF-8 comes back intact: the ISO-8859-1 answer carries the rune beyond
// Latin-1 as a character reference instead of failing with HTTP 500.
func TestStringBeyondLatin1RoundTrips(t *testing.T) {
	const name = "Küche €"
	v := startWithBINRPC(t)
	url := "http://" + v.XMLRPCAddr().String() + "/"

	// A UTF-8 request, as a Python client sends it.
	body := `<?xml version="1.0" encoding="UTF-8"?><methodCall><methodName>setMetadata</methodName><params>` +
		`<param><value><string>VCU0000045</string></value></param>` +
		`<param><value><string>NAME</string></value></param>` +
		`<param><value><string>` + name + `</string></value></param></params></methodCall>`
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "text/xml; charset=UTF-8")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("setMetadata: HTTP %d", resp.StatusCode)
	}

	got, err := newXMLRPCClient(t, url).Call(context.Background(), "getMetadata",
		value.String("VCU0000045"), value.String("NAME"))
	if err != nil {
		t.Fatalf("getMetadata: %v", err)
	}
	if s, err := value.AsString(got); err != nil || s != name {
		t.Fatalf("getMetadata = %v, %v; want %q", got, err, name)
	}
}
