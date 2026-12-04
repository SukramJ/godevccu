// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ.

package valuechange_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"sukramj.dev/godevccu/internal/hmconst"
	"sukramj.dev/godevccu/internal/state"
	"sukramj.dev/godevccu/internal/valuechange"
)

const ms = time.Millisecond

func newHub(t *testing.T) (*valuechange.Hub, *state.Manager) {
	t.Helper()
	m := state.New(hmconst.BackendModeCCU, "TEST0001")
	h := valuechange.New(m.SystemVariables)
	h.MinExpiry = 0
	m.RegisterSysVarCallback(h.OnSysVarChange)
	t.Cleanup(h.Close)
	return h, m
}

func subscribe(t *testing.T, h *valuechange.Hub, owner string, maxWait, minWait time.Duration) string {
	t.Helper()
	id, err := h.Subscribe(owner, true, nil, maxWait, minWait)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	return id
}

func values(res valuechange.Result) []any {
	out := make([]any, 0, len(res.Changes))
	for _, c := range res.Changes {
		out = append(out, c.Value)
	}
	return out
}

func TestEmptyPollReturnsAfterMaxWait(t *testing.T) {
	h, _ := newHub(t)
	id := subscribe(t, h, "s", 100*ms, 0)
	start := time.Now()
	res, err := h.Poll("s", id)
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if d := time.Since(start); d < 100*ms || d > 180*ms {
		t.Fatalf("empty poll took %v, want ~100ms", d)
	}
	if len(res.Changes) != 0 || res.Lost != 0 {
		t.Fatalf("empty poll = %+v", res)
	}
}

func TestChangeWakesPoll(t *testing.T) {
	h, m := newHub(t)
	m.AddSystemVariable("Temp", "FLOAT", 0.0, state.AddSystemVariableOpts{})
	id := subscribe(t, h, "s", 2*time.Second, 0)
	go func() {
		time.Sleep(30 * ms)
		m.SetSystemVariable("Temp", 21.5)
	}()
	start := time.Now()
	res, err := h.Poll("s", id)
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if d := time.Since(start); d > 500*ms {
		t.Fatalf("poll took %v, want it woken by the change", d)
	}
	sv, _ := m.SystemVariable("Temp")
	if len(res.Changes) != 1 || res.Changes[0].ID != sv.ID || res.Changes[0].Value != 21.5 || res.Changes[0].VarType != "FLOAT" {
		t.Fatalf("poll = %+v, want one change of Temp to 21.5", res)
	}
	if res.Changes[0].Time.IsZero() {
		t.Fatal("a poll entry must carry a time")
	}
}

func TestSameValueAndBurstsAreNotCoalesced(t *testing.T) {
	h, m := newHub(t)
	m.AddSystemVariable("Temp", "FLOAT", 1.0, state.AddSystemVariableOpts{})
	id := subscribe(t, h, "s", 50*ms, 0)
	m.SetSystemVariable("Temp", 1.0) // same value again
	m.SetSystemVariable("Temp", 2.0)
	m.SetSystemVariable("Temp", 3.0)
	res, _ := h.Poll("s", id)
	got := values(res)
	if len(got) != 3 || got[0] != 1.0 || got[1] != 2.0 || got[2] != 3.0 {
		t.Fatalf("values = %v, want [1 2 3]", got)
	}
}

func TestMinWaitDelaysTheAnswer(t *testing.T) {
	h, m := newHub(t)
	m.AddSystemVariable("Temp", "FLOAT", 0.0, state.AddSystemVariableOpts{})
	id := subscribe(t, h, "s", 2*time.Second, 120*ms)
	go func() {
		time.Sleep(20 * ms)
		m.SetSystemVariable("Temp", 1.0)
		time.Sleep(40 * ms)
		m.SetSystemVariable("Temp", 2.0)
	}()
	start := time.Now()
	res, _ := h.Poll("s", id)
	if d := time.Since(start); d < 130*ms || d > 400*ms {
		t.Fatalf("poll took %v, want ~140ms (first change + minWait)", d)
	}
	if len(res.Changes) != 2 {
		t.Fatalf("poll = %v, want both changes collected", values(res))
	}
}

func TestMinWaitForBufferedChangeCountsFromPollStart(t *testing.T) {
	h, m := newHub(t)
	m.AddSystemVariable("Temp", "FLOAT", 0.0, state.AddSystemVariableOpts{})
	id := subscribe(t, h, "s", 2*time.Second, 100*ms)
	m.SetSystemVariable("Temp", 1.0)
	time.Sleep(150 * ms)
	start := time.Now()
	res, _ := h.Poll("s", id)
	if d := time.Since(start); d < 90*ms || d > 300*ms {
		t.Fatalf("poll took %v, want ~minWait from the start of the poll", d)
	}
	if len(res.Changes) != 1 {
		t.Fatalf("poll = %v, want the buffered change", values(res))
	}
}

func TestMaxWaitCapsMinWait(t *testing.T) {
	h, m := newHub(t)
	m.AddSystemVariable("Temp", "FLOAT", 0.0, state.AddSystemVariableOpts{})
	id := subscribe(t, h, "s", 100*ms, 100*ms)
	go func() {
		time.Sleep(80 * ms)
		m.SetSystemVariable("Temp", 1.0)
	}()
	start := time.Now()
	res, _ := h.Poll("s", id)
	if d := time.Since(start); d > 160*ms {
		t.Fatalf("poll took %v, want it capped at maxWait (~100ms)", d)
	}
	if len(res.Changes) != 1 {
		t.Fatalf("poll = %v, want the change", values(res))
	}
}

func TestTwoClientsBothReceive(t *testing.T) {
	h, m := newHub(t)
	m.AddSystemVariable("Flag", "BOOL", false, state.AddSystemVariableOpts{})
	a := subscribe(t, h, "s", 50*ms, 0)
	b := subscribe(t, h, "s", 50*ms, 0)
	m.SetSystemVariable("Flag", true)
	for _, id := range []string{a, b} {
		res, _ := h.Poll("s", id)
		if len(res.Changes) != 1 || res.Changes[0].Value != true {
			t.Fatalf("client %s got %+v, want the change", id, res)
		}
	}
}

func TestSecondPollTakesOver(t *testing.T) {
	h, m := newHub(t)
	m.AddSystemVariable("Temp", "FLOAT", 0.0, state.AddSystemVariableOpts{})
	id := subscribe(t, h, "s", 2*time.Second, 0)

	first := make(chan valuechange.Result, 1)
	go func() {
		res, _ := h.Poll("s", id)
		first <- res
	}()
	time.Sleep(30 * ms)
	second := make(chan valuechange.Result, 1)
	go func() {
		res, _ := h.Poll("s", id)
		second <- res
	}()
	select {
	case res := <-first:
		if len(res.Changes) != 0 || res.Lost != 0 {
			t.Fatalf("the superseded poll = %+v, want empty", res)
		}
	case <-time.After(200 * ms):
		t.Fatal("the first poll did not return when a second one started")
	}
	m.SetSystemVariable("Temp", 5.0)
	select {
	case res := <-second:
		if len(res.Changes) != 1 || res.Changes[0].Value != 5.0 {
			t.Fatalf("the second poll = %+v, want the change", res)
		}
	case <-time.After(200 * ms):
		t.Fatal("the second poll did not receive the change")
	}
}

func TestOwnership(t *testing.T) {
	h, _ := newHub(t)
	id := subscribe(t, h, "s1", 50*ms, 0)
	if _, err := h.Poll("s2", id); !errors.Is(err, valuechange.ErrUnknownClient) {
		t.Fatalf("poll from another session: err = %v, want ErrUnknownClient", err)
	}
	if _, err := h.GetValues("s2", id, true, nil); !errors.Is(err, valuechange.ErrUnknownClient) {
		t.Fatalf("getValues from another session: err = %v", err)
	}
	if _, err := h.Unsubscribe("s2", id); !errors.Is(err, valuechange.ErrUnknownClient) {
		t.Fatalf("unsubscribe from another session: err = %v", err)
	}
	ok, err := h.Unsubscribe("s1", id)
	if err != nil || !ok {
		t.Fatalf("unsubscribe = %v, %v, want true", ok, err)
	}
	if _, err := h.Poll("s1", id); !errors.Is(err, valuechange.ErrUnknownClient) {
		t.Fatalf("poll after unsubscribe: err = %v", err)
	}
}

func TestUnsubscribeEndsWaitingPoll(t *testing.T) {
	h, _ := newHub(t)
	id := subscribe(t, h, "s", 2*time.Second, 0)
	done := make(chan error, 1)
	go func() {
		_, err := h.Poll("s", id)
		done <- err
	}()
	time.Sleep(30 * ms)
	if ok, err := h.Unsubscribe("s", id); !ok || err != nil {
		t.Fatalf("unsubscribe = %v, %v", ok, err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, valuechange.ErrUnknownClient) {
			t.Fatalf("waiting poll err = %v, want ErrUnknownClient", err)
		}
	case <-time.After(200 * ms):
		t.Fatal("the waiting poll did not end")
	}
}

func TestExpiry(t *testing.T) {
	h, _ := newHub(t)
	a := subscribe(t, h, "s", 20*ms, 0)
	b := subscribe(t, h, "s", 20*ms, 0)
	time.Sleep(60 * ms) // > 2*maxWait
	if _, err := h.Poll("s", a); !errors.Is(err, valuechange.ErrUnknownClient) {
		t.Fatalf("poll after expiry: err = %v, want ErrUnknownClient", err)
	}
	if _, err := h.Poll("s", a); !errors.Is(err, valuechange.ErrUnknownClient) {
		t.Fatalf("second poll after expiry: err = %v", err)
	}
	ok, err := h.Unsubscribe("s", b)
	if err != nil || ok {
		t.Fatalf("unsubscribe after expiry = %v, %v, want false", ok, err)
	}
	if _, err := h.Unsubscribe("s", b); !errors.Is(err, valuechange.ErrUnknownClient) {
		t.Fatalf("second unsubscribe after expiry: err = %v", err)
	}
}

func TestGetValuesDoesNotKeepAlive(t *testing.T) {
	h, _ := newHub(t)
	id := subscribe(t, h, "s", 20*ms, 0)
	for range 4 {
		time.Sleep(15 * ms)
		_, _ = h.GetValues("s", id, true, nil)
	}
	if _, err := h.Poll("s", id); !errors.Is(err, valuechange.ErrUnknownClient) {
		t.Fatalf("poll after getValues only: err = %v, want ErrUnknownClient", err)
	}
}

func TestMinExpiryFloor(t *testing.T) {
	h, _ := newHub(t)
	h.MinExpiry = 100 * ms
	id := subscribe(t, h, "s", 0, 0)
	time.Sleep(30 * ms)
	if _, err := h.Poll("s", id); err != nil {
		t.Fatalf("poll within MinExpiry: %v", err)
	}
}

func TestClientLimit(t *testing.T) {
	h, _ := newHub(t)
	for i := range valuechange.MaxClients {
		if _, err := h.Subscribe("s", true, nil, time.Minute, 0); err != nil {
			t.Fatalf("subscribe %d: %v", i+1, err)
		}
	}
	if _, err := h.Subscribe("other", true, nil, time.Minute, 0); !errors.Is(err, valuechange.ErrNoFreeClient) {
		t.Fatalf("subscribe 17: err = %v, want ErrNoFreeClient", err)
	}
}

func TestOverflowKeepsNewest(t *testing.T) {
	h, m := newHub(t)
	m.AddSystemVariable("N", "FLOAT", 0.0, state.AddSystemVariableOpts{})
	id := subscribe(t, h, "s", 20*ms, 0)
	for i := range 700 {
		m.SetSystemVariable("N", float64(i))
	}
	res, _ := h.Poll("s", id)
	if len(res.Changes) != valuechange.BufferSize || res.Lost != 201 {
		t.Fatalf("poll = %d changes, lost %d; want 499, 201", len(res.Changes), res.Lost)
	}
	if res.Changes[0].Value != 201.0 || res.Changes[len(res.Changes)-1].Value != 699.0 {
		t.Fatalf("kept %v..%v, want 201..699", res.Changes[0].Value, res.Changes[len(res.Changes)-1].Value)
	}
	res, _ = h.Poll("s", id)
	if len(res.Changes) != 0 || res.Lost != 0 {
		t.Fatalf("next poll = %+v, want empty", res)
	}
}

func TestStructureChangesAreNotReported(t *testing.T) {
	h, m := newHub(t)
	id := subscribe(t, h, "s", 20*ms, 0)
	m.AddSystemVariable("New", "BOOL", false, state.AddSystemVariableOpts{})
	m.AddSystemVariable("Mode", "ENUM", 0, state.AddSystemVariableOpts{})
	m.SetSystemVariableValueList("Mode", "a;b")
	m.DeleteSystemVariable("Mode")
	if res, _ := h.Poll("s", id); len(res.Changes) != 0 {
		t.Fatalf("structure changes reported: %+v", res)
	}
	// A variable created after subscribe is reported once it is set.
	m.SetSystemVariable("New", true)
	if res, _ := h.Poll("s", id); len(res.Changes) != 1 {
		t.Fatalf("set of a new variable: %+v, want one change", res)
	}
}

func TestSubscriptionByID(t *testing.T) {
	h, m := newHub(t)
	a := m.AddSystemVariable("A", "FLOAT", 0.0, state.AddSystemVariableOpts{})
	m.AddSystemVariable("B", "FLOAT", 0.0, state.AddSystemVariableOpts{})
	id, err := h.Subscribe("s", false, []int{a.ID, 99999}, 20*ms, 0)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	m.SetSystemVariable("A", 1.0)
	m.SetSystemVariable("B", 2.0)
	res, _ := h.Poll("s", id)
	if len(res.Changes) != 1 || res.Changes[0].ID != a.ID {
		t.Fatalf("poll = %+v, want only A", res)
	}
	vals, _ := h.GetValues("s", id, true, nil)
	if len(vals.Changes) != 1 || vals.Changes[0].ID != a.ID {
		t.Fatalf("getValues(sysvars) = %+v, want only the subscribed A", vals)
	}
}

func TestGetValues(t *testing.T) {
	h, m := newHub(t)
	a := m.AddSystemVariable("A", "FLOAT", 1.5, state.AddSystemVariableOpts{})
	m.AddSystemVariable("B", "BOOL", true, state.AddSystemVariableOpts{})
	id := subscribe(t, h, "s", 50*ms, 0)
	res, err := h.GetValues("s", id, true, nil)
	if err != nil {
		t.Fatalf("getValues: %v", err)
	}
	if len(res.Changes) != 2 || res.Lost != 0 {
		t.Fatalf("getValues = %+v, want both variables", res)
	}
	for _, c := range res.Changes {
		if !c.Time.IsZero() {
			t.Fatalf("getValues entry carries a time: %+v", c)
		}
	}
	res, _ = h.GetValues("s", id, false, []int{a.ID})
	if len(res.Changes) != 1 || res.Changes[0].Value != 1.5 {
		t.Fatalf("getValues(ids) = %+v, want A only", res)
	}
}

func TestCloseEndsWaitingPoll(t *testing.T) {
	h, _ := newHub(t)
	id := subscribe(t, h, "s", 5*time.Second, 0)
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = h.Poll("s", id) })
	time.Sleep(20 * ms)
	start := time.Now()
	h.Close()
	wg.Wait()
	if d := time.Since(start); d > 200*ms {
		t.Fatalf("Close took %v to end the poll", d)
	}
	h.Open()
	short := subscribe(t, h, "s", 60*ms, 0)
	start = time.Now()
	if _, err := h.Poll("s", short); err != nil {
		t.Fatalf("poll after Open: %v", err)
	}
	if d := time.Since(start); d < 50*ms {
		t.Fatalf("poll after Open returned after %v, want it to wait again", d)
	}
}
