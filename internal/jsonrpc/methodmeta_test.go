// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ.

package jsonrpc

import (
	"testing"

	"sukramj.dev/go-hmrpc/jsonrpc"
)

// An extension the CCU's method table gains must take the table's level
// and text, not shadow them with godevccu's own.
func TestExtensionMethodsAreNotInTheCatalogue(t *testing.T) {
	for name := range extensionMethods {
		if _, ok := jsonrpc.Lookup(name); ok {
			t.Errorf("%s is in go-hmrpc's catalogue; drop it from extensionMethods", name)
		}
	}
}

// A CCU method the catalogue gains must take the catalogue's entry.
func TestNightlyMethodsAreNotInTheCatalogue(t *testing.T) {
	for name := range nightlyMethods {
		if _, ok := jsonrpc.Lookup(name); ok {
			t.Errorf("%s is in go-hmrpc's catalogue; drop it from nightlyMethods", name)
		}
	}
}
