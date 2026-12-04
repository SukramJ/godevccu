// SPDX-License-Identifier: MIT
// Copyright (C) 2026 godevccu authors.

package jsonrpc

import "sukramj.dev/go-hmrpc/jsonrpc"

// methodMeta is the privilege level and description a CCU reports for a
// JSON-RPC method. system.listMethods returns these alongside the name;
// answering with the bare name left clients without the level
// information the real API publishes.
type methodMeta struct {
	level string
	info  string
}

// extensionMethods are the methods godevccu serves that the CCU's method
// table does not define, with the level and note godevccu reports for
// them. Every other method takes LEVEL and INFO from go-hmrpc's catalogue,
// generated from the CCU's own methods.conf.
var extensionMethods = map[string]methodMeta{
	"Interface.ping":           {level: "GUEST", info: "Prüft die Erreichbarkeit der Schnittstelle (godevccu-Erweiterung)"},
	"Interface.setInstallMode": {level: "ADMIN", info: "Aktiviert oder deaktiviert den Anlernmodus (godevccu-Erweiterung)"},
	"Program.setActive":        {level: "USER", info: "Aktiviert oder deaktiviert ein Programm (godevccu-Erweiterung)"},
	"SysVar.setString":         {level: "USER", info: "Setzt den Wert einer Systemvariable vom Typ Zeichenkette (godevccu-Erweiterung)"},
}

// nightlyMethods are CCU methods newer than go-hmrpc's catalogue, with
// the LEVEL and INFO of their methods.conf entries (OpenCCU-Base
// 29a8db15, src/webui/www/api/methods.conf:637-663). They are kept
// apart from extensionMethods because the CCU defines them; drop an
// entry once the catalogue has it.
var nightlyMethods = map[string]methodMeta{
	"ValueChange.subscribe":   {level: "USER", info: `Meldet einen Client für die Wertänderungen von Systemvariablen (oder anderen Objekten) an (Long Polling); optional: ids (Standard "sysvars"), maxWait, minWait [ms]`},
	"ValueChange.poll":        {level: "USER", info: "Wartet auf Wertänderungen der Objekte eines Clients und liefert alle seit der letzten Abfrage"},
	"ValueChange.getValues":   {level: "USER", info: `Liefert die aktuellen Werte der Objekte eines Clients; optional: ids (Standard "sysvars")`},
	"ValueChange.unsubscribe": {level: "USER", info: "Meldet einen Client für Wertänderungen ab"},
}

// defaultMethodLevel is what a method in neither table reports; USER is
// the CCU's most common level.
const defaultMethodLevel = "USER"

// metaFor returns the level and description for a method name.
func metaFor(name string) methodMeta {
	if m, ok := extensionMethods[name]; ok {
		return m
	}
	if m, ok := nightlyMethods[name]; ok {
		return m
	}
	if m, ok := jsonrpc.Lookup(name); ok {
		return methodMeta{level: m.Level.String(), info: m.Info}
	}
	return methodMeta{level: defaultMethodLevel}
}
