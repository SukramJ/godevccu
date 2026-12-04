// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ.

package virtualccu_test

import (
	"testing"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/hmrpctest"
	"sukramj.dev/godevccu/internal/hmconst"
	"sukramj.dev/godevccu/internal/virtualccu"
)

// sharedMuxExtensions are the methods godevccu serves on every simulated
// interface from one shared method table although the catalogue (read from
// the CCU firmware) does not list them for that process: the system
// variable methods, clientServerInitialized, and the metadata and service
// message methods a process of the other family serves. system.methodSignature
// is listed by go-hmrpc's method mux. A method that appears in the list
// without being added here fails the check.
var sharedMuxExtensions = []string{
	"clientServerInitialized",
	"deleteSystemVariable",
	"getAllMetadata",
	"getAllSystemVariables",
	"getSuppressedServiceMessages",
	"getSystemVariable",
	"installFirmware",
	"setSystemVariable",
	"suppressServiceMessages",
	"system.methodSignature",
}

// TestInterfaceProcessConformance runs go-hmrpc's read-only contract
// checks against the simulated interface processes. The checks pin what
// a real CCU answers: the method list each process advertises, the shape
// of device and paramset descriptions, and fault -2 for an unknown
// device. The simulator implements part of each process, so the method
// list must hold only methods the process serves, not all of them. It runs
// with the realistic fault codes; its default answers every failure with -1.
//
// The BIN-RPC (CUxD) listener is not checked: the method catalogue
// knows no CUxD process.
func TestInterfaceProcessConformance(t *testing.T) {
	v := startInterfaceCCU(t, virtualccu.Realism{FaultCodes: true})
	for _, tc := range []struct {
		iface string
		proc  hmrpc.Process
	}{
		{hmconst.InterfaceHmIPRF, hmrpc.ProcHmIPRF},
		{hmconst.InterfaceBidCosRF, hmrpc.ProcBidCosRF},
	} {
		t.Run(tc.iface, func(t *testing.T) {
			client := newXMLRPCClient(t, "http://"+v.InterfaceAddr(tc.iface).String()+"/")
			hmrpctest.Conformance(t, client, tc.proc, hmrpctest.Partial(sharedMuxExtensions...))
		})
	}
}
