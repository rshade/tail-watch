package main

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"tailscale.com/tstime"
)

const (
	changesDir       = "monitors"
	changesFile      = "changes.jsonl"
	changesKeep      = 30 * 24 * time.Hour
	changesWindow    = 24 * time.Hour
	changesMax       = 50
	changesFlaps     = 4
	changesRepeats   = 10
	changesQueue     = 1024
	changesPruneEach = 24 * time.Hour
	changesListMax   = 64
	changesNameMax   = 128
	// changesNearby is how long before a failure a change is still worth naming.
	changesNearby = 15 * time.Minute
	// changesLate is how long after the start of a failure a node may still be
	// reported offline and count. The monitor page has the same limit.
	changesLate = 2 * time.Minute
)

const (
	changeJoined  = "joined"
	changeLeft    = "left"
	changeOnline  = "online"
	changeOffline = "offline"
	changeRoutes  = "routes"
	changeTags    = "tags"
	changeKey     = "key"
	changeRouter  = "router"
)

// changeEntry is one line of changes.jsonl. These are the only fields that
// reach the disk; TestChangeEntryFields fails when one is added.
type changeEntry struct {
	At      time.Time `json:"at"`
	Node    string    `json:"node"`
	Kind    string    `json:"kind"`
	Added   []string  `json:"added,omitempty"`
	Removed []string  `json:"removed,omitempty"`
	// Expires is the date a node key expires. A key change without one means
	// expiry was turned off.
	Expires string `json:"expires,omitempty"`
	Expired bool   `json:"expired,omitempty"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	// Gap marks a change found after a reconnect: it happened at some point
	// while the collector could not see the tailnet.
	Gap bool `json:"gap,omitempty"`
}

func newChange(kind string, at time.Time, node string) changeEntry {
	if node == "" || strings.HasPrefix(node, "nodekey:") {
		node = "unnamed node"
	}
	if len(node) > changesNameMax {
		node = strings.ToValidUTF8(node[:changesNameMax], "")
	}
	return changeEntry{
		At: at.UTC(), Node: node, Kind: kind,
		Added: nil, Removed: nil, Expires: "", Expired: false, From: "", To: "", Gap: false,
	}
}

// peerDelta is what one bus message did to one peer. The peer as it was and as
// it is now say which monitors it belongs to, and are never written.
type peerDelta struct {
	prev, next *peerInfo
	suffix     string
	entries    []changeEntry
}

// diffPeer lists what changed between two views of a node. A nil prev joined
// and a nil next left. A state that one view does not know is not a change.
func diffPeer(prev, next *peerInfo, at time.Time) []changeEntry {
	switch {
	case prev == nil && next == nil:
		return nil
	case prev == nil:
		return []changeEntry{newChange(changeJoined, at, next.Name)}
	case next == nil:
		return []changeEntry{newChange(changeLeft, at, prev.Name)}
	}
	var out []changeEntry
	was, wasKnown := prev.Online.Get()
	is, isKnown := next.Online.Get()
	if wasKnown && isKnown && was != is {
		kind := changeOffline
		if is {
			kind = changeOnline
		}
		out = append(out, newChange(kind, at, next.Name))
	}
	list := func(kind string, before, after []string) {
		e := newChange(kind, at, next.Name)
		e.Added, e.Removed = missingFrom(after, before), missingFrom(before, after)
		if len(e.Added)+len(e.Removed) > 0 {
			out = append(out, e)
		}
	}
	if !samePrefixes(prev.Routes, next.Routes) {
		list(changeRoutes, prefixStrings(prev.Routes), prefixStrings(next.Routes))
	}
	list(changeTags, prev.Tags, next.Tags)
	if prev.KeyExpiry.Unix() != next.KeyExpiry.Unix() || prev.Expired != next.Expired {
		e := newChange(changeKey, at, next.Name)
		if !next.KeyExpiry.IsZero() {
			e.Expires = next.KeyExpiry.UTC().Format(time.DateOnly)
			e.Expired = next.Expired || !next.KeyExpiry.After(at)
		}
		out = append(out, e)
	}
	return out
}

// missingFrom lists the items of a that b lacks, sorted.
func missingFrom(a, b []string) []string {
	had := make(map[string]bool, len(b))
	for _, item := range b {
		had[item] = true
	}
	var out []string
	for _, item := range a {
		if !had[item] {
			out = append(out, item)
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	return out[:min(len(out), changesListMax)]
}

func prefixStrings(prefs []netip.Prefix) []string {
	out := make([]string, len(prefs))
	for i, pref := range prefs {
		out[i] = pref.String()
	}
	return out
}

// onNode reports whether t's address names p. A LAN target behind a router is
// not on the router. The hostname does not count, because a node picks its own
// and could otherwise write into another monitor's log. For the same reason a
// short name counts only for a node of this tailnet, whose suffix is given.
func onNode(t *Target, p *peerInfo, suffix string) bool {
	if t == nil || p == nil || t.Network == NetworkLocal {
		return false
	}
	addr := strings.TrimSuffix(strings.TrimSpace(t.Addr), ".")
	if ip, err := netip.ParseAddr(addr); err == nil {
		return slices.Contains(p.IPs, ip.Unmap())
	}
	return p.DNSName != "" && (strings.EqualFold(addr, p.DNSName) ||
		(suffix != "" && strings.EqualFold(addr+"."+strings.Trim(suffix, "."), p.DNSName)))
}

// changeLog writes tailnet changes to the folder of each monitor they concern.
// A node without a monitor is never recorded. Nothing is kept in memory, and a
// nil log, which is what the app holds without a state_dir, records nothing.
type changeLog struct {
	log     *slog.Logger
	clock   tstime.Clock
	files   *lineLog
	targets func() []*Target
	queue   chan func()
	// mu holds a whole queued write, so forget cannot land in the middle of one.
	mu      sync.Mutex
	dropped atomic.Bool
	failed  atomic.Bool
}

func newChangeLog(
	log *slog.Logger, clock tstime.Clock, stateDir string, targets func() []*Target,
) (*changeLog, error) {
	files, err := openLineLog(stateDir, changesDir, changesFile)
	if err != nil {
		return nil, err
	}
	return &changeLog{
		log: log, clock: clock, files: files, targets: targets,
		queue: make(chan func(), changesQueue), mu: sync.Mutex{}, dropped: atomic.Bool{}, failed: atomic.Bool{},
	}, nil
}

// run writes queued changes until ctx is canceled, and drops old ones at
// startup and once a day.
func (c *changeLog) run(ctx context.Context) {
	if c == nil {
		return
	}
	tick, ticks := c.clock.NewTicker(changesPruneEach)
	defer tick.Stop()
	c.prune()
	for {
		select {
		case <-ctx.Done():
			return
		case write := <-c.queue:
			write()
		case <-ticks:
			c.prune()
		}
	}
}

// enqueue never blocks: its callers hold up the peer view and the classifier.
func (c *changeLog) enqueue(write func(targets []*Target)) {
	locked := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		write(c.targets())
	}
	select {
	case c.queue <- locked:
	default:
		if !c.dropped.Swap(true) {
			c.log.Warn("change log is behind; dropping changes")
		}
	}
}

// peersChanged records what one bus message changed.
func (c *changeLog) peersChanged(deltas []peerDelta) {
	if c == nil || len(deltas) == 0 {
		return
	}
	c.enqueue(func(targets []*Target) {
		for _, d := range deltas {
			for _, t := range targets {
				if onNode(t, d.prev, d.suffix) || onNode(t, d.next, d.suffix) {
					c.write(t.Name, d.entries...)
				}
			}
		}
	})
}

// routerChanged records that a monitor is behind another router. A first
// router is not a change: every start of the collector learns them again.
func (c *changeLog) routerChanged(name, from, to string) {
	if c == nil || from == "" || from == to {
		return
	}
	e := newChange(changeRouter, c.clock.Now(), name)
	e.From, e.To = from, to
	c.enqueue(func(targets []*Target) {
		if slices.ContainsFunc(targets, func(t *Target) bool { return t.Name == name }) {
			c.write(name, e)
		}
	})
}

func (c *changeLog) write(monitor string, entries ...changeEntry) {
	if !folderOK(monitor) {
		return
	}
	for _, e := range entries {
		line, err := json.Marshal(e)
		if err == nil {
			err = c.files.append(monitor, line)
		}
		c.report(err)
	}
}

// report warns about the first failure, and again after the daily prune.
func (c *changeLog) report(err error) {
	if err != nil && !c.failed.Swap(true) {
		c.log.Warn("change log failed", "err", err)
	}
}

func (c *changeLog) prune() {
	c.dropped.Store(false)
	c.failed.Store(false)
	oldest := c.clock.Now().Add(-changesKeep)
	c.report(c.files.prune(func(line []byte) bool {
		var e changeEntry
		return json.Unmarshal(line, &e) == nil && e.At.After(oldest)
	}))
}

// forget deletes the log of a monitor that is no longer registered. A write
// still in the queue finds no such monitor and is skipped.
func (c *changeLog) forget(name string) {
	if c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.report(c.files.remove(name))
	}
}

// thinRepeats keeps the newest few of each kind of change per node, so one that
// repeats does not push everything else off the page. The changes on either
// side of a failure always stay, because they are the ones that may explain it.
func thinRepeats(newestFirst []changeView, downSince time.Time) []changeView {
	before, after := -1, -1
	if !downSince.IsZero() {
		before = slices.IndexFunc(newestFirst, func(e changeView) bool { return !e.At.After(downSince) })
		after = before - 1
		if before < 0 {
			after = len(newestFirst) - 1
		}
	}
	seen := map[[2]string]int{}
	out := []changeView{}
	for i, e := range newestFirst {
		kind, limit := e.Kind, changesRepeats
		if kind == changeOnline || kind == changeOffline {
			kind, limit = changeOnline, changesFlaps
		}
		key := [2]string{e.Node, kind}
		seen[key]++
		if i == before || i == after || (seen[key] <= limit && len(out) < changesMax-2) {
			out = append(out, e)
		}
	}
	return out
}

// changeView is one change as the page and an event show it. Monitor is the monitor whose
// log it came from, which is the name the operator knows the node by.
type changeView struct {
	changeEntry

	Monitor string `json:"monitor"`
}

// recent is what the monitor page shows: the last day, without the repeats.
func (c *changeLog) recent(name, router string, downSince time.Time) []changeView {
	if c == nil {
		return []changeView{}
	}
	return thinRepeats(c.around(name, router, c.clock.Now().Add(-changesWindow)), downSince)
}

// nearby is the change around a monitor closest to the start of its failure, or
// nil when nothing changed near it. Tailscale reports a node offline some time
// after it stops answering, so that report also counts shortly after the start,
// unless the node is back. Any other change after the start may be a
// consequence. It says what happened, not what caused the failure.
func (c *changeLog) nearby(name, router string, start time.Time) *changeView {
	if c == nil || start.IsZero() {
		return nil
	}
	var late *changeView
	back := map[string]bool{}
	for _, e := range c.around(name, router, start.Add(-changesWindow)) {
		after := e.At.Sub(start)
		if after <= 0 {
			if -after > changesNearby || (late != nil && late.At.Sub(start) < -after) {
				return late
			}
			return &e
		}
		switch {
		case e.Kind == changeOnline:
			back[e.Node] = true
		case e.Kind == changeOffline && after <= changesLate && !back[e.Node]:
			late = &e
		}
	}
	return late
}

// around is every change that concerns a monitor, newest first: its own, and
// those of the router it is or was behind.
func (c *changeLog) around(name, router string, since time.Time) []changeView {
	out := c.load(name, since)
	routers := []string{router}
	for _, e := range out {
		if e.Kind == changeRouter {
			routers = append(routers, e.From, e.To)
		}
	}
	slices.Sort(routers)
	for _, other := range slices.Compact(routers) {
		if other != "" && other != name {
			out = append(out, c.load(other, since)...)
		}
	}
	slices.SortStableFunc(out, func(a, b changeView) int {
		return cmp.Or(b.At.Compare(a.At), strings.Compare(a.Node, b.Node), strings.Compare(a.Kind, b.Kind))
	})
	// Two monitors on one node hold the same line. The first is the page's own.
	out = slices.CompactFunc(out, func(a, b changeView) bool {
		return a.At.Equal(b.At) && a.Node == b.Node && a.Kind == b.Kind
	})
	return out
}

func (c *changeLog) load(name string, since time.Time) []changeView {
	lines, err := c.files.read(name)
	c.report(err)
	out := []changeView{}
	for _, line := range lines {
		var e changeEntry
		if json.Unmarshal(line, &e) == nil && e.At.After(since) {
			out = append(out, changeView{changeEntry: e, Monitor: name})
		}
	}
	return out
}
