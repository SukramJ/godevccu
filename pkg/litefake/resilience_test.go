// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

package litefake_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"sukramj.dev/godevccu/pkg/godevccu"
	"sukramj.dev/godevccu/pkg/litefake"
)

// Close lets a call go that an injected fault holds.
func TestCloseWithAHeldCall(t *testing.T) {
	f := startFake(t, litefake.Options{})
	if err := f.V().InjectFault("*", godevccu.FaultRule{Hang: true}); err != nil {
		t.Fatal(err)
	}
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.URL()+"/api/rpc/v1/xmlrpc/"+godevccu.InterfaceHmIPRF,
			strings.NewReader(`<?xml version="1.0"?><methodCall><methodName>getVersion</methodName><params></params></methodCall>`))
		if err != nil {
			return
		}
		req.SetBasicAuth("loom", litefake.DefaultToken)
		if resp, err := f.Client().Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	time.Sleep(300 * time.Millisecond)
	begin := time.Now()
	if err := f.Close(); err != nil {
		t.Error(err)
	}
	if d := time.Since(begin); d > 3*time.Second {
		t.Errorf("Close took %v", d)
	}
}
