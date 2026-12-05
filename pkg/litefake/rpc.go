// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ.

package litefake

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"sukramj.dev/go-hmrpc/occulited"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/value"
	"sukramj.dev/go-hmrpc/xmlrpc"
)

// Proxy limits and timings of the lite-rpc XML-RPC proxy.
const (
	proxyRequestLimit  = 4 << 20
	proxyResponseLimit = 16 << 20
	proxyTimeout       = 30 * time.Second
)

// initRefusal is the exact fault string the box answers init with,
// alone or inside system.multicall. The document it cites does not
// exist; the text is reproduced verbatim anyway because clients match
// on it.
const initRefusal = "init is not available remotely on openccu-lite: " +
	"subscribe to /api/rpc/v1/events - see docs/rpc-remote.md"

// interfaceInfo is one row of GET /api/rpc/v1/interfaces.
type interfaceInfo struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	URLPath  string `json:"url_path"`
	Running  bool   `json:"running"`
	// Addon names the add-on that provides the interface; absent for the
	// system's own interface processes.
	Addon string `json:"addon,omitempty"`
}

// handleInterfaces answers GET /api/rpc/v1/interfaces, sorted by name.
// running is false only for an interface marked down.
func (f *Fake) handleInterfaces(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := f.authorize(w, r, occulited.ScopeRPCRead, true); !ok {
		return
	}
	names := f.interfaceNames()
	out := make([]interfaceInfo, 0, len(names))
	for _, n := range names {
		st, _ := f.ifaceSnapshot(n)
		out = append(out, interfaceInfo{
			Name:     n,
			Protocol: "xmlrpc",
			URLPath:  "/api/rpc/v1/xmlrpc/" + n,
			Running:  !st.down,
			Addon:    st.addon,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// methodTier returns the scope a method needs, from the lite-rpc tier
// table. Every method not listed needs rpc:admin.
func methodTier(method string, params []value.Value) string {
	switch method {
	case "system.listMethods", "system.methodHelp", "system.methodSignature",
		"listDevices", "getDeviceDescription", "getParamsetDescription",
		"getParamset", "getParamsetId", "getValue", "getLinks", "getLinkInfo",
		"getLinkPeers", "getMetadata", "getAllMetadata", "listBidcosInterfaces",
		"getInstallMode", "getKeyMismatchDevice", "getServiceMessages",
		"listReplaceableDevices", "getVersion", "ping", "rssiInfo",
		"getLGWStatus", "listTeams", "getDeviceStatus", "getMasterValue",
		"clientServerInitialized", "refreshDeployedDeviceFirmwareList",
		"getRFLGWInfoLED", "getParamsetsInfo", "listAllDevices",
		"getBackgroundBackupState", "getCurrentDutyCycle":
		return occulited.ScopeRPCRead
	case "logLevel":
		if len(params) == 0 {
			return occulited.ScopeRPCRead
		}
		return occulited.ScopeRPCConfigure
	case "setValue":
		return occulited.ScopeRPCOperate
	case "putParamset":
		if len(params) > 1 {
			if key, err := value.AsString(params[1]); err == nil && strings.EqualFold(key, "VALUES") {
				return occulited.ScopeRPCOperate
			}
		}
		return occulited.ScopeRPCConfigure
	case "setInstallMode", "addLink", "removeLink", "setLinkInfo", "setMetadata",
		"deleteMetadata", "setBidcosInterface", "setTeam", "addDevice",
		"activateLinkParamset", "reportValueUsage", "abortDeleteDevice",
		"setRFLGWInfoLED", "setInterfaceClock", "addVirtualDevice",
		"setMasterValue", "determineParameter", "searchDevices", "setTempKey":
		return occulited.ScopeRPCConfigure
	default:
		return occulited.ScopeRPCAdmin
	}
}

// innerCall is one method invocation of a request, the sub-calls of a
// multicall unpacked.
type innerCall struct {
	method string
	params []value.Value
}

// unpackCalls lists the invocations a request makes. A system.multicall
// whose parameter is not an array of {methodName, params} structs counts
// as the single method system.multicall.
func unpackCalls(call *xmlrpc.MethodCall) []innerCall {
	whole := []innerCall{{method: call.Method, params: call.Params}}
	if call.Method != "system.multicall" || len(call.Params) != 1 {
		return whole
	}
	arr, err := value.AsArray(call.Params[0])
	if err != nil {
		return whole
	}
	out := make([]innerCall, 0, len(arr))
	for _, item := range arr {
		s, err := value.AsStruct(item)
		if err != nil {
			return whole
		}
		name, err := value.Field[value.String](s, "methodName")
		if err != nil {
			return whole
		}
		var params []value.Value
		if p, ok := s.Get("params"); ok {
			if a, err := value.AsArray(p); err == nil {
				params = a
			}
		}
		out = append(out, innerCall{method: string(name), params: params})
	}
	return out
}

// handleXMLRPC is POST /api/rpc/v1/xmlrpc/{iface}: route auth, the init
// refusal and the tier check (both as faults over HTTP 200), then the
// forward to the interface process. An interface that is marked down or
// does not answer yields 503 {"error":"down"}, JSON rather than a fault.
func (f *Fake) handleXMLRPC(w http.ResponseWriter, r *http.Request) {
	who, _, ok := f.authorize(w, r, occulited.ScopeRPCRead, true)
	if !ok {
		return
	}
	iface := r.PathValue("iface")
	st, known := f.ifaceSnapshot(iface)
	if !known {
		writeError(w, http.StatusNotFound, occulited.CodeUnknownInterface, "no such interface: "+iface)
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method-not-allowed", "use POST")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, proxyRequestLimit+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad-request", "cannot read the request: "+err.Error())
		return
	}
	if len(body) > proxyRequestLimit {
		writeError(w, http.StatusBadRequest, "bad-request", "the request exceeds 4 MiB")
		return
	}
	call, err := xmlrpc.DecodeCall(bytes.NewReader(body))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad-request", "not an XML-RPC call: "+err.Error())
		return
	}
	calls := unpackCalls(call)
	methods := make([]string, 0, len(calls))
	for _, c := range calls {
		methods = append(methods, c.method)
	}
	recordRPCMethods(r, methods)
	if f.refuseCalls(w, who, calls) {
		return
	}
	if st.down {
		f.writeDown(w, iface, "marked down")
		return
	}

	f.mu.Lock()
	if s, ok := f.ifaces[iface]; ok {
		s.calls++
	}
	f.mu.Unlock()

	resp, err := forward(r.Context(), st.daemonURL, call)
	if err != nil {
		if local, ok := errors.AsType[*localError](err); ok {
			writeFault(w, -1, local.Error())
			return
		}
		f.writeDown(w, iface, err.Error())
		return
	}
	if resp.Fault != nil {
		writeFault(w, resp.Fault.Code, resp.Fault.Message)
		return
	}
	if len(resp.Params) == 0 {
		// A void answer becomes an empty string value.
		resp.Params = []value.Value{value.String("")}
	}
	writeXMLRPC(w, &xmlrpc.MethodResponse{Params: resp.Params[:1]})
}

// refuseCalls answers the proxy's own refusals as faults over HTTP 200:
// init first, wherever it appears, then the tier check of every call.
// It reports whether it answered.
func (f *Fake) refuseCalls(w http.ResponseWriter, who principal, calls []innerCall) bool {
	for _, c := range calls {
		if c.method == "init" {
			text := initRefusal
			if f.deviates(DeviateInitFaultText) {
				text = "init is not supported"
			}
			writeFault(w, -1, text)
			return true
		}
	}
	for _, c := range calls {
		tier := methodTier(c.method, c.params)
		if !hasScope(who.scopes, tier) {
			text := "not permitted: " + c.method + " needs " + tier
			if f.deviates(DeviateTierFaultText) {
				text = "forbidden: " + c.method + " requires " + tier
			}
			writeFault(w, -1, text)
			return true
		}
	}
	return false
}

// localError is a failure on the box's side of the forward (the request
// could not be re-encoded); it becomes fault -1, not 503.
type localError struct{ err error }

func (e *localError) Error() string { return e.err.Error() }
func (e *localError) Unwrap() error { return e.err }

// forward sends call to the interface process re-encoded as ISO-8859-1
// and decodes its answer. Every failure to get a decodable answer
// (refused, timeout, non-2xx, undecodable) is an error: the process
// does not answer.
func forward(ctx context.Context, url string, call *xmlrpc.MethodCall) (*xmlrpc.MethodResponse, error) {
	payload, err := encodeLatin1Call(call)
	if err != nil {
		return nil, &localError{err: err}
	}
	ctx, cancel := context.WithTimeout(ctx, proxyTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, &localError{err: err}
	}
	req.Header.Set("Content-Type", "text/xml; charset=ISO-8859-1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, proxyResponseLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > proxyResponseLimit {
		return nil, errors.New("answer exceeds 16 MiB")
	}
	mr, err := xmlrpc.DecodeResponse(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("undecodable answer: %w", err)
	}
	return mr, nil
}

// ncrMarkOpen and ncrMarkClose bracket a code point that ISO-8859-1
// cannot carry while the call passes through the Latin-1 encoder; the
// markers are then rewritten into numeric character references.
const (
	ncrMarkOpen  = "¤¤NCR"
	ncrMarkClose = "¤¤"
)

// encodeLatin1Call encodes call as ISO-8859-1, turning every character
// outside Latin-1 into a numeric character reference the way the box
// re-encodes a UTF-8 request before forwarding it. The XML-RPC encoder
// writes ISO-8859-1 and refuses a rune above U+00FF, so such runes are
// marked first and the markers rewritten in the encoded bytes.
func encodeLatin1Call(call *xmlrpc.MethodCall) ([]byte, error) {
	marked := false
	params := make([]value.Value, len(call.Params))
	for i, p := range call.Params {
		params[i] = markNonLatin1(p, &marked)
	}
	var buf bytes.Buffer
	if err := xmlrpc.EncodeCall(&buf, &xmlrpc.MethodCall{Method: call.Method, Params: params}); err != nil {
		return nil, err
	}
	if !marked {
		return buf.Bytes(), nil
	}
	return rewriteMarks(buf.Bytes()), nil
}

// markNonLatin1 replaces every rune above U+00FF in string carriers
// with a marker the Latin-1 encoder passes through.
func markNonLatin1(v value.Value, marked *bool) value.Value {
	switch t := v.(type) {
	case value.String:
		return value.String(markString(string(t), marked))
	case value.Struct:
		members := make([]value.Member, len(t.Members))
		for i, m := range t.Members {
			members[i] = value.Member{Name: markString(m.Name, marked), Value: markNonLatin1(m.Value, marked)}
		}
		return value.Struct{Members: members}
	case value.Array:
		out := make(value.Array, len(t))
		for i, item := range t {
			out[i] = markNonLatin1(item, marked)
		}
		return out
	default:
		return v
	}
}

func markString(s string, marked *bool) string {
	var b strings.Builder
	for _, r := range s {
		if r > 0xFF {
			*marked = true
			b.WriteString(ncrMarkOpen + strconv.Itoa(int(r)) + ncrMarkClose)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// rewriteMarks replaces the Latin-1 bytes of every marker with the
// numeric character reference it stands for.
func rewriteMarks(latin1 []byte) []byte {
	open := []byte{0xA4, 0xA4, 'N', 'C', 'R'}
	closeMark := []byte{0xA4, 0xA4}
	var out bytes.Buffer
	for {
		i := bytes.Index(latin1, open)
		if i < 0 {
			out.Write(latin1)
			return out.Bytes()
		}
		out.Write(latin1[:i])
		rest := latin1[i+len(open):]
		before, after, ok := bytes.Cut(rest, closeMark)
		if !ok {
			out.Write(latin1[i:])
			return out.Bytes()
		}
		out.WriteString("&#" + string(before) + ";")
		latin1 = after
	}
}

// writeDown answers 503 {"error":"down"} for an interface process that
// does not answer ([DeviateDownErrorCode] changes the code).
func (f *Fake) writeDown(w http.ResponseWriter, iface, detail string) {
	code := "down"
	if f.deviates(DeviateDownErrorCode) {
		code = "interface-down"
	}
	writeError(w, http.StatusServiceUnavailable, code,
		"the interface process does not answer: "+iface+": "+detail)
}

// writeFault answers an XML-RPC fault over HTTP 200.
func writeFault(w http.ResponseWriter, code hmrpc.FaultCode, msg string) {
	writeXMLRPC(w, &xmlrpc.MethodResponse{Fault: &hmrpc.Fault{Code: code, Message: msg}})
}

// utf8Preamble is the declaration of every proxy answer.
const utf8Preamble = `<?xml version="1.0" encoding="UTF-8"?>`

// writeXMLRPC writes mr as the box answers: UTF-8, the way occulited
// re-encodes what a Latin-1 interface process returned. The XML-RPC
// encoder writes ISO-8859-1, so its bytes are transcoded and the
// declaration replaced; a rune above U+00FF, which the encoder refuses,
// travels through it as a marker and is restored in the UTF-8 text.
func writeXMLRPC(w http.ResponseWriter, mr *xmlrpc.MethodResponse) {
	text, err := encodeUTF8Response(mr)
	if err != nil {
		text, err = encodeUTF8Response(&xmlrpc.MethodResponse{Fault: &hmrpc.Fault{Code: -1, Message: "cannot encode the answer"}})
		if err != nil {
			http.Error(w, "encode failed", http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, text)
}

// encodeUTF8Response renders mr as a UTF-8 XML-RPC document.
func encodeUTF8Response(mr *xmlrpc.MethodResponse) (string, error) {
	marked := false
	out := &xmlrpc.MethodResponse{Params: make([]value.Value, len(mr.Params))}
	for i, p := range mr.Params {
		out.Params[i] = markNonLatin1(p, &marked)
	}
	if mr.Fault != nil {
		out.Fault = &hmrpc.Fault{Code: mr.Fault.Code, Message: markString(mr.Fault.Message, &marked)}
	}
	var buf bytes.Buffer
	if err := xmlrpc.EncodeResponse(&buf, out); err != nil {
		return "", err
	}
	runes := make([]rune, buf.Len())
	for i, c := range buf.Bytes() {
		runes[i] = rune(c)
	}
	text := string(runes)
	if i := strings.Index(text, "?>"); strings.HasPrefix(text, "<?xml") && i >= 0 {
		text = utf8Preamble + text[i+2:]
	}
	if marked {
		text = restoreMarks(text)
	}
	return text, nil
}

// restoreMarks replaces every marker in UTF-8 text with the character
// it stands for.
func restoreMarks(text string) string {
	var b strings.Builder
	for {
		before, rest, ok := strings.Cut(text, ncrMarkOpen)
		if !ok {
			b.WriteString(text)
			return b.String()
		}
		digits, after, ok := strings.Cut(rest, ncrMarkClose)
		n, err := strconv.Atoi(digits)
		if !ok || err != nil || n < 0 || n > unicode.MaxRune {
			b.WriteString(before + ncrMarkOpen)
			text = rest
			continue
		}
		b.WriteString(before)
		b.WriteRune(rune(n))
		text = after
	}
}

// stateAnswer is the GET /api/rpc/v1/state answer.
type stateAnswer struct {
	Entries     []stateEntry `json:"entries"`
	Total       int          `json:"total"`
	Unconfirmed int          `json:"unconfirmed"`
	Next        string       `json:"next,omitempty"`
	EventID     string       `json:"event_id"`
}

// Paging bounds of /api/rpc/v1/state.
const (
	stateLimitDefault = 1000
	stateLimitMax     = 5000
)

// handleState answers GET /api/rpc/v1/state. event_id is read before the
// values, so a client that resumes the stream from it misses nothing
// that happened after its seed. next is an opaque cursor.
func (f *Fake) handleState(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := f.authorize(w, r, occulited.ScopeRPCRead, true); !ok {
		return
	}
	boot, seq := f.ring.position()
	q := r.URL.Query()
	limit := stateLimitDefault
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > stateLimitMax {
			writeError(w, http.StatusBadRequest, "bad-request", "limit must be 1-5000")
			return
		}
		limit = n
	}
	offset := 0
	if s := q.Get("after"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "bad-request", "invalid after cursor")
			return
		}
		offset = n
	}
	flt := parseFilter(q)
	var matched []stateEntry
	for _, e := range f.values.snapshot() {
		if flt.matchState(e.Interface, e.Address, e.Datapoint) {
			matched = append(matched, e)
		}
	}
	ans := stateAnswer{Entries: []stateEntry{}, Total: len(matched), EventID: boot + "-" + strconv.FormatUint(seq, 10)}
	for _, e := range matched {
		if !e.Confirmed {
			ans.Unconfirmed++
		}
	}
	if offset < len(matched) {
		end := min(offset+limit, len(matched))
		ans.Entries = matched[offset:end]
		if end < len(matched) {
			ans.Next = strconv.Itoa(end)
		}
	}
	writeJSON(w, http.StatusOK, ans)
}
