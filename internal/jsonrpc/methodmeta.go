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

// defaultMethodLevel is what a method in neither table reports; USER is
// the CCU's most common level.
const defaultMethodLevel = "USER"

// metaFor returns the level and description for a method name.
func metaFor(name string) methodMeta {
	if m, ok := extensionMethods[name]; ok {
		return m
	}
	if m, ok := jsonrpc.Lookup(name); ok {
		return methodMeta{level: m.Level.String(), info: m.Info}
	}
	return methodMeta{level: defaultMethodLevel}
}
