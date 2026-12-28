package geneva

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// StrategyStat is the exported status/API contract for one saved strategy.
// Hosts are never exposed here: persistence keeps bounded hashes only.
type StrategyStat struct {
	ID          string  `json:"id"`
	Strategy    string  `json:"strategy"`
	Domains     int     `json:"domains"`
	Successes   uint64  `json:"successes"`
	Failures    uint64  `json:"failures"`
	LastSuccess int64   `json:"last_success"`
	HTTP        bool    `json:"http"`
	HTTPS       bool    `json:"https"`
	Rating      float64 `json:"rating"`
}

const (
	historyMaxStrategies = 64
	historyMaxHosts      = 32
	historyQuietPeriod   = 5 * time.Second
	historyMaxCandidates = 8
	historyMaxFileBytes  = 1 << 20
)

var historyID = regexp.MustCompile(`^[a-z0-9]{1,32}$`)
var hostTagRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// validateStrategy requires real geneva strategy syntax: usable() is the
// shared gate (bracketed rule, trailing `\/>`, bounded length, no sleep),
// which also excludes option-style arguments reaching the CLI.
func validateStrategy(s string) error {
	if !usable(s) {
		return fmt.Errorf("strategy %q is not usable", s)
	}
	return nil
}

func hostTag(host string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSuffix(host, "."))))
	return hex.EncodeToString(sum[:])[:16]
}

type strategyEntry struct {
	ID          string
	Strategy    string
	Successes   uint64
	Failures    uint64
	LastSuccess time.Time
	HTTP        bool
	HTTPS       bool
	hosts       []string // LRU-ordered hashes
	hostSet     map[string]struct{}
}

func newStrategyEntry(id, strategy string) *strategyEntry {
	return &strategyEntry{ID: id, Strategy: strategy, hostSet: make(map[string]struct{})}
}

func (e *strategyEntry) stat() StrategyStat {
	total := e.Successes + e.Failures
	rating := 0.0
	if total > 0 {
		rating = float64(e.Successes) / float64(total)
	}
	var last int64
	if !e.LastSuccess.IsZero() {
		last = e.LastSuccess.Unix()
	}
	return StrategyStat{ID: e.ID, Strategy: e.Strategy, Domains: len(e.hosts), Successes: e.Successes, Failures: e.Failures,
		LastSuccess: last, HTTP: e.HTTP, HTTPS: e.HTTPS, Rating: rating}
}

func (e *strategyEntry) touchHost(tag string) {
	if _, ok := e.hostSet[tag]; ok {
		return
	}
	if len(e.hosts) >= historyMaxHosts {
		drop := e.hosts[0]
		e.hosts = e.hosts[1:]
		delete(e.hostSet, drop)
	}
	e.hosts = append(e.hosts, tag)
	e.hostSet[tag] = struct{}{}
}

// strategyHistory is a zero-ready thread-safe store of verified strategies.
type strategyHistory struct {
	mu      sync.Mutex
	path    string
	items   map[string]*strategyEntry
	order   []string // id insertion order, for deterministic ids and flush
	next    uint64
	dirty   bool
	changed chan struct{}
}

func (h *strategyHistory) ensureLocked() {
	if h.items == nil {
		h.items = make(map[string]*strategyEntry)
	}
	if h.changed == nil {
		h.changed = make(chan struct{}, 1)
	}
}

func (h *strategyHistory) markDirtyLocked() {
	h.dirty = true
	select {
	case h.changed <- struct{}{}:
	default:
	}
}

// init loads a previously persisted store. Path is optional; a missing or
// invalid file starts an empty store rather than failing the daemon.
func (h *strategyHistory) init(path string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ensureLocked()

	h.path = path
	h.items = make(map[string]*strategyEntry)
	h.order = nil
	h.next = 0
	h.dirty = false
	if path == "" {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, historyMaxFileBytes))
	if err != nil {
		return
	}
	var doc struct {
		Version int             `json:"version"`
		Items   []persistedStat `json:"strategies"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || doc.Version != 1 || len(doc.Items) > historyMaxStrategies {
		return
	}
	for _, it := range doc.Items {
		if !historyID.MatchString(it.ID) || validateStrategy(it.Strategy) != nil || it.Successes == 0 {
			continue
		}
		if len(it.Hosts) > historyMaxHosts {
			continue
		}
		e := &strategyEntry{ID: it.ID, Strategy: it.Strategy, Successes: it.Successes,
			Failures: it.Failures, HTTP: it.HTTP, HTTPS: it.HTTPS,
			hosts: nil, hostSet: make(map[string]struct{}, len(it.Hosts))}
		for _, t := range it.Hosts {
			if !hostTagRe.MatchString(t) {
				e = nil
				break
			}
			if _, dup := e.hostSet[t]; dup {
				continue
			}
			e.hostSet[t] = struct{}{}
			e.hosts = append(e.hosts, t)
		}
		if e == nil {
			continue // nonhex or oversized tag: reject entry
		}
		e.LastSuccess = decodeTime(it.LastSuccess)
		if _, dup := h.items[e.ID]; dup {
			continue
		}
		n, cerr := strconv.ParseUint(it.ID, 10, 64)
		if cerr != nil || n == math.MaxUint64 {
			continue // id overflow: reject
		}
		h.items[e.ID] = e
		h.order = append(h.order, e.ID)
		if n >= h.next {
			if n == math.MaxUint64 {
				h.next = math.MaxUint64
			} else {
				h.next = n + 1
			}
		}
	}
}

func decodeTime(unix int64) time.Time {
	if unix <= 0 {
		return time.Time{}
	}
	return time.Unix(unix, 0)
}

// run persists with a quiet period after changes and always flushes the final
// state when ctx is cancelled.
func (h *strategyHistory) run(ctx context.Context) {
	for {
		h.mu.Lock()
		h.ensureLocked()
		ch := h.changed
		h.mu.Unlock()
		select {
		case <-ctx.Done():
			h.persist()
			return
		case <-ch:
		}
		timer := time.NewTimer(historyQuietPeriod)
		select {
		case <-ctx.Done():
			timer.Stop()
			h.persist()
			return
		case <-timer.C:
			h.mu.Lock()
			still := h.dirty
			h.mu.Unlock()
			if !still {
				continue
			}
			h.persist()
		}
	}
}

type persistedStat struct {
	ID          string   `json:"id"`
	Strategy    string   `json:"strategy"`
	Successes   uint64   `json:"successes"`
	Failures    uint64   `json:"failures"`
	LastSuccess int64    `json:"last_success"`
	HTTP        bool     `json:"http"`
	HTTPS       bool     `json:"https"`
	Hosts       []string `json:"hosts"`
}

// persist writes atomically (temp file + rename, 0600) with hashed hosts only.
func (h *strategyHistory) persist() {
	h.mu.Lock()
	if h.path == "" || !h.dirty {
		h.mu.Unlock()
		return
	}
	doc := struct {
		Version int             `json:"version"`
		Items   []persistedStat `json:"strategies"`
	}{Version: 1}
	for _, id := range h.order {
		e := h.items[id]
		if e == nil {
			continue
		}
		doc.Items = append(doc.Items, persistedStat{ID: e.ID, Strategy: e.Strategy,
			Successes: e.Successes, Failures: e.Failures, LastSuccess: e.stat().LastSuccess,
			HTTP: e.HTTP, HTTPS: e.HTTPS, Hosts: append([]string(nil), e.hosts...)})
	}
	data, err := json.MarshalIndent(doc, "", " ")
	h.dirty = false
	h.mu.Unlock()
	if err != nil {
		return
	}
	dir := filepath.Dir(h.path)
	tmp, err := os.CreateTemp(dir, ".poxui-geneva-*.tmp")
	if err != nil {
		return
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return
	}
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		os.Remove(name)
		return
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return
	}
	if err := os.Rename(name, h.path); err != nil {
		os.Remove(name)
	}
}

// candidates ranks stored strategies for the port's protocol: entries proven
// for that protocol first, then by successes, fewest failures, newest first.
func (h *strategyHistory) candidates(port uint16) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.items) == 0 {
		return nil
	}
	matched := func(e *strategyEntry) bool {
		switch port {
		case 80:
			return e.HTTP
		case 443:
			return e.HTTPS
		}
		return false // no unbounded fallback on unknown ports
	}
	var list []*strategyEntry
	for _, id := range h.order {
		if e := h.items[id]; e != nil && matched(e) {
			list = append(list, e)
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		ra, rb := float64(a.Successes)/float64(a.Successes+a.Failures), float64(b.Successes)/float64(b.Successes+b.Failures)
		if ra != rb {
			return ra > rb
		}
		if a.Successes != b.Successes {
			return a.Successes > b.Successes
		}
		return a.LastSuccess.After(b.LastSuccess)
	})
	out := make([]string, 0, min(historyMaxCandidates, len(list)))
	for _, e := range list {
		out = append(out, e.Strategy)
		if len(out) >= historyMaxCandidates {
			break
		}
	}
	return out
}

// record adds a newly verified strategy on success; failures only accumulate
// on strategies already in the store.
func (h *strategyHistory) record(k Key, strategy string, ok bool) {
	if validateStrategy(strategy) != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ensureLocked()
	for _, e := range h.items {
		if e.Strategy == strategy {
			if ok {
				e.Successes++
				e.LastSuccess = time.Now()
				switch k.Addr.Port() {
				case 80:
					e.HTTP = true
				case 443:
					e.HTTPS = true
				}
				e.touchHost(hostTag(k.Host))
				h.markDirtyLocked()
			} else {
				e.Failures++
				h.markDirtyLocked()
			}
			return
		}
	}
	if !ok {
		return // failures never mint entries
	}
	if len(h.items) >= historyMaxStrategies {
		return
	}
	if h.next == math.MaxUint64 {
		return // exhausted ids: keep store frozen
	}
	h.next++
	e := newStrategyEntry(strconv.FormatUint(h.next, 10), strategy)
	e.Successes = 1
	e.LastSuccess = time.Now()
	switch k.Addr.Port() {
	case 80:
		e.HTTP = true
	case 443:
		e.HTTPS = true
	}
	e.touchHost(hostTag(k.Host))
	h.items[e.ID] = e
	h.order = append(h.order, e.ID)
	h.markDirtyLocked()
}

func (h *strategyHistory) snapshot() []StrategyStat {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.items) == 0 {
		return nil
	}
	list := make([]StrategyStat, 0, len(h.items))
	for _, id := range h.order {
		if e := h.items[id]; e != nil {
			list = append(list, e.stat())
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].LastSuccess != list[j].LastSuccess {
			return list[i].LastSuccess > list[j].LastSuccess
		}
		return list[i].ID < list[j].ID
	})
	return list
}

// remove deletes one strategy; an empty id clears the whole store.
func (h *strategyHistory) remove(id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ensureLocked()
	if id == "" {
		h.items = make(map[string]*strategyEntry)
		h.order = nil
		h.next = 0
		h.markDirtyLocked()
		return nil
	}
	e, ok := h.items[id]
	if !ok {
		return fmt.Errorf("unknown strategy %q", id)
	}
	delete(h.items, id)
	for i, oid := range h.order {
		if oid == id {
			h.order = append(h.order[:i], h.order[i+1:]...)
			break
		}
	}
	_ = e
	h.markDirtyLocked()
	return nil
}
