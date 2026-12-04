// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ.

// Wire tests of the ValueChange.* methods: long polling of system
// variable value changes.

package jsonrpc_test

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"sukramj.dev/godevccu/internal/hmconst"
	"sukramj.dev/godevccu/internal/jsonrpc"
	"sukramj.dev/godevccu/internal/session"
	"sukramj.dev/godevccu/internal/state"
)

type vcServer struct {
	base     string
	state    *state.Manager
	handlers *jsonrpc.Handlers
	srv      *jsonrpc.Server
	sid      string
}

type vcOpts struct {
	ccuErrorModel bool
	disabled      bool
}

func newVCServer(t *testing.T, opts vcOpts) *vcServer {
	t.Helper()
	stateMgr := state.New(hmconst.BackendModeCCU, "TESTSERIAL1234567890")
	sessMgr := session.New("Admin", "secret", 30*time.Minute, true)
	handlers := jsonrpc.NewHandlers(stateMgr, sessMgr, nil, nil, 2001)
	handlers.DisableValueChange = opts.disabled
	srv := jsonrpc.NewServer(jsonrpc.Config{Address: "127.0.0.1:0", Handlers: handlers})
	srv.SetCCUErrorModel(opts.ccuErrorModel)
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Stop() })
	s := &vcServer{base: "http://" + srv.LocalAddr().String(), state: stateMgr, handlers: handlers, srv: srv}
	s.sid = s.login(t)
	return s
}

func (s *vcServer) login(t *testing.T) string {
	t.Helper()
	r := callTo(t, s.base, "Session.login", map[string]any{"username": "Admin", "password": "secret"}, 1)
	sid, _ := r.Result.(string)
	if sid == "" {
		t.Fatalf("login failed: %+v", r)
	}
	return sid
}

func (s *vcServer) call(t *testing.T, method string, params map[string]any) rpcResp {
	t.Helper()
	return callWithSid(t, s.base, method, params, 1, s.sid)
}

func (s *vcServer) subscribe(t *testing.T, params map[string]any) string {
	t.Helper()
	r := s.call(t, "ValueChange.subscribe", params)
	if r.Error != nil {
		t.Fatalf("subscribe: %v", r.Error)
	}
	res, ok := r.Result.(map[string]any)
	if !ok {
		t.Fatalf("subscribe result = %T %v, want an object", r.Result, r.Result)
	}
	id, _ := res["client"].(string)
	return id
}

func (s *vcServer) poll(t *testing.T, client string) (changes []map[string]any, lost float64) {
	t.Helper()
	r := s.call(t, "ValueChange.poll", map[string]any{"client": client})
	if r.Error != nil {
		t.Fatalf("poll: %v", r.Error)
	}
	return decodeChanges(t, r.Result)
}

func decodeChanges(t *testing.T, result any) ([]map[string]any, float64) {
	t.Helper()
	res, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("result = %T %v, want an object", result, result)
	}
	raw, ok := res["changes"].([]any)
	if !ok {
		t.Fatalf("changes = %T %v, want an array", res["changes"], res["changes"])
	}
	out := make([]map[string]any, 0, len(raw))
	for _, c := range raw {
		out = append(out, c.(map[string]any))
	}
	lost, _ := res["lost"].(float64)
	return out, lost
}

func wantError(t *testing.T, r rpcResp, code float64, message string) {
	t.Helper()
	if r.Error == nil {
		t.Fatalf("result %v, want error %v %q", r.Result, code, message)
	}
	if r.Error["code"] != code || r.Error["message"] != message {
		t.Fatalf("error = %v, want code %v message %q", r.Error, code, message)
	}
}

func TestValueChangeSubscribeShape(t *testing.T) {
	s := newVCServer(t, vcOpts{})
	id := s.subscribe(t, nil)
	if !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(id) {
		t.Fatalf("client = %q, want a non-zero string of digits", id)
	}
	// Default ids are "sysvars": a later variable change is delivered.
	s.state.AddSystemVariable("Temp", "FLOAT", 0.0, state.AddSystemVariableOpts{})
	s.state.SetSystemVariable("Temp", 21.5)
	changes, lost := s.poll(t, id)
	if len(changes) != 1 || lost != 0 {
		t.Fatalf("poll = %v lost %v, want one change", changes, lost)
	}
	sv, _ := s.state.SystemVariable("Temp")
	c := changes[0]
	if c["id"] != jsonString(sv.ID) || c["value"] != 21.5 {
		t.Fatalf("change = %v, want id %q value 21.5", c, jsonString(sv.ID))
	}
	tm, _ := c["time"].(string)
	if _, err := time.ParseInLocation("2006-01-02 15:04:05", tm, time.Local); err != nil {
		t.Fatalf("time = %q: %v", tm, err)
	}
}

func jsonString(id int) string {
	b, _ := json.Marshal(id)
	return string(b)
}

func TestValueChangeInvalidArguments(t *testing.T) {
	s := newVCServer(t, vcOpts{})
	wantError(t, s.call(t, "ValueChange.subscribe", map[string]any{"ids": "abc"}), 406, "invalid argument (ids: abc)")
	wantError(t, s.call(t, "ValueChange.subscribe", map[string]any{"ids": "12,x1"}), 406, "invalid argument (ids: x1)")
	wantError(t, s.call(t, "ValueChange.subscribe", map[string]any{"ids": " , "}), 406, "invalid argument (ids)")
	wantError(t, s.call(t, "ValueChange.subscribe", map[string]any{"maxWait": "x"}), 406, "invalid argument (maxWait: x)")
	wantError(t, s.call(t, "ValueChange.subscribe", map[string]any{"minWait": -1}), 406, "invalid argument (minWait: -1)")
	wantError(t, s.call(t, "ValueChange.poll", map[string]any{"client": "abc"}), 404, "unknown client")
	wantError(t, s.call(t, "ValueChange.poll", map[string]any{"client": "123"}), 404, "unknown client")
	// Accepted forms: CSV, an array of numbers and strings, digit strings.
	s.subscribe(t, map[string]any{"ids": "sysvars, 7957\t12"})
	s.subscribe(t, map[string]any{"ids": []any{40, "41"}})
	s.subscribe(t, map[string]any{"ids": []any{}})
	s.subscribe(t, map[string]any{"maxWait": "3000", "minWait": "0"})
}

func TestValueChangeWaitClamps(t *testing.T) {
	s := newVCServer(t, vcOpts{})
	id := s.subscribe(t, map[string]any{"maxWait": 90000, "minWait": 70000})
	maxWait, minWait, ok := s.handlers.ValueChange.ClientWaits(id)
	if !ok || maxWait != 60*time.Second || minWait != 60*time.Second {
		t.Fatalf("waits = %v/%v, want 60s/60s", maxWait, minWait)
	}
	id = s.subscribe(t, map[string]any{"maxWait": 1000, "minWait": 5000})
	if maxWait, minWait, _ = s.handlers.ValueChange.ClientWaits(id); maxWait != time.Second || minWait != time.Second {
		t.Fatalf("waits = %v/%v, want minWait clamped to maxWait 1s", maxWait, minWait)
	}
	id = s.subscribe(t, nil)
	if maxWait, minWait, _ = s.handlers.ValueChange.ClientWaits(id); maxWait != 30*time.Second || minWait != 0 {
		t.Fatalf("default waits = %v/%v, want 30s/0", maxWait, minWait)
	}
}

func TestValueChangeEmptyPollAndWake(t *testing.T) {
	s := newVCServer(t, vcOpts{})
	s.state.AddSystemVariable("Temp", "FLOAT", 0.0, state.AddSystemVariableOpts{})
	id := s.subscribe(t, map[string]any{"maxWait": 100})
	start := time.Now()
	changes, _ := s.poll(t, id)
	if d := time.Since(start); len(changes) != 0 || d < 100*time.Millisecond {
		t.Fatalf("empty poll = %v after %v, want empty after maxWait", changes, d)
	}

	id = s.subscribe(t, map[string]any{"maxWait": 5000})
	go func() {
		time.Sleep(50 * time.Millisecond)
		s.state.SetSystemVariable("Temp", 1.0)
		s.state.SetSystemVariable("Temp", 1.0)
		s.state.SetSystemVariable("Temp", 2.0)
	}()
	start = time.Now()
	changes, _ = s.poll(t, id)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("poll took %v, want it woken by the change", d)
	}
	// The poll may answer after the first write already; collect the rest.
	for len(changes) < 3 {
		more, _ := s.poll(t, id)
		if len(more) == 0 {
			break
		}
		changes = append(changes, more...)
	}
	got := make([]any, 0, len(changes))
	for _, c := range changes {
		got = append(got, c["value"])
	}
	if len(got) != 3 || got[0] != 1.0 || got[1] != 1.0 || got[2] != 2.0 {
		t.Fatalf("values = %v, want [1 1 2] (same value counts, nothing coalesced)", got)
	}
}

func TestValueChangeMinWait(t *testing.T) {
	s := newVCServer(t, vcOpts{})
	s.state.AddSystemVariable("Temp", "FLOAT", 0.0, state.AddSystemVariableOpts{})
	id := s.subscribe(t, map[string]any{"maxWait": 5000, "minWait": 200})
	go func() {
		time.Sleep(30 * time.Millisecond)
		s.state.SetSystemVariable("Temp", 1.0)
		time.Sleep(50 * time.Millisecond)
		s.state.SetSystemVariable("Temp", 2.0)
	}()
	start := time.Now()
	changes, _ := s.poll(t, id)
	if d := time.Since(start); d < 200*time.Millisecond || d > time.Second {
		t.Fatalf("poll took %v, want ~230ms", d)
	}
	if len(changes) != 2 {
		t.Fatalf("changes = %v, want both collected during minWait", changes)
	}
}

func TestValueChangeTwoClientsAndTakeover(t *testing.T) {
	s := newVCServer(t, vcOpts{})
	s.state.AddSystemVariable("Flag", "BOOL", false, state.AddSystemVariableOpts{})
	a := s.subscribe(t, map[string]any{"maxWait": 100})
	b := s.subscribe(t, map[string]any{"maxWait": 100})
	s.state.SetSystemVariable("Flag", true)
	for _, id := range []string{a, b} {
		if changes, _ := s.poll(t, id); len(changes) != 1 || changes[0]["value"] != true {
			t.Fatalf("client %s: %v, want the change", id, changes)
		}
	}

	id := s.subscribe(t, map[string]any{"maxWait": 5000})
	first := make(chan []map[string]any, 1)
	go func() {
		changes, _ := s.poll(t, id)
		first <- changes
	}()
	time.Sleep(50 * time.Millisecond)
	second := make(chan []map[string]any, 1)
	go func() {
		changes, _ := s.poll(t, id)
		second <- changes
	}()
	select {
	case changes := <-first:
		if len(changes) != 0 {
			t.Fatalf("superseded poll = %v, want empty", changes)
		}
	case <-time.After(time.Second):
		t.Fatal("first poll did not return when the second started")
	}
	s.state.SetSystemVariable("Flag", false)
	select {
	case changes := <-second:
		if len(changes) != 1 {
			t.Fatalf("second poll = %v, want the change", changes)
		}
	case <-time.After(time.Second):
		t.Fatal("second poll did not receive the change")
	}
}

func TestValueChangeSessionBindingAndUnsubscribe(t *testing.T) {
	s := newVCServer(t, vcOpts{})
	id := s.subscribe(t, map[string]any{"maxWait": 100})
	other := s.login(t)
	wantError(t, callWithSid(t, s.base, "ValueChange.poll", map[string]any{"client": id}, 1, other), 404, "unknown client")

	r := s.call(t, "ValueChange.unsubscribe", map[string]any{"client": id})
	if r.Error != nil || r.Result != true {
		t.Fatalf("unsubscribe = %+v, want true", r)
	}
	wantError(t, s.call(t, "ValueChange.poll", map[string]any{"client": id}), 404, "unknown client")
	wantError(t, s.call(t, "ValueChange.unsubscribe", map[string]any{"client": id}), 404, "unknown client")
}

func TestValueChangeExpiry(t *testing.T) {
	s := newVCServer(t, vcOpts{})
	s.handlers.ValueChange.MinExpiry = 0
	a := s.subscribe(t, map[string]any{"maxWait": 20})
	b := s.subscribe(t, map[string]any{"maxWait": 20})
	time.Sleep(80 * time.Millisecond)
	wantError(t, s.call(t, "ValueChange.poll", map[string]any{"client": a}), 404, "unknown client")
	r := s.call(t, "ValueChange.unsubscribe", map[string]any{"client": b})
	if r.Error != nil || r.Result != false {
		t.Fatalf("unsubscribe of an expired client = %+v, want false", r)
	}
	wantError(t, s.call(t, "ValueChange.unsubscribe", map[string]any{"client": b}), 404, "unknown client")
}

func TestValueChangeClientLimit(t *testing.T) {
	for _, model := range []bool{false, true} {
		s := newVCServer(t, vcOpts{ccuErrorModel: model})
		for range 16 {
			s.subscribe(t, nil)
		}
		r := s.call(t, "ValueChange.subscribe", nil)
		wantError(t, r, 409, "no free client")
		if model && r.Error["name"] != "JSONRPCError" {
			t.Fatalf("CCU error model: error = %v, want name JSONRPCError", r.Error)
		}
	}
}

func TestValueChangeOverflow(t *testing.T) {
	s := newVCServer(t, vcOpts{})
	s.state.AddSystemVariable("N", "FLOAT", 0.0, state.AddSystemVariableOpts{})
	id := s.subscribe(t, map[string]any{"maxWait": 50})
	for i := range 700 {
		s.state.SetSystemVariable("N", float64(i))
	}
	changes, lost := s.poll(t, id)
	if len(changes) != 499 || lost != 201 {
		t.Fatalf("poll = %d changes lost %v, want 499 lost 201", len(changes), lost)
	}
	if changes[0]["value"] != 201.0 || changes[498]["value"] != 699.0 {
		t.Fatalf("kept %v..%v, want the newest 201..699", changes[0]["value"], changes[498]["value"])
	}
	if changes, lost = s.poll(t, id); len(changes) != 0 || lost != 0 {
		t.Fatalf("next poll = %v lost %v, want empty", changes, lost)
	}
}

func TestValueChangeStructureChanges(t *testing.T) {
	s := newVCServer(t, vcOpts{})
	id := s.subscribe(t, map[string]any{"maxWait": 50})
	created := s.call(t, "SysVar.createEnum", map[string]any{"name": "Modus", "valList": "a;b"})
	if created.Error != nil {
		t.Fatalf("createEnum: %v", created.Error)
	}
	s.call(t, "SysVar.setEnum", map[string]any{"name": "Modus", "valueList": "a;b;c"})
	s.call(t, "SysVar.deleteSysVarByName", map[string]any{"name": "Modus"})
	if changes, _ := s.poll(t, id); len(changes) != 0 {
		t.Fatalf("structure changes reported: %v", changes)
	}
	s.state.AddSystemVariable("Neu", "BOOL", false, state.AddSystemVariableOpts{})
	s.state.SetSystemVariable("Neu", true)
	if changes, _ := s.poll(t, id); len(changes) != 1 {
		t.Fatalf("set of a variable created after subscribe: %v, want one change", changes)
	}
}

func TestValueChangeGetValuesAndTyping(t *testing.T) {
	s := newVCServer(t, vcOpts{})
	ids := map[string]int{}
	for name, def := range map[string]struct {
		typ   string
		value any
	}{
		"bool":      {"BOOL", true},
		"boolStr":   {"BOOL", "1"},
		"alarm":     {"ALARM", false},
		"float":     {"FLOAT", 21.5},
		"floatStr":  {"FLOAT", "3.25"},
		"enum":      {"ENUM", 2},
		"string":    {"STRING", `hä <x> & "q"`},
		"notNumber": {"FLOAT", "n/a"},
	} {
		ids[name] = s.state.AddSystemVariable(name, def.typ, def.value, state.AddSystemVariableOpts{}).ID
	}
	want := map[string]any{
		"bool": true, "boolStr": true, "alarm": false, "float": 21.5, "floatStr": 3.25,
		"enum": 2.0, "string": `hä <x> & "q"`, "notNumber": "n/a",
	}
	id := s.subscribe(t, nil)
	r := s.call(t, "ValueChange.getValues", map[string]any{"client": id})
	if r.Error != nil {
		t.Fatalf("getValues: %v", r.Error)
	}
	changes, lost := decodeChanges(t, r.Result)
	if len(changes) != len(want) || lost != 0 {
		t.Fatalf("getValues = %v lost %v, want %d entries", changes, lost, len(want))
	}
	byID := map[string]map[string]any{}
	for _, c := range changes {
		if _, has := c["time"]; has {
			t.Fatalf("getValues entry carries a time: %v", c)
		}
		byID[c["id"].(string)] = c
	}
	for name, v := range want {
		c := byID[jsonString(ids[name])]
		if c == nil || c["value"] != v {
			t.Errorf("%s: entry %v, want value %#v", name, c, v)
		}
	}

	// ids narrows the answer to the named objects.
	r = s.call(t, "ValueChange.getValues", map[string]any{"client": id, "ids": jsonString(ids["float"])})
	if changes, _ = decodeChanges(t, r.Result); len(changes) != 1 || changes[0]["value"] != 21.5 {
		t.Fatalf("getValues(ids) = %v, want the float only", changes)
	}
	// The string travels as JSON text, unescaped.
	s.state.SetSystemVariable("string", `<&>"`)
	pollID := s.subscribe(t, map[string]any{"ids": jsonString(ids["string"]), "maxWait": 50})
	s.state.SetSystemVariable("string", `a<b>&"c"`)
	if changes, _ = s.poll(t, pollID); len(changes) != 1 || changes[0]["value"] != `a<b>&"c"` {
		t.Fatalf("poll = %v, want the string unescaped", changes)
	}
}

// A poll whose HTTP request was abandoned still runs server-side and
// consumes the change; the next poll is empty with lost 0 (measured).
func TestValueChangeAbortedPollConsumesChange(t *testing.T) {
	s := newVCServer(t, vcOpts{})
	s.state.AddSystemVariable("Temp", "FLOAT", 0.0, state.AddSystemVariableOpts{})
	id := s.subscribe(t, map[string]any{"maxWait": 300})

	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "1.1", "method": "ValueChange.poll", "id": 1,
		"params": map[string]any{"client": id, "_session_id_": s.sid},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/api/homematic.cgi", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("the request should have been cancelled")
	}
	time.Sleep(50 * time.Millisecond)
	s.state.SetSystemVariable("Temp", 7.0)
	time.Sleep(300 * time.Millisecond) // the abandoned poll ends server-side
	changes, lost := s.poll(t, id)
	if len(changes) != 0 || lost != 0 {
		t.Fatalf("poll after the abort = %v lost %v, want empty (the dead poll took the change)", changes, lost)
	}
}

func TestValueChangeStopWithWaitingPoll(t *testing.T) {
	s := newVCServer(t, vcOpts{})
	id := s.subscribe(t, map[string]any{"maxWait": 30000})
	var wg sync.WaitGroup
	wg.Go(func() {
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "1.1", "method": "ValueChange.poll", "id": 1,
			"params": map[string]any{"client": id, "_session_id_": s.sid},
		})
		resp, err := http.Post(s.base+"/api/homematic.cgi", "application/json", strings.NewReader(string(body)))
		if err == nil {
			resp.Body.Close()
		}
	})
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	if err := s.srv.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Stop took %v with a waiting poll, want < 1s", d)
	}
	wg.Wait()
}

func TestValueChangeListMethods(t *testing.T) {
	names := []string{"ValueChange.subscribe", "ValueChange.poll", "ValueChange.getValues", "ValueChange.unsubscribe"}
	listed := func(s *vcServer) map[string]map[string]any {
		r := s.call(t, "system.listMethods", nil)
		out := map[string]map[string]any{}
		for _, m := range r.Result.([]any) {
			entry := m.(map[string]any)
			out[entry["name"].(string)] = entry
		}
		return out
	}

	on := listed(newVCServer(t, vcOpts{}))
	for _, n := range names {
		if on[n] == nil || on[n]["level"] != "USER" || on[n]["info"] == "" {
			t.Errorf("%s: listMethods entry %v, want level USER with info", n, on[n])
		}
	}

	off := newVCServer(t, vcOpts{disabled: true})
	offList := listed(off)
	for _, n := range names {
		if offList[n] != nil {
			t.Errorf("%s listed although ValueChange is disabled", n)
		}
	}
	unknown := off.call(t, "No.suchMethod", nil)
	got := off.call(t, "ValueChange.subscribe", nil)
	if got.Error == nil || got.Error["code"] != unknown.Error["code"] {
		t.Fatalf("disabled subscribe = %+v, want the unknown-method error %v", got, unknown.Error)
	}
}
