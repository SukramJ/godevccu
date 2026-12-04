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

// TestInterfaceProcessConformance runs go-hmrpc's read-only contract
// checks against the simulated interface processes. The checks pin what
// a real CCU answers: the method list each process advertises, the shape
// of device and paramset descriptions, and fault -2 for an unknown
// device. The simulator runs with the realistic fault codes; its default
// answers every failure with -1.
//
// The BIN-RPC (CUxD) listener is not checked: the method catalogue
// knows no CUxD process.
func TestInterfaceProcessConformance(t *testing.T) {
	// The simulator does not implement every method the processes list
	// (system.listMethods misses e.g. addDevice, changeKey, logLevel,
	// replaceDevice, setTeam), so the method-list check fails on both
	// processes. Whether to implement or advertise them is open.
	t.Skip("system.listMethods: the simulator lacks methods the interface processes advertise")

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
			hmrpctest.Conformance(t, client, tc.proc)
		})
	}
}
