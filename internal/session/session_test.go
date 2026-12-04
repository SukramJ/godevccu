// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

package session_test

import (
	"testing"
	"time"

	"sukramj.dev/godevccu/internal/session"
)

func TestLoginLogout(t *testing.T) {
	m := session.New("Admin", "secret", time.Minute, true)

	if id := m.Login("Admin", "wrong"); id != "" {
		t.Fatalf("login with wrong password returned %q", id)
	}

	id := m.Login("Admin", "secret")
	if id == "" {
		t.Fatal("login with correct credentials failed")
	}
	if !m.Validate(id) {
		t.Fatal("session not valid after login")
	}
	if !m.Logout(id) {
		t.Fatal("logout returned false")
	}
	if m.Validate(id) {
		t.Fatal("session still valid after logout")
	}
}

func TestRenewKeepsID(t *testing.T) {
	m := session.New("Admin", "secret", 50*time.Millisecond, true)
	id := m.Login("Admin", "secret")
	time.Sleep(30 * time.Millisecond)
	if got := m.Renew(id); got != id {
		t.Fatalf("renew returned %q, want the same id %q", got, id)
	}
	if m.ActiveCount() != 1 {
		t.Fatalf("ActiveCount after renew = %d, want 1", m.ActiveCount())
	}
	// Renew touched the session: 30 ms after it, the 50 ms timeout
	// counted from login has passed, but the session is still live.
	time.Sleep(30 * time.Millisecond)
	if !m.Validate(id) {
		t.Fatal("session should still be valid after renew")
	}
}

func TestExpiry(t *testing.T) {
	m := session.New("Admin", "secret", time.Millisecond, true)
	id := m.Login("Admin", "secret")
	time.Sleep(5 * time.Millisecond)
	if m.Validate(id) {
		t.Fatal("session should be expired")
	}
}

func TestAuthDisabled(t *testing.T) {
	m := session.New("Admin", "secret", time.Minute, false)
	if !m.Validate("") {
		t.Fatal("validate should pass when auth is disabled")
	}
}

func TestCleanupExpired(t *testing.T) {
	m := session.New("Admin", "secret", time.Millisecond, true)
	m.Login("Admin", "secret")
	m.Login("Admin", "secret")
	time.Sleep(5 * time.Millisecond)
	if got := m.CleanupExpired(); got != 2 {
		t.Fatalf("CleanupExpired = %d, want 2", got)
	}
}
