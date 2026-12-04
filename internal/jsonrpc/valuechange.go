// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ.

package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"sukramj.dev/godevccu/internal/valuechange"
)

// ValueChange.* — long polling of system variable value changes.
//
// The argument checks, error codes and value typing follow OpenCCU-Base
// src/webui/www/api/methods/valuechange/common.tcl at 29a8db15
// (valuechange_ids, valuechange_int, valuechange_client,
// valuechange_value); the hub models the ReGaHss side, see package
// valuechange.

// CCU error codes of the ValueChange methods (common.tcl, subscribe.tcl).
const (
	ccuErrUnknownClient   = 404
	ccuErrInvalidArgument = 406
	ccuErrNoFreeClient    = 409
)

// valueChangeTimeLayout is the "time" member of a poll entry: local
// time, second resolution, no zone (measured).
const valueChangeTimeLayout = "2006-01-02 15:04:05"

var (
	reValueChangeID     = regexp.MustCompile(`^([0-9]+|sysvars)$`)
	reValueChangeClient = regexp.MustCompile(`^[0-9]+$`)
	reValueChangeInt    = regexp.MustCompile(`^[0-9]+$`)
	reValueChangeNumber = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?([eE][-+]?[0-9]+)?$`)
)

// valueChangeMethods returns the four handlers, keyed by method name.
func (h *Handlers) valueChangeMethods() map[string]HandlerFunc {
	return map[string]HandlerFunc{
		"ValueChange.subscribe":   h.valueChangeSubscribe,
		"ValueChange.poll":        h.valueChangePoll,
		"ValueChange.getValues":   h.valueChangeGetValues,
		"ValueChange.unsubscribe": h.valueChangeUnsubscribe,
	}
}

func (h *Handlers) valueChangeSubscribe(_ context.Context, params map[string]any) (any, error) {
	all, ids, err := valueChangeIDs(params)
	if err != nil {
		return nil, err
	}
	maxWait, err := valueChangeInt(params, "maxWait", int(valuechange.DefaultMaxWait/time.Millisecond), int(valuechange.MaxWaitLimit/time.Millisecond))
	if err != nil {
		return nil, err
	}
	minWait, err := valueChangeInt(params, "minWait", 0, maxWait)
	if err != nil {
		return nil, err
	}
	id, err := h.ValueChange.Subscribe(valueChangeOwner(params), all, ids,
		time.Duration(maxWait)*time.Millisecond, time.Duration(minWait)*time.Millisecond)
	if err != nil {
		return nil, valueChangeError(err)
	}
	return map[string]any{"client": id}, nil
}

func (h *Handlers) valueChangePoll(_ context.Context, params map[string]any) (any, error) {
	id, err := valueChangeClient(params)
	if err != nil {
		return nil, err
	}
	res, err := h.ValueChange.Poll(valueChangeOwner(params), id)
	if err != nil {
		return nil, valueChangeError(err)
	}
	return valueChangeResult(res, true), nil
}

func (h *Handlers) valueChangeGetValues(_ context.Context, params map[string]any) (any, error) {
	id, err := valueChangeClient(params)
	if err != nil {
		return nil, err
	}
	all, ids, err := valueChangeIDs(params)
	if err != nil {
		return nil, err
	}
	res, err := h.ValueChange.GetValues(valueChangeOwner(params), id, all, ids)
	if err != nil {
		return nil, valueChangeError(err)
	}
	return valueChangeResult(res, false), nil
}

func (h *Handlers) valueChangeUnsubscribe(_ context.Context, params map[string]any) (any, error) {
	id, err := valueChangeClient(params)
	if err != nil {
		return nil, err
	}
	ok, err := h.ValueChange.Unsubscribe(valueChangeOwner(params), id)
	if err != nil {
		return nil, valueChangeError(err)
	}
	return ok, nil
}

// valueChangeOwner is the session a client belongs to.
func valueChangeOwner(params map[string]any) string {
	return stringParam(params, "_session_id_")
}

// valueChangeClient reads the client argument; anything but a string of
// digits is an unknown client (common.tcl valuechange_client).
func valueChangeClient(params map[string]any) (string, error) {
	raw, ok := params["client"]
	if !ok {
		return "", ErrParams("missing argument (client)")
	}
	id := scalarString(raw)
	if !reValueChangeClient.MatchString(id) {
		return "", ErrCCU(ccuErrUnknownClient, "unknown client")
	}
	return id, nil
}

// valueChangeIDs parses the ids argument (common.tcl valuechange_ids): a
// string or an array, split on comma and whitespace, each token a
// number or "sysvars". Missing or empty means "sysvars".
func valueChangeIDs(params map[string]any) (bool, []int, error) {
	raw, ok := params["ids"]
	if !ok {
		return true, nil, nil
	}
	var joined string
	switch v := raw.(type) {
	case nil:
		return true, nil, nil
	case string:
		joined = v
	case []any:
		parts := make([]string, 0, len(v))
		for _, e := range v {
			parts = append(parts, scalarString(e))
		}
		joined = strings.Join(parts, ",")
	default:
		joined = scalarString(v)
	}
	if joined == "" {
		// Simulator choice for an empty array: the CCU accepts it
		// (measured) but which objects it then subscribes is not
		// measured; the default applies here.
		return true, nil, nil
	}
	all := false
	var ids []int
	tokens := strings.FieldsFunc(joined, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
	})
	for _, tok := range tokens {
		if !reValueChangeID.MatchString(tok) {
			return false, nil, ErrCCU(ccuErrInvalidArgument, "invalid argument (ids: "+tok+")")
		}
		if tok == "sysvars" {
			all = true
			continue
		}
		n, err := strconv.Atoi(tok)
		if err != nil {
			return false, nil, ErrCCU(ccuErrInvalidArgument, "invalid argument (ids: "+tok+")")
		}
		ids = append(ids, n)
	}
	if len(tokens) == 0 {
		return false, nil, ErrCCU(ccuErrInvalidArgument, "invalid argument (ids)")
	}
	return all, ids, nil
}

// valueChangeInt parses a non-negative integer argument in ms
// (common.tcl valuechange_int): missing or empty gives def, a larger
// value is clamped to limit, anything else is 406.
func valueChangeInt(params map[string]any, name string, def, limit int) (int, error) {
	raw, ok := params[name]
	if !ok {
		return def, nil
	}
	s := scalarString(raw)
	if s == "" {
		return def, nil
	}
	if !reValueChangeInt.MatchString(s) {
		return 0, ErrCCU(ccuErrInvalidArgument, fmt.Sprintf("invalid argument (%s: %s)", name, s))
	}
	n, err := strconv.Atoi(s)
	if err != nil || n > limit {
		n = limit
	}
	return n, nil
}

// scalarString renders a decoded JSON scalar as text, a whole number
// without a fraction. Simulator choice: only integers and digit
// strings were measured as arguments on a CCU.
func scalarString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		return fmt.Sprint(x)
	}
}

func valueChangeError(err error) error {
	switch {
	case errors.Is(err, valuechange.ErrUnknownClient):
		return ErrCCU(ccuErrUnknownClient, "unknown client")
	case errors.Is(err, valuechange.ErrNoFreeClient):
		return ErrCCU(ccuErrNoFreeClient, "no free client")
	default:
		return ErrInternal(err.Error())
	}
}

// valueChangeResult renders {"changes": [...], "lost": n}.
func valueChangeResult(res valuechange.Result, withTime bool) map[string]any {
	changes := make([]map[string]any, 0, len(res.Changes))
	for _, c := range res.Changes {
		entry := map[string]any{
			"id":    strconv.Itoa(c.ID),
			"value": valueChangeValue(c.VarType, c.Value),
		}
		if withTime {
			entry["time"] = c.Time.Local().Format(valueChangeTimeLayout)
		}
		changes = append(changes, entry)
	}
	return map[string]any{"changes": changes, "lost": res.Lost}
}

// valueChangeValue types a value the way common.tcl valuechange_value
// does by ReGa value type: a logic value as a JSON bool, a number as a
// JSON number when it reads as one, anything else as a string.
func valueChangeValue(varType string, value any) any {
	s := scalarString(value)
	switch strings.ToUpper(varType) {
	case "BOOL", "ALARM", "LOGIC":
		return s == "true" || s == "1"
	case "FLOAT", "ENUM", "NUMBER", "LIST", "INTEGER":
		if reValueChangeNumber.MatchString(s) {
			return json.Number(s)
		}
	}
	return s
}
