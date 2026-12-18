// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ.

package litefake_test

import (
	"encoding/json"
	"net/http"
	"testing"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/value"
	"sukramj.dev/godevccu/pkg/litefake"
)

func ptr[T any](v T) *T { return &v } // T: any literal a test takes the address of.

// logicFixture is an imported number, an object made in Logic, an
// import without a serial, a read-only system value, a list, an alarm,
// and two programs, one not operable.
func logicFixture() *litefake.LogicOptions {
	return &litefake.LogicOptions{
		Variables: []litefake.LogicVariable{
			{
				Key: "temp", Name: "Temperatur", Type: litefake.LogicNumber, Unit: "°C",
				Min: ptr(-10.0), Max: ptr(40.0), Visible: true, Description: "Wohnzimmer",
				Origin: &litefake.LogicOrigin{RegaID: 1234, Serial: "3014F711A0001F"}, Value: 20.5,
			},
			{Key: "made-here", Name: "Neu", Type: litefake.LogicBool, Visible: true, Internal: true},
			{Key: "no-serial", Name: "Ohne", Type: litefake.LogicString, Origin: &litefake.LogicOrigin{RegaID: 77}},
			{Key: "sun-elevation", Name: "Sonnenhöhe", Type: litefake.LogicNumber, Unit: "°", ReadOnly: true, Visible: true},
			{Key: "mode", Name: "Modus", Type: litefake.LogicList, Entries: []string{"aus", "an", "auto"}, Visible: true},
			{Key: "alarm", Name: "Alarm", Type: litefake.LogicAlarm, Visible: true},
		},
		Programs: []litefake.LogicProgram{
			{Key: "morning", Name: "Morgens", Active: true, Operable: true, Visible: true, Origin: &litefake.LogicOrigin{RegaID: 1500, Serial: "3014F711A0001F"}},
			{Key: "locked", Name: "Gesperrt", Active: true, Visible: true},
		},
	}
}

func listLogicDevices(t *testing.T, f *litefake.Fake) map[string]value.Struct {
	t.Helper()
	res, err := rpcClient(t, f, litefake.LogicInterface, litefake.DefaultToken).Call(t.Context(), "listDevices", nil)
	if err != nil {
		t.Fatalf("listDevices: %v", err)
	}
	list, err := value.AsArray(res)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]value.Struct{}
	for _, e := range list {
		st, err := value.AsStruct(e)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := st.Get("ADDRESS")
		addr, _ := value.AsString(a)
		out[addr] = st
	}
	return out
}

func field(st value.Struct, name string) any {
	v, ok := st.Get(name)
	if !ok {
		return nil
	}
	return value.Go(v)
}

// TestLogicInterfaceIsListedAsAddon pins the interface row: Logic
// carries addon "logic", the radio interfaces no addon key at all.
func TestLogicInterfaceIsListedAsAddon(t *testing.T) {
	f := startFake(t, litefake.Options{Logic: logicFixture()})
	resp, body := get(t, f, "/api/rpc/v1/interfaces", litefake.DefaultToken)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("interfaces: %d", resp.StatusCode)
	}
	var rows []map[string]any
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, r := range rows {
		switch r["name"] {
		case litefake.LogicInterface:
			seen = true
			if r["addon"] != litefake.LogicAddon || r["running"] != true || r["url_path"] != "/api/rpc/v1/xmlrpc/Logic" {
				t.Errorf("Logic row %v, want addon logic, running, the proxy path", r)
			}
		default:
			if _, has := r["addon"]; has {
				t.Errorf("radio row %v carries addon", r)
			}
		}
	}
	if !seen {
		t.Fatalf("no Logic row in %s", body)
	}
}

// TestLogicDescribesObjectsAsTheAddOnDoes pins the device and paramset
// descriptions: the LOGIC_* fields on imported objects only (the serial
// only when known), the value channel's type and FLAGS, and VALUE's
// type, operations, unit, limits and list.
func TestLogicDescribesObjectsAsTheAddOnDoes(t *testing.T) {
	f := startFake(t, litefake.Options{Logic: logicFixture()})
	devs := listLogicDevices(t, f)
	if len(devs) != 8*3 {
		t.Fatalf("listDevices has %d descriptions, want 24 (8 objects × device + 2 channels)", len(devs))
	}

	temp := devs["var-temp"]
	if field(temp, "TYPE") != litefake.LogicTypeVariable || field(temp, "INTERFACE") != litefake.LogicInterface {
		t.Errorf("var-temp type/interface: %v / %v", field(temp, "TYPE"), field(temp, "INTERFACE"))
	}
	if field(temp, litefake.LogicFieldRegaID) != 1234 || field(temp, litefake.LogicFieldRegaSerial) != "3014F711A0001F" || field(temp, litefake.LogicFieldDescription) != "Wohnzimmer" {
		t.Errorf("var-temp origin fields: %v %v %v", field(temp, litefake.LogicFieldRegaID), field(temp, litefake.LogicFieldRegaSerial), field(temp, litefake.LogicFieldDescription))
	}
	if hasField(devs["var-made-here"], litefake.LogicFieldRegaID) {
		t.Error("an object made in Logic carries LOGIC_REGA_ID")
	}
	noSerial := devs["var-no-serial"]
	if hasField(noSerial, litefake.LogicFieldRegaSerial) || field(noSerial, litefake.LogicFieldRegaID) != 77 {
		t.Errorf("an import without serial: id %v, serial present %v", field(noSerial, litefake.LogicFieldRegaID), hasField(noSerial, litefake.LogicFieldRegaSerial))
	}
	if ch := devs["var-temp:1"]; field(ch, "TYPE") != "VARIABLE" || field(ch, "FLAGS") != 1 {
		t.Errorf("var-temp:1 type/flags: %v / %v", field(ch, "TYPE"), field(ch, "FLAGS"))
	}
	if ch := devs["var-made-here:1"]; field(ch, "FLAGS") != 3 {
		t.Errorf("visible+internal FLAGS %v, want 3", field(ch, "FLAGS"))
	}
	if ch := devs["var-alarm:1"]; field(ch, "TYPE") != "ALARM" {
		t.Errorf("alarm channel type %v", field(ch, "TYPE"))
	}
	if ch := devs["prg-morning:1"]; field(ch, "TYPE") != "PROGRAM" {
		t.Errorf("program channel type %v", field(ch, "TYPE"))
	}
	if field(devs["prg-morning"], "TYPE") != litefake.LogicTypeProgram {
		t.Errorf("program device type %v", field(devs["prg-morning"], "TYPE"))
	}

	c := rpcClient(t, f, litefake.LogicInterface, litefake.DefaultToken)
	desc := func(addr string) map[string]any {
		t.Helper()
		res, err := c.Call(t.Context(), "getParamsetDescription", []value.Value{value.String(addr), value.String("VALUES")})
		if err != nil {
			t.Fatalf("getParamsetDescription %s: %v", addr, err)
		}
		m, _ := value.Go(res).(map[string]any)
		return m
	}
	v, _ := desc("var-temp:1")["VALUE"].(map[string]any)
	if v["TYPE"] != "FLOAT" || v["OPERATIONS"] != 7 || v["UNIT"] != "°C" || v["MIN"] != -10.0 || v["MAX"] != 40.0 {
		t.Errorf("var-temp VALUE %v", v)
	}
	ro, _ := desc("var-sun-elevation:1")["VALUE"].(map[string]any)
	if ro["OPERATIONS"] != 5 {
		t.Errorf("read-only VALUE operations %v, want 5", ro["OPERATIONS"])
	}
	enum, _ := desc("var-mode:1")["VALUE"].(map[string]any)
	if enum["TYPE"] != "ENUM" || enum["MAX"] != 2 {
		t.Errorf("list VALUE %v", enum)
	}
	alarm := desc("var-alarm:1")
	for _, k := range []string{"VALUE", "ACKNOWLEDGE", "COUNT", "FIRST", "LAST"} {
		if _, ok := alarm[k]; !ok {
			t.Errorf("alarm paramset lacks %s: %v", k, alarm)
		}
	}
	prg := desc("prg-locked:1")
	for _, k := range []string{"ACTIVE", "RUN", "RUN_THEN", "LAST_RUN"} {
		if _, ok := prg[k]; !ok {
			t.Errorf("program paramset lacks %s", k)
		}
	}
	if run, _ := prg["RUN_THEN"].(map[string]any); run["OPERATIONS"] != 0 {
		t.Errorf("a program that is not operable has RUN_THEN operations %v, want 0", run["OPERATIONS"])
	}

	res, err := c.Call(t.Context(), "getValue", []value.Value{value.String("var-mode:1"), value.String("VALUE")})
	if err != nil || value.Go(res) != 0 {
		t.Errorf("list VALUE reads %v (%v), want index 0", res, err)
	}
}

func hasField(st value.Struct, name string) bool {
	_, ok := st.Get(name)
	return ok
}

// TestLogicWritesFromOutsideAreChecked pins the write path: an accepted
// write is an event on the stream, a list takes its index, a read-only
// value and a program that is not operable answer fault -6, RUN_THEN is
// recorded as such.
func TestLogicWritesFromOutsideAreChecked(t *testing.T) {
	f := startFake(t, litefake.Options{Logic: logicFixture()})
	s, resp := openStream(t, f, litefake.DefaultToken, "type=event&interface=Logic", "")
	if s == nil {
		t.Fatalf("events: %d", resp.StatusCode)
	}
	readHello(t, s)
	c := rpcClient(t, f, litefake.LogicInterface, litefake.DefaultToken)

	if _, err := c.Call(t.Context(), "setValue", []value.Value{value.String("var-temp:1"), value.String("VALUE"), value.Double(21.5)}); err != nil {
		t.Fatalf("setValue: %v", err)
	}
	ev := decode[eventPayload](t, s.nextMessage(t, waitFrame).data)
	if ev.Address != "var-temp:1" || ev.Key != "VALUE" || string(ev.Value) != "21.5" {
		t.Errorf("event %+v, want var-temp:1 VALUE 21.5", ev)
	}

	if _, err := c.Call(t.Context(), "setValue", []value.Value{value.String("var-mode:1"), value.String("VALUE"), value.Int(2)}); err != nil {
		t.Fatalf("setValue list: %v", err)
	}
	if got, _ := f.LogicValue("mode"); got != "auto" {
		t.Errorf("list value %v, want auto", got)
	}

	_, err := c.Call(t.Context(), "setValue", []value.Value{value.String("var-sun-elevation:1"), value.String("VALUE"), value.Double(3)})
	if fl := asFault(t, err); fl.Code != hmrpc.FaultOperationUnsupported {
		t.Errorf("read-only write fault %d, want -6", fl.Code)
	}
	_, err = c.Call(t.Context(), "setValue", []value.Value{value.String("var-temp:1"), value.String("VALUE"), value.Double(99)})
	if fl := asFault(t, err); fl.Code != hmrpc.FaultInvalidParameter {
		t.Errorf("out-of-limits write fault %d, want -5", fl.Code)
	}
	_, err = c.Call(t.Context(), "setValue", []value.Value{value.String("prg-locked:1"), value.String("RUN_THEN"), value.Bool(true)})
	if fl := asFault(t, err); fl.Code != hmrpc.FaultOperationUnsupported {
		t.Errorf("RUN_THEN on a program that is not operable: fault %d, want -6", fl.Code)
	}
	if _, err := c.Call(t.Context(), "setValue", []value.Value{value.String("prg-morning:1"), value.String("RUN_THEN"), value.Bool(true)}); err != nil {
		t.Fatalf("RUN_THEN: %v", err)
	}
	if runs := f.LogicRuns(); len(runs) != 1 || runs[0] != (litefake.LogicRun{Key: "morning", Then: true}) {
		t.Errorf("runs %+v, want one RUN_THEN of morning", runs)
	}
	if _, err := c.Call(t.Context(), "setValue", []value.Value{value.String("prg-morning:1"), value.String("ACTIVE"), value.Bool(false)}); err != nil {
		t.Fatalf("ACTIVE: %v", err)
	}
	if ev := decode[eventPayload](t, s.nextMessage(t, waitFrame).data); ev.Address != "var-mode:1" {
		t.Errorf("second event %+v, want the list write", ev)
	}
	if ev := decode[eventPayload](t, s.nextMessage(t, waitFrame).data); ev.Address != "prg-morning:1" || ev.Key != "ACTIVE" || string(ev.Value) != "false" {
		t.Errorf("third event %+v, want prg-morning:1 ACTIVE false", ev)
	}
}

// TestLogicAlarmCountsAndAcknowledges pins the alarm datapoints: true
// from false starts at COUNT 1, true again counts up, ACKNOWLEDGE writes
// false and leaves the counter.
func TestLogicAlarmCountsAndAcknowledges(t *testing.T) {
	f := startFake(t, litefake.Options{Logic: logicFixture()})
	c := rpcClient(t, f, litefake.LogicInterface, litefake.DefaultToken)
	count := func() any {
		t.Helper()
		res, err := c.Call(t.Context(), "getValue", []value.Value{value.String("var-alarm:1"), value.String("COUNT")})
		if err != nil {
			t.Fatal(err)
		}
		return value.Go(res)
	}
	for range 2 {
		if err := f.SetLogicValue("alarm", true); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(); n != 2 {
		t.Errorf("COUNT after two raises %v, want 2", n)
	}
	if _, err := c.Call(t.Context(), "setValue", []value.Value{value.String("var-alarm:1"), value.String("ACKNOWLEDGE"), value.Bool(true)}); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.LogicValue("alarm"); v != false {
		t.Errorf("alarm after ACKNOWLEDGE %v, want false", v)
	}
	if n := count(); n != 2 {
		t.Errorf("COUNT after ACKNOWLEDGE %v, want 2", n)
	}
}

// TestLogicAttachAndDetachWhileRunning pins the runtime install: the
// stream reports added then up and the add-on's devices as newDevices;
// removal reports removed and the proxy no longer knows the interface.
func TestLogicAttachAndDetachWhileRunning(t *testing.T) {
	f := startFake(t, litefake.Options{})
	s, resp := openStream(t, f, litefake.DefaultToken, "type=interface,newDevices&interface=Logic", "")
	if s == nil {
		t.Fatalf("events: %d", resp.StatusCode)
	}
	readHello(t, s)
	if err := f.AttachLogic(t.Context(), *logicFixture()); err != nil {
		t.Fatalf("AttachLogic: %v", err)
	}
	type ifaceMsg struct {
		Interface string `json:"interface"`
		State     string `json:"state"`
	}
	added := s.nextMessage(t, waitFrame)
	if m := decode[ifaceMsg](t, added.data); added.event != "interface" || m.State != "added" {
		t.Fatalf("first message %s %s, want interface added", added.event, added.data)
	}
	// up and newDevices race: up follows the init answer, newDevices the
	// process's greeting after it.
	seen := map[string]bool{}
	for range 2 {
		fr := s.nextMessage(t, waitFrame)
		switch fr.event {
		case "interface":
			if m := decode[ifaceMsg](t, fr.data); m.State == "up" {
				seen["up"] = true
			}
		case "newDevices":
			d := decode[struct {
				Addresses []string `json:"addresses"`
			}](t, fr.data)
			if len(d.Addresses) == 24 {
				seen["newDevices"] = true
			}
		}
	}
	if !seen["up"] || !seen["newDevices"] {
		t.Fatalf("after added: %v, want up and newDevices with 24 addresses", seen)
	}

	if err := f.DetachLogic(t.Context()); err != nil {
		t.Fatalf("DetachLogic: %v", err)
	}
	removed := s.nextMessage(t, waitFrame)
	if m := decode[ifaceMsg](t, removed.data); m.State != "removed" {
		t.Errorf("after detach %s, want removed", removed.data)
	}
	r, body := rawRPC(t, f, litefake.LogicInterface, litefake.DefaultToken, "listDevices")
	if r.StatusCode != http.StatusNotFound {
		t.Errorf("proxy after detach: %d %s, want 404", r.StatusCode, body)
	}
}

// nextAfterGreeting returns the next message, skipping the process's
// greeting: the newDevices of the whole catalogue it sends after the
// subscriber's init, which [litefake.Start] does not wait for, so it may
// reach a stream opened after Start returned.
func nextAfterGreeting(t *testing.T, s *sseStream) frame {
	t.Helper()
	for {
		fr := s.nextMessage(t, waitFrame)
		if fr.event == "newDevices" && len(decode[struct {
			Addresses []string `json:"addresses"`
		}](t, fr.data).Addresses) == 24 {
			continue
		}
		return fr
	}
}

// TestLogicAnnouncesChangedObjects pins sync: another origin is
// updateDevice with hint 0, another shape deleteDevices then newDevices,
// a deleted object deleteDevices; the names follow in the metadata.
func TestLogicAnnouncesChangedObjects(t *testing.T) {
	f := startFake(t, litefake.Options{Logic: logicFixture()})
	if got := f.Meta().Snapshot().Objects["Logic.var-temp"].Name; got != "Temperatur" {
		t.Errorf("meta name of Logic.var-temp %q, want Temperatur", got)
	}
	if got := f.Meta().Snapshot().Objects["Logic.var-temp:0"].Name; got != "Temperatur:0" {
		t.Errorf("meta name of Logic.var-temp:0 %q", got)
	}
	s, resp := openStream(t, f, litefake.DefaultToken, "type=updateDevice,newDevices,deleteDevices&interface=Logic", "")
	if s == nil {
		t.Fatalf("events: %d", resp.StatusCode)
	}
	readHello(t, s)
	type devs struct {
		Addresses []string `json:"addresses"`
		Hint      *int     `json:"hint"`
	}

	v := logicFixture().Variables[0]
	v.Origin = &litefake.LogicOrigin{RegaID: 1234, Serial: "OTHERSERIAL"}
	v.Name = "Temperatur neu"
	if err := f.PutLogicVariable(v); err != nil {
		t.Fatal(err)
	}
	next := func() frame {
		t.Helper()
		return nextAfterGreeting(t, s)
	}
	fr := next()
	if d := decode[devs](t, fr.data); fr.event != "updateDevice" || len(d.Addresses) != 1 || d.Addresses[0] != "var-temp" || d.Hint == nil || *d.Hint != 0 {
		t.Errorf("origin change: %s %s, want updateDevice var-temp hint 0", fr.event, fr.data)
	}
	if got := f.Meta().Snapshot().Objects["Logic.var-temp"].Name; got != "Temperatur neu" {
		t.Errorf("renamed meta name %q", got)
	}

	v.Max = ptr(50.0)
	if err := f.PutLogicVariable(v); err != nil {
		t.Fatal(err)
	}
	del, add := next(), next()
	if del.event != "deleteDevices" || add.event != "newDevices" {
		t.Errorf("shape change: %s then %s, want deleteDevices then newDevices", del.event, add.event)
	}

	if err := f.DeleteLogicObject("prg-locked"); err != nil {
		t.Fatal(err)
	}
	fr = next()
	if d := decode[devs](t, fr.data); fr.event != "deleteDevices" || len(d.Addresses) != 3 || d.Addresses[0] != "prg-locked" {
		t.Errorf("delete: %s %s", fr.event, fr.data)
	}
	if _, ok := f.Meta().Snapshot().Objects["Logic.prg-locked"]; ok {
		t.Error("the deleted program's name stays in the metadata")
	}
}

// systemValueFixture is a known sun azimuth, a sun elevation and a
// service-message count without a value (not known), the number of
// alarm messages without a value (always known), and a plain number.
func systemValueFixture() *litefake.LogicOptions {
	return &litefake.LogicOptions{Variables: []litefake.LogicVariable{
		{Key: litefake.LogicSystemSunAzimuth, Name: "Sonnenazimut", Type: litefake.LogicNumber, Visible: true, Value: 180.0},
		{Key: litefake.LogicSystemSunElevation, Name: "Sonnenhöhe", Type: litefake.LogicNumber, Visible: true, Value: 30.0},
		{Key: litefake.LogicSystemServiceMessages, Name: "Servicemeldungen", Type: litefake.LogicNumber, Visible: true},
		{Key: litefake.LogicSystemAlarmMessages, Name: "Alarmmeldungen", Type: litefake.LogicNumber, Visible: true},
		{Key: "temp", Name: "Temperatur", Type: litefake.LogicNumber, Visible: true, Value: 20.5},
	}}
}

func getLogicValue(t *testing.T, c *rpcXMLClient, addr, name string) any {
	t.Helper()
	res, err := c.Call(t.Context(), "getValue", []value.Value{value.String(addr), value.String(name)})
	if err != nil {
		t.Fatalf("getValue %s %s: %v", addr, name, err)
	}
	return value.Go(res)
}

// TestLogicSystemValueDescribesValueKnown pins VALUE_KNOWN in the
// paramset description: on system values only, BOOL, read and event,
// tab order 1; a system value's VALUE is read-only without ReadOnly.
func TestLogicSystemValueDescribesValueKnown(t *testing.T) {
	f := startFake(t, litefake.Options{Logic: systemValueFixture()})
	c := rpcClient(t, f, litefake.LogicInterface, litefake.DefaultToken)
	desc := func(addr string) map[string]any {
		t.Helper()
		res, err := c.Call(t.Context(), "getParamsetDescription", []value.Value{value.String(addr), value.String("VALUES")})
		if err != nil {
			t.Fatalf("getParamsetDescription %s: %v", addr, err)
		}
		m, _ := value.Go(res).(map[string]any)
		return m
	}
	sun := desc("var-sun-azimuth:1")
	known, _ := sun["VALUE_KNOWN"].(map[string]any)
	want := map[string]any{
		"ID": "VALUE_KNOWN", "TYPE": "BOOL", "OPERATIONS": 5, "FLAGS": 1, "TAB_ORDER": 1,
		"MIN": false, "MAX": true, "DEFAULT": false, "UNIT": "",
	}
	if len(known) != len(want) {
		t.Errorf("VALUE_KNOWN description %v, want %v", known, want)
	}
	for k, w := range want {
		if known[k] != w {
			t.Errorf("VALUE_KNOWN %s = %v, want %v", k, known[k], w)
		}
	}
	if v, _ := sun["VALUE"].(map[string]any); v["OPERATIONS"] != 5 {
		t.Errorf("system value VALUE operations %v, want 5", v["OPERATIONS"])
	}
	if _, has := desc("var-temp:1")["VALUE_KNOWN"]; has {
		t.Error("a variable that is no system value carries VALUE_KNOWN")
	}

	_, err := c.Call(t.Context(), "setValue", []value.Value{value.String("var-sun-azimuth:1"), value.String("VALUE_KNOWN"), value.Bool(false)})
	if fl := asFault(t, err); fl.Code != hmrpc.FaultOperationUnsupported {
		t.Errorf("VALUE_KNOWN write fault %d, want -6", fl.Code)
	}

	bad, err := litefake.Start(t.Context(), litefake.Options{Logic: &litefake.LogicOptions{Variables: []litefake.LogicVariable{
		{Key: litefake.LogicSystemDutyCycle, Type: litefake.LogicBool},
	}}})
	if err == nil {
		_ = bad.Close()
		t.Error("a system value that is no number was accepted")
	}
}

// TestLogicSystemValueReadsValueKnown pins getValue and getParamset:
// VALUE_KNOWN is whether the value is known, a value that is not known
// reads 0, the number of alarm messages is known without a value.
func TestLogicSystemValueReadsValueKnown(t *testing.T) {
	f := startFake(t, litefake.Options{Logic: systemValueFixture()})
	c := rpcClient(t, f, litefake.LogicInterface, litefake.DefaultToken)
	for addr, want := range map[string]bool{"var-sun-azimuth:1": true, "var-service-messages:1": false, "var-alarm-messages:1": true} {
		if got := getLogicValue(t, c, addr, "VALUE_KNOWN"); got != want {
			t.Errorf("%s VALUE_KNOWN %v, want %v", addr, got, want)
		}
	}
	if got := getLogicValue(t, c, "var-service-messages:1", "VALUE"); got != 0.0 {
		t.Errorf("unknown VALUE reads %v, want 0", got)
	}
	if got, _ := f.LogicValue(litefake.LogicSystemServiceMessages); got != nil {
		t.Errorf("LogicValue of an unknown system value %v, want nil", got)
	}
	res, err := c.Call(t.Context(), "getParamset", []value.Value{value.String("var-service-messages:1"), value.String("VALUES")})
	if err != nil {
		t.Fatalf("getParamset: %v", err)
	}
	if m, _ := value.Go(res).(map[string]any); m["VALUE"] != 0.0 || m["VALUE_KNOWN"] != false || len(m) != 2 {
		t.Errorf("getParamset %v, want VALUE 0 and VALUE_KNOWN false", m)
	}
	if err := f.ForgetLogicValue(litefake.LogicSystemServiceMessages); err == nil {
		t.Error("ForgetLogicValue took a system value the add-on never forgets")
	}
}

// TestLogicSystemValueKnownTransition pins the events: VALUE then
// VALUE_KNOWN in one multicall (one batch) when a system value goes
// unknown and known again; forgetting an unknown value and setting the
// same known value again are no events.
func TestLogicSystemValueKnownTransition(t *testing.T) {
	f := startFake(t, litefake.Options{Logic: systemValueFixture()})
	s, resp := openStream(t, f, litefake.DefaultToken, "type=event&interface=Logic", "")
	if s == nil {
		t.Fatalf("events: %d", resp.StatusCode)
	}
	readHello(t, s)
	c := rpcClient(t, f, litefake.LogicInterface, litefake.DefaultToken)
	pair := func(step, wantValue, wantKnown string) uint64 {
		t.Helper()
		first := decode[eventPayload](t, s.nextMessage(t, waitFrame).data)
		second := decode[eventPayload](t, s.nextMessage(t, waitFrame).data)
		if first.Address != "var-sun-azimuth:1" || first.Key != "VALUE" || string(first.Value) != wantValue {
			t.Errorf("%s: first event %+v, want VALUE %s", step, first, wantValue)
		}
		if second.Address != "var-sun-azimuth:1" || second.Key != "VALUE_KNOWN" || string(second.Value) != wantKnown {
			t.Errorf("%s: second event %+v, want VALUE_KNOWN %s", step, second, wantKnown)
		}
		if first.Batch != second.Batch {
			t.Errorf("%s: VALUE in batch %d, VALUE_KNOWN in %d, want one multicall", step, first.Batch, second.Batch)
		}
		return first.Batch
	}

	if err := f.ForgetLogicValue(litefake.LogicSystemSunAzimuth); err != nil {
		t.Fatal(err)
	}
	forgot := pair("unknown", "0", "false")
	if got := getLogicValue(t, c, "var-sun-azimuth:1", "VALUE_KNOWN"); got != false {
		t.Errorf("VALUE_KNOWN after forgetting %v, want false", got)
	}
	if got := getLogicValue(t, c, "var-sun-azimuth:1", "VALUE"); got != 0.0 {
		t.Errorf("VALUE after forgetting %v, want 0", got)
	}
	if err := f.ForgetLogicValue(litefake.LogicSystemSunAzimuth); err != nil {
		t.Fatal(err)
	}

	if err := f.SetLogicValue(litefake.LogicSystemSunAzimuth, 12.5); err != nil {
		t.Fatal(err)
	}
	known := pair("known again", "12.5", "true")
	if known == forgot {
		t.Errorf("forgetting and setting share batch %d, want two multicalls", known)
	}
	if got := getLogicValue(t, c, "var-sun-azimuth:1", "VALUE_KNOWN"); got != true {
		t.Errorf("VALUE_KNOWN after setting %v, want true", got)
	}
	if err := f.SetLogicValue(litefake.LogicSystemSunAzimuth, 12.5); err != nil {
		t.Fatal(err)
	}
	if err := f.SetLogicValue(litefake.LogicSystemSunAzimuth, 13.0); err != nil {
		t.Fatal(err)
	}
	pair("moved", "13", "true")
}
