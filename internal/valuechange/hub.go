// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ.

// Package valuechange models the client interface of ReGaHss behind the
// CCU's ValueChange.* JSON-RPC methods: long polling of system variable
// value changes.
//
// The methods arrived with OpenCCU-Base 29a8db15 (PR #456; ReGaHss
// R1.00.0388.0279 came with PR #461); no OpenCCU release has them yet.
// What this package does was measured on a CCU 3.89.14.20261204 with
// that ReGaHss, except where a comment cites the firmware source or
// says "simulator choice". The points the measurement left open, and how the
// simulator settles them:
//
//   - Expiry: ReGaHss drops a client that does not poll for roughly
//     twice its maxWait (measured: alive at 2.5×, gone at 5×). The hub
//     drops it after exactly max(2×maxWait, MinExpiry) without a poll —
//     stricter on purpose, so a client that relies on the slack fails
//     here first.
//   - minWait for changes already buffered when a poll starts counts
//     from the start of the poll (measured), and a change never delays
//     the answer past the poll's maxWait deadline (measured).
//   - GetValues answers in the hub's own order. The CCU's order is not
//     by id either; a client must not rely on it.
//   - Only system variables are objects here: device datapoints have no
//     ReGa ids in the simulator.
package valuechange

import (
	"crypto/rand"
	"errors"
	"math/big"
	"slices"
	"strconv"
	"sync"
	"time"

	"sukramj.dev/godevccu/internal/state"
)

const (
	// MaxClients is the number of clients ReGaHss serves at once, across
	// all sessions (measured: the 17th subscribe fails).
	MaxClients = 16
	// BufferSize is the number of changes a client keeps between polls
	// (measured: 700 writes gave 499 changes and lost 201).
	BufferSize = 499
	// DefaultMaxWait is the poll wait when subscribe names none.
	DefaultMaxWait = 30 * time.Second
	// MaxWaitLimit caps maxWait (measured: 90000 ms waited 60 s).
	MaxWaitLimit = 60 * time.Second
	// defaultMinExpiry is the floor of the idle limit, so a client with
	// maxWait 0 lives long enough to be polled (measured: gone within
	// 3 s).
	defaultMinExpiry = 2 * time.Second
)

// ErrUnknownClient is returned for a client id the session does not
// own, or one that expired or was unsubscribed (CCU: 404).
var ErrUnknownClient = errors.New("unknown client")

// ErrNoFreeClient is returned when [MaxClients] clients exist (CCU: 409).
var ErrNoFreeClient = errors.New("no free client")

// Change is one entry of a poll or getValues answer.
type Change struct {
	ID      int
	Time    time.Time // zero in GetValues
	VarType string
	Value   any
}

// Result is the answer of Poll and GetValues.
type Result struct {
	Changes []Change
	Lost    int
}

// Hub holds the clients. It is safe for concurrent use.
type Hub struct {
	// MinExpiry is the floor of the idle limit. Tests set it to 0.
	MinExpiry time.Duration

	mu      sync.Mutex
	clients map[string]*client // live in "ReGaHss"
	owners  map[string]string  // client id -> session id; models the owner files
	source  func() []*state.SystemVariable

	stop chan struct{} // closed by Close; replaced by Open
}

type client struct {
	all      bool // "sysvars"
	ids      map[int]struct{}
	maxWait  time.Duration
	minWait  time.Duration
	buf      []Change
	lost     int
	lastUsed time.Time // subscribe, or the end of the last poll
	polling  bool
	pollGen  uint64        // a newer poll bumps it
	wake     chan struct{} // closed and replaced on change, takeover, removal
}

// New returns a hub reading the current system variables from source.
func New(source func() []*state.SystemVariable) *Hub {
	return &Hub{
		MinExpiry: defaultMinExpiry,
		clients:   make(map[string]*client),
		owners:    make(map[string]string),
		source:    source,
		stop:      make(chan struct{}),
	}
}

// Close ends every waiting poll with an empty result, and makes every
// later poll answer at once until Open. Idempotent.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.stoppedLocked() {
		close(h.stop)
	}
}

// Open undoes Close, for a server that starts again. Idempotent.
func (h *Hub) Open() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stoppedLocked() {
		h.stop = make(chan struct{})
	}
}

// Subscribe registers a client for owner. all selects every system
// variable; ids adds single objects.
func (h *Hub) Subscribe(owner string, all bool, ids []int, maxWait, minWait time.Duration) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweepLocked(time.Now())
	if len(h.clients) >= MaxClients {
		return "", ErrNoFreeClient
	}
	id := h.newIDLocked()
	set := make(map[int]struct{}, len(ids))
	for _, i := range ids {
		set[i] = struct{}{}
	}
	h.clients[id] = &client{
		all:      all,
		ids:      set,
		maxWait:  maxWait,
		minWait:  minWait,
		lastUsed: time.Now(),
		wake:     make(chan struct{}),
	}
	h.owners[id] = owner
	return id, nil
}

// Poll waits for changes of the client and returns them. It takes no
// context on purpose: a poll whose request was abandoned still runs to
// its end and consumes the changes that arrive before then, unless a
// newer poll has taken over (measured).
func (h *Hub) Poll(owner, id string) (Result, error) {
	h.mu.Lock()
	c, err := h.lookupLocked(owner, id)
	if err != nil {
		h.mu.Unlock()
		return Result{}, err
	}
	// A second poll on the same client ends the first with an empty
	// answer (measured).
	c.pollGen++
	gen := c.pollGen
	h.wakeLocked(c)
	c.polling = true

	start := time.Now()
	deadline := start.Add(c.maxWait)
	var firstAt time.Time
	for {
		if c.pollGen != gen {
			h.mu.Unlock()
			return Result{}, nil
		}
		if h.clients[id] != c {
			// Unsubscribed while waiting (measured: 404).
			h.mu.Unlock()
			return Result{}, ErrUnknownClient
		}
		if h.stoppedLocked() {
			c.polling = false
			c.lastUsed = time.Now()
			h.mu.Unlock()
			return Result{}, nil
		}
		now := time.Now()
		until := deadline
		if len(c.buf) > 0 {
			if firstAt.IsZero() {
				firstAt = now
			}
			until = minTime(firstAt.Add(c.minWait), deadline)
		}
		if !now.Before(until) {
			break
		}
		wake, stop := c.wake, h.stop
		h.mu.Unlock()
		timer := time.NewTimer(until.Sub(now))
		select {
		case <-wake:
		case <-timer.C:
		case <-stop:
		}
		timer.Stop()
		h.mu.Lock()
	}
	res := Result{Changes: c.buf, Lost: c.lost}
	c.buf = nil
	c.lost = 0
	c.polling = false
	c.lastUsed = time.Now()
	h.mu.Unlock()
	return res, nil
}

// GetValues returns the current values of the client's objects that are
// also selected by all/ids, without time and with Lost 0. It does not
// count as activity (measured: a client read only by getValues expires).
func (h *Hub) GetValues(owner, id string, all bool, ids []int) (Result, error) {
	h.mu.Lock()
	c, err := h.lookupLocked(owner, id)
	if err != nil {
		h.mu.Unlock()
		return Result{}, err
	}
	subAll := c.all
	subIDs := make(map[int]struct{}, len(c.ids))
	for i := range c.ids {
		subIDs[i] = struct{}{}
	}
	h.mu.Unlock()

	res := Result{Changes: []Change{}}
	if h.source == nil {
		return res, nil
	}
	for _, sv := range h.source() {
		_, subscribed := subIDs[sv.ID]
		if !subAll && !subscribed {
			continue
		}
		if !all && !slices.Contains(ids, sv.ID) {
			continue
		}
		res.Changes = append(res.Changes, Change{ID: sv.ID, VarType: sv.VarType, Value: sv.Value})
	}
	return res, nil
}

// Unsubscribe removes the client. It returns true for a live client and
// false for one that had already expired (measured); both remove the
// owner record (unsubscribe.tcl).
func (h *Hub) Unsubscribe(owner, id string) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweepLocked(time.Now())
	if o, ok := h.owners[id]; !ok || o != owner {
		return false, ErrUnknownClient
	}
	delete(h.owners, id)
	c, live := h.clients[id]
	if !live {
		return false, nil
	}
	delete(h.clients, id)
	h.wakeLocked(c)
	return true, nil
}

// OnSysVarChange records a value write for every client that subscribed
// the variable. Writing the same value again is a change, and nothing
// is coalesced (measured). On overflow the oldest change is dropped and
// counted as lost (measured).
func (h *Hub) OnSysVarChange(sv state.SystemVariable) {
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweepLocked(now)
	for _, c := range h.clients {
		if _, ok := c.ids[sv.ID]; !c.all && !ok {
			continue
		}
		c.buf = append(c.buf, Change{ID: sv.ID, Time: now, VarType: sv.VarType, Value: sv.Value})
		if over := len(c.buf) - BufferSize; over > 0 {
			c.buf = slices.Delete(c.buf, 0, over)
			c.lost += over
		}
		h.wakeLocked(c)
	}
}

// ClientCount returns the number of live clients.
func (h *Hub) ClientCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweepLocked(time.Now())
	return len(h.clients)
}

// ClientWaits returns the stored maxWait and minWait of a client.
func (h *Hub) ClientWaits(id string) (maxWait, minWait time.Duration, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.clients[id]
	if !ok {
		return 0, 0, false
	}
	return c.maxWait, c.minWait, true
}

// lookupLocked checks ownership and liveness. An expired client loses
// its owner record, so the next call sees an unknown client too.
func (h *Hub) lookupLocked(owner, id string) (*client, error) {
	h.sweepLocked(time.Now())
	if o, ok := h.owners[id]; !ok || o != owner {
		return nil, ErrUnknownClient
	}
	c, ok := h.clients[id]
	if !ok {
		delete(h.owners, id)
		return nil, ErrUnknownClient
	}
	return c, nil
}

// sweepLocked removes expired clients; their owner records stay.
func (h *Hub) sweepLocked(now time.Time) {
	for id, c := range h.clients {
		if c.polling {
			continue
		}
		if now.Sub(c.lastUsed) > max(2*c.maxWait, h.MinExpiry) {
			delete(h.clients, id)
			h.wakeLocked(c)
		}
	}
}

func (h *Hub) wakeLocked(c *client) {
	close(c.wake)
	c.wake = make(chan struct{})
}

func (h *Hub) stoppedLocked() bool {
	select {
	case <-h.stop:
		return true
	default:
		return false
	}
}

// newIDLocked returns a random, non-zero decimal id not in use (the CCU
// answers a string of digits).
func (h *Hub) newIDLocked() string {
	limit := big.NewInt(1_000_000_000)
	for {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil || n.Sign() == 0 {
			continue
		}
		id := strconv.FormatInt(n.Int64(), 10)
		if _, used := h.clients[id]; used {
			continue
		}
		if _, used := h.owners[id]; used {
			continue
		}
		return id
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
