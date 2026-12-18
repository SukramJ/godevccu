// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ.

package litefake

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/value"
	"sukramj.dev/go-hmrpc/xmlrpc"
)

// The Logic add-on's interface.
//
// openccu-lite's Logic add-on (lite-addon-logic, MIT) serves the box's
// system variables and programs as devices of its own XML-RPC interface
// process "Logic", which occulited lists with addon "logic" and
// subscribes like a radio daemon. The fake models that process from the
// add-on's own interface code (lite-addon-logic internal/rpciface,
// devices.go and server.go at 0581dfb): one device per object, the
// address made of the object's key, values on channel :1, the import
// origin as LOGIC_* fields of the device description, names written to
// the metadata store under Logic.<address>. What the add-on's engine
// does beyond that (conditions, program blocks, computed values) is not
// modelled: a test sets values and LAST_RUN through the knobs below.

const (
	// LogicInterface is the interface name the Logic add-on declares.
	LogicInterface = "Logic"
	// LogicAddon is the add-on id /api/rpc/v1/interfaces reports for it.
	LogicAddon = "logic"
	// LogicTypeVariable and LogicTypeProgram are its device types.
	LogicTypeVariable = "LOGIC-VARIABLE"
	LogicTypeProgram  = "LOGIC-PROGRAM"
	// LogicFieldRegaID, LogicFieldRegaSerial and LogicFieldDescription
	// are the device-description fields of an imported object.
	LogicFieldRegaID      = "LOGIC_REGA_ID"
	LogicFieldRegaSerial  = "LOGIC_REGA_SERIAL"
	LogicFieldDescription = "LOGIC_DESCRIPTION"

	logicPrefixVar = "var-"
	logicPrefixPrg = "prg-"
	logicVersion   = "litefake-logic"
)

// The Logic add-on's system values: read-only numbers the add-on keeps
// (the number of alarm messages) or the system feeds (service messages,
// duty cycle, the sun's position). A variable with one of these keys is
// a system value (lite-addon-logic internal/model/set.go:17-44 at
// v1.0.0-beta.15).
const (
	LogicSystemAlarmMessages   = "alarm-messages"
	LogicSystemServiceMessages = "service-messages"
	LogicSystemDutyCycle       = "duty-cycle"
	LogicSystemSunAzimuth      = "sun-azimuth"
	LogicSystemSunElevation    = "sun-elevation"

	// logicParamKnown says whether a system value's VALUE is one; only
	// the system values have it (lite-addon-logic
	// internal/rpciface/devices.go:69-74 at v1.0.0-beta.15).
	logicParamKnown = "VALUE_KNOWN"
)

func logicIsSystemValue(key string) bool {
	switch key {
	case LogicSystemAlarmMessages, LogicSystemServiceMessages, LogicSystemDutyCycle, LogicSystemSunAzimuth, LogicSystemSunElevation:
		return true
	}
	return false
}

// Operations and channel flags as Homematic descriptions carry them.
const (
	logicOpRead  = 1
	logicOpWrite = 2
	logicOpEvent = 4

	logicFlagVisible  = 1
	logicFlagInternal = 2
)

// LogicVarType is a Logic variable's type.
type LogicVarType int

// The variable types: VALUE is BOOL for a bool and an alarm, FLOAT for a
// number, ENUM (by index) for a list, STRING for a string.
const (
	LogicBool LogicVarType = iota
	LogicAlarm
	LogicNumber
	LogicList
	LogicString
)

// LogicOrigin is where an imported object came from. An object made in
// Logic has none.
type LogicOrigin struct {
	// RegaID is the object's id in the source CCU's ReGa database.
	RegaID int
	// Serial is the source CCU's serial; empty when the import did not
	// know it, and then left out of the description.
	Serial string
}

// LogicVariable is one Logic variable.
//
// A variable whose key is a system value's (LogicSystemAlarmMessages
// and the others) is a system value, as on the add-on: it must be a
// LogicNumber, its VALUE is read-only whatever ReadOnly says, and it
// carries VALUE_KNOWN. Without a Value it starts not known, as the
// add-on's service messages, duty cycle and sun position do until they
// are fed; the number of alarm messages is always known
// (lite-addon-logic internal/engine/variables.go:455-464 at
// v1.0.0-beta.15).
type LogicVariable struct {
	// Key is the stable key; the device address is var-<Key>.
	Key  string
	Name string
	Type LogicVarType
	// Unit, Min and Max apply to a number; nil limits are open.
	Unit     string
	Min, Max *float64
	// Entries are a list's entries.
	Entries []string
	// FalseLabel and TrueLabel are a bool's own texts, if any.
	FalseLabel, TrueLabel string
	// ReadOnly marks a computed value or a helper's: its VALUE has no
	// write operation. A system value is read-only without it.
	ReadOnly bool
	// Visible and Internal are the value channel's FLAGS bits.
	Visible, Internal bool
	// Description reaches the device description only with an Origin,
	// as on the add-on.
	Description string
	Origin      *LogicOrigin
	// Value is the initial value: bool, float64, the entry (string) of a
	// list, or string. Nil means the type's default, and for a system
	// value other than the number of alarm messages: not known.
	Value any
}

// LogicProgram is one Logic program.
type LogicProgram struct {
	// Key is the stable key; the device address is prg-<Key>.
	Key         string
	Name        string
	Active      bool
	Operable    bool
	Visible     bool
	Internal    bool
	Description string
	Origin      *LogicOrigin
}

// LogicOptions is the object set the Logic process starts with.
type LogicOptions struct {
	Variables []LogicVariable
	Programs  []LogicProgram
}

// LogicRun is one RUN or RUN_THEN the process accepted.
type LogicRun struct {
	Key string
	// Then is true for RUN_THEN (the first THEN without the conditions).
	Then bool
}

// logicVar is a variable with its current state.
type logicVar struct {
	def   LogicVariable
	value any
	// unknown marks a system value that is not known: VALUE reads 0 and
	// VALUE_KNOWN false.
	unknown bool
	count   int
	first   time.Time
	last    time.Time
}

// logicPrg is a program with its current state.
type logicPrg struct {
	def     LogicProgram
	lastRun int
}

// logicParam is one datapoint's description.
type logicParam struct {
	name  string
	typ   string
	ops   int
	min   any
	max   any
	def   any
	unit  string
	list  []string
	order int
}

// logicDevice is one object as the interface describes it.
type logicDevice struct {
	address  string
	typ      string
	channel  string
	params   []logicParam
	flags    int
	firmware string
	origin   *LogicOrigin
	note     string
}

// logicProcess is the fake Logic interface process.
type logicProcess struct {
	fake *Fake
	srv  *httptest.Server

	mu      sync.Mutex
	vars    map[string]*logicVar
	prgs    map[string]*logicPrg
	devices map[string]*logicDevice
	subs    map[string]string // callback URL -> interface id
	runs    []LogicRun
	named   map[string]bool

	work chan func()
	done chan struct{}
	wg   sync.WaitGroup
}

func newLogicProcess(f *Fake, opts LogicOptions) (*logicProcess, error) {
	p := &logicProcess{
		fake:  f,
		vars:  map[string]*logicVar{},
		prgs:  map[string]*logicPrg{},
		subs:  map[string]string{},
		named: map[string]bool{},
		work:  make(chan func(), 256),
		done:  make(chan struct{}),
	}
	for _, v := range opts.Variables {
		if err := p.putVariable(v); err != nil {
			return nil, err
		}
	}
	for _, g := range opts.Programs {
		if err := p.putProgram(g); err != nil {
			return nil, err
		}
	}
	p.devices = p.build()
	mux := hmrpc.NewMux()
	p.register(mux)
	p.srv = httptest.NewServer(xmlrpc.NewServer(mux, xmlrpc.WithLogger(f.logger)))
	p.wg.Add(1)
	go p.loop()
	return p, nil
}

// loop runs the process's outgoing calls one after the other, so the
// subscriber sees them in the order they were caused. It ends on close.
func (p *logicProcess) loop() {
	defer p.wg.Done()
	for {
		select {
		case <-p.done:
			return
		case fn := <-p.work:
			fn()
		}
	}
}

func (p *logicProcess) enqueue(fn func()) {
	select {
	case <-p.done:
	case p.work <- fn:
	}
}

func (p *logicProcess) close() {
	select {
	case <-p.done:
		return
	default:
	}
	close(p.done)
	p.wg.Wait()
	p.srv.Close()
}

func (p *logicProcess) url() string { return p.srv.URL }

// logicKeyPattern is the add-on's key rule: lowercase letters, digits
// and single hyphens, at most 48, starting and ending with a letter or
// digit (lite-addon-logic internal/model/model.go:621-625).
var logicKeyPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,46}[a-z0-9])?$`)

func validLogicKey(key string) bool {
	return logicKeyPattern.MatchString(key) && !strings.Contains(key, "--")
}

func (p *logicProcess) putVariable(v LogicVariable) error {
	if !validLogicKey(v.Key) {
		return fmt.Errorf("litefake: logic variable key %q is not a Logic key", v.Key)
	}
	system := logicIsSystemValue(v.Key)
	if system && v.Type != LogicNumber {
		// the add-on describes every system value as a number
		// (lite-addon-logic internal/rpciface/backend.go:33-44 at v1.0.0-beta.15)
		return fmt.Errorf("litefake: logic system value %q must be a LogicNumber", v.Key)
	}
	st := &logicVar{def: v}
	prev := p.vars[v.Key]
	if prev != nil && prev.def.Type == v.Type {
		st.value, st.unknown, st.count, st.first, st.last = prev.value, prev.unknown, prev.count, prev.first, prev.last
	} else if system && v.Key != LogicSystemAlarmMessages {
		st.unknown = true
	}
	if v.Value != nil {
		st.value, st.unknown = v.Value, false
	}
	if st.unknown {
		// a system value that is not known reads as 0 (lite-addon-logic
		// internal/engine/variables.go:394-407 at v1.0.0-beta.15)
		st.value = 0.0
	}
	if _, err := logicWire(st.def, st.value); err != nil || st.value == nil {
		st.value = logicDefault(v)
	}
	p.vars[v.Key] = st
	return nil
}

func (p *logicProcess) putProgram(g LogicProgram) error {
	if !validLogicKey(g.Key) {
		return fmt.Errorf("litefake: logic program key %q is not a Logic key", g.Key)
	}
	st := &logicPrg{def: g}
	if prev := p.prgs[g.Key]; prev != nil {
		st.lastRun = prev.lastRun
	}
	p.prgs[g.Key] = st
	return nil
}

func logicDefault(v LogicVariable) any {
	switch v.Type {
	case LogicBool, LogicAlarm:
		return false
	case LogicNumber:
		return math.Max(0, logicLimit(v.Min, -math.MaxFloat32))
	case LogicList:
		if len(v.Entries) > 0 {
			return v.Entries[0]
		}
		return ""
	}
	return ""
}

func logicLimit(p *float64, fallback float64) float64 {
	if p != nil && !math.IsInf(*p, 0) && !math.IsNaN(*p) {
		return *p
	}
	return fallback
}

// variableDevice describes a variable: VALUE, for a system value
// VALUE_KNOWN, and for an alarm ACKNOWLEDGE, COUNT, FIRST and LAST
// (lite-addon-logic devices.go:179-214; VALUE_KNOWN and the system
// value's read-only VALUE internal/rpciface/devices.go:204-233 at
// v1.0.0-beta.15).
func variableDevice(v LogicVariable) *logicDevice {
	d := &logicDevice{address: logicPrefixVar + v.Key, typ: LogicTypeVariable, channel: "VARIABLE", origin: v.Origin, note: v.Description}
	ops := logicOpRead | logicOpWrite | logicOpEvent
	if v.ReadOnly || logicIsSystemValue(v.Key) {
		ops = logicOpRead | logicOpEvent
	}
	val := logicParam{name: "VALUE", ops: ops}
	switch v.Type {
	case LogicBool, LogicAlarm:
		val.typ, val.min, val.max, val.def = "BOOL", false, true, false
		if v.FalseLabel != "" || v.TrueLabel != "" {
			val.list = []string{v.FalseLabel, v.TrueLabel}
		}
	case LogicNumber:
		val.typ, val.unit = "FLOAT", v.Unit
		lo, hi := logicLimit(v.Min, -math.MaxFloat32), logicLimit(v.Max, math.MaxFloat32)
		val.min, val.max, val.def = lo, hi, math.Max(0, lo)
	case LogicList:
		val.typ, val.min, val.max, val.def = "ENUM", 0, len(v.Entries)-1, 0
		val.list = append([]string{}, v.Entries...)
	default:
		val.typ, val.min, val.max, val.def = "STRING", "", "", ""
	}
	d.params = []logicParam{val}
	if logicIsSystemValue(v.Key) {
		d.params = append(d.params, logicParam{name: logicParamKnown, typ: "BOOL", ops: logicOpRead | logicOpEvent, min: false, max: true, def: false, order: 1})
	}
	if v.Type == LogicAlarm {
		d.channel = "ALARM"
		d.params = append(d.params,
			logicParam{name: "ACKNOWLEDGE", typ: "ACTION", ops: logicOpWrite, min: false, max: true, def: false, order: 1},
			logicParam{name: "COUNT", typ: "INTEGER", ops: logicOpRead | logicOpEvent, min: 0, max: math.MaxInt32, def: 0, order: 2},
			logicParam{name: "FIRST", typ: "INTEGER", ops: logicOpRead | logicOpEvent, min: 0, max: math.MaxInt32, def: 0, unit: "s", order: 3},
			logicParam{name: "LAST", typ: "INTEGER", ops: logicOpRead | logicOpEvent, min: 0, max: math.MaxInt32, def: 0, unit: "s", order: 4})
	}
	d.flags = logicFlags(v.Visible, v.Internal)
	d.fingerprint()
	return d
}

// programDevice describes a program: ACTIVE, RUN, RUN_THEN and LAST_RUN;
// a program that is not operable takes no RUN (lite-addon-logic
// devices.go:216-231).
func programDevice(g LogicProgram) *logicDevice {
	d := &logicDevice{address: logicPrefixPrg + g.Key, typ: LogicTypeProgram, channel: "PROGRAM", origin: g.Origin, note: g.Description}
	run := 0
	if g.Operable {
		run = logicOpWrite
	}
	d.params = []logicParam{
		{name: "ACTIVE", typ: "BOOL", ops: logicOpRead | logicOpWrite | logicOpEvent, min: false, max: true, def: false},
		{name: "RUN", typ: "ACTION", ops: run, min: false, max: true, def: false, order: 1},
		{name: "RUN_THEN", typ: "ACTION", ops: run, min: false, max: true, def: false, order: 2},
		{name: "LAST_RUN", typ: "INTEGER", ops: logicOpRead | logicOpEvent, min: 0, max: math.MaxInt32, def: 0, order: 3},
	}
	d.flags = logicFlags(g.Visible, g.Internal)
	d.fingerprint()
	return d
}

func logicFlags(visible, internal bool) int {
	f := 0
	if visible {
		f |= logicFlagVisible
	}
	if internal {
		f |= logicFlagInternal
	}
	return f
}

// fingerprint makes FIRMWARE out of the datapoints and the value
// channel's flags, so a client that caches paramset descriptions by type
// and firmware keeps one per shape, as the add-on intends.
func (d *logicDevice) fingerprint() {
	h := fnv.New32a()
	_, _ = fmt.Fprintf(h, "flags %d\n", d.flags) // a hash never fails a write
	for _, p := range d.params {
		_, _ = fmt.Fprintf(h, "%s|%s|%d|%v|%v|%v|%s|%s\n", p.name, p.typ, p.ops, p.min, p.max, p.def, p.unit, strings.Join(p.list, ";"))
	}
	d.firmware = "1." + strconv.FormatUint(uint64(h.Sum32()), 10)
}

// extra is what the description says beyond Homematic's fields: a change
// of it is a changed device, not a new one.
func (d *logicDevice) extra() string {
	if d.origin == nil {
		return ""
	}
	return fmt.Sprintf("%d|%s|%s", d.origin.RegaID, d.origin.Serial, d.note)
}

func (d *logicDevice) param(name string) *logicParam {
	for i := range d.params {
		if d.params[i].name == name {
			return &d.params[i]
		}
	}
	return nil
}

func (d *logicDevice) addresses() []string {
	return []string{d.address, d.address + ":0", d.address + ":1"}
}

// descriptions are the device's and its two channels' descriptions, as
// listDevices answers them (lite-addon-logic devices.go:262-277).
func (d *logicDevice) descriptions() []map[string]any {
	dev := map[string]any{
		"ADDRESS": d.address, "TYPE": d.typ, "PARENT": "", "CHILDREN": []string{d.address + ":0", d.address + ":1"},
		"PARAMSETS": []string{"MASTER"}, "FIRMWARE": d.firmware, "VERSION": 1, "FLAGS": 1,
		"INTERFACE": LogicInterface, "RF_ADDRESS": 0, "ROAMING": 0, "RX_MODE": 0,
	}
	if d.origin != nil {
		dev[LogicFieldRegaID], dev[LogicFieldDescription] = d.origin.RegaID, d.note
		if d.origin.Serial != "" {
			dev[LogicFieldRegaSerial] = d.origin.Serial
		}
	}
	channel := func(index int, typ string, flags int) map[string]any {
		return map[string]any{
			"ADDRESS": d.address + ":" + strconv.Itoa(index), "TYPE": typ, "PARENT": d.address, "PARENT_TYPE": d.typ,
			"INDEX": index, "PARAMSETS": []string{"MASTER", "VALUES"}, "VERSION": 1, "FLAGS": flags,
			"DIRECTION": 0, "AES_ACTIVE": 0, "LINK_SOURCE_ROLES": "", "LINK_TARGET_ROLES": "",
		}
	}
	return []map[string]any{dev, channel(0, "MAINTENANCE", logicFlagVisible), channel(1, d.channel, d.flags)}
}

func (p logicParam) description() map[string]any {
	d := map[string]any{
		"ID": p.name, "TYPE": p.typ, "OPERATIONS": p.ops, "FLAGS": 1, "TAB_ORDER": p.order,
		"MIN": p.min, "MAX": p.max, "DEFAULT": p.def, "UNIT": p.unit,
	}
	if p.list != nil {
		d["VALUE_LIST"] = p.list
	}
	return d
}

// build makes the devices of every object, by address. Called with mu
// held or before the process serves.
func (p *logicProcess) build() map[string]*logicDevice {
	out := map[string]*logicDevice{}
	for _, v := range p.vars {
		d := variableDevice(v.def)
		out[d.address] = d
	}
	for _, g := range p.prgs {
		d := programDevice(g.def)
		out[d.address] = d
	}
	return out
}

func sortedLogic(m map[string]*logicDevice) []*logicDevice {
	out := make([]*logicDevice, 0, len(m))
	for _, d := range m {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].address < out[j].address })
	return out
}

func logicFault(code hmrpc.FaultCode, format string, args ...any) error {
	return &hmrpc.Fault{Code: code, Message: fmt.Sprintf(format, args...)}
}

func mustValue(x any) value.Value {
	v, err := value.Of(x)
	if err != nil {
		// invariant: every value the process builds is a bool, an int
		// within int32, a finite float, a string, or lists and maps of them.
		panic(fmt.Sprintf("litefake: logic value %#v: %v", x, err))
	}
	return v
}

func stringParam(params []value.Value, i int) (string, bool) {
	if i >= len(params) {
		return "", false
	}
	s, err := value.AsString(params[i])
	return s, err == nil
}

// register wires the methods the add-on's interface serves
// (lite-addon-logic server.go:553-554).
func (p *logicProcess) register(mux *hmrpc.Mux) {
	mux.Handle("getVersion", func(context.Context, []value.Value) (value.Value, error) {
		return value.String(logicVersion), nil
	})
	mux.Handle("getServiceMessages", func(context.Context, []value.Value) (value.Value, error) {
		return value.Array{}, nil
	})
	mux.Handle("init", p.handleInit)
	mux.Handle("ping", func(_ context.Context, params []value.Value) (value.Value, error) {
		id, _ := stringParam(params, 0)
		p.enqueue(func() { p.events([][3]any{{"CENTRAL", "PONG", id}}) })
		return value.Bool(true), nil
	})
	mux.Handle("listDevices", func(context.Context, []value.Value) (value.Value, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		out := value.Array{}
		for _, d := range sortedLogic(p.devices) {
			for _, desc := range d.descriptions() {
				out = append(out, mustValue(desc))
			}
		}
		return out, nil
	})
	mux.Handle("getDeviceDescription", func(_ context.Context, params []value.Value) (value.Value, error) {
		addr, ok := stringParam(params, 0)
		if !ok {
			return nil, logicFault(hmrpc.FaultGeneral, "getDeviceDescription takes an address")
		}
		d, ch, err := p.find(addr)
		if err != nil {
			return nil, err
		}
		return mustValue(d.descriptions()[ch+1]), nil
	})
	mux.Handle("getParamsetDescription", func(_ context.Context, params []value.Value) (value.Value, error) {
		return p.paramset(params, true)
	})
	mux.Handle("getParamset", func(_ context.Context, params []value.Value) (value.Value, error) {
		return p.paramset(params, false)
	})
	mux.Handle("getValue", func(_ context.Context, params []value.Value) (value.Value, error) {
		addr, ok1 := stringParam(params, 0)
		name, ok2 := stringParam(params, 1)
		if !ok1 || !ok2 {
			return nil, logicFault(hmrpc.FaultGeneral, "getValue takes an address and a datapoint")
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		d, err := p.valueChannel(addr)
		if err != nil {
			return nil, err
		}
		return p.read(d, name)
	})
	mux.Handle("setValue", func(_ context.Context, params []value.Value) (value.Value, error) {
		addr, ok1 := stringParam(params, 0)
		name, ok2 := stringParam(params, 1)
		if !ok1 || !ok2 || len(params) < 3 {
			return nil, logicFault(hmrpc.FaultGeneral, "setValue takes an address, a datapoint and a value")
		}
		if err := p.writeFromOutside(addr, map[string]value.Value{name: params[2]}); err != nil {
			return nil, err
		}
		return value.String(""), nil
	})
	mux.Handle("putParamset", func(_ context.Context, params []value.Value) (value.Value, error) {
		addr, ok1 := stringParam(params, 0)
		set, ok2 := stringParam(params, 1)
		var values value.Struct
		ok3 := false
		if len(params) >= 3 {
			s, err := value.AsStruct(params[2])
			values, ok3 = s, err == nil
		}
		if !ok1 || !ok2 || !ok3 {
			return nil, logicFault(hmrpc.FaultGeneral, "putParamset takes an address, a paramset and the values")
		}
		if set != "VALUES" {
			return nil, logicFault(hmrpc.FaultUnknownParamset, "%s has no writable paramset %s", addr, set)
		}
		if err := p.writeFromOutside(addr, values.Map()); err != nil {
			return nil, err
		}
		return value.String(""), nil
	})
}

// handleInit registers a subscriber, or with an empty id removes it. A
// registration is greeted like rfd greets one: the subscriber is asked
// what it knows, and told what it lacks (lite-addon-logic
// server.go:362-415, 706-733).
func (p *logicProcess) handleInit(_ context.Context, params []value.Value) (value.Value, error) {
	url, ok := stringParam(params, 0)
	if !ok {
		return nil, logicFault(hmrpc.FaultGeneral, "init takes a URL and an interface id")
	}
	id, _ := stringParam(params, 1)
	p.mu.Lock()
	if id == "" {
		delete(p.subs, url)
		p.mu.Unlock()
		return value.String(""), nil
	}
	p.subs[url] = id
	p.mu.Unlock()
	p.enqueue(func() { p.greet(url, id) })
	return value.String(""), nil
}

func (p *logicProcess) call(url, method string, params ...value.Value) (value.Value, error) {
	ctx, cancel := context.WithTimeout(context.Background(), subscribeTimeout)
	defer cancel()
	return logicCall(ctx, url, method, params...)
}

func logicCall(ctx context.Context, url, method string, params ...value.Value) (value.Value, error) {
	client, err := xmlrpc.NewClient(url, xmlrpc.WithHTTPClient(&http.Client{Timeout: subscribeTimeout}))
	if err != nil {
		return nil, err
	}
	return client.Call(ctx, method, params...)
}

func (p *logicProcess) greet(url, id string) {
	known := map[string]string{}
	if res, err := p.call(url, "listDevices", value.String(id)); err == nil {
		if list, err := value.AsArray(res); err == nil {
			for _, e := range list {
				st, err := value.AsStruct(e)
				if err != nil {
					continue
				}
				a, _ := st.Get("ADDRESS")
				addr, err := value.AsString(a)
				if err != nil {
					continue
				}
				fw := ""
				if v, ok := st.Get("FIRMWARE"); ok {
					fw, _ = value.AsString(v)
				}
				known[addr] = fw
			}
		}
	}
	p.mu.Lock()
	devices := sortedLogic(p.devices)
	p.mu.Unlock()
	ours := map[string]bool{}
	var come value.Array
	var gone []string
	for _, d := range devices {
		lacks := false
		for _, a := range d.addresses() {
			ours[a] = true
			if _, ok := known[a]; !ok {
				lacks = true
			}
		}
		if fw := known[d.address]; !lacks && fw != "" && fw != d.firmware {
			gone = append(gone, d.addresses()...)
			lacks = true
		}
		if lacks {
			for _, desc := range d.descriptions() {
				come = append(come, mustValue(desc))
			}
		}
	}
	for a := range known {
		if !ours[a] {
			gone = append(gone, a)
		}
	}
	sort.Strings(gone)
	if len(gone) > 0 {
		_, _ = p.call(url, "deleteDevices", value.String(id), mustValue(gone))
	}
	if len(come) > 0 {
		_, _ = p.call(url, "newDevices", value.String(id), come)
	}
}

// events sends [address, datapoint, value] events to every subscriber as
// one system.multicall each.
func (p *logicProcess) events(events [][3]any) {
	if len(events) == 0 {
		return
	}
	p.mu.Lock()
	subs := make(map[string]string, len(p.subs))
	for u, id := range p.subs {
		subs[u] = id
	}
	p.mu.Unlock()
	for url, id := range subs {
		calls := make(value.Array, 0, len(events))
		for _, e := range events {
			calls = append(calls, mustValue(map[string]any{
				"methodName": "event",
				"params":     []any{id, e[0], e[1], e[2]},
			}))
		}
		_, _ = p.call(url, "system.multicall", calls)
	}
}

// sync rebuilds the devices and announces what came, went and changed:
// another shape goes and comes, another origin or description is
// updateDevice with hint 0 (lite-addon-logic server.go:321-358).
func (p *logicProcess) sync() {
	p.mu.Lock()
	prev := p.devices
	next := p.build()
	p.devices = next
	subs := make(map[string]string, len(p.subs))
	for u, id := range p.subs {
		subs[u] = id
	}
	p.mu.Unlock()
	var gone []string
	var come value.Array
	var changed []string
	for _, d := range sortedLogic(prev) {
		if n := next[d.address]; n == nil || n.firmware != d.firmware || n.channel != d.channel {
			gone = append(gone, d.addresses()...)
		}
	}
	for _, d := range sortedLogic(next) {
		old := prev[d.address]
		switch {
		case old == nil || old.firmware != d.firmware || old.channel != d.channel:
			for _, desc := range d.descriptions() {
				come = append(come, mustValue(desc))
			}
		case old.extra() != d.extra():
			changed = append(changed, d.address)
		}
	}
	p.enqueue(func() {
		for url, id := range subs {
			if len(gone) > 0 {
				_, _ = p.call(url, "deleteDevices", value.String(id), mustValue(gone))
			}
			if len(come) > 0 {
				_, _ = p.call(url, "newDevices", value.String(id), come)
			}
			for _, a := range changed {
				_, _ = p.call(url, "updateDevice", value.String(id), value.String(a), value.Int(0))
			}
		}
	})
}

// names writes every object's name to the box's metadata under
// Logic.<address>, Logic.<address>:0 and Logic.<address>:1, and removes
// the names of objects that are gone (lite-addon-logic server.go:460-509).
func (p *logicProcess) names() error {
	p.mu.Lock()
	want := map[string]string{}
	for _, v := range p.vars {
		p.wantName(want, logicPrefixVar+v.def.Key, v.def.Name)
	}
	for _, g := range p.prgs {
		p.wantName(want, logicPrefixPrg+g.def.Key, g.def.Name)
	}
	var remove []string
	for ref := range p.named {
		if _, ok := want[ref]; !ok {
			remove = append(remove, ref)
		}
	}
	p.named = map[string]bool{}
	for ref := range want {
		p.named[ref] = true
	}
	p.mu.Unlock()
	refs := make([]string, 0, len(want))
	for ref := range want {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	sort.Strings(remove)
	meta := p.fake.Meta()
	var errs []error
	for _, ref := range refs {
		if want[ref] == "" {
			continue
		}
		if err := meta.Rename(ref, want[ref]); err != nil {
			errs = append(errs, err)
		}
	}
	for _, ref := range remove {
		if err := meta.Delete(ref); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (p *logicProcess) wantName(want map[string]string, address, name string) {
	base := LogicInterface + "." + address
	want[base] = name
	want[base+":0"] = name + ":0"
	want[base+":1"] = name
}

// find resolves an address to its device and channel (-1 for the device).
func (p *logicProcess) find(addr string) (*logicDevice, int, error) {
	base, ch := addr, -1
	if i := strings.LastIndexByte(addr, ':'); i >= 0 {
		base = addr[:i]
		switch addr[i+1:] {
		case "0":
			ch = 0
		case "1":
			ch = 1
		default:
			return nil, 0, logicFault(hmrpc.FaultUnknownDevice, "unknown channel %s", addr)
		}
	}
	p.mu.Lock()
	d := p.devices[base]
	p.mu.Unlock()
	if d == nil {
		return nil, 0, logicFault(hmrpc.FaultUnknownDevice, "unknown device %s", addr)
	}
	return d, ch, nil
}

// valueChannel resolves the value channel; called with mu held.
func (p *logicProcess) valueChannel(addr string) (*logicDevice, error) {
	base, ch, ok := strings.Cut(addr, ":")
	if !ok {
		ch = ""
	}
	d := p.devices[base]
	if d == nil {
		return nil, logicFault(hmrpc.FaultUnknownDevice, "unknown device %s", addr)
	}
	if ch != "1" {
		return nil, logicFault(hmrpc.FaultInvalidParameter, "%s has no datapoints (they are on channel 1)", addr)
	}
	return d, nil
}

func (p *logicProcess) paramset(params []value.Value, description bool) (value.Value, error) {
	addr, ok1 := stringParam(params, 0)
	set, ok2 := stringParam(params, 1)
	if !ok1 || !ok2 {
		return nil, logicFault(hmrpc.FaultGeneral, "a paramset call takes an address and a paramset")
	}
	d, ch, err := p.find(addr)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	switch {
	case set == "MASTER":
		return mustValue(out), nil
	case set != "VALUES" || ch < 0:
		return nil, logicFault(hmrpc.FaultUnknownParamset, "%s has no paramset %s", addr, set)
	case ch == 0:
		return mustValue(out), nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, prm := range d.params {
		if description {
			out[prm.name] = prm.description()
			continue
		}
		if prm.ops&logicOpRead == 0 {
			continue
		}
		v, err := p.read(d, prm.name)
		if err != nil {
			return nil, err
		}
		out[prm.name] = v
	}
	return mustValue(out), nil
}

// read answers a datapoint's value; called with mu held.
func (p *logicProcess) read(d *logicDevice, name string) (value.Value, error) {
	prm := d.param(name)
	if prm == nil {
		return nil, logicFault(hmrpc.FaultInvalidParameter, "%s has no datapoint %s", d.address, name)
	}
	if prm.ops&logicOpRead == 0 {
		return nil, logicFault(hmrpc.FaultOperationUnsupported, "%s of %s cannot be read", name, d.address)
	}
	if d.typ == LogicTypeProgram {
		g := p.prgs[strings.TrimPrefix(d.address, logicPrefixPrg)]
		if name == "ACTIVE" {
			return value.Bool(g.def.Active), nil
		}
		return value.Int(int32(g.lastRun)), nil
	}
	v := p.vars[strings.TrimPrefix(d.address, logicPrefixVar)]
	switch name {
	case "VALUE":
		w, _ := logicWire(v.def, v.value)
		return w, nil
	case logicParamKnown:
		// lite-addon-logic internal/rpciface/server.go:915-916 at v1.0.0-beta.15
		return value.Bool(!v.unknown), nil
	case "COUNT":
		return value.Int(int32(v.count)), nil
	case "FIRST":
		return value.Int(int32(logicUnix(v.first))), nil
	}
	return value.Int(int32(logicUnix(v.last))), nil
}

func logicUnix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// logicWire converts a variable's value to what VALUE carries: a list's
// entry as its index.
func logicWire(def LogicVariable, x any) (value.Value, error) {
	switch def.Type {
	case LogicBool, LogicAlarm:
		b, ok := x.(bool)
		if !ok {
			return nil, errLogicValue
		}
		return value.Bool(b), nil
	case LogicNumber:
		f, ok := x.(float64)
		if !ok {
			return nil, errLogicValue
		}
		return value.Double(f), nil
	case LogicList:
		s, _ := x.(string)
		for i, e := range def.Entries {
			if e == s {
				return value.Int(int32(i)), nil
			}
		}
		return nil, errLogicValue
	}
	s, ok := x.(string)
	if !ok {
		return nil, errLogicValue
	}
	return value.String(s), nil
}

var errLogicValue = errors.New("the value does not fit the datapoint")

func logicTruth(x any) (bool, bool) {
	switch v := x.(type) {
	case bool:
		return v, true
	case int:
		return v != 0, true
	case int32:
		return v != 0, true
	case float64:
		return v != 0, true
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1":
			return true, true
		case "false", "0", "":
			return false, true
		}
	}
	return false, false
}

// logicUnwire converts what a client sent to the variable's own value: a
// list takes the index or the entry, a number any numeric spelling, a
// boolean true/false/1/0 (lite-addon-logic devices.go:357-405).
func logicUnwire(def LogicVariable, x any) (any, error) {
	switch def.Type {
	case LogicBool, LogicAlarm:
		if b, ok := logicTruth(x); ok {
			return b, nil
		}
	case LogicNumber:
		switch n := x.(type) {
		case float64:
			return n, nil
		case int:
			return float64(n), nil
		case int32:
			return float64(n), nil
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
				return f, nil
			}
		}
	case LogicList:
		idx := -1
		switch n := x.(type) {
		case int:
			idx = n
		case int32:
			idx = int(n)
		case float64:
			if float64(int(n)) == n {
				idx = int(n)
			}
		case string:
			for _, e := range def.Entries {
				if e == n {
					return n, nil
				}
			}
			if i, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
				idx = i
			}
		}
		if idx >= 0 && idx < len(def.Entries) {
			return def.Entries[idx], nil
		}
	default:
		switch s := x.(type) {
		case string:
			return s, nil
		case nil:
			return "", nil
		case bool, int, int32, float64:
			return fmt.Sprint(s), nil
		}
	}
	return nil, errLogicValue
}

// writeFromOutside does a client's write: the operations, the limits
// and the operable flag hold, every accepted write is an event
// (lite-addon-logic server.go:813-857).
func (p *logicProcess) writeFromOutside(addr string, values map[string]value.Value) error {
	p.mu.Lock()
	d, err := p.valueChannel(addr)
	if err != nil {
		p.mu.Unlock()
		return err
	}
	names := make([]string, 0, len(values))
	for k := range values {
		names = append(names, k)
	}
	sort.Strings(names)
	var events [][3]any
	for _, name := range names {
		ev, err := p.writeLocked(d, name, value.Go(values[name]), true)
		if err != nil {
			p.mu.Unlock()
			if len(events) > 0 {
				p.enqueue(func() { p.events(events) })
			}
			return err
		}
		events = append(events, ev...)
	}
	p.mu.Unlock()
	p.enqueue(func() { p.events(events) })
	return nil
}

// writeLocked writes one datapoint and returns the events it causes.
// outside applies the checks a client's write meets; a knob writes as
// the add-on itself would. Called with mu held.
func (p *logicProcess) writeLocked(d *logicDevice, name string, x any, outside bool) ([][3]any, error) {
	prm := d.param(name)
	if prm == nil {
		return nil, logicFault(hmrpc.FaultInvalidParameter, "%s has no datapoint %s", d.address, name)
	}
	ch := d.address + ":1"
	if d.typ == LogicTypeProgram {
		g := p.prgs[strings.TrimPrefix(d.address, logicPrefixPrg)]
		if outside && prm.typ == "ACTION" && !g.def.Operable {
			return nil, logicFault(hmrpc.FaultOperationUnsupported, "%s is not operable: it cannot be run from outside", d.address)
		}
		if outside && prm.ops&logicOpWrite == 0 {
			return nil, logicFault(hmrpc.FaultOperationUnsupported, "%s of %s cannot be written", name, d.address)
		}
		switch name {
		case "ACTIVE":
			b, ok := logicTruth(x)
			if !ok {
				return nil, logicFault(hmrpc.FaultInvalidParameter, "ACTIVE of %s takes true or false", d.address)
			}
			g.def.Active = b
			return [][3]any{{ch, "ACTIVE", b}}, nil
		case "LAST_RUN":
			n, ok := x.(int)
			if !ok {
				return nil, logicFault(hmrpc.FaultInvalidParameter, "LAST_RUN takes a block number")
			}
			g.lastRun = n
			return [][3]any{{ch, "LAST_RUN", n}}, nil
		}
		p.runs = append(p.runs, LogicRun{Key: g.def.Key, Then: name == "RUN_THEN"})
		return nil, nil
	}
	v := p.vars[strings.TrimPrefix(d.address, logicPrefixVar)]
	if outside && prm.ops&logicOpWrite == 0 {
		return nil, logicFault(hmrpc.FaultOperationUnsupported, "%s of %s cannot be written", name, d.address)
	}
	if name == "ACKNOWLEDGE" {
		// An acknowledgement is a write of false, an event also when the
		// alarm is false already (lite-addon-logic engine variables.go:282-301).
		name, x = "VALUE", false
	}
	if name != "VALUE" {
		return nil, logicFault(hmrpc.FaultOperationUnsupported, "%s of %s cannot be written", name, d.address)
	}
	next, err := logicUnwire(v.def, x)
	if err != nil {
		return nil, logicFault(hmrpc.FaultInvalidParameter, "%s of %s: %v", name, d.address, err)
	}
	if f, ok := next.(float64); ok && v.def.Type == LogicNumber {
		if f < logicLimit(v.def.Min, -math.MaxFloat64) || f > logicLimit(v.def.Max, math.MaxFloat64) {
			return nil, logicFault(hmrpc.FaultInvalidParameter, "%s of %s: %v is outside the limits", name, d.address, f)
		}
	}
	system := logicIsSystemValue(v.def.Key)
	if system && !v.unknown && next == v.value {
		// a system value told again unchanged is no event
		// (lite-addon-logic internal/engine/variables.go:384-392 at v1.0.0-beta.15)
		return nil, nil
	}
	now := time.Now()
	changed := next != v.value
	if v.def.Type == LogicAlarm {
		// true from false starts an occurrence at 1, true again counts
		// up, false leaves the counter (lite-addon-logic engine
		// variables.go:454-468).
		b, _ := next.(bool)
		switch {
		case b && changed:
			v.count, v.first = 1, now
		case b:
			v.count++
		}
	}
	v.value, v.last, v.unknown = next, now, false
	w, _ := logicWire(v.def, v.value)
	events := [][3]any{{ch, "VALUE", w}}
	if system {
		// VALUE_KNOWN follows VALUE in the same multicall
		// (lite-addon-logic internal/rpciface/server.go:313-316 at v1.0.0-beta.15)
		events = append(events, [3]any{ch, logicParamKnown, true})
	}
	if v.def.Type == LogicAlarm {
		events = append(events,
			[3]any{ch, "COUNT", v.count},
			[3]any{ch, "FIRST", int(logicUnix(v.first))},
			[3]any{ch, "LAST", int(logicUnix(v.last))})
	}
	return events, nil
}

// knobWrite writes as the add-on itself does (a program, the page, the
// sun): read-only values change too.
func (p *logicProcess) knobWrite(address, name string, x any) error {
	p.mu.Lock()
	d := p.devices[address]
	if d == nil {
		p.mu.Unlock()
		return fmt.Errorf("litefake: logic has no object %s", address)
	}
	events, err := p.writeLocked(d, name, x, false)
	p.mu.Unlock()
	if err != nil {
		return err
	}
	p.enqueue(func() { p.events(events) })
	return nil
}

// ----------------------------------------------------------------------
// Fake knobs
// ----------------------------------------------------------------------

var errNoLogic = errors.New("litefake: the Logic add-on is not attached")

func (f *Fake) logicProcess() (*logicProcess, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.logic == nil {
		return nil, errNoLogic
	}
	return f.logic, nil
}

// attachLogic starts the process and adds its interface, unregistered
// and down until the subscriber's init succeeds.
func (f *Fake) attachLogic(opts LogicOptions) (*logicProcess, error) {
	f.mu.Lock()
	if f.logic != nil {
		f.mu.Unlock()
		return nil, errors.New("litefake: the Logic add-on is attached already")
	}
	if _, taken := f.ifaces[LogicInterface]; taken {
		f.mu.Unlock()
		return nil, fmt.Errorf("litefake: interface %s exists already", LogicInterface)
	}
	f.mu.Unlock()
	p, err := newLogicProcess(f, opts)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.logic = p
	f.ifaces[LogicInterface] = &ifaceState{name: LogicInterface, daemonURL: p.url(), addon: LogicAddon}
	f.callbacks[LogicInterface] = f.callbackFor(LogicInterface)
	f.mu.Unlock()
	if err := p.names(); err != nil {
		return nil, fmt.Errorf("litefake: logic names: %w", err)
	}
	return p, nil
}

// AttachLogic installs the Logic add-on on the running box, as occulited
// sees it when the add-on's interface enters the interface list: an
// interface message added (the interface listed with running false),
// the subscriber's init, then up (occulited internal/rpcsub
// rpcsub.go:432-479 and 699-718, at 818ea22). The add-on writes its
// objects' names to the metadata store first. ctx bounds the init.
func (f *Fake) AttachLogic(ctx context.Context, opts LogicOptions) error {
	if f.closed() {
		return errFakeClosed
	}
	if _, err := f.attachLogic(opts); err != nil {
		return err
	}
	f.mu.Lock()
	f.ifaces[LogicInterface].down = true
	f.mu.Unlock()
	f.publishInterface(LogicInterface, "added")
	if err := f.subscribe(ctx, LogicInterface); err != nil {
		return err
	}
	f.mu.Lock()
	if st, ok := f.ifaces[LogicInterface]; ok {
		st.down = false
	}
	f.mu.Unlock()
	f.publishInterface(LogicInterface, "up")
	return nil
}

// DetachLogic removes the Logic add-on from the running box: the
// subscriber deregisters, the interface leaves the list, and an
// interface message removed follows. The names the add-on wrote stay in
// the metadata store.
func (f *Fake) DetachLogic(ctx context.Context) error {
	p, err := f.logicProcess()
	if err != nil {
		return err
	}
	if _, err := logicCall(ctx, p.url(), "init", value.String(f.cb.URL+"/cb/"+LogicInterface), value.String("")); err != nil {
		return fmt.Errorf("litefake: deregister %s: %w", LogicInterface, err)
	}
	f.mu.Lock()
	delete(f.ifaces, LogicInterface)
	delete(f.callbacks, LogicInterface)
	f.logic = nil
	f.mu.Unlock()
	f.publishInterface(LogicInterface, "removed")
	p.close()
	return nil
}

// SetLogicValue sets a variable's VALUE as the add-on itself would (a
// program, the page, a system value's source): read-only variables
// change too, and the subscriber gets the event. value is a bool, a
// float64, a list entry (string) or its index, or a string. A system
// value becomes known, and its VALUE event is followed by VALUE_KNOWN
// true in the same multicall; the same value again while it is known is
// no event.
func (f *Fake) SetLogicValue(key string, value any) error {
	p, err := f.logicProcess()
	if err != nil {
		return err
	}
	return p.knobWrite(logicPrefixVar+key, "VALUE", value)
}

// ForgetLogicValue makes a system value not known, as the add-on does
// with the sun's position when it has no location: VALUE reads 0,
// VALUE_KNOWN false, and the subscriber gets VALUE 0 then VALUE_KNOWN
// false in one multicall; nothing happens when the value is not known
// already (lite-addon-logic internal/engine/variables.go:394-407 and
// internal/rpciface/server.go:302-316, :343 at v1.0.0-beta.15). The add-on
// forgets no other system value (variables.go:421-442), so only
// LogicSystemSunAzimuth and LogicSystemSunElevation are taken.
// SetLogicValue makes the value known again.
func (f *Fake) ForgetLogicValue(key string) error {
	p, err := f.logicProcess()
	if err != nil {
		return err
	}
	if key != LogicSystemSunAzimuth && key != LogicSystemSunElevation {
		return fmt.Errorf("litefake: logic forgets only the sun's position, not %q", key)
	}
	p.mu.Lock()
	v := p.vars[key]
	if v == nil {
		p.mu.Unlock()
		return fmt.Errorf("litefake: logic has no variable %s", key)
	}
	if v.unknown {
		p.mu.Unlock()
		return nil
	}
	v.value, v.unknown = 0.0, true
	ch := logicPrefixVar + key + ":1"
	events := [][3]any{{ch, "VALUE", value.Double(0)}, {ch, logicParamKnown, false}}
	p.mu.Unlock()
	p.enqueue(func() { p.events(events) })
	return nil
}

// SetLogicActive sets a program's ACTIVE as the add-on's page would.
func (f *Fake) SetLogicActive(key string, active bool) error {
	p, err := f.logicProcess()
	if err != nil {
		return err
	}
	return p.knobWrite(logicPrefixPrg+key, "ACTIVE", active)
}

// SetLogicLastRun sets a program's LAST_RUN (1 the first rule, 2 the
// second, …, 0 the else branch or nothing yet). The fake does not
// evaluate programs, so a test says which block ran.
func (f *Fake) SetLogicLastRun(key string, block int) error {
	p, err := f.logicProcess()
	if err != nil {
		return err
	}
	return p.knobWrite(logicPrefixPrg+key, "LAST_RUN", block)
}

// LogicValue returns a variable's current value in its own form (a list
// variable's entry, not its index); nil for a system value that is not
// known.
func (f *Fake) LogicValue(key string) (any, error) {
	p, err := f.logicProcess()
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	v := p.vars[key]
	if v == nil {
		return nil, fmt.Errorf("litefake: logic has no variable %s", key)
	}
	if v.unknown {
		return nil, nil
	}
	return v.value, nil
}

// LogicActive returns a program's ACTIVE.
func (f *Fake) LogicActive(key string) (bool, error) {
	p, err := f.logicProcess()
	if err != nil {
		return false, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	g := p.prgs[key]
	if g == nil {
		return false, fmt.Errorf("litefake: logic has no program %s", key)
	}
	return g.def.Active, nil
}

// LogicRuns returns the RUN and RUN_THEN writes the process accepted, in
// order.
func (f *Fake) LogicRuns() []LogicRun {
	p, err := f.logicProcess()
	if err != nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]LogicRun(nil), p.runs...)
}

// PutLogicVariable adds or replaces a variable while the add-on runs. A
// new shape is deleteDevices + newDevices, another origin or description
// updateDevice with hint 0; the names follow in the metadata store.
func (f *Fake) PutLogicVariable(v LogicVariable) error {
	p, err := f.logicProcess()
	if err != nil {
		return err
	}
	p.mu.Lock()
	err = p.putVariable(v)
	p.mu.Unlock()
	if err != nil {
		return err
	}
	p.sync()
	return p.names()
}

// PutLogicProgram adds or replaces a program while the add-on runs, with
// the announcements of [Fake.PutLogicVariable].
func (f *Fake) PutLogicProgram(g LogicProgram) error {
	p, err := f.logicProcess()
	if err != nil {
		return err
	}
	p.mu.Lock()
	err = p.putProgram(g)
	p.mu.Unlock()
	if err != nil {
		return err
	}
	p.sync()
	return p.names()
}

// DeleteLogicObject removes the variable or program at address
// (var-<key> or prg-<key>): deleteDevices, and its names leave the
// metadata store.
func (f *Fake) DeleteLogicObject(address string) error {
	p, err := f.logicProcess()
	if err != nil {
		return err
	}
	p.mu.Lock()
	switch {
	case strings.HasPrefix(address, logicPrefixVar) && p.vars[strings.TrimPrefix(address, logicPrefixVar)] != nil:
		delete(p.vars, strings.TrimPrefix(address, logicPrefixVar))
	case strings.HasPrefix(address, logicPrefixPrg) && p.prgs[strings.TrimPrefix(address, logicPrefixPrg)] != nil:
		delete(p.prgs, strings.TrimPrefix(address, logicPrefixPrg))
	default:
		p.mu.Unlock()
		return fmt.Errorf("litefake: logic has no object %s", address)
	}
	p.mu.Unlock()
	p.sync()
	return p.names()
}
