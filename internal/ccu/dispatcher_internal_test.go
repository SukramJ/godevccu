// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

package ccu

import "testing"

// Neither a replaced client nor a stopped server gets a dispatcher: nobody
// would stop it.
func TestNoDispatcherForAReplacedClient(t *testing.T) {
	r, err := NewRPCFunctions(Options{Devices: []string{"HmIP-SWSD"}})
	if err != nil {
		t.Fatal(err)
	}
	r.EnableBatchEvents()
	r.Init("http://127.0.0.1:1", "a")
	r.mu.Lock()
	former := r.remotes["a"].client
	r.mu.Unlock()
	r.Init("http://127.0.0.1:2", "a")
	get := func(c remoteCaller) *dispatcher {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.dispatcherFor("a", c)
	}
	if get(former) != nil {
		t.Error("a dispatcher for the replaced client")
	}
	r.mu.Lock()
	current := r.remotes["a"].client
	r.mu.Unlock()
	if get(current) == nil {
		t.Error("no dispatcher for the registered client")
	}
	r.stopDispatchers()
	if get(current) != nil {
		t.Error("a dispatcher after the stop")
	}
	r.SetActive(true)
	if get(current) == nil {
		t.Error("no dispatcher after the next start")
	}
	r.stopDispatchers()
}
