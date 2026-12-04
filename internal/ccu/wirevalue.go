// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ.

package ccu

import (
	"fmt"
	"math"
	"slices"
	"time"

	"sukramj.dev/go-hmrpc/value"
)

// toValue converts the simulator's catalogue and state data to its wire
// value. The data comes from json.Unmarshal into any, where every JSON
// number is a float64, so an integral float within the int32 range is
// sent as an int: device and paramset descriptions carry integers
// (VERSION, FLAGS, DIRECTION, MIN/MAX of INTEGER parameters) that a CCU
// sends as i4. value.Of would send them as double. A type the wire cannot
// carry is sent as its fmt rendering instead of failing the answer.
//
// The parameter is any because the input is decoded JSON and runtime
// state of arbitrary shape; every accepted type is listed in the switch.
func toValue(v any) value.Value {
	switch x := v.(type) {
	case nil:
		return value.Nil{}
	case value.Value:
		return x
	case bool:
		return value.Bool(x)
	case string:
		return value.String(x)
	case []byte:
		return value.Base64(x)
	case time.Time:
		return value.DateTime(x)
	case int:
		return value.Int(int32(x)) //nolint:gosec // catalogue integers are int32 on the wire
	case int8:
		return value.Int(int32(x))
	case int16:
		return value.Int(int32(x))
	case int32:
		return value.Int(x)
	case int64:
		return value.Int(int32(x)) //nolint:gosec // catalogue integers are int32 on the wire
	case uint:
		return value.Int(int32(x)) //nolint:gosec // catalogue integers are int32 on the wire
	case uint8:
		return value.Int(int32(x))
	case uint16:
		return value.Int(int32(x))
	case uint32:
		return value.Int(int32(x)) //nolint:gosec // catalogue integers are int32 on the wire
	case uint64:
		return value.Int(int32(x)) //nolint:gosec // catalogue integers are int32 on the wire
	case float32:
		if isIntegralFloat(float64(x)) {
			return value.Int(int32(x))
		}
		return value.Double(x)
	case float64:
		if isIntegralFloat(x) && x >= math.MinInt32 && x <= math.MaxInt32 {
			return value.Int(int32(x))
		}
		return value.Double(x)
	case [][]any:
		out := make(value.Array, len(x))
		for i, inner := range x {
			innerArr := make(value.Array, len(inner))
			for j, e := range inner {
				innerArr[j] = toValue(e)
			}
			out[i] = innerArr
		}
		return out
	case []any:
		out := make(value.Array, len(x))
		for i, e := range x {
			out[i] = toValue(e)
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		out := value.Struct{Members: make([]value.Member, 0, len(keys))}
		for _, k := range keys {
			out.Members = append(out.Members, value.Member{Name: k, Value: toValue(x[k])})
		}
		return out
	case []map[string]any:
		out := make(value.Array, len(x))
		for i, e := range x {
			out[i] = toValue(e)
		}
		return out
	case []string:
		out := make(value.Array, len(x))
		for i, e := range x {
			out[i] = value.String(e)
		}
		return out
	case []int:
		out := make(value.Array, len(x))
		for i, e := range x {
			out[i] = value.Int(int32(e)) //nolint:gosec // catalogue integers are int32 on the wire
		}
		return out
	default:
		return value.String(fmt.Sprintf("%v", x))
	}
}

// isIntegralFloat reports whether f is a finite whole number.
func isIntegralFloat(f float64) bool {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return false
	}
	return f == math.Trunc(f)
}
