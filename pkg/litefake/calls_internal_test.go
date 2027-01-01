// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

package litefake

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The log of requests keeps the newest maxCalls.
func TestCallsAreBounded(t *testing.T) {
	f := &Fake{}
	h := f.record(http.NotFoundHandler())
	for i := range maxCalls + 5 {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/none?n=%d", i), http.NoBody))
	}
	calls := f.Calls()
	if len(calls) != maxCalls || calls[len(calls)-1].RawQuery != fmt.Sprintf("n=%d", maxCalls+4) {
		t.Errorf("%d calls, the last %q", len(calls), calls[len(calls)-1].RawQuery)
	}
}
