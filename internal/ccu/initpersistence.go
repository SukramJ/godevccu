// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

package ccu

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Persisted callback registrations.
//
// init() registrations live only in memory, so a restarted simulator
// forgets every client that had registered — while a rebooting CCU
// re-establishes them and starts pushing events again on its own. A
// client that does not re-register after a restart therefore goes
// silent against the simulator and keeps working against real hardware.
//
// The registrations are stored next to the paramset database, under the
// same [Options.Persistence] switch plus an explicit opt-in, since
// reconnecting on startup is a behaviour a test must ask for.

// initRegistrationsSuffix is appended to the paramset database path.
const initRegistrationsSuffix = ".init.json"

// EnableInitPersistence makes init registrations survive a restart.
// Requires persistence to be configured; without it this is a no-op. A
// file of an earlier run that cannot be read is an error.
func (r *RPCFunctions) EnableInitPersistence() error {
	r.mu.Lock()
	enabled := r.persistence
	r.persistInit = enabled
	r.mu.Unlock()
	if !enabled {
		return nil
	}
	return r.restoreRegistrations(r.registrationsPath())
}

// registrationsPath is where the registrations are stored.
func (r *RPCFunctions) registrationsPath() string {
	return r.persistencePath + initRegistrationsSuffix
}

// SaveRegistrations writes the current registrations. The server calls
// it on shutdown; fixtures call it directly.
func (r *RPCFunctions) SaveRegistrations() error { return r.saveRegistrations() }

// storedRegistration is one persisted init registration.
type storedRegistration struct {
	InterfaceID string `json:"interface_id"`
	URL         string `json:"url"`
}

// saveRegistrations writes the current registrations as a list, so two
// clients sharing an interface id under init semantics both survive.
func (r *RPCFunctions) saveRegistrations() error {
	r.mu.Lock()
	if !r.persistInit {
		r.mu.Unlock()
		return nil
	}
	registrations := make([]storedRegistration, 0, len(r.remotes))
	for _, reg := range r.remotes {
		registrations = append(registrations, storedRegistration{InterfaceID: reg.interfaceID, URL: reg.client.URL()})
	}
	path := r.registrationsPath()
	r.mu.Unlock()

	data, err := json.Marshal(registrations)
	if err != nil {
		return err
	}
	return writeStateFile(path, data, 0o600)
}

// restoreRegistrations re-registers the clients recorded by an earlier
// run. A stored entry whose client is gone gets dropped again by the
// normal transport-error handling on the first event. Both the list
// written now and the (interfaceID → URL) map of earlier releases are
// read.
func (r *RPCFunctions) restoreRegistrations(path string) error {
	var registrations []storedRegistration
	var earlier map[string]string
	found, err := readStateFile(path, &registrations, &earlier)
	if err != nil || !found {
		return err
	}
	if registrations == nil && earlier == nil {
		return fmt.Errorf("ccu: %s is damaged; repair or remove it: no list of clients", path)
	}
	for interfaceID, url := range earlier {
		registrations = append(registrations, storedRegistration{InterfaceID: interfaceID, URL: url})
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, stored := range registrations {
		if stored.InterfaceID == "" || strings.TrimSpace(stored.URL) == "" {
			continue
		}
		key := stored.InterfaceID
		if r.initSemantics {
			key = stored.URL
		}
		if _, exists := r.remotes[key]; exists {
			continue
		}
		r.remotes[key] = registration{interfaceID: stored.InterfaceID, client: r.newRemote(stored.URL)}
	}
	return nil
}
